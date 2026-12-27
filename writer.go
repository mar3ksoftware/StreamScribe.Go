// WireWriter accumulates wire bytes (WIRE-SPEC sections 2-5), the analogue
// of .NET's pooled buffer write context. All multi-byte writes take an
// explicit Endian; lengths are byte counts for strings/blobs and element
// counts for collections.
//
// Go method shapes follow the typed-argument idiom: fixed-width writes into
// correctly typed parameters cannot overflow and therefore return nothing;
// the few operations that can fail (24/48-bit range checks, U8/U16 string
// payload caps, length prefixes, negative padding) return an error.
package streamscribe

import (
	"encoding/binary"
	"math"
	"time"
)

// WireWriter is an append-only byte accumulator.
type WireWriter struct {
	buf []byte
}

// NewWireWriter creates an empty writer.
func NewWireWriter() *WireWriter { return &WireWriter{} }

// Len returns the number of bytes written so far.
func (w *WireWriter) Len() int { return len(w.buf) }

// Length is an alias for Len (the .NET contexts expose Position/Length).
func (w *WireWriter) Length() int { return len(w.buf) }

// BytesSoFar returns a copy of all bytes written so far. Used by
// checksumming converters.
func (w *WireWriter) BytesSoFar() []byte { return w.ToBytes() }

// ToBytes returns the accumulated bytes (a fresh copy).
func (w *WireWriter) ToBytes() []byte {
	out := make([]byte, len(w.buf))
	copy(out, w.buf)
	return out
}

// Reset discards all bytes written so far.
func (w *WireWriter) Reset() { w.buf = w.buf[:0] }

// FillWith replaces every byte written so far with value (length unchanged).
// The append-only analogue of .NET's `FillWith`; on a MutableStream the same
// call overwrites the existing content in place.
func (w *WireWriter) FillWith(value byte) {
	for i := range w.buf {
		w.buf[i] = value
	}
}

// WriteBytes appends raw bytes.
func (w *WireWriter) WriteBytes(bs []byte) { w.buf = append(w.buf, bs...) }

// WriteSpan is an alias for WriteBytes (the `WriteSpan` extension in .NET).
func (w *WireWriter) WriteSpan(bs []byte) { w.WriteBytes(bs) }

// WriteFixedBytes writes raw bytes zero-padded (or truncated) to exactly
// fixedLength.
func (w *WireWriter) WriteFixedBytes(bs []byte, fixedLength int) error {
	if fixedLength < 0 {
		return formatErrorf("Fixed length must be >= 0, got %d.", fixedLength)
	}
	count := len(bs)
	if count > fixedLength {
		count = fixedLength
	}
	w.buf = append(w.buf, bs[:count]...)
	for i := count; i < fixedLength; i++ {
		w.buf = append(w.buf, 0)
	}
	return nil
}

// WritePadding writes count copies of fill (0 by default): reserved/padding
// fields.
func (w *WireWriter) WritePadding(count int, fill ...byte) error {
	if count < 0 {
		return formatErrorf("Padding count must be >= 0, got %d.", count)
	}
	f := byte(0)
	if len(fill) > 0 {
		f = fill[0]
	}
	for i := 0; i < count; i++ {
		w.buf = append(w.buf, f)
	}
	return nil
}

