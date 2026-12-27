// .NET decimal (WIRE-SPEC section 2): a 96-bit mantissa plus sign/scale
// flags, carried as four int32 words (decimal.GetBits order).
package streamscribe

import (
	"math/big"
	"strings"
)

// ScribeDecimal is the Go analogue of .NET's decimal: a 96-bit non-negative
// mantissa, a scale of 0..28 and a sign. The value is
// ±mantissa × 10^-scale. It is the schema-API value type for "decimal"
// members; the wire codec also accepts decimal strings and integers.
type ScribeDecimal struct {
	Lo       uint32
	Mid      uint32
	Hi       uint32
	Scale    uint8
	Negative bool
}

// ZeroDecimal is the decimal zero (scale 0).
var ZeroDecimal = ScribeDecimal{}

// DecimalFromWords builds a ScribeDecimal from the four .NET GetBits words
// (lo, mid, hi, flags). Flags: bit 31 = sign, bits 16-23 = scale.
func DecimalFromWords(words [4]int32) ScribeDecimal {
	flags := uint32(words[3])
	return ScribeDecimal{
		Lo:       uint32(words[0]),
		Mid:      uint32(words[1]),
		Hi:       uint32(words[2]),
		Scale:    uint8((flags >> 16) & 0xff),
		Negative: flags&(1<<31) != 0,
	}
}

// DecimalFromBits is an alias for DecimalFromWords taking the words as
// separate arguments (the TypeScript port's helper shape).
func DecimalFromBits(lo, mid, hi, flags int32) ScribeDecimal {
	return DecimalFromWords([4]int32{lo, mid, hi, flags})
}

// Words returns the four .NET GetBits words (lo, mid, hi, flags).
func (d ScribeDecimal) Words() [4]int32 {
	flags := uint32(d.Scale) << 16
	if d.Negative {
		flags |= 1 << 31
	}
	return [4]int32{int32(d.Lo), int32(d.Mid), int32(d.Hi), int32(flags)}
}

// Bits is an alias for Words.
func (d ScribeDecimal) Bits() [4]int32 { return d.Words() }

// Mantissa returns the 96-bit mantissa as a big integer.
func (d ScribeDecimal) Mantissa() *big.Int {
	m := new(big.Int).SetUint64(uint64(d.Hi))
	m.Lsh(m, 32)
	m.Or(m, new(big.Int).SetUint64(uint64(d.Mid)))
	m.Lsh(m, 32)
	m.Or(m, new(big.Int).SetUint64(uint64(d.Lo)))
	return m
}

// String formats the decimal exactly (trailing zeros of the scale are kept,
// like .NET's decimal.ToString with its stored scale).
func (d ScribeDecimal) String() string {
	digits := d.Mantissa().String()
	if d.Scale > 0 {
		scale := int(d.Scale)
		for len(digits) <= scale {
			digits = "0" + digits
		}
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
	}
	if d.Negative {
		return "-" + digits
	}
	return digits
}

var decimalMaxMantissa = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 96), big.NewInt(1))

// ParseDecimal parses an exact decimal string ("123.45", "-0.001") to a
// ScribeDecimal. Exponents are rejected, the scale must be <= 28 and the mantissa
// must fit in 96 bits.
func ParseDecimal(text string) (ScribeDecimal, error) {
	t := strings.TrimSpace(text)
	neg := false
	if strings.HasPrefix(t, "-") {
		neg = true
		t = t[1:]
	} else if strings.HasPrefix(t, "+") {
		t = t[1:]
	}
	intPart := t
	fracPart := ""
	if dot := strings.IndexByte(t, '.'); dot >= 0 {
		intPart = t[:dot]
		fracPart = t[dot+1:]
		if strings.Contains(fracPart, ".") {
			return ScribeDecimal{}, formatErrorf("Invalid decimal string: %s", text)
		}
	}
	if !isDecimalDigits(intPart) || (fracPart != "" && !isDecimalDigits(fracPart)) || intPart == "" {
		return ScribeDecimal{}, formatErrorf("Invalid decimal string: %s", text)
	}
	if len(fracPart) > 28 {
		return ScribeDecimal{}, formatErrorf("ScribeDecimal scale %d exceeds 28: %s", len(fracPart), text)
	}
	mantissa, ok := new(big.Int).SetString(intPart+fracPart, 10)
	if !ok {
		return ScribeDecimal{}, formatErrorf("Invalid decimal string: %s", text)
	}
	if mantissa.Cmp(decimalMaxMantissa) > 0 {
		return ScribeDecimal{}, formatErrorf("ScribeDecimal mantissa overflows 96 bits: %s", text)
	}
	lo := uint32(new(big.Int).And(mantissa, big.NewInt(0xffffffff)).Uint64())
	m := new(big.Int).Rsh(mantissa, 32)
	mid := uint32(new(big.Int).And(m, big.NewInt(0xffffffff)).Uint64())
	hi := uint32(new(big.Int).Rsh(mantissa, 64).Uint64())
	return ScribeDecimal{Lo: lo, Mid: mid, Hi: hi, Scale: uint8(len(fracPart)), Negative: neg}, nil
}

func isDecimalDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// DecimalFromInt64 builds a ScribeDecimal from an integer (scale 0).
func DecimalFromInt64(v int64) ScribeDecimal {
	return ParseDecimalInt(v)
}

// ParseDecimalInt is DecimalFromInt64 (kept separate so both natural call
// shapes exist).
func ParseDecimalInt(v int64) ScribeDecimal {
	neg := v < 0
	var uv uint64
	if neg {
		uv = uint64(-(v + 1)) + 1
	} else {
		uv = uint64(v)
	}
	return ScribeDecimal{
		Lo:       uint32(uv),
		Mid:      uint32(uv >> 32),
		Scale:    0,
		Negative: neg,
	}
}

// DecimalToBits parses text and returns the four .NET words (the TypeScript
// port's helper shape).
func DecimalToBits(text string) ([4]int32, error) {
	d, err := ParseDecimal(text)
	if err != nil {
		return [4]int32{}, err
	}
	return d.Words(), nil
}

// DecimalFromStringValue formats ScribeDecimal words (lo, mid, hi, flags) — alias
// kept for parity with the TypeScript decimalFromBits helper: it returns the
// exact decimal string.
func DecimalStringFromWords(words [4]int32) string {
	return DecimalFromWords(words).String()
}
