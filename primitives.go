// Scalar (fixed-width and formatted-integer) member codecs, including
// ScribeFormat handling (WIRE-SPEC sections 2-3) and CLR-style defaults for
// absent conditional/optional members.
//
// Schema-API values are Go-native: sized integers for integral kinds, rune
// for char, float32/float64/Float16 for floats, Guid, time.Time (datetime),
// TimeSpan, ScribeDateTimeOffset, ScribeDecimal, string, []byte. The write side accepts
// any Go numeric type and range-checks it (the typed equivalents of the
// TypeScript port's number checks, with the same messages).
package streamscribe

import (
	"fmt"
	"math"
	"time"
)

// --- value coercion helpers -------------------------------------------------

func valueTypeName(v any) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%T", v)
}

// toInt64Value coerces any Go integral value (or an integral float) to int64.
// Floats must be integral and within the safe range, mirroring the
// TypeScript port's number checks.
func toInt64Value(v any, label string) (int64, error) {
	switch n := v.(type) {
	case int:
		return int64(n), nil
	case int8:
		return int64(n), nil
	case int16:
		return int64(n), nil
	case int32:
		return int64(n), nil
	case int64:
		return n, nil
	case uint:
		return toInt64Value(uint64(n), label)
	case uint8:
		return int64(n), nil
	case uint16:
		return int64(n), nil
	case uint32:
		return int64(n), nil
	case uint64:
		if n > 9223372036854775807 {
			return 0, formatErrorf("%s value %d exceeds the safe integer range for this encoding.", label, n)
		}
		return int64(n), nil
	case float32:
		return toInt64Value(float64(n), label)
	case float64:
		if math.Trunc(n) != n || n < -9.223372036854776e18 || n > 9.223372036854776e18 {
			return 0, formatErrorf("%s value %v exceeds the safe integer range for this encoding.", label, n)
		}
		return int64(n), nil
	case Float16:
		return toInt64Value(n.Float64(), label)
	case TimeSpan:
		return int64(n), nil
	default:
		return 0, formatErrorf("%s expects a number value, got %s.", label, valueTypeName(v))
	}
}

// toUint64Value coerces any Go integral value to uint64.
func toUint64Value(v any, label string) (uint64, error) {
	switch n := v.(type) {
	case uint:
		return uint64(n), nil
	case uint8:
		return uint64(n), nil
	case uint16:
		return uint64(n), nil
	case uint32:
		return uint64(n), nil
	case uint64:
		return n, nil
	case int:
		return toUint64Value(int64(n), label)
	case int8:
		return toUint64Value(int64(n), label)
	case int16:
		return toUint64Value(int64(n), label)
	case int32:
		return toUint64Value(int64(n), label)
	case int64:
		if n < 0 {
			return 0, formatErrorf("%s value %d exceeds the safe integer range for this encoding.", label, n)
		}
		return uint64(n), nil
	case float32:
		return toUint64Value(float64(n), label)
	case float64:
		if math.Trunc(n) != n || n < 0 || n > 1.8446744073709552e19 {
			return 0, formatErrorf("%s value %v exceeds the safe integer range for this encoding.", label, n)
		}
		return uint64(n), nil
	case Float16:
		return toUint64Value(n.Float64(), label)
	default:
		return 0, formatErrorf("%s expects a number value, got %s.", label, valueTypeName(v))
	}
}

// toFloat64Value coerces any Go numeric value (including Float16) to float64.
func toFloat64Value(v any, label string) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case float32:
		return float64(n), nil
	case Float16:
		return n.Float64(), nil
	default:
		i, err := toInt64Value(v, label)
		if err == nil {
			return float64(i), nil
		}
		u, uerr := toUint64Value(v, label)
		if uerr == nil {
			return float64(u), nil
		}
		return 0, formatErrorf("%s expects a number value, got %s.", label, valueTypeName(v))
	}
}

func checkIntRange(v int64, min, max int64, label string) error {
	if v < min || v > max {
		return formatErrorf("%s value %d is out of range (%d..%d).", label, v, min, max)
	}
	return nil
}

func checkUintRange(v uint64, max uint64, label string) error {
	if v > max {
		return formatErrorf("%s value %d is out of range (0..%d).", label, v, max)
	}
	return nil
}

// IsSignedScalar reports whether a scalar type is signed.
func IsSignedScalar(t string) bool {
	switch t {
	case TypeSByte, TypeInt16, TypeInt32, TypeInt64:
		return true
	}
	return false
}