func byteOrder(e Endian) binary.ByteOrder {
	if e == EndianBig {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

func (w *WireWriter) putUint16(v uint16, e Endian) {
	var b [2]byte
	byteOrder(e).PutUint16(b[:], v)
	w.buf = append(w.buf, b[:]...)
}

func (w *WireWriter) putUint32(v uint32, e Endian) {
	var b [4]byte
	byteOrder(e).PutUint32(b[:], v)
	w.buf = append(w.buf, b[:]...)
}

func (w *WireWriter) putUint64(v uint64, e Endian) {
	var b [8]byte
	byteOrder(e).PutUint64(b[:], v)
	w.buf = append(w.buf, b[:]...)
}

// WriteUInt8 writes one unsigned byte.
func (w *WireWriter) WriteUInt8(v uint8) { w.buf = append(w.buf, v) }

// WriteInt8 writes a signed byte (sbyte), stored as its two's-complement byte.
func (w *WireWriter) WriteInt8(v int8) { w.buf = append(w.buf, byte(v)) }

// WriteBoolean writes a boolean as one byte (0x00/0x01).
func (w *WireWriter) WriteBoolean(v bool) {
	if v {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
}

// WriteInt16 writes a 16-bit integer in the given byte order (default little).
func (w *WireWriter) WriteInt16(v int16, endian ...Endian) {
	w.putUint16(uint16(v), pickEndian(endian))
}

// WriteUInt16 writes a 16-bit unsigned integer in the given byte order.
func (w *WireWriter) WriteUInt16(v uint16, endian ...Endian) { w.putUint16(v, pickEndian(endian)) }

// WriteCharCodeUnit writes a UTF-16 code unit in the given byte order.
func (w *WireWriter) WriteCharCodeUnit(v uint16, endian ...Endian) {
	w.putUint16(v, pickEndian(endian))
}

// WriteChar writes a rune as a UTF-16 code unit (low 16 bits), the wire form
// of a .NET char.
func (w *WireWriter) WriteChar(r rune, endian ...Endian) { w.putUint16(uint16(r), pickEndian(endian)) }

// WriteInt32 writes a 32-bit integer in the given byte order.
func (w *WireWriter) WriteInt32(v int32, endian ...Endian) {
	w.putUint32(uint32(v), pickEndian(endian))
}

// WriteUInt32 writes a 32-bit unsigned integer in the given byte order.
func (w *WireWriter) WriteUInt32(v uint32, endian ...Endian) { w.putUint32(v, pickEndian(endian)) }

// WriteInt64 writes a 64-bit integer in the given byte order.
func (w *WireWriter) WriteInt64(v int64, endian ...Endian) {
	w.putUint64(uint64(v), pickEndian(endian))
}

// WriteUInt64 writes a 64-bit unsigned integer in the given byte order.
func (w *WireWriter) WriteUInt64(v uint64, endian ...Endian) { w.putUint64(v, pickEndian(endian)) }

// WriteSingle writes an IEEE-754 binary32 in the given byte order.
func (w *WireWriter) WriteSingle(v float32, endian ...Endian) {
	w.putUint32(math.Float32bits(v), pickEndian(endian))
}

// WriteDouble writes an IEEE-754 binary64 in the given byte order.
func (w *WireWriter) WriteDouble(v float64, endian ...Endian) {
	w.putUint64(math.Float64bits(v), pickEndian(endian))
}

// WriteFloat16 writes a half-precision float in the given byte order.
func (w *WireWriter) WriteFloat16(v float64, endian ...Endian) {
	w.putUint16(Float16ToBits(v), pickEndian(endian))
}

// WriteHalfValue writes a Float16 value in the given byte order.
func (w *WireWriter) WriteHalfValue(v Float16, endian ...Endian) {
	w.putUint16(uint16(v), pickEndian(endian))
}

// WriteHalf is an alias for WriteFloat16 (the .NET `WriteHalf` extension).
func (w *WireWriter) WriteHalf(v float64, endian ...Endian) { w.WriteFloat16(v, endian...) }

// WriteUInt24 writes a 24-bit unsigned integer in the given byte order.
func (w *WireWriter) WriteUInt24(v uint32, endian ...Endian) error {
	if v > 0xffffff {
		return formatErrorf("uint24 value %d is out of range (0..16777215).", v)
	}
	e := pickEndian(endian)
	if e == EndianBig {
		w.buf = append(w.buf, byte(v>>16), byte(v>>8), byte(v))
	} else {
		w.buf = append(w.buf, byte(v), byte(v>>8), byte(v>>16))
	}
	return nil
}

// WriteInt24 writes a 24-bit signed integer in the given byte order.
func (w *WireWriter) WriteInt24(v int32, endian ...Endian) error {
	if v < -0x800000 || v > 0x7fffff {
		return formatErrorf("int24 value %d is out of range (-8388608..8388607).", v)
	}
	return w.WriteUInt24(uint32(v)&0xffffff, endian...)
}

// WriteUInt48 writes a 48-bit unsigned integer in the given byte order.
func (w *WireWriter) WriteUInt48(v uint64, endian ...Endian) error {
	if v > (uint64(1)<<48)-1 {
		return formatErrorf("uint48 value %d is out of range.", v)
	}
	e := pickEndian(endian)
	var b [6]byte
	for i := 0; i < 6; i++ {
		b[i] = byte(v >> (8 * i))
	}
	if e == EndianBig {
		for i := 5; i >= 0; i-- {
			w.buf = append(w.buf, b[i])
		}
	} else {
		w.buf = append(w.buf, b[:]...)
	}
	return nil
}

// WriteInt48 writes a 48-bit signed integer in the given byte order.
func (w *WireWriter) WriteInt48(v int64, endian ...Endian) error {
	if v < -(int64(1)<<47) || v > (int64(1)<<47)-1 {
		return formatErrorf("int48 value %d is out of range.", v)
	}
	return w.WriteUInt48(uint64(v)&((uint64(1)<<48)-1), endian...)
}

// WriteVarUInt32 writes unsigned LEB128 (ScribeFormat.VarUInt32 and VarUInt32
// length prefixes).
func (w *WireWriter) WriteVarUInt32(v uint32) {
	for v >= 0x80 {
		w.buf = append(w.buf, byte(v)|0x80)
		v >>= 7
	}
	w.buf = append(w.buf, byte(v))
}

// WriteVarInt32 writes ZigZag + unsigned LEB128 (ScribeFormat.VarInt32).
func (w *WireWriter) WriteVarInt32(v int32) {
	w.WriteVarUInt32(uint32((v << 1) ^ (v >> 31)))
}

// WriteSevenBitEncodedInt writes a 7-bit encoded int, BinaryWriter-compatible
// (ScribeFormat.SevenBit).
func (w *WireWriter) WriteSevenBitEncodedInt(v int32) {
	w.WriteVarUInt32(uint32(v))
}

// WriteLengthPrefix writes a length/count prefix (WIRE-SPEC section 5).
func (w *WireWriter) WriteLengthPrefix(count int, prefix ScribeLengthPrefix, endian ...Endian) error {
	e := pickEndian(endian)
	switch prefix {
	case PrefixNone, "":
		return nil
	case PrefixVarUInt32:
		if count < 0 || uint64(count) > 0xffffffff {
			return formatErrorf("length (varUInt32 prefix) value %d is out of range (0..4294967295).", count)
		}
		w.WriteVarUInt32(uint32(count))
		return nil
	case PrefixU8:
		if count < 0 || count > 0xff {
			return formatErrorf("length (u8 prefix) value %d is out of range (0..255).", count)
		}
		w.WriteUInt8(uint8(count))
		return nil
	case PrefixU16:
		if count < 0 || count > 0xffff {
			return formatErrorf("length (u16 prefix) value %d is out of range (0..65535).", count)
		}
		w.putUint16(uint16(count), e)
		return nil
	case PrefixU32:
		if count < 0 || uint64(count) > 0xffffffff {
			return formatErrorf("length (u32 prefix) value %d is out of range (0..4294967295).", count)
		}
		w.putUint32(uint32(count), e)
		return nil
	default:
		return formatErrorf("Unknown length prefix '%s'.", prefix)
	}
}

// WriteGuid writes a Guid as its 16 .NET-order bytes.
func (w *WireWriter) WriteGuid(g Guid) { w.buf = append(w.buf, g[:]...) }

// WriteDecimal writes a .NET decimal: four int32 words from GetBits, each in
// the member endianness.
func (w *WireWriter) WriteDecimal(d ScribeDecimal, endian ...Endian) {
	e := pickEndian(endian)
	for _, word := range d.Words() {
		w.putUint32(uint32(word), e)
	}
}

// WriteDateTime writes a time.Time as Unix milliseconds (UTC), the wire form
// of .NET DateTime (WIRE-SPEC section 2). Sub-millisecond precision is
// truncated, exactly as in .NET.
func (w *WireWriter) WriteDateTime(t time.Time, endian ...Endian) {
	w.WriteInt64(t.UnixMilli(), endian...)
}

// WriteDateTimeUtc is an alias for WriteDateTime (the .NET `WriteDateTimeUtc`
// extension).
func (w *WireWriter) WriteDateTimeUtc(t time.Time, endian ...Endian) { w.WriteDateTime(t, endian...) }

// WriteTimeSpan writes TimeSpan ticks as int64.
func (w *WireWriter) WriteTimeSpan(ticks TimeSpan, endian ...Endian) {
	w.WriteInt64(int64(ticks), endian...)
}

// WriteDateTimeOffset writes UTC ticks (int64) + offset minutes (int16).
func (w *WireWriter) WriteDateTimeOffset(v ScribeDateTimeOffset, endian ...Endian) {
	w.WriteInt64(v.Ticks, endian...)
	w.WriteInt16(v.OffsetMinutes, endian...)
}

// WriteStringU8 writes a UTF-8 string with a 1-byte length prefix (payload
// must fit in 255 bytes).
func (w *WireWriter) WriteStringU8(s string) error {
	payload := []byte(s)
	if len(payload) > 0xff {
		return formatErrorf("UTF-8 payload is %d bytes, exceeds U8 max 255.", len(payload))
	}
	w.WriteUInt8(uint8(len(payload)))
	w.buf = append(w.buf, payload...)
	return nil
}

// WriteStringU16 writes a UTF-8 string with a 2-byte length prefix.
func (w *WireWriter) WriteStringU16(s string, endian ...Endian) error {
	payload := []byte(s)
	if len(payload) > 0xffff {
		return formatErrorf("UTF-8 payload is %d bytes, exceeds U16 max.", len(payload))
	}
	w.putUint16(uint16(len(payload)), pickEndian(endian))
	w.buf = append(w.buf, payload...)
	return nil
}

// WriteStringU32 writes a UTF-8 string with a 4-byte length prefix.
func (w *WireWriter) WriteStringU32(s string, endian ...Endian) error {
	payload := []byte(s)
	w.putUint32(uint32(len(payload)), pickEndian(endian))
	w.buf = append(w.buf, payload...)
	return nil
}

// Endian-suffixed pairs and *Native methods (parity with the .NET
// ScribeExtensions surface; the endian-parameter methods above are primary).

// WriteInt16BigEndian writes an int16 big-endian.
func (w *WireWriter) WriteInt16BigEndian(v int16) { w.putUint16(uint16(v), EndianBig) }

// WriteInt16LittleEndian writes an int16 little-endian.
func (w *WireWriter) WriteInt16LittleEndian(v int16) { w.putUint16(uint16(v), EndianLittle) }

// WriteUInt16BigEndian writes a uint16 big-endian.
func (w *WireWriter) WriteUInt16BigEndian(v uint16) { w.putUint16(v, EndianBig) }

// WriteUInt16LittleEndian writes a uint16 little-endian.
func (w *WireWriter) WriteUInt16LittleEndian(v uint16) { w.putUint16(v, EndianLittle) }

// WriteInt32BigEndian writes an int32 big-endian.
func (w *WireWriter) WriteInt32BigEndian(v int32) { w.putUint32(uint32(v), EndianBig) }

// WriteInt32LittleEndian writes an int32 little-endian.
func (w *WireWriter) WriteInt32LittleEndian(v int32) { w.putUint32(uint32(v), EndianLittle) }

// WriteUInt32BigEndian writes a uint32 big-endian.
func (w *WireWriter) WriteUInt32BigEndian(v uint32) { w.putUint32(v, EndianBig) }

// WriteUInt32LittleEndian writes a uint32 little-endian.
func (w *WireWriter) WriteUInt32LittleEndian(v uint32) { w.putUint32(v, EndianLittle) }

// WriteInt64BigEndian writes an int64 big-endian.
func (w *WireWriter) WriteInt64BigEndian(v int64) { w.putUint64(uint64(v), EndianBig) }

// WriteInt64LittleEndian writes an int64 little-endian.
func (w *WireWriter) WriteInt64LittleEndian(v int64) { w.putUint64(uint64(v), EndianLittle) }

// WriteUInt64BigEndian writes a uint64 big-endian.
func (w *WireWriter) WriteUInt64BigEndian(v uint64) { w.putUint64(v, EndianBig) }

// WriteUInt64LittleEndian writes a uint64 little-endian.
func (w *WireWriter) WriteUInt64LittleEndian(v uint64) { w.putUint64(v, EndianLittle) }

// WriteSingleBigEndian writes a float32 big-endian.
func (w *WireWriter) WriteSingleBigEndian(v float32) { w.putUint32(math.Float32bits(v), EndianBig) }

// WriteSingleLittleEndian writes a float32 little-endian.
func (w *WireWriter) WriteSingleLittleEndian(v float32) {
	w.putUint32(math.Float32bits(v), EndianLittle)
}

// WriteDoubleBigEndian writes a float64 big-endian.
func (w *WireWriter) WriteDoubleBigEndian(v float64) { w.putUint64(math.Float64bits(v), EndianBig) }

// WriteDoubleLittleEndian writes a float64 little-endian.
func (w *WireWriter) WriteDoubleLittleEndian(v float64) {
	w.putUint64(math.Float64bits(v), EndianLittle)
}

// WriteInt16Native writes an int16 in host byte order.
func (w *WireWriter) WriteInt16Native(v int16) { w.putUint16(uint16(v), HostEndian) }

// WriteUInt16Native writes a uint16 in host byte order.
func (w *WireWriter) WriteUInt16Native(v uint16) { w.putUint16(v, HostEndian) }

// WriteInt32Native writes an int32 in host byte order.
func (w *WireWriter) WriteInt32Native(v int32) { w.putUint32(uint32(v), HostEndian) }

// WriteUInt32Native writes a uint32 in host byte order.
func (w *WireWriter) WriteUInt32Native(v uint32) { w.putUint32(v, HostEndian) }

// WriteInt64Native writes an int64 in host byte order.
func (w *WireWriter) WriteInt64Native(v int64) { w.putUint64(uint64(v), HostEndian) }

// WriteUInt64Native writes a uint64 in host byte order.
func (w *WireWriter) WriteUInt64Native(v uint64) { w.putUint64(v, HostEndian) }

// WriteSingleNative writes a float32 in host byte order.
func (w *WireWriter) WriteSingleNative(v float32) { w.putUint32(math.Float32bits(v), HostEndian) }

// WriteDoubleNative writes a float64 in host byte order.
func (w *WireWriter) WriteDoubleNative(v float64) { w.putUint64(math.Float64bits(v), HostEndian) }

// CRC32 computes the IEEE CRC-32 of everything written so far (the .NET
// `CRC32()` stream extension).
func (w *WireWriter) CRC32() uint32 { return CRC32(w.buf) }

// CRC32C computes CRC-32C (Castagnoli) of everything written so far.
func (w *WireWriter) CRC32C() uint32 { return CRC32C(w.buf) }

func pickEndian(endian []Endian) Endian {
	if len(endian) > 0 && endian[0] != "" {
		return endian[0]
	}
	return EndianLittle
}
