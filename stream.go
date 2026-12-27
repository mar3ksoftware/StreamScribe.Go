// Unified read/write streams and their builder — the Go analogue of .NET's
// IMutableStream / IImmutableStream / IStreamBuilder (StreamBuilder
// .CreateMutable() / .CreateImmutable()). One cursor serves both directions:
// writes overwrite at the cursor inside existing content and extend at the
// end (exactly like the .NET MutableStream), reads advance the same cursor.
// WireWriter (write-only) and WireReader (read-only) remain the narrower
// building blocks underneath; reach for these when you work with raw bytes
// directly, without defining a model.
//
// Method shapes follow Go idiom: writes return error (validation failures),
// reads return (value, error) — fluent chaining is traded for explicit
// errors.
package streamscribe

import (
	"fmt"
	"time"
)

// MutableStream is a growable stream you can both read and write with one
// cursor — the analogue of .NET's `IMutableStream` (from
// `StreamBuilder.CreateMutable()`). All primitive reads/writes mirror
// WireReader/WireWriter.
type MutableStream struct {
	backing []byte
	n       int
	pos     int
	maxLen  int
}

// NewMutableStream creates a mutable stream over a copy of initial (or empty).
func NewMutableStream(initial []byte) *MutableStream {
	return NewMutableStreamWithMax(initial, DefaultMaxArrayLength)
}

// NewMutableStreamWithMax creates a mutable stream with an explicit
// MaxArrayLength cap for length-prefixed reads (0 means the default).
func NewMutableStreamWithMax(initial []byte, maxArrayLength int) *MutableStream {
	if maxArrayLength == 0 {
		maxArrayLength = DefaultMaxArrayLength
	}
	capacity := len(initial)
	if capacity < 16 {
		capacity = 16
	}
	backing := make([]byte, capacity)
	copy(backing, initial)
	return &MutableStream{backing: backing, n: len(initial), maxLen: maxArrayLength}
}

// Len returns the number of bytes currently stored.
func (s *MutableStream) Len() int { return s.n }

// Length is an alias for Len.
func (s *MutableStream) Length() int { return s.n }

// Position returns the current read/write position (0..length).
func (s *MutableStream) Position() int { return s.pos }

// Remaining returns the bytes remaining from Position to the end.
func (s *MutableStream) Remaining() int { return s.n - s.pos }

// AtEnd reports whether the cursor is at (or past) the end.
func (s *MutableStream) AtEnd() bool { return s.pos >= s.n }

// ToBytes returns a copy of all bytes currently stored.
func (s *MutableStream) ToBytes() []byte {
	out := make([]byte, s.n)
	copy(out, s.backing[:s.n])
	return out
}

// BytesSoFar returns the bytes before the cursor (a copy) — what
// checksumming converters read.
func (s *MutableStream) BytesSoFar() []byte {
	out := make([]byte, s.pos)
	copy(out, s.backing[:s.pos])
	return out
}

// ByteAt returns the byte at an absolute index (0..length-1),
// cursor-independent.
func (s *MutableStream) ByteAt(index int) (byte, error) {
	if index < 0 || index >= s.n {
		return 0, truncatedErrorf("Index %d is outside the stream (length %d).", index, s.n)
	}
	return s.backing[index], nil
}

// Clone returns a deep copy: same bytes, cursor reset to 0.
func (s *MutableStream) Clone() *MutableStream {
	return NewMutableStreamWithMax(s.ToBytes(), s.maxLen)
}

// Equals reports byte-for-byte equality against another stream or byte
// slice (all bytes, any cursor).
func (s *MutableStream) Equals(other any) bool {
	var bs []byte
	switch o := other.(type) {
	case *MutableStream:
		bs = o.ToBytes()
	case *ImmutableStream:
		bs = o.ToBytes()
	case []byte:
		bs = o
	default:
		return false
	}
	if len(bs) != s.n {
		return false
	}
	for i := 0; i < s.n; i++ {
		if s.backing[i] != bs[i] {
			return false
		}
	}
	return true
}

// Slice returns a new immutable stream over a copy of bytes
// [offset, offset+count).
func (s *MutableStream) Slice(offset, count int) (*ImmutableStream, error) {
	if err := checkSliceRange(offset, count, s.n); err != nil {
		return nil, err
	}
	return NewImmutableStream(s.backing[offset : offset+count]), nil
}

func checkSliceRange(offset, count, length int) error {
	if offset < 0 || count < 0 || offset+count > length {
		return formatErrorf("Slice [%d,%d) outside length %d.", offset, offset+count, length)
	}
	return nil
}

// CRC32 computes the IEEE CRC-32 over all stored bytes.
func (s *MutableStream) CRC32() uint32 { return CRC32(s.ToBytes()) }

