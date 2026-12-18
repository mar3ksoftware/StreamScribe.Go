// BitPack: carve small flag/value fields out of packed integers and pack them
// back — the Go analogue of .NET's static `BitPack` class. Bit 0 is the
// least significant bit of the unit; fields pack least-significant-first.
// Every function validates its arguments and returns an error on misuse,
// like its .NET twin (which throws in all builds).
package streamscribe

// MaskUInt32 returns a mask with the lowest count bits set. Count must be
// 0..32.
func MaskUInt32(count int) (uint32, error) {
	if count < 0 || count > 32 {
		return 0, formatErrorf("Count must be in 0..32, got %d.", count)
	}
	if count >= 32 {
		return 0xffffffff, nil
	}
	return (uint32(1) << uint(count)) - 1, nil
}

// MaskUInt64 returns a mask with the lowest count bits set. Count must be
// 0..64.
func MaskUInt64(count int) (uint64, error) {
	if count < 0 || count > 64 {
		return 0, formatErrorf("Count must be in 0..64, got %d.", count)
	}
	if count >= 64 {
		return ^uint64(0), nil
	}
	return (uint64(1) << uint(count)) - 1, nil
}

func checkBitRange(unitBits, offset, count int) error {
	if offset < 0 || offset > unitBits-1 {
		return formatErrorf("Offset must be in 0..%d, got %d.", unitBits-1, offset)
	}
	if count < 1 || offset+count > unitBits {
		return formatErrorf("Count must be >= 1 with offset + count <= %d, got %d.", unitBits, count)
	}
	return nil
}

func checkFits32(field uint32, count int) error {
	mask, err := MaskUInt32(count)
	if err != nil {
		return err
	}
	if field &^ mask != 0 {
		return formatErrorf("Value does not fit in %d bits.", count)
	}
	return nil
}

func checkFits64(field uint64, count int) error {
	mask, err := MaskUInt64(count)
	if err != nil {
		return err
	}
	if field &^ mask != 0 {
		return formatErrorf("Value does not fit in %d bits.", count)
	}
	return nil
}

func checkSignedFits32(field int32, count int) error {
	if count >= 32 {
		return nil
	}
	min := -(int64(1) << uint(count-1))
	max := (int64(1) << uint(count-1)) - 1
	if int64(field) < min || int64(field) > max {
		return formatErrorf("Value does not fit in the signed %d-bit range [%d, %d].", count, min, max)
	}
	return nil
}

func checkSignedFits64(field int64, count int) error {
	if count >= 64 {
		return nil
	}
	min := -(int64(1) << uint(count-1))
	max := (int64(1) << uint(count-1)) - 1
	if field < min || field > max {
		return formatErrorf("Value does not fit in the signed %d-bit range [%d, %d].", count, min, max)
	}
	return nil
}

