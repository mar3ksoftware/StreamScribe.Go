// WireReader is a sequential reader over a byte slice with bounds tracking
// and length caps (WIRE-SPEC sections 2-5, 12). Truncated input yields a
// *ScribeTruncatedInputError; malformed framing yields a *ScribeError.
package streamscribe

import (
	"fmt"
	"math"
	"time"
)

// WireReader reads values sequentially from a byte slice. Reads that would
// run past the end fail without advancing the cursor (except the individual
// fixed-width reads, which check before consuming).
type WireReader struct {
	data   []byte
	pos    int
	maxLen int
}

// NewWireReader creates a reader with the default MaxArrayLength cap.
func NewWireReader(data []byte) *WireReader {
	return &WireReader{data: data, maxLen: DefaultMaxArrayLength}
}

// NewWireReaderWithMax creates a reader with an explicit MaxArrayLength cap
// (0 means the default).
func NewWireReaderWithMax(data []byte, maxArrayLength int) *WireReader {
	if maxArrayLength == 0 {
		maxArrayLength = DefaultMaxArrayLength
	}
	return &WireReader{data: data, maxLen: maxArrayLength}
}

// NewWireReaderWithOptions creates a reader using the options' cap.
func NewWireReaderWithOptions(data []byte, options *ScribeOptions) *WireReader {
	return NewWireReaderWithMax(data, ResolveOptions(options).MaxArrayLength)
}

// Len returns the total number of bytes in the underlying data.
func (r *WireReader) Len() int { return len(r.data) }

// Length is an alias for Len.
func (r *WireReader) Length() int { return len(r.data) }

// Position returns the current read cursor.
func (r *WireReader) Position() int { return r.pos }

// SetPosition moves the read cursor (same as MoveTo).
func (r *WireReader) SetPosition(pos int) error { return r.MoveTo(pos) }

// Remaining returns the number of unread bytes.
func (r *WireReader) Remaining() int { return len(r.data) - r.pos }

// AtEnd reports whether the cursor is at (or past) the end.
func (r *WireReader) AtEnd() bool { return r.pos >= len(r.data) }

// BytesSoFar returns a copy of the bytes consumed so far. Used by
// checksumming converters.
func (r *WireReader) BytesSoFar() []byte {
	out := make([]byte, r.pos)
	copy(out, r.data[:r.pos])
	return out
}

// ToBytes returns a copy of all bytes in the stream, regardless of cursor
// position (the `ToArraySafe` extension in .NET).
func (r *WireReader) ToBytes() []byte {
	out := make([]byte, len(r.data))
	copy(out, r.data)
	return out
}

func (r *WireReader) need(count int) error {
	if count < 0 || r.pos+count > len(r.data) {
		return truncatedErrorf("Truncated input: wanted %d byte(s) at offset %d (length %d).", count, r.pos, len(r.data))
	}
	return nil
}

// Skip advances the cursor by count bytes.
func (r *WireReader) Skip(count int) error {
	if err := r.need(count); err != nil {
		return err
	}
	r.pos += count
	return nil
}

// MoveTo moves the cursor to an absolute position (0..length). It returns a
// *PointerOverflowError outside that range.
func (r *WireReader) MoveTo(position int) error {
	if position < 0 || position > len(r.data) {
		return &PointerOverflowError{Msg: fmt.Sprintf("Value of %d has to be contained within the range of 0..%d.", r.pos, len(r.data))}
	}
	r.pos = position
	return nil
}

// MoveBy moves the cursor by a signed offset. It returns a
// *PointerOverflowError if the target leaves 0..length.
func (r *WireReader) MoveBy(offset int) error {
	return r.MoveTo(r.pos + offset)
}

// SkipBytes skips count bytes ahead (fluent name for forward Skip/MoveBy).
func (r *WireReader) SkipBytes(count int) error {
	if count < 0 {
		return formatErrorf("Cannot skip a negative number of bytes (%d).", count)
	}
	return r.Skip(count)
}

// AlignRead advances to the next alignment boundary; it returns the number
// of bytes skipped.
func (r *WireReader) AlignRead(alignment int) (int, error) {
	if alignment <= 0 {
		return 0, formatErrorf("Alignment must be > 0, got %d.", alignment)
	}
	skipped := (alignment - (r.pos % alignment)) % alignment
	if skipped > 0 {
		if err := r.Skip(skipped); err != nil {
			return skipped, err
		}
	}
	return skipped, nil
}

