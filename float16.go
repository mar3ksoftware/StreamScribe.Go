// Half-precision floats (IEEE-754 binary16, WIRE-SPEC section 2).
package streamscribe

import "math"

// Float16 is a half-precision float stored as its 16 IEEE-754 bits. It is the
// schema-API value type for "float16" members; the wire codec also accepts
// plain float64 values for them.
type Float16 uint16

// Float64 decodes the half-precision value to float64.
func (f Float16) Float64() float64 { return Float16FromBits(uint16(f)) }

// Float16FromFloat64 encodes a float64 as half-precision bits
// (round-to-nearest-even).
func Float16FromFloat64(value float64) Float16 { return Float16(Float16ToBits(value)) }

// Float16FromBits decodes one IEEE-754 binary16 value from its 16 bits.
func Float16FromBits(bits uint16) float64 {
	sign := float64(1)
	if bits&0x8000 != 0 {
		sign = -1
	}
	exp := int(bits>>10) & 0x1f
	frac := bits & 0x3ff
	if exp == 0 {
		return sign * (float64(frac) / 1024) * math.Pow(2, -14) // subnormal (also signed zero)
	}
	if exp == 0x1f {
		if frac == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * (1 + float64(frac)/1024) * math.Pow(2, float64(exp-15))
}

// Float16ToBits encodes a number as IEEE-754 binary16 bits
// (round-to-nearest-even).
func Float16ToBits(value float64) uint16 {
	if math.IsNaN(value) {
		return 0x7e00
	}
	bits32 := math.Float32bits(float32(value))
	sign := uint16((bits32 >> 16) & 0x8000)
	exp := int(bits32>>23) & 0xff
	frac := bits32 & 0x7fffff
	if exp == 0xff {
		r := sign | 0x7c00
		if frac != 0 {
			r |= 0x0200
		}
		return r
	}
	exp += 15 - 127
	if exp >= 31 {
		return sign | 0x7c00
	}
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		frac |= 0x800000
		shift := uint(14 - exp)
		half := uint32(1) << (shift - 1)
		target := frac >> shift
		remainder := frac & ((uint32(1) << shift) - 1)
		if remainder > half || (remainder == half && target&1 == 1) {
			target++
		}
		return sign | uint16(target)
	}
	half := uint32(0x1000)
	remainder := frac & 0x1fff
	h := sign | uint16(exp<<10) | uint16(frac>>13)
	if remainder > half || (remainder == half && h&1 == 1) {
		h++
	}
	return h & 0xffff
}