// CRC32C computes CRC-32C (Castagnoli) over all stored bytes.
func (s *MutableStream) CRC32C() uint32 { return CRC32C(s.ToBytes()) }

// MoveTo moves the cursor to an absolute position (0..length).
func (s *MutableStream) MoveTo(position int) error {
	if position < 0 || position > s.n {
		return &PointerOverflowError{Msg: pointerOverflowMessage(s.pos, 0, s.n)}
	}
	s.pos = position
	return nil
}

// MoveBy moves the cursor by a signed offset.
func (s *MutableStream) MoveBy(offset int) error { return s.MoveTo(s.pos + offset) }

// Skip skips count bytes ahead. It fails past the end.
func (s *MutableStream) Skip(count int) error {
	if count < 0 {
		return formatErrorf("Cannot skip a negative number of bytes (%d).", count)
	}
	if s.pos+count > s.n {
		return truncatedErrorf("Truncated input: wanted %d byte(s) at offset %d (length %d).", count, s.pos, s.n)
	}
	s.pos += count
	return nil
}

// SkipBytes is an alias for Skip.
func (s *MutableStream) SkipBytes(count int) error { return s.Skip(count) }

// AlignRead advances to the next alignment boundary; it returns the number
// of bytes skipped.
func (s *MutableStream) AlignRead(alignment int) (int, error) {
	if alignment <= 0 {
		return 0, formatErrorf("Alignment must be > 0, got %d.", alignment)
	}
	skipped := (alignment - (s.pos % alignment)) % alignment
	if skipped > 0 {
		if err := s.Skip(skipped); err != nil {
			return skipped, err
		}
	}
	return skipped, nil
}

// FillWith overwrites every stored byte with value and leaves the cursor at
// the end (the .NET `FillWith`). On an empty stream this is a no-op.
func (s *MutableStream) FillWith(value byte) error {
	for i := 0; i < s.n; i++ {
		s.backing[i] = value
	}
	s.pos = s.n
	return nil
}

// --- delegation plumbing -----------------------------------------------------

func (s *MutableStream) ensureCapacity(needed int) {
	if needed <= len(s.backing) {
		return
	}
	capacity := len(s.backing) * 2
	if capacity < 16 {
		capacity = 16
	}
	for capacity < needed {
		capacity *= 2
	}
	grown := make([]byte, capacity)
	copy(grown, s.backing[:s.n])
	s.backing = grown
}

// spliceWrite writes bs at the cursor (overwrite inside, extend at end) and
// advances the cursor past them.
func (s *MutableStream) spliceWrite(bs []byte) error {
	if len(bs) == 0 {
		return nil
	}
	s.ensureCapacity(s.pos + len(bs))
	copy(s.backing[s.pos:], bs)
	s.pos += len(bs)
	if s.pos > s.n {
		s.n = s.pos
	}
	return nil
}

// remainingBytes returns a view of the unread bytes (shared backing).
func (s *MutableStream) remainingBytes() []byte { return s.backing[s.pos:s.n] }

func (s *MutableStream) writeWith(fn func(*WireWriter) error) error {
	w := NewWireWriter()
	if err := fn(w); err != nil {
		return err
	}
	return s.spliceWrite(w.ToBytes())
}

// --- writes ------------------------------------------------------------------

// WriteBytes appends/overwrites raw bytes at the cursor.
func (s *MutableStream) WriteBytes(bs []byte) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteBytes(bs); return nil })
}

// WriteSpan is an alias for WriteBytes.
func (s *MutableStream) WriteSpan(bs []byte) error { return s.WriteBytes(bs) }

// WriteFixedBytes writes bytes zero-padded/truncated to fixedLength.
func (s *MutableStream) WriteFixedBytes(bs []byte, fixedLength int) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteFixedBytes(bs, fixedLength) })
}

// WritePadding writes count copies of fill (default 0).
func (s *MutableStream) WritePadding(count int, fill ...byte) error {
	return s.writeWith(func(w *WireWriter) error { return w.WritePadding(count, fill...) })
}

// WriteUInt8 writes one unsigned byte at the cursor.
func (s *MutableStream) WriteUInt8(v uint8) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt8(v); return nil })
}

// WriteInt8 writes one signed byte at the cursor.
func (s *MutableStream) WriteInt8(v int8) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt8(v); return nil })
}

// WriteBoolean writes a boolean byte at the cursor.
func (s *MutableStream) WriteBoolean(v bool) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteBoolean(v); return nil })
}

// WriteInt16 writes an int16 at the cursor.
func (s *MutableStream) WriteInt16(v int16, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt16(v, endian...); return nil })
}

// WriteUInt16 writes a uint16 at the cursor.
func (s *MutableStream) WriteUInt16(v uint16, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt16(v, endian...); return nil })
}