// ReadBytesExact reads exactly count bytes (a copy).
func (r *WireReader) ReadBytesExact(count int) ([]byte, error) {
	if err := r.need(count); err != nil {
		return nil, err
	}
	out := make([]byte, count)
	copy(out, r.data[r.pos:r.pos+count])
	r.pos += count
	return out, nil
}

// ReadBytes reads exactly count bytes (a copy) — the `ReadBytes` name from
// .NET. It fails without advancing the cursor when fewer than count bytes
// remain.
func (r *WireReader) ReadBytes(count int) ([]byte, error) {
	if count < 0 {
		return nil, formatErrorf("Amount must be >= 0, got %d.", count)
	}
	return r.ReadBytesExact(count)
}

// ReadBytesMemory reads exactly count bytes as a view sharing the underlying
// array (no copy); the cursor advances. Later mutation of the source array
// is visible through the returned slice.
func (r *WireReader) ReadBytesMemory(count int) ([]byte, error) {
	if count < 0 {
		return nil, formatErrorf("Amount must be >= 0, got %d.", count)
	}
	if err := r.need(count); err != nil {
		return nil, err
	}
	out := r.data[r.pos : r.pos+count]
	r.pos += count
	return out, nil
}

// ReadFixedBytes reads exactly count bytes (a copy).
func (r *WireReader) ReadFixedBytes(count int) ([]byte, error) { return r.ReadBytesExact(count) }

// TryReadUInt8 reads one byte, or reports false at end of input.
func (r *WireReader) TryReadUInt8() (uint8, bool) {
	if r.Remaining() < 1 {
		return 0, false
	}
	v, err := r.ReadUInt8()
	if err != nil {
		return 0, false
	}
	return v, true
}

// TryReadBytes reads exactly count bytes, or reports false when fewer
// remain. Unlike the .NET version the cursor does not move on failure
// (atomic).
func (r *WireReader) TryReadBytes(count int) ([]byte, bool, error) {
	if count < 0 {
		return nil, false, formatErrorf("Amount must be >= 0, got %d.", count)
	}
	if count > r.Remaining() {
		return nil, false, nil
	}
	out, err := r.ReadBytesExact(count)
	return out, err == nil, err
}

// ReadInto copies up to len(dst) bytes into dst and returns the count copied
// (0 at end of input). Unlike ReadBytes a short stream ends the copy instead
// of failing (the `ReadInto` extension in .NET).
func (r *WireReader) ReadInto(dst []byte) int {
	count := len(dst)
	if rem := r.Remaining(); count > rem {
		count = rem
	}
	if count > 0 {
		copy(dst, r.data[r.pos:r.pos+count])
		r.pos += count
	}
	return count
}

// ReadExactly fills dst completely or returns a *ScribeTruncatedInputError (the
// `ReadExactly` extension in .NET).
func (r *WireReader) ReadExactly(dst []byte) error {
	posBefore := r.pos
	read := r.ReadInto(dst)
	if read < len(dst) {
		return truncatedErrorf("Cannot read %d bytes at position %d (got %d).", len(dst), posBefore, read)
	}
	return nil
}

// ByteAt returns the byte at an absolute index (the stream indexer in .NET).
func (r *WireReader) ByteAt(index int) (byte, error) {
	if index < 0 || index >= len(r.data) {
		return 0, truncatedErrorf("Index %d is outside the stream (length %d).", index, len(r.data))
	}
	return r.data[index], nil
}

// CRC32 computes the IEEE CRC-32 over all bytes in the stream (the .NET
// `CRC32()` extension).
func (r *WireReader) CRC32() uint32 { return CRC32(r.data) }

// CRC32C computes CRC-32C (Castagnoli) over all bytes in the stream.
func (r *WireReader) CRC32C() uint32 { return CRC32C(r.data) }

// ReadUInt8 reads one unsigned byte.
func (r *WireReader) ReadUInt8() (uint8, error) {
	if err := r.need(1); err != nil {
		return 0, err
	}
	v := r.data[r.pos]
	r.pos++
	return v, nil
}

// ReadInt8 reads one signed byte (sbyte).
func (r *WireReader) ReadInt8() (int8, error) {
	b, err := r.ReadUInt8()
	return int8(b), err
}