// IsIntegralScalar reports whether a scalar type is integral.
func IsIntegralScalar(t string) bool {
	switch t {
	case TypeByte, TypeSByte, TypeInt16, TypeUInt16, TypeInt32, TypeUInt32, TypeInt64, TypeUInt64:
		return true
	}
	return false
}

// UnderlyingOf returns the scalar type a TypeOptions encodes as (the enum
// underlying type for enums).
func UnderlyingOf(t *TypeOptions) string {
	if t.Type == TypeEnum {
		if t.Enum != nil && t.Enum.Underlying != "" {
			return t.Enum.Underlying
		}
		return TypeInt32
	}
	return t.Type
}

// --- primitive write/read ---------------------------------------------------

// WritePrimitive encodes one scalar (or enum) value.
func WritePrimitive(w *WireWriter, t *TypeOptions, value any, endian Endian) error {
	scalar := UnderlyingOf(t)
	format := t.Format
	if format == "" {
		format = FormatDefault
	}
	label := "member of type " + scalar

	if format != FormatDefault {
		if !IsIntegralScalar(scalar) {
			return formatErrorf("Format '%s' is only valid on integral members, not '%s'.", format, scalar)
		}
		switch format {
		case FormatUInt24:
			n, err := toUint64Value(value, label)
			if err != nil {
				return err
			}
			if err := checkUintRange(n, 0xffffff, "uint24"); err != nil {
				return err
			}
			return w.WriteUInt24(uint32(n), endian)
		case FormatInt24:
			n, err := toInt64Value(value, label)
			if err != nil {
				return err
			}
			if err := checkIntRange(n, -0x800000, 0x7fffff, "int24"); err != nil {
				return err
			}
			return w.WriteInt24(int32(n), endian)
		case FormatUInt48:
			n, err := toUint64Value(value, label)
			if err != nil {
				return err
			}
			return w.WriteUInt48(n, endian)
		case FormatInt48:
			n, err := toInt64Value(value, label)
			if err != nil {
				return err
			}
			return w.WriteInt48(n, endian)
		case FormatVarUInt32:
			n, err := toUint64Value(value, label)
			if err != nil {
				return err
			}
			if n > 0xffffffff {
				return formatErrorf("VarUInt32 %s cannot exceed %d (%d).", label, uint64(0xffffffff), n)
			}
			w.WriteVarUInt32(uint32(n))
			return nil
		case FormatVarInt32:
			n, err := toInt64Value(value, label)
			if err != nil {
				return err
			}
			if err := checkIntRange(n, -2147483648, 2147483647, "varint32"); err != nil {
				return err
			}
			w.WriteVarInt32(int32(n))
			return nil
		case FormatSevenBit:
			n, err := toInt64Value(value, label)
			if err != nil {
				return err
			}
			if err := checkIntRange(n, -2147483648, 2147483647, "7bit"); err != nil {
				return err
			}
			w.WriteSevenBitEncodedInt(int32(n))
			return nil
		default:
			return formatErrorf("Unknown Format '%s'.", format)
		}
	}

	switch scalar {
	case TypeBool:
		b, ok := value.(bool)
		if !ok {
			// Mirror the TypeScript Boolean(value) coercion for truthiness:
			// only an explicit false/nil/0 is false.
			b = truthyValue(value)
		}
		w.WriteBoolean(b)
		return nil
	case TypeByte:
		n, err := toUint64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkUintRange(n, 0xff, "byte"); err != nil {
			return err
		}
		w.WriteUInt8(uint8(n))
		return nil
	case TypeSByte:
		n, err := toInt64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkIntRange(n, -0x80, 0x7f, "sbyte"); err != nil {
			return err
		}
		w.WriteInt8(int8(n))
		return nil
	case TypeInt16:
		n, err := toInt64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkIntRange(n, -32768, 32767, "int16"); err != nil {
			return err
		}
		w.WriteInt16(int16(n), endian)
		return nil
	case TypeUInt16:
		n, err := toUint64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkUintRange(n, 0xffff, "uint16"); err != nil {
			return err
		}
		w.WriteUInt16(uint16(n), endian)
		return nil
	case TypeChar:
		unit, err := toCharUnit(value, label)
		if err != nil {
			return err
		}
		w.WriteCharCodeUnit(unit, endian)
		return nil
	case TypeInt32:
		n, err := toInt64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkIntRange(n, -2147483648, 2147483647, "int32"); err != nil {
			return err
		}
		w.WriteInt32(int32(n), endian)
		return nil
	case TypeUInt32:
		n, err := toUint64Value(value, label)
		if err != nil {
			return err
		}
		if err := checkUintRange(n, 0xffffffff, "uint32"); err != nil {
			return err
		}
		w.WriteUInt32(uint32(n), endian)
		return nil
	case TypeInt64:
		n, err := toInt64Value(value, label)
		if err != nil {
			return err
		}
		w.WriteInt64(n, endian)
		return nil
	case TypeUInt64:
		n, err := toUint64Value(value, label)
		if err != nil {
			return err
		}
		w.WriteUInt64(n, endian)
		return nil
	case TypeFloat16:
		f, err := toFloat64Value(value, label)
		if err != nil {
			return err
		}
		w.WriteFloat16(f, endian)
		return nil
	case TypeFloat32:
		f, err := toFloat64Value(value, label)
		if err != nil {
			return err
		}
		w.WriteSingle(float32(f), endian)
		return nil
	case TypeFloat64:
		f, err := toFloat64Value(value, label)
		if err != nil {
			return err
		}
		w.WriteDouble(f, endian)
		return nil
	case TypeGuid:
		g, err := toGuidValue(value, label)
		if err != nil {
			return err
		}
		w.WriteGuid(g)
		return nil
	case TypeDateTime:
		tm, err := toTimeValue(value, label)
		if err != nil {
			return err
		}
		w.WriteDateTime(tm, endian)
		return nil
	case TypeTimeSpan:
		ts, err := toTimeSpanValue(value, label)
		if err != nil {
			return err
		}
		w.WriteTimeSpan(ts, endian)
		return nil
	case TypeDateTimeOffset:
		dto, err := toDateTimeOffsetValue(value, label)
		if err != nil {
			return err
		}
		w.WriteDateTimeOffset(dto, endian)
		return nil
	case TypeDecimal:
		d, err := toDecimalValue(value, label)
		if err != nil {
			return err
		}
		w.WriteDecimal(d, endian)
		return nil
	default:
		return formatErrorf("Unsupported scalar type '%s'.", scalar)
	}
}