// WriteCharCodeUnit writes a UTF-16 code unit at the cursor.
func (s *MutableStream) WriteCharCodeUnit(v uint16, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteCharCodeUnit(v, endian...); return nil })
}

// WriteChar writes a rune as a UTF-16 code unit at the cursor.
func (s *MutableStream) WriteChar(r rune, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteChar(r, endian...); return nil })
}

// WriteInt32 writes an int32 at the cursor.
func (s *MutableStream) WriteInt32(v int32, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt32(v, endian...); return nil })
}

// WriteUInt32 writes a uint32 at the cursor.
func (s *MutableStream) WriteUInt32(v uint32, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt32(v, endian...); return nil })
}

// WriteInt64 writes an int64 at the cursor.
func (s *MutableStream) WriteInt64(v int64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt64(v, endian...); return nil })
}

// WriteUInt64 writes a uint64 at the cursor.
func (s *MutableStream) WriteUInt64(v uint64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt64(v, endian...); return nil })
}

// WriteSingle writes a float32 at the cursor.
func (s *MutableStream) WriteSingle(v float32, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteSingle(v, endian...); return nil })
}

// WriteDouble writes a float64 at the cursor.
func (s *MutableStream) WriteDouble(v float64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDouble(v, endian...); return nil })
}

// WriteFloat16 writes a half-precision float at the cursor.
func (s *MutableStream) WriteFloat16(v float64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteFloat16(v, endian...); return nil })
}

// WriteHalfValue writes a Float16 value at the cursor.
func (s *MutableStream) WriteHalfValue(v Float16, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteHalfValue(v, endian...); return nil })
}

// WriteHalf is an alias for WriteFloat16.
func (s *MutableStream) WriteHalf(v float64, endian ...Endian) error {
	return s.WriteFloat16(v, endian...)
}

// WriteUInt24 writes a 24-bit unsigned integer at the cursor.
func (s *MutableStream) WriteUInt24(v uint32, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteUInt24(v, endian...) })
}

// WriteInt24 writes a 24-bit signed integer at the cursor.
func (s *MutableStream) WriteInt24(v int32, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteInt24(v, endian...) })
}

// WriteUInt48 writes a 48-bit unsigned integer at the cursor.
func (s *MutableStream) WriteUInt48(v uint64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteUInt48(v, endian...) })
}

// WriteInt48 writes a 48-bit signed integer at the cursor.
func (s *MutableStream) WriteInt48(v int64, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteInt48(v, endian...) })
}

// WriteVarUInt32 writes unsigned LEB128 at the cursor.
func (s *MutableStream) WriteVarUInt32(v uint32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteVarUInt32(v); return nil })
}

// WriteVarInt32 writes ZigZag + LEB128 at the cursor.
func (s *MutableStream) WriteVarInt32(v int32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteVarInt32(v); return nil })
}

// WriteSevenBitEncodedInt writes a 7-bit encoded int at the cursor.
func (s *MutableStream) WriteSevenBitEncodedInt(v int32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteSevenBitEncodedInt(v); return nil })
}

// WriteLengthPrefix writes a length prefix at the cursor.
func (s *MutableStream) WriteLengthPrefix(count int, prefix ScribeLengthPrefix, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteLengthPrefix(count, prefix, endian...) })
}

// WriteGuid writes a Guid at the cursor.
func (s *MutableStream) WriteGuid(g Guid) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteGuid(g); return nil })
}

// WriteDecimal writes a ScribeDecimal at the cursor.
func (s *MutableStream) WriteDecimal(d ScribeDecimal, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDecimal(d, endian...); return nil })
}

// WriteDateTime writes a time.Time (Unix ms) at the cursor.
func (s *MutableStream) WriteDateTime(t time.Time, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDateTime(t, endian...); return nil })
}

// WriteDateTimeUtc is an alias for WriteDateTime.
func (s *MutableStream) WriteDateTimeUtc(t time.Time, endian ...Endian) error {
	return s.WriteDateTime(t, endian...)
}

// WriteTimeSpan writes TimeSpan ticks at the cursor.
func (s *MutableStream) WriteTimeSpan(ticks TimeSpan, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteTimeSpan(ticks, endian...); return nil })
}

// WriteDateTimeOffset writes a ScribeDateTimeOffset at the cursor.
func (s *MutableStream) WriteDateTimeOffset(v ScribeDateTimeOffset, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDateTimeOffset(v, endian...); return nil })
}

// WriteStringU8 writes a U8-prefixed UTF-8 string at the cursor.
func (s *MutableStream) WriteStringU8(str string) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteStringU8(str) })
}

// WriteStringU16 writes a U16-prefixed UTF-8 string at the cursor.
func (s *MutableStream) WriteStringU16(str string, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteStringU16(str, endian...) })
}