// ReadBoolean reads a boolean from a single byte (0 or 1).
func (r *WireReader) ReadBoolean() (bool, error) {
	b, err := r.ReadUInt8()
	return b != 0, err
}

func (r *WireReader) readUint16(e Endian) (uint16, error) {
	if err := r.need(2); err != nil {
		return 0, err
	}
	v := byteOrder(e).Uint16(r.data[r.pos:])
	r.pos += 2
	return v, nil
}

func (r *WireReader) readUint32(e Endian) (uint32, error) {
	if err := r.need(4); err != nil {
		return 0, err
	}
	v := byteOrder(e).Uint32(r.data[r.pos:])
	r.pos += 4
	return v, nil
}

func (r *WireReader) readUint64(e Endian) (uint64, error) {
	if err := r.need(8); err != nil {
		return 0, err
	}
	v := byteOrder(e).Uint64(r.data[r.pos:])
	r.pos += 8
	return v, nil
}

// ReadInt16 reads a 16-bit integer in the given byte order.
func (r *WireReader) ReadInt16(endian ...Endian) (int16, error) {
	v, err := r.readUint16(pickEndian(endian))
	return int16(v), err
}

// ReadUInt16 reads a 16-bit unsigned integer in the given byte order.
func (r *WireReader) ReadUInt16(endian ...Endian) (uint16, error) {
	return r.readUint16(pickEndian(endian))
}

// ReadCharCodeUnit reads a UTF-16 code unit in the given byte order.
func (r *WireReader) ReadCharCodeUnit(endian ...Endian) (uint16, error) {
	return r.readUint16(pickEndian(endian))
}

// ReadChar reads a .NET char (UTF-16 code unit) as a rune.
func (r *WireReader) ReadChar(endian ...Endian) (rune, error) {
	v, err := r.readUint16(pickEndian(endian))
	return rune(v), err
}

// ReadInt32 reads a 32-bit integer in the given byte order.
func (r *WireReader) ReadInt32(endian ...Endian) (int32, error) {
	v, err := r.readUint32(pickEndian(endian))
	return int32(v), err
}

// ReadUInt32 reads a 32-bit unsigned integer in the given byte order.
func (r *WireReader) ReadUInt32(endian ...Endian) (uint32, error) {
	return r.readUint32(pickEndian(endian))
}

// ReadInt64 reads a 64-bit integer in the given byte order.
func (r *WireReader) ReadInt64(endian ...Endian) (int64, error) {
	v, err := r.readUint64(pickEndian(endian))
	return int64(v), err
}

// ReadUInt64 reads a 64-bit unsigned integer in the given byte order.
func (r *WireReader) ReadUInt64(endian ...Endian) (uint64, error) {
	return r.readUint64(pickEndian(endian))
}

// ReadSingle reads an IEEE-754 binary32 in the given byte order.
func (r *WireReader) ReadSingle(endian ...Endian) (float32, error) {
	v, err := r.readUint32(pickEndian(endian))
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(v), nil
}

// ReadDouble reads an IEEE-754 binary64 in the given byte order.
func (r *WireReader) ReadDouble(endian ...Endian) (float64, error) {
	v, err := r.readUint64(pickEndian(endian))
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(v), nil
}

// ReadFloat16 reads a half-precision float in the given byte order.
func (r *WireReader) ReadFloat16(endian ...Endian) (float64, error) {
	bits, err := r.readUint16(pickEndian(endian))
	if err != nil {
		return 0, err
	}
	return Float16FromBits(bits), nil
}

// ReadHalfValue reads a Float16 value in the given byte order.
func (r *WireReader) ReadHalfValue(endian ...Endian) (Float16, error) {
	bits, err := r.readUint16(pickEndian(endian))
	if err != nil {
		return 0, err
	}
	return Float16(bits), nil
}

// ReadHalf is an alias for ReadFloat16 (the .NET `ReadHalf` extension).
func (r *WireReader) ReadHalf(endian ...Endian) (float64, error) { return r.ReadFloat16(endian...) }