func truthyValue(v any) bool {
	switch n := v.(type) {
	case nil:
		return false
	case bool:
		return n
	}
	i, err := toInt64Value(v, "value")
	if err == nil {
		return i != 0
	}
	return v != nil
}

func toCharUnit(value any, label string) (uint16, error) {
	switch n := value.(type) {
	case rune:
		return uint16(n), nil
	case string:
		for _, r := range n {
			return uint16(r), nil
		}
		return 0, formatErrorf("%s expects a char (rune) value, got an empty string.", label)
	default:
		i, err := toInt64Value(value, label)
		if err != nil {
			return 0, err
		}
		return uint16(i), nil
	}
}

func toGuidValue(value any, label string) (Guid, error) {
	switch n := value.(type) {
	case Guid:
		return n, nil
	case string:
		return ParseGuid(n)
	case []byte:
		return GuidFromBytes(n)
	default:
		return Guid{}, formatErrorf("%s expects a Guid value, got %s.", label, valueTypeName(value))
	}
}

func toTimeValue(value any, label string) (time.Time, error) {
	switch n := value.(type) {
	case time.Time:
		return n, nil
	default:
		// Unix-millisecond numbers are accepted, mirroring the TypeScript
		// port's Date|number input.
		i, err := toInt64Value(value, label)
		if err != nil {
			return time.Time{}, formatErrorf("datetime expects a time.Time (or Unix-ms number), got %s.", valueTypeName(value))
		}
		return time.UnixMilli(i).UTC(), nil
	}
}

func toTimeSpanValue(value any, label string) (TimeSpan, error) {
	switch n := value.(type) {
	case TimeSpan:
		return n, nil
	case time.Duration:
		return TimeSpanFromDuration(n), nil
	default:
		i, err := toInt64Value(value, label)
		if err != nil {
			return 0, err
		}
		return TimeSpan(i), nil
	}
}

func toDateTimeOffsetValue(value any, label string) (ScribeDateTimeOffset, error) {
	switch n := value.(type) {
	case ScribeDateTimeOffset:
		return n, nil
	case time.Time:
		return DateTimeOffsetFromTime(n), nil
	default:
		return ScribeDateTimeOffset{}, formatErrorf("datetimeoffset expects a ScribeDateTimeOffset value, got %s.", valueTypeName(value))
	}
}