// WriteStringU32 writes a U32-prefixed UTF-8 string at the cursor.
func (s *MutableStream) WriteStringU32(str string, endian ...Endian) error {
	return s.writeWith(func(w *WireWriter) error { return w.WriteStringU32(str, endian...) })
}

// WriteInt16BigEndian writes an int16 big-endian at the cursor.
func (s *MutableStream) WriteInt16BigEndian(v int16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt16BigEndian(v); return nil })
}

// WriteInt16LittleEndian writes an int16 little-endian at the cursor.
func (s *MutableStream) WriteInt16LittleEndian(v int16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt16LittleEndian(v); return nil })
}

// WriteUInt16BigEndian writes a uint16 big-endian at the cursor.
func (s *MutableStream) WriteUInt16BigEndian(v uint16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt16BigEndian(v); return nil })
}

// WriteUInt16LittleEndian writes a uint16 little-endian at the cursor.
func (s *MutableStream) WriteUInt16LittleEndian(v uint16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt16LittleEndian(v); return nil })
}

// WriteInt32BigEndian writes an int32 big-endian at the cursor.
func (s *MutableStream) WriteInt32BigEndian(v int32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt32BigEndian(v); return nil })
}

// WriteInt32LittleEndian writes an int32 little-endian at the cursor.
func (s *MutableStream) WriteInt32LittleEndian(v int32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt32LittleEndian(v); return nil })
}

// WriteUInt32BigEndian writes a uint32 big-endian at the cursor.
func (s *MutableStream) WriteUInt32BigEndian(v uint32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt32BigEndian(v); return nil })
}

// WriteUInt32LittleEndian writes a uint32 little-endian at the cursor.
func (s *MutableStream) WriteUInt32LittleEndian(v uint32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt32LittleEndian(v); return nil })
}

// WriteInt64BigEndian writes an int64 big-endian at the cursor.
func (s *MutableStream) WriteInt64BigEndian(v int64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt64BigEndian(v); return nil })
}

// WriteInt64LittleEndian writes an int64 little-endian at the cursor.
func (s *MutableStream) WriteInt64LittleEndian(v int64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt64LittleEndian(v); return nil })
}

// WriteUInt64BigEndian writes a uint64 big-endian at the cursor.
func (s *MutableStream) WriteUInt64BigEndian(v uint64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt64BigEndian(v); return nil })
}

// WriteUInt64LittleEndian writes a uint64 little-endian at the cursor.
func (s *MutableStream) WriteUInt64LittleEndian(v uint64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt64LittleEndian(v); return nil })
}

// WriteSingleBigEndian writes a float32 big-endian at the cursor.
func (s *MutableStream) WriteSingleBigEndian(v float32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteSingleBigEndian(v); return nil })
}

// WriteSingleLittleEndian writes a float32 little-endian at the cursor.
func (s *MutableStream) WriteSingleLittleEndian(v float32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteSingleLittleEndian(v); return nil })
}

// WriteDoubleBigEndian writes a float64 big-endian at the cursor.
func (s *MutableStream) WriteDoubleBigEndian(v float64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDoubleBigEndian(v); return nil })
}

// WriteDoubleLittleEndian writes a float64 little-endian at the cursor.
func (s *MutableStream) WriteDoubleLittleEndian(v float64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDoubleLittleEndian(v); return nil })
}

// WriteInt16Native writes an int16 in host order at the cursor.
func (s *MutableStream) WriteInt16Native(v int16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt16Native(v); return nil })
}

// WriteUInt16Native writes a uint16 in host order at the cursor.
func (s *MutableStream) WriteUInt16Native(v uint16) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt16Native(v); return nil })
}

// WriteInt32Native writes an int32 in host order at the cursor.
func (s *MutableStream) WriteInt32Native(v int32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt32Native(v); return nil })
}

// WriteUInt32Native writes a uint32 in host order at the cursor.
func (s *MutableStream) WriteUInt32Native(v uint32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt32Native(v); return nil })
}

// WriteInt64Native writes an int64 in host order at the cursor.
func (s *MutableStream) WriteInt64Native(v int64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteInt64Native(v); return nil })
}

// WriteUInt64Native writes a uint64 in host order at the cursor.
func (s *MutableStream) WriteUInt64Native(v uint64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteUInt64Native(v); return nil })
}

// WriteSingleNative writes a float32 in host order at the cursor.
func (s *MutableStream) WriteSingleNative(v float32) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteSingleNative(v); return nil })
}

// WriteDoubleNative writes a float64 in host order at the cursor.
func (s *MutableStream) WriteDoubleNative(v float64) error {
	return s.writeWith(func(w *WireWriter) error { w.WriteDoubleNative(v); return nil })
}