// GetBits extracts count bits at offset from a 32-bit value, right-aligned.
func GetBits(raw uint32, offset, count int) (uint32, error) {
	if err := checkBitRange(32, offset, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt32(count)
	return (raw >> uint(offset)) & mask, nil
}

// GetBits64 extracts count bits at offset from a 64-bit value, right-aligned.
func GetBits64(raw uint64, offset, count int) (uint64, error) {
	if err := checkBitRange(64, offset, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt64(count)
	return (raw >> uint(offset)) & mask, nil
}

// SetBits replaces count bits at offset in a 32-bit value; field must fit.
func SetBits(raw uint32, offset, count int, field uint32) (uint32, error) {
	if err := checkBitRange(32, offset, count); err != nil {
		return 0, err
	}
	if err := checkFits32(field, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt32(count)
	m := mask << uint(offset)
	return (raw &^ m) | ((field << uint(offset)) & m), nil
}

// SetBits64 replaces count bits at offset in a 64-bit value; field must fit.
func SetBits64(raw uint64, offset, count int, field uint64) (uint64, error) {
	if err := checkBitRange(64, offset, count); err != nil {
		return 0, err
	}
	if err := checkFits64(field, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt64(count)
	m := mask << uint(offset)
	return (raw &^ m) | ((field << uint(offset)) & m), nil
}

// GetSignedBits extracts a signed (two's complement, sign-extended) field
// from a 32-bit value.
func GetSignedBits(raw uint32, offset, count int) (int32, error) {
	if err := checkBitRange(32, offset, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt32(count)
	field := (raw >> uint(offset)) & mask
	if count < 32 && field&(uint32(1)<<uint(count-1)) != 0 {
		field |= ^mask
	}
	return int32(field), nil
}

// GetSignedBits64 extracts a signed (two's complement, sign-extended) field
// from a 64-bit value.
func GetSignedBits64(raw uint64, offset, count int) (int64, error) {
	if err := checkBitRange(64, offset, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt64(count)
	field := (raw >> uint(offset)) & mask
	if count < 64 && field&(uint64(1)<<uint(count-1)) != 0 {
		field |= ^mask
	}
	return int64(field), nil
}

// SetSignedBits replaces a signed field in a 32-bit value; field must fit the
// signed range.
func SetSignedBits(raw uint32, offset, count int, field int32) (uint32, error) {
	if err := checkBitRange(32, offset, count); err != nil {
		return 0, err
	}
	if err := checkSignedFits32(field, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt32(count)
	m := mask << uint(offset)
	return (raw &^ m) | ((uint32(field) & mask) << uint(offset) & m), nil
}

// SetSignedBits64 replaces a signed field in a 64-bit value; field must fit
// the signed range.
func SetSignedBits64(raw uint64, offset, count int, field int64) (uint64, error) {
	if err := checkBitRange(64, offset, count); err != nil {
		return 0, err
	}
	if err := checkSignedFits64(field, count); err != nil {
		return 0, err
	}
	mask, _ := MaskUInt64(count)
	m := mask << uint(offset)
	return (raw &^ m) | (((uint64(field)) & mask) << uint(offset) & m), nil
}

// Pack32Field is one [value, width] pair for PackUInt32.
type Pack32Field struct {
	Value uint32
	Width int
}

// Pack64Field is one [value, width] pair for PackUInt64.
type Pack64Field struct {
	Value uint64
	Width int
}

// PackUInt32 packs consecutive unsigned fields into a 32-bit value, first
// field at bit 0.
func PackUInt32(fields ...Pack32Field) (uint32, error) {
	var packed uint32
	offset := 0
	for _, f := range fields {
		if f.Width < 0 || offset+f.Width > 32 {
			return 0, formatErrorf("Field width %d at offset %d exceeds the 32-bit unit.", f.Width, offset)
		}
		if err := checkFits32(f.Value, f.Width); err != nil {
			return 0, err
		}
		packed |= f.Value << uint(offset)
		offset += f.Width
	}
	return packed, nil
}

// PackUInt64 packs consecutive unsigned fields into a 64-bit value, first
// field at bit 0.
func PackUInt64(fields ...Pack64Field) (uint64, error) {
	var packed uint64
	offset := 0
	for _, f := range fields {
		if f.Width < 0 || offset+f.Width > 64 {
			return 0, formatErrorf("Field width %d at offset %d exceeds the 64-bit unit.", f.Width, offset)
		}
		if err := checkFits64(f.Value, f.Width); err != nil {
			return 0, err
		}
		packed |= f.Value << uint(offset)
		offset += f.Width
	}
	return packed, nil
}

// UnpackUInt32 unpacks consecutive unsigned fields from a 32-bit value, first
// width at bit 0.
func UnpackUInt32(raw uint32, widths ...int) ([]uint32, error) {
	values := make([]uint32, 0, len(widths))
	offset := 0
	for _, width := range widths {
		if width < 0 || offset+width > 32 {
			return nil, formatErrorf("Field width %d at offset %d exceeds the 32-bit unit.", width, offset)
		}
		if width == 0 {
			values = append(values, 0)
		} else {
			v, err := GetBits(raw, offset, width)
			if err != nil {
				return nil, err
			}
			values = append(values, v)
		}
		offset += width
	}
	return values, nil
}

// UnpackUInt64 unpacks consecutive unsigned fields from a 64-bit value,
// first width at bit 0.
func UnpackUInt64(raw uint64, widths ...int) ([]uint64, error) {
	values := make([]uint64, 0, len(widths))
	offset := 0
	for _, width := range widths {
		if width < 0 || offset+width > 64 {
			return nil, formatErrorf("Field width %d at offset %d exceeds the 64-bit unit.", width, offset)
		}
		if width == 0 {
			values = append(values, 0)
		} else {
			v, err := GetBits64(raw, offset, width)
			if err != nil {
				return nil, err
			}
			values = append(values, v)
		}
		offset += width
	}
	return values, nil
}