// ReadUInt24 reads a 24-bit unsigned integer in the given byte order.
func (r *WireReader) ReadUInt24(endian ...Endian) (uint32, error) {
	if err := r.need(3); err != nil {
		return 0, err
	}
	p := r.pos
	r.pos += 3
	if pickEndian(endian) == EndianBig {
		return uint32(r.data[p])<<16 | uint32(r.data[p+1])<<8 | uint32(r.data[p+2]), nil
	}
	return uint32(r.data[p]) | uint32(r.data[p+1])<<8 | uint32(r.data[p+2])<<16, nil
}

// ReadInt24 reads a 24-bit signed integer in the given byte order.
func (r *WireReader) ReadInt24(endian ...Endian) (int32, error) {
	v, err := r.ReadUInt24(endian...)
	if err != nil {
		return 0, err
	}
	if v&0x800000 != 0 {
		return int32(v) - 0x1000000, nil
	}
	return int32(v), nil
}

// ReadUInt48 reads a 48-bit unsigned integer in the given byte order.
func (r *WireReader) ReadUInt48(endian ...Endian) (uint64, error) {
	if err := r.need(6); err != nil {
		return 0, err
	}
	big := pickEndian(endian) == EndianBig
	var v uint64
	for i := 0; i < 6; i++ {
		idx := r.pos + i
		if big {
			idx = r.pos + (5 - i)
		}
		v |= uint64(r.data[idx]) << (8 * i)
	}
	r.pos += 6
	return v, nil
}

// ReadInt48 reads a 48-bit signed integer in the given byte order.
func (r *WireReader) ReadInt48(endian ...Endian) (int64, error) {
	v, err := r.ReadUInt48(endian...)
	if err != nil {
		return 0, err
	}
	if v >= uint64(1)<<47 {
		return int64(v) - (int64(1) << 48), nil
	}
	return int64(v), nil
}

// ReadVarUInt32 reads unsigned LEB128, at most 5 bytes (ScribeFormat.VarUInt32).
func (r *WireReader) ReadVarUInt32() (uint32, error) {
	var result uint32
	shift := uint(0)
	for {
		b, err := r.ReadUInt8()
		if err != nil {
			return 0, err
		}
		result |= uint32(b&0x7f) << shift
		if b&0x80 == 0 {
			return result, nil
		}
		shift += 7
		if shift > 28 {
			return 0, formatErrorf("Malformed VarUInt32: more than 5 bytes.")
		}
	}
}

// ReadVarInt32 reads ZigZag + unsigned LEB128 (ScribeFormat.VarInt32).
func (r *WireReader) ReadVarInt32() (int32, error) {
	v, err := r.ReadVarUInt32()
	if err != nil {
		return 0, err
	}
	return int32((v >> 1) ^ uint32(-int32(v&1))), nil
}

// ReadSevenBitEncodedInt reads a 7-bit encoded int, BinaryReader-compatible
// (ScribeFormat.SevenBit).
func (r *WireReader) ReadSevenBitEncodedInt() (int32, error) {
	var result int32
	shift := uint(0)
	for i := 0; i < 5; i++ {
		b, err := r.ReadUInt8()
		if err != nil {
			return 0, err
		}
		result |= int32(b&0x7f) << shift
		if b&0x80 == 0 {
			return result, nil
		}
		shift += 7
	}
	return 0, formatErrorf("Malformed 7-bit encoded int: more than 5 bytes.")
}

// ReadLengthPrefix reads a length/count prefix and enforces the
// MaxArrayLength cap.
func (r *WireReader) ReadLengthPrefix(prefix ScribeLengthPrefix, endian ...Endian) (int, error) {
	var count uint64
	var err error
	switch prefix {
	case PrefixVarUInt32, "":
		var v uint32
		v, err = r.ReadVarUInt32()
		count = uint64(v)
	case PrefixU8:
		var v uint8
		v, err = r.ReadUInt8()
		count = uint64(v)
	case PrefixU16:
		var v uint16
		v, err = r.readUint16(pickEndian(endian))
		count = uint64(v)
	case PrefixU32:
		var v uint32
		v, err = r.readUint32(pickEndian(endian))
		count = uint64(v)
	case PrefixNone:
		return 0, formatErrorf("LengthPrefix.None carries no length on the wire.")
	default:
		return 0, formatErrorf("Unknown length prefix '%s'.", prefix)
	}
	if err != nil {
		return 0, err
	}
	if count > uint64(r.maxLen) {
		return 0, formatErrorf("Length %d exceeds the maximum of %d (MaxArrayLength).", count, r.maxLen)
	}
	return int(count), nil
}