// pointerOverflowMessage formats the shared cursor-bounds message.
func pointerOverflowMessage(value, start, stop int) string {
	return fmt.Sprintf("Value of %d has to be contained within the range of %d..%d.", value, start, stop)
}

// --- reads -------------------------------------------------------------------

func (s *MutableStream) newViewReader() *WireReader {
	return NewWireReaderWithMax(s.backing[s.pos:s.n], s.maxLen)
}

// ReadBytes reads exactly count bytes (a copy) at the cursor.
func (s *MutableStream) ReadBytes(count int) ([]byte, error) {
	r := s.newViewReader()
	v, err := r.ReadBytes(count)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadBytesExact reads exactly count bytes (a copy) at the cursor.
func (s *MutableStream) ReadBytesExact(count int) ([]byte, error) { return s.ReadBytes(count) }

// ReadBytesMemory reads exactly count bytes as a view sharing the backing
// array at the cursor.
func (s *MutableStream) ReadBytesMemory(count int) ([]byte, error) {
	r := s.newViewReader()
	v, err := r.ReadBytesMemory(count)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadFixedBytes reads exactly count bytes (a copy) at the cursor.
func (s *MutableStream) ReadFixedBytes(count int) ([]byte, error) { return s.ReadBytes(count) }

// TryReadUInt8 reads one byte, or reports false at end of input.
func (s *MutableStream) TryReadUInt8() (uint8, bool) {
	v, ok := s.newViewReader().TryReadUInt8()
	if ok {
		s.pos++
	}
	return v, ok
}

// TryReadBytes reads exactly count bytes, or reports false when fewer
// remain (the cursor does not move on failure).
func (s *MutableStream) TryReadBytes(count int) ([]byte, bool, error) {
	r := s.newViewReader()
	v, ok, err := r.TryReadBytes(count)
	if err == nil && ok {
		s.pos += r.Position()
	}
	return v, ok, err
}

// ReadInto copies up to len(dst) bytes from the cursor into dst and returns
// the count copied.
func (s *MutableStream) ReadInto(dst []byte) int {
	r := s.newViewReader()
	n := r.ReadInto(dst)
	s.pos += n
	return n
}

// ReadExactly fills dst completely from the cursor or returns an error.
func (s *MutableStream) ReadExactly(dst []byte) error {
	r := s.newViewReader()
	before := r.Position()
	read := r.ReadInto(dst)
	if read < len(dst) {
		return truncatedErrorf("Cannot read %d bytes at position %d (got %d).", len(dst), s.pos+before, read)
	}
	s.pos += r.Position()
	return nil
}

// ReadUInt8 reads one unsigned byte at the cursor.
func (s *MutableStream) ReadUInt8() (uint8, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt8()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt8 reads one signed byte at the cursor.
func (s *MutableStream) ReadInt8() (int8, error) {
	r := s.newViewReader()
	v, err := r.ReadInt8()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadBoolean reads a boolean byte at the cursor.
func (s *MutableStream) ReadBoolean() (bool, error) {
	r := s.newViewReader()
	v, err := r.ReadBoolean()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt16 reads an int16 at the cursor.
func (s *MutableStream) ReadInt16(endian ...Endian) (int16, error) {
	r := s.newViewReader()
	v, err := r.ReadInt16(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadUInt16 reads a uint16 at the cursor.
func (s *MutableStream) ReadUInt16(endian ...Endian) (uint16, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt16(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadCharCodeUnit reads a UTF-16 code unit at the cursor.
func (s *MutableStream) ReadCharCodeUnit(endian ...Endian) (uint16, error) {
	r := s.newViewReader()
	v, err := r.ReadCharCodeUnit(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadChar reads a .NET char at the cursor.
func (s *MutableStream) ReadChar(endian ...Endian) (rune, error) {
	r := s.newViewReader()
	v, err := r.ReadChar(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt32 reads an int32 at the cursor.
func (s *MutableStream) ReadInt32(endian ...Endian) (int32, error) {
	r := s.newViewReader()
	v, err := r.ReadInt32(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadUInt32 reads a uint32 at the cursor.
func (s *MutableStream) ReadUInt32(endian ...Endian) (uint32, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt32(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt64 reads an int64 at the cursor.
func (s *MutableStream) ReadInt64(endian ...Endian) (int64, error) {
	r := s.newViewReader()
	v, err := r.ReadInt64(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadUInt64 reads a uint64 at the cursor.
func (s *MutableStream) ReadUInt64(endian ...Endian) (uint64, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt64(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadSingle reads a float32 at the cursor.
func (s *MutableStream) ReadSingle(endian ...Endian) (float32, error) {
	r := s.newViewReader()
	v, err := r.ReadSingle(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadDouble reads a float64 at the cursor.
func (s *MutableStream) ReadDouble(endian ...Endian) (float64, error) {
	r := s.newViewReader()
	v, err := r.ReadDouble(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadFloat16 reads a half-precision float at the cursor.
func (s *MutableStream) ReadFloat16(endian ...Endian) (float64, error) {
	r := s.newViewReader()
	v, err := r.ReadFloat16(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadHalfValue reads a Float16 value at the cursor.
func (s *MutableStream) ReadHalfValue(endian ...Endian) (Float16, error) {
	r := s.newViewReader()
	v, err := r.ReadHalfValue(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadHalf is an alias for ReadFloat16.
func (s *MutableStream) ReadHalf(endian ...Endian) (float64, error) { return s.ReadFloat16(endian...) }

// ReadUInt24 reads a 24-bit unsigned integer at the cursor.
func (s *MutableStream) ReadUInt24(endian ...Endian) (uint32, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt24(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt24 reads a 24-bit signed integer at the cursor.
func (s *MutableStream) ReadInt24(endian ...Endian) (int32, error) {
	r := s.newViewReader()
	v, err := r.ReadInt24(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadUInt48 reads a 48-bit unsigned integer at the cursor.
func (s *MutableStream) ReadUInt48(endian ...Endian) (uint64, error) {
	r := s.newViewReader()
	v, err := r.ReadUInt48(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt48 reads a 48-bit signed integer at the cursor.
func (s *MutableStream) ReadInt48(endian ...Endian) (int64, error) {
	r := s.newViewReader()
	v, err := r.ReadInt48(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadVarUInt32 reads unsigned LEB128 at the cursor.
func (s *MutableStream) ReadVarUInt32() (uint32, error) {
	r := s.newViewReader()
	v, err := r.ReadVarUInt32()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadVarInt32 reads ZigZag + LEB128 at the cursor.
func (s *MutableStream) ReadVarInt32() (int32, error) {
	r := s.newViewReader()
	v, err := r.ReadVarInt32()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadSevenBitEncodedInt reads a 7-bit encoded int at the cursor.
func (s *MutableStream) ReadSevenBitEncodedInt() (int32, error) {
	r := s.newViewReader()
	v, err := r.ReadSevenBitEncodedInt()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadLengthPrefix reads a length prefix at the cursor.
func (s *MutableStream) ReadLengthPrefix(prefix ScribeLengthPrefix, endian ...Endian) (int, error) {
	r := s.newViewReader()
	v, err := r.ReadLengthPrefix(prefix, endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// CheckLength enforces the stream's MaxArrayLength cap.
func (s *MutableStream) CheckLength(count int) (int, error) {
	return s.newViewReader().CheckLength(count)
}

// ReadGuid reads a Guid at the cursor.
func (s *MutableStream) ReadGuid() (Guid, error) {
	r := s.newViewReader()
	v, err := r.ReadGuid()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadDecimal reads a ScribeDecimal at the cursor.
func (s *MutableStream) ReadDecimal(endian ...Endian) (ScribeDecimal, error) {
	r := s.newViewReader()
	v, err := r.ReadDecimal(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadDateTime reads a time.Time (Unix ms) at the cursor.
func (s *MutableStream) ReadDateTime(endian ...Endian) (time.Time, error) {
	r := s.newViewReader()
	v, err := r.ReadDateTime(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadDateTimeUtc is an alias for ReadDateTime.
func (s *MutableStream) ReadDateTimeUtc(endian ...Endian) (time.Time, error) {
	return s.ReadDateTime(endian...)
}

// ReadTimeSpan reads TimeSpan ticks at the cursor.
func (s *MutableStream) ReadTimeSpan(endian ...Endian) (TimeSpan, error) {
	r := s.newViewReader()
	v, err := r.ReadTimeSpan(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadDateTimeOffset reads a ScribeDateTimeOffset at the cursor.
func (s *MutableStream) ReadDateTimeOffset(endian ...Endian) (ScribeDateTimeOffset, error) {
	r := s.newViewReader()
	v, err := r.ReadDateTimeOffset(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadStringU8 reads a U8-prefixed UTF-8 string at the cursor.
func (s *MutableStream) ReadStringU8() (string, error) {
	r := s.newViewReader()
	v, err := r.ReadStringU8()
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadStringU16 reads a U16-prefixed UTF-8 string at the cursor.
func (s *MutableStream) ReadStringU16(endian ...Endian) (string, error) {
	r := s.newViewReader()
	v, err := r.ReadStringU16(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadStringU32 reads a U32-prefixed UTF-8 string at the cursor.
func (s *MutableStream) ReadStringU32(endian ...Endian) (string, error) {
	r := s.newViewReader()
	v, err := r.ReadStringU32(endian...)
	if err == nil {
		s.pos += r.Position()
	}
	return v, err
}

// ReadInt16BigEndian reads an int16 big-endian at the cursor.
func (s *MutableStream) ReadInt16BigEndian() (int16, error) { return s.ReadInt16(EndianBig) }

// ReadInt16LittleEndian reads an int16 little-endian at the cursor.
func (s *MutableStream) ReadInt16LittleEndian() (int16, error) { return s.ReadInt16(EndianLittle) }

// ReadUInt16BigEndian reads a uint16 big-endian at the cursor.
func (s *MutableStream) ReadUInt16BigEndian() (uint16, error) { return s.ReadUInt16(EndianBig) }

// ReadUInt16LittleEndian reads a uint16 little-endian at the cursor.
func (s *MutableStream) ReadUInt16LittleEndian() (uint16, error) { return s.ReadUInt16(EndianLittle) }

// ReadInt32BigEndian reads an int32 big-endian at the cursor.
func (s *MutableStream) ReadInt32BigEndian() (int32, error) { return s.ReadInt32(EndianBig) }

// ReadInt32LittleEndian reads an int32 little-endian at the cursor.
func (s *MutableStream) ReadInt32LittleEndian() (int32, error) { return s.ReadInt32(EndianLittle) }

// ReadUInt32BigEndian reads a uint32 big-endian at the cursor.
func (s *MutableStream) ReadUInt32BigEndian() (uint32, error) { return s.ReadUInt32(EndianBig) }

// ReadUInt32LittleEndian reads a uint32 little-endian at the cursor.
func (s *MutableStream) ReadUInt32LittleEndian() (uint32, error) { return s.ReadUInt32(EndianLittle) }

// ReadInt64BigEndian reads an int64 big-endian at the cursor.
func (s *MutableStream) ReadInt64BigEndian() (int64, error) { return s.ReadInt64(EndianBig) }

// ReadInt64LittleEndian reads an int64 little-endian at the cursor.
func (s *MutableStream) ReadInt64LittleEndian() (int64, error) { return s.ReadInt64(EndianLittle) }

// ReadUInt64BigEndian reads a uint64 big-endian at the cursor.
func (s *MutableStream) ReadUInt64BigEndian() (uint64, error) { return s.ReadUInt64(EndianBig) }

// ReadUInt64LittleEndian reads a uint64 little-endian at the cursor.
func (s *MutableStream) ReadUInt64LittleEndian() (uint64, error) { return s.ReadUInt64(EndianLittle) }

// ReadSingleBigEndian reads a float32 big-endian at the cursor.
func (s *MutableStream) ReadSingleBigEndian() (float32, error) { return s.ReadSingle(EndianBig) }

// ReadSingleLittleEndian reads a float32 little-endian at the cursor.
func (s *MutableStream) ReadSingleLittleEndian() (float32, error) { return s.ReadSingle(EndianLittle) }

// ReadDoubleBigEndian reads a float64 big-endian at the cursor.
func (s *MutableStream) ReadDoubleBigEndian() (float64, error) { return s.ReadDouble(EndianBig) }

// ReadDoubleLittleEndian reads a float64 little-endian at the cursor.
func (s *MutableStream) ReadDoubleLittleEndian() (float64, error) { return s.ReadDouble(EndianLittle) }

// ReadInt16Native reads an int16 in host order at the cursor.
func (s *MutableStream) ReadInt16Native() (int16, error) { return s.ReadInt16(HostEndian) }

// ReadUInt16Native reads a uint16 in host order at the cursor.
func (s *MutableStream) ReadUInt16Native() (uint16, error) { return s.ReadUInt16(HostEndian) }

// ReadInt32Native reads an int32 in host order at the cursor.
func (s *MutableStream) ReadInt32Native() (int32, error) { return s.ReadInt32(HostEndian) }

// ReadUInt32Native reads a uint32 in host order at the cursor.
func (s *MutableStream) ReadUInt32Native() (uint32, error) { return s.ReadUInt32(HostEndian) }

// ReadInt64Native reads an int64 in host order at the cursor.
func (s *MutableStream) ReadInt64Native() (int64, error) { return s.ReadInt64(HostEndian) }

// ReadUInt64Native reads a uint64 in host order at the cursor.
func (s *MutableStream) ReadUInt64Native() (uint64, error) { return s.ReadUInt64(HostEndian) }

// ReadSingleNative reads a float32 in host order at the cursor.
func (s *MutableStream) ReadSingleNative() (float32, error) { return s.ReadSingle(HostEndian) }

// ReadDoubleNative reads a float64 in host order at the cursor.
func (s *MutableStream) ReadDoubleNative() (float64, error) { return s.ReadDouble(HostEndian) }

// ---------------------------------------------------------------------------
// ImmutableStream

// ImmutableStream is a read-only stream over a private copy of the given
// bytes — the analogue of .NET's `IImmutableStream` (from
// `StreamBuilder.CreateImmutable(bytes)`). All WireReader reads are
// promoted; this adds the stream operations (slice/clone/equals).
type ImmutableStream struct {
	*WireReader
}

// NewImmutableStream creates a read-only stream over a copy of data.
func NewImmutableStream(data []byte) *ImmutableStream {
	copied := make([]byte, len(data))
	copy(copied, data)
	return &ImmutableStream{WireReader: NewWireReader(copied)}
}

// NewImmutableStreamWithMax creates a read-only stream with an explicit cap.
func NewImmutableStreamWithMax(data []byte, maxArrayLength int) *ImmutableStream {
	copied := make([]byte, len(data))
	copy(copied, data)
	return &ImmutableStream{WireReader: NewWireReaderWithMax(copied, maxArrayLength)}
}

// Slice returns a new immutable stream over a copy of bytes
// [offset, offset+count).
func (s *ImmutableStream) Slice(offset, count int) (*ImmutableStream, error) {
	if err := checkSliceRange(offset, count, s.Length()); err != nil {
		return nil, err
	}
	return NewImmutableStream(s.ToBytes()[offset : offset+count]), nil
}

// Clone returns a copy with the cursor reset to 0.
func (s *ImmutableStream) Clone() *ImmutableStream {
	return NewImmutableStream(s.ToBytes())
}

// Equals reports byte-for-byte equality against another stream or byte
// slice (all bytes, any cursor).
func (s *ImmutableStream) Equals(other any) bool {
	var bs []byte
	switch o := other.(type) {
	case *ImmutableStream:
		bs = o.ToBytes()
	case *MutableStream:
		bs = o.ToBytes()
	case []byte:
		bs = o
	default:
		return false
	}
	mine := s.ToBytes()
	if len(bs) != len(mine) {
		return false
	}
	for i := range mine {
		if mine[i] != bs[i] {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// StreamBuilder

// StreamBuilder is a factory/builder for streams — the analogue of .NET's
// `StreamBuilder` / `IStreamBuilder`. The `WithContext(...).Build...()` form
// is consume-once: building takes the context, so a second build starts
// empty (mutable) or fails (immutable), exactly as in .NET.
type StreamBuilder struct {
	context []byte
	has     bool
}

// NewStreamBuilder creates a new builder (.NET: `StreamBuilder.GetInstance()`).
func NewStreamBuilder() *StreamBuilder { return &StreamBuilder{} }

// GetStreamBuilder is an alias for NewStreamBuilder (mirrors the .NET
// GetInstance naming).
func GetStreamBuilder() *StreamBuilder { return NewStreamBuilder() }

// CreateMutable creates a fresh empty (or pre-filled) mutable stream.
func CreateMutable(initial []byte) *MutableStream { return NewMutableStream(initial) }

// CreateImmutable creates a read-only stream over a copy of bytes.
func CreateImmutable(data []byte) *ImmutableStream { return NewImmutableStream(data) }

// CreateMutableStream is a shorthand for CreateMutable.
func CreateMutableStream(initial []byte) *MutableStream { return NewMutableStream(initial) }

// CreateImmutableStream is a shorthand for CreateImmutable.
func CreateImmutableStream(data []byte) *ImmutableStream { return NewImmutableStream(data) }

// CreateStreamBuilder is a shorthand for NewStreamBuilder.
func CreateStreamBuilder() *StreamBuilder { return NewStreamBuilder() }

// WithContext sets the initial bytes for the next build; returns the
// builder for chaining. A nil context is an error, mirroring .NET.
func (b *StreamBuilder) WithContext(context []byte) (*StreamBuilder, error) {
	if context == nil {
		return nil, formatErrorf("context must not be null.")
	}
	copied := make([]byte, len(context))
	copy(copied, context)
	b.context = copied
	b.has = true
	return b, nil
}

// BuildMutableStream builds a mutable stream over the context bytes
// (consumes them), or an empty one when no context was set.
func (b *StreamBuilder) BuildMutableStream() *MutableStream {
	if !b.has {
		return NewMutableStream(nil)
	}
	ctx := b.context
	b.context = nil
	b.has = false
	return NewMutableStream(ctx)
}

// BuildImmutableStream builds an immutable stream over the context bytes
// (consumes them). It fails when no context was set.
func (b *StreamBuilder) BuildImmutableStream() (*ImmutableStream, error) {
	if !b.has {
		return nil, &ContextNullError{Msg: "IImmutableStream requires initial Context of []byte to be provided."}
	}
	ctx := b.context
	b.context = nil
	b.has = false
	return NewImmutableStream(ctx), nil
}