func toDecimalValue(value any, label string) (ScribeDecimal, error) {
	switch n := value.(type) {
	case ScribeDecimal:
		return n, nil
	case string:
		return ParseDecimal(n)
	default:
		i, err := toInt64Value(value, label)
		if err != nil {
			return ScribeDecimal{}, err
		}
		return DecimalFromInt64(i), nil
	}
}

// ReadPrimitive decodes one scalar (or enum) value. The returned Go value is
// the canonical type for the kind: uint8/int8/int16/uint16/rune/int32/uint32/
// int64/uint64/float32/float64/Float16/Guid/time.Time/TimeSpan/
// ScribeDateTimeOffset/ScribeDecimal (enums return their underlying sized type).
func ReadPrimitive(r *WireReader, t *TypeOptions, endian Endian) (any, error) {
	scalar := UnderlyingOf(t)
	format := t.Format
	if format == "" {
		format = FormatDefault
	}

	if format != FormatDefault {
		if !IsIntegralScalar(scalar) {
			return nil, formatErrorf("Format '%s' is only valid on integral members, not '%s'.", format, scalar)
		}
		switch format {
		case FormatUInt24:
			v, err := r.ReadUInt24(endian)
			return wrapEnumValue(t, uint32(v), err)
		case FormatInt24:
			v, err := r.ReadInt24(endian)
			return wrapEnumValue(t, v, err)
		case FormatUInt48:
			v, err := r.ReadUInt48(endian)
			return wrapEnumValue(t, v, err)
		case FormatInt48:
			v, err := r.ReadInt48(endian)
			return wrapEnumValue(t, v, err)
		case FormatVarUInt32:
			v, err := r.ReadVarUInt32()
			return wrapEnumValue(t, v, err)
		case FormatVarInt32:
			v, err := r.ReadVarInt32()
			return wrapEnumValue(t, v, err)
		case FormatSevenBit:
			v, err := r.ReadSevenBitEncodedInt()
			return wrapEnumValue(t, v, err)
		default:
			return nil, formatErrorf("Unknown Format '%s'.", format)
		}
	}

	switch scalar {
	case TypeBool:
		return r.ReadBoolean()
	case TypeByte:
		v, err := r.ReadUInt8()
		return wrapEnumValue(t, v, err)
	case TypeSByte:
		v, err := r.ReadInt8()
		return wrapEnumValue(t, v, err)
	case TypeInt16:
		v, err := r.ReadInt16(endian)
		return wrapEnumValue(t, v, err)
	case TypeUInt16:
		v, err := r.ReadUInt16(endian)
		return wrapEnumValue(t, v, err)
	case TypeChar:
		v, err := r.ReadChar(endian)
		return wrapEnumValue(t, v, err)
	case TypeInt32:
		v, err := r.ReadInt32(endian)
		return wrapEnumValue(t, v, err)
	case TypeUInt32:
		v, err := r.ReadUInt32(endian)
		return wrapEnumValue(t, v, err)
	case TypeInt64:
		v, err := r.ReadInt64(endian)
		return wrapEnumValue(t, v, err)
	case TypeUInt64:
		v, err := r.ReadUInt64(endian)
		return wrapEnumValue(t, v, err)
	case TypeFloat16:
		v, err := r.ReadHalfValue(endian)
		if err != nil {
			return nil, err
		}
		return v, nil
	case TypeFloat32:
		return r.ReadSingle(endian)
	case TypeFloat64:
		return r.ReadDouble(endian)
	case TypeGuid:
		return r.ReadGuid()
	case TypeDateTime:
		return r.ReadDateTime(endian)
	case TypeTimeSpan:
		return r.ReadTimeSpan(endian)
	case TypeDateTimeOffset:
		return r.ReadDateTimeOffset(endian)
	case TypeDecimal:
		return r.ReadDecimal(endian)
	default:
		return nil, formatErrorf("Unsupported scalar type '%s'.", scalar)
	}
}

// wrapEnumValue converts a decoded underlying value to the canonical Go
// type for the declared scalar (or enum underlying) kind, centralizing the
// error pass-through for every scalar decode path in ReadPrimitive.
func wrapEnumValue(t *TypeOptions, v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return canonicalScalarValue(UnderlyingOf(t), v), nil
}