// CheckLength enforces the MaxArrayLength cap on a count that came from
// elsewhere (CountFrom / fixed).
func (r *WireReader) CheckLength(count int) (int, error) {
	if count < 0 || count > r.maxLen {
		return 0, formatErrorf("Length %d exceeds the maximum of %d (MaxArrayLength).", count, r.maxLen)
	}
	return count, nil
}

// ReadGuid reads a Guid from 16 bytes.
func (r *WireReader) ReadGuid() (Guid, error) {
	b, err := r.ReadBytesExact(16)
	if err != nil {
		return Guid{}, err
	}
	g, gerr := GuidFromBytes(b)
	return g, gerr
}

// ReadDecimal reads a .NET decimal (four int32 words, member endianness).
func (r *WireReader) ReadDecimal(endian ...Endian) (ScribeDecimal, error) {
	e := pickEndian(endian)
	var words [4]int32
	for i := 0; i < 4; i++ {
		v, err := r.readUint32(e)
		if err != nil {
			return ScribeDecimal{}, err
		}
		words[i] = int32(v)
	}
	return DecimalFromWords(words), nil
}

// ReadDateTime reads Unix milliseconds as a time.Time (UTC) — the wire form
// of .NET DateTime (WIRE-SPEC section 2).
func (r *WireReader) ReadDateTime(endian ...Endian) (time.Time, error) {
	ms, err := r.ReadInt64(endian...)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(ms).UTC(), nil
}

// ReadDateTimeUtc is an alias for ReadDateTime (the .NET `ReadDateTimeUtc`
// extension).
func (r *WireReader) ReadDateTimeUtc(endian ...Endian) (time.Time, error) {
	return r.ReadDateTime(endian...)
}

// ReadTimeSpan reads TimeSpan ticks.
func (r *WireReader) ReadTimeSpan(endian ...Endian) (TimeSpan, error) {
	v, err := r.ReadInt64(endian...)
	return TimeSpan(v), err
}

// ReadDateTimeOffset reads UTC ticks + offset minutes.
func (r *WireReader) ReadDateTimeOffset(endian ...Endian) (ScribeDateTimeOffset, error) {
	ticks, err := r.ReadInt64(endian...)
	if err != nil {
		return ScribeDateTimeOffset{}, err
	}
	off, err := r.ReadInt16(endian...)
	if err != nil {
		return ScribeDateTimeOffset{}, err
	}
	return ScribeDateTimeOffset{Ticks: ticks, OffsetMinutes: off}, nil
}

// ReadStringU8 reads a UTF-8 string with a 1-byte length prefix (pair of
// WriteStringU8).
func (r *WireReader) ReadStringU8() (string, error) {
	l, err := r.ReadUInt8()
	if err != nil {
		return "", err
	}
	if l == 0 {
		return "", nil
	}
	b, err := r.ReadBytesExact(int(l))
	if err != nil {
		return "", err
	}
	return DecodeText(b, EncUTF8, EndianLittle), nil
}

// ReadStringU16 reads a UTF-8 string with a 2-byte length prefix.
func (r *WireReader) ReadStringU16(endian ...Endian) (string, error) {
	l, err := r.readUint16(pickEndian(endian))
	if err != nil {
		return "", err
	}
	if l == 0 {
		return "", nil
	}
	b, err := r.ReadBytesExact(int(l))
	if err != nil {
		return "", err
	}
	return DecodeText(b, EncUTF8, pickEndian(endian)), nil
}

// ReadStringU32 reads a UTF-8 string with a 4-byte length prefix.
func (r *WireReader) ReadStringU32(endian ...Endian) (string, error) {
	l, err := r.readUint32(pickEndian(endian))
	if err != nil {
		return "", err
	}
	if l > 0x7fffffff {
		return "", formatErrorf("String payload %d exceeds max.", l)
	}
	if l == 0 {
		return "", nil
	}
	b, err := r.ReadBytesExact(int(l))
	if err != nil {
		return "", err
	}
	return DecodeText(b, EncUTF8, pickEndian(endian)), nil
}

// Endian-suffixed pairs and *Native methods (parity with the .NET
// ScribeExtensions surface).

