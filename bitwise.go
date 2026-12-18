// Width-specific bitwise helpers — the Go analogue of .NET's
// UInt8/Int8/UInt16/... BitwiseExtensions classes. .NET ships one class per
// integer width because C# has no generics over primitives; Go has distinct
// integer types, so each helper comes in a 32-bit (uint32) and a 64-bit
// (uint64) form. Unlike BitPack these validate only the bit position (the
// .NET classes assert the rest in Debug builds only).
//
// .NET's ClearFlag takes a `ref` parameter and mutates in place; Go has no
// by-reference integers here, so ClearFlag32/64 return the new value —
// assign the result: `value = ClearFlag32(value, flag)`.
package streamscribe

func assertBitPosition(position, bits int) error {
	if position < 0 || position > bits-1 {
		return formatErrorf("Bit position %d is out of range (0..%d).", position, bits-1)
	}
	return nil
}

func mask32Bits(amount int) uint32 {
	if amount >= 32 {
		return ^uint32(0)
	}
	if amount <= 0 {
		return 0
	}
	return (uint32(1) << uint(amount)) - 1
}

func mask64Bits(amount int) uint64 {
	if amount >= 64 {
		return ^uint64(0)
	}
	if amount <= 0 {
		return 0
	}
	return (uint64(1) << uint(amount)) - 1
}

// ClearBit32 returns value with the bit at position cleared.
func ClearBit32(value uint32, position int) (uint32, error) {
	if err := assertBitPosition(position, 32); err != nil {
		return 0, err
	}
	return value &^ (uint32(1) << uint(position)), nil
}

// ClearBit64 returns value with the bit at position cleared.
func ClearBit64(value uint64, position int) (uint64, error) {
	if err := assertBitPosition(position, 64); err != nil {
		return 0, err
	}
	return value &^ (uint64(1) << uint(position)), nil
}

// SetBit32 returns value with the bit at position set.
func SetBit32(value uint32, position int) (uint32, error) {
	if err := assertBitPosition(position, 32); err != nil {
		return 0, err
	}
	return value | (uint32(1) << uint(position)), nil
}

// SetBit64 returns value with the bit at position set.
func SetBit64(value uint64, position int) (uint64, error) {
	if err := assertBitPosition(position, 64); err != nil {
		return 0, err
	}
	return value | (uint64(1) << uint(position)), nil
}

// IsBitSet32 reports whether the bit at position is set in value.
func IsBitSet32(value uint32, position int) (bool, error) {
	if err := assertBitPosition(position, 32); err != nil {
		return false, err
	}
	return value&(uint32(1)<<uint(position)) != 0, nil
}

// IsBitSet64 reports whether the bit at position is set in value.
func IsBitSet64(value uint64, position int) (bool, error) {
	if err := assertBitPosition(position, 64); err != nil {
		return false, err
	}
	return value&(uint64(1)<<uint(position)) != 0, nil
}

// ExtractValue32 extracts amount bits starting at position, right-aligned.
func ExtractValue32(value uint32, position, amount int) (uint32, error) {
	if err := assertBitPosition(position, 32); err != nil {
		return 0, err
	}
	return (value >> uint(position)) & mask32Bits(amount), nil
}

// ExtractValue64 extracts amount bits starting at position, right-aligned.
func ExtractValue64(value uint64, position, amount int) (uint64, error) {
	if err := assertBitPosition(position, 64); err != nil {
		return 0, err
	}
	return (value >> uint(position)) & mask64Bits(amount), nil
}

// InsertValue32 inserts field at position (bits outside are preserved; the
// field is not masked down, matching .NET).
func InsertValue32(value uint32, position int, field uint32) (uint32, error) {
	if err := assertBitPosition(position, 32); err != nil {
		return 0, err
	}
	return value | (field << uint(position)), nil
}

// InsertValue64 inserts field at position (bits outside are preserved; the
// field is not masked down, matching .NET).
func InsertValue64(value uint64, position int, field uint64) (uint64, error) {
	if err := assertBitPosition(position, 64); err != nil {
		return 0, err
	}
	return value | (field << uint(position)), nil
}

// HasFlag32 reports whether every flag bit in flag is set in value.
func HasFlag32(value, flag uint32) bool { return value&flag == flag }

// HasFlag64 reports whether every flag bit in flag is set in value.
func HasFlag64(value, flag uint64) bool { return value&flag == flag }

// SetFlag32 returns value with all bits of flag set.
func SetFlag32(value, flag uint32) uint32 { return value | flag }

// SetFlag64 returns value with all bits of flag set.
func SetFlag64(value, flag uint64) uint64 { return value | flag }

// ClearFlag32 returns value with all bits of flag cleared (assign the
// result; Go has no `ref` integers here).
func ClearFlag32(value, flag uint32) uint32 { return value &^ flag }

// ClearFlag64 returns value with all bits of flag cleared (assign the
// result; Go has no `ref` integers here).
func ClearFlag64(value, flag uint64) uint64 { return value &^ flag }

// HasNoFlag32 reports whether no flag bit in flag is set in value.
func HasNoFlag32(value, flag uint32) bool { return value&flag == 0 }

// HasNoFlag64 reports whether no flag bit in flag is set in value.
func HasNoFlag64(value, flag uint64) bool { return value&flag == 0 }