// canonicalScalarValue converts a decoded integer to the canonical Go type
// for the declared scalar kind. Format decoders return their own wire type
// (UInt24/VarUInt32 decode as uint32, Int24/VarInt32 as int32, the 48-bit
// forms as uint64/int64), so without this an int32 member formatted as
// VarUInt32 would surface as a uint32 row value. Values already in the
// canonical type (the non-format decode paths) pass through unchanged.
func canonicalScalarValue(scalar string, v any) any {
	switch n := v.(type) {
	case uint32:
		switch scalar {
		case TypeSByte:
			return int8(n)
		case TypeByte:
			return uint8(n)
		case TypeInt16:
			return int16(n)
		case TypeUInt16:
			return uint16(n)
		case TypeInt32:
			return int32(n)
		case TypeInt64:
			return int64(n)
		case TypeUInt64:
			return uint64(n)
		default:
			return n
		}
	case uint64:
		switch scalar {
		case TypeSByte:
			return int8(n)
		case TypeByte:
			return uint8(n)
		case TypeInt16:
			return int16(n)
		case TypeUInt16:
			return uint16(n)
		case TypeInt32:
			return int32(n)
		case TypeUInt32:
			return uint32(n)
		case TypeInt64:
			return int64(n)
		default:
			return n
		}
	case int32:
		switch scalar {
		case TypeSByte:
			return int8(n)
		case TypeByte:
			return uint8(n)
		case TypeInt16:
			return int16(n)
		case TypeUInt16:
			return uint16(n)
		case TypeUInt32:
			return uint32(n)
		case TypeInt64:
			return int64(n)
		case TypeUInt64:
			return uint64(n)
		default:
			return n
		}
	case int64:
		switch scalar {
		case TypeSByte:
			return int8(n)
		case TypeByte:
			return uint8(n)
		case TypeInt16:
			return int16(n)
		case TypeUInt16:
			return uint16(n)
		case TypeInt32:
			return int32(n)
		case TypeUInt32:
			return uint32(n)
		default:
			return n
		}
	default:
		return v
	}
}

// DefaultValueFor returns the CLR-style default for a member type (used for
// absent When-gated and trailing Optional members).
func DefaultValueFor(t *TypeOptions) any {
	switch t.Type {
	case TypeBool:
		return false
	case TypeByte:
		return uint8(0)
	case TypeSByte:
		return int8(0)
	case TypeInt16:
		return int16(0)
	case TypeUInt16:
		return uint16(0)
	case TypeInt32:
		return int32(0)
	case TypeUInt32:
		return uint32(0)
	case TypeFloat16:
		return Float16(0)
	case TypeFloat32:
		return float32(0)
	case TypeFloat64:
		return float64(0)
	case TypeInt64:
		return int64(0)
	case TypeUInt64:
		return uint64(0)
	case TypeTimeSpan:
		return TimeSpan(0)
	case TypeChar:
		return rune(0)
	case TypeGuid:
		return Guid{}
	case TypeDateTime:
		return time.UnixMilli(0).UTC()
	case TypeDateTimeOffset:
		return ScribeDateTimeOffset{}
	case TypeDecimal:
		return ZeroDecimal
	case TypeString:
		return ""
	case TypeBytes:
		return []byte{}
	case TypeArray:
		return []any{}
	case TypeEnum:
		u := ""
		if t.Enum != nil {
			u = t.Enum.Underlying
		}
		return enumZeroValue(u)
	default:
		return nil
	}
}

func enumZeroValue(underlying string) any {
	switch underlying {
	case TypeByte:
		return uint8(0)
	case TypeSByte:
		return int8(0)
	case TypeInt16:
		return int16(0)
	case TypeUInt16:
		return uint16(0)
	case TypeUInt32:
		return uint32(0)
	case TypeInt64:
		return int64(0)
	case TypeUInt64:
		return uint64(0)
	default:
		return int32(0)
	}
}

// ToBigIntField coerces a bit-field value to int64 (the TS port's
// toBigIntField; widths are capped at 64 by validation).
func ToBigIntField(value any, label string) (int64, error) {
	// Unsigned values above MaxInt64 keep their bit pattern: bit fields read
	// them back sign-extended per the member type.
	if u, ok := value.(uint64); ok {
		return int64(u), nil
	}
	if u, ok := value.(uint32); ok {
		return int64(u), nil
	}
	i, err := toInt64Value(value, "bit field")
	if err != nil {
		return 0, formatErrorf("Bit field '%s' expects an integer value, got %v.", label, value)
	}
	return i, nil
}