// ReadInt16BigEndian reads an int16 big-endian.
func (r *WireReader) ReadInt16BigEndian() (int16, error) { return r.ReadInt16(EndianBig) }

// ReadInt16LittleEndian reads an int16 little-endian.
func (r *WireReader) ReadInt16LittleEndian() (int16, error) { return r.ReadInt16(EndianLittle) }

// ReadUInt16BigEndian reads a uint16 big-endian.
func (r *WireReader) ReadUInt16BigEndian() (uint16, error) { return r.ReadUInt16(EndianBig) }

// ReadUInt16LittleEndian reads a uint16 little-endian.
func (r *WireReader) ReadUInt16LittleEndian() (uint16, error) { return r.ReadUInt16(EndianLittle) }

// ReadInt32BigEndian reads an int32 big-endian.
func (r *WireReader) ReadInt32BigEndian() (int32, error) { return r.ReadInt32(EndianBig) }

// ReadInt32LittleEndian reads an int32 little-endian.
func (r *WireReader) ReadInt32LittleEndian() (int32, error) { return r.ReadInt32(EndianLittle) }

// ReadUInt32BigEndian reads a uint32 big-endian.
func (r *WireReader) ReadUInt32BigEndian() (uint32, error) { return r.ReadUInt32(EndianBig) }

// ReadUInt32LittleEndian reads a uint32 little-endian.
func (r *WireReader) ReadUInt32LittleEndian() (uint32, error) { return r.ReadUInt32(EndianLittle) }

// ReadInt64BigEndian reads an int64 big-endian.
func (r *WireReader) ReadInt64BigEndian() (int64, error) { return r.ReadInt64(EndianBig) }

// ReadInt64LittleEndian reads an int64 little-endian.
func (r *WireReader) ReadInt64LittleEndian() (int64, error) { return r.ReadInt64(EndianLittle) }

// ReadUInt64BigEndian reads a uint64 big-endian.
func (r *WireReader) ReadUInt64BigEndian() (uint64, error) { return r.ReadUInt64(EndianBig) }

// ReadUInt64LittleEndian reads a uint64 little-endian.
func (r *WireReader) ReadUInt64LittleEndian() (uint64, error) { return r.ReadUInt64(EndianLittle) }

// ReadSingleBigEndian reads a float32 big-endian.
func (r *WireReader) ReadSingleBigEndian() (float32, error) { return r.ReadSingle(EndianBig) }

// ReadSingleLittleEndian reads a float32 little-endian.
func (r *WireReader) ReadSingleLittleEndian() (float32, error) { return r.ReadSingle(EndianLittle) }

// ReadDoubleBigEndian reads a float64 big-endian.
func (r *WireReader) ReadDoubleBigEndian() (float64, error) { return r.ReadDouble(EndianBig) }

// ReadDoubleLittleEndian reads a float64 little-endian.
func (r *WireReader) ReadDoubleLittleEndian() (float64, error) { return r.ReadDouble(EndianLittle) }

// ReadInt16Native reads an int16 in host byte order.
func (r *WireReader) ReadInt16Native() (int16, error) { return r.ReadInt16(HostEndian) }

// ReadUInt16Native reads a uint16 in host byte order.
func (r *WireReader) ReadUInt16Native() (uint16, error) { return r.ReadUInt16(HostEndian) }

// ReadInt32Native reads an int32 in host byte order.
func (r *WireReader) ReadInt32Native() (int32, error) { return r.ReadInt32(HostEndian) }

// ReadUInt32Native reads a uint32 in host byte order.
func (r *WireReader) ReadUInt32Native() (uint32, error) { return r.ReadUInt32(HostEndian) }

// ReadInt64Native reads an int64 in host byte order.
func (r *WireReader) ReadInt64Native() (int64, error) { return r.ReadInt64(HostEndian) }

// ReadUInt64Native reads a uint64 in host byte order.
func (r *WireReader) ReadUInt64Native() (uint64, error) { return r.ReadUInt64(HostEndian) }

// ReadSingleNative reads a float32 in host byte order.
func (r *WireReader) ReadSingleNative() (float32, error) { return r.ReadSingle(HostEndian) }

// ReadDoubleNative reads a float64 in host byte order.
func (r *WireReader) ReadDoubleNative() (float64, error) { return r.ReadDouble(HostEndian) }
