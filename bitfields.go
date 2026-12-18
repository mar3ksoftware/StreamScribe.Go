// Bit-packed field groups (WIRE-SPEC section 6): members sharing one order
// pack into a single 8/16/32/64-bit unit at their offsets.
package streamscribe

func bitGroupUnitBits(group []FieldDef) int {
	maxEnd := 0
	for _, f := range group {
		if e := f.BitOffset + f.BitWidth; e > maxEnd {
			maxEnd = e
		}
	}
	switch {
	case maxEnd <= 8:
		return 8
	case maxEnd <= 16:
		return 16
	case maxEnd <= 32:
		return 32
	default:
		return 64
	}
}

func writeBitGroup(w *WireWriter, group []FieldDef, row map[string]any, model *ModelDef) error {
	endian := ResolveEndian(&group[0].TypeOptions, model)
	unitBits := bitGroupUnitBits(group)
	var unit uint64
	for i := range group {
		field := &group[i]
		width := field.BitWidth
		offset := field.BitOffset
		var raw int64
		if field.Type == TypeBool {
			if truthyValue(row[field.Name]) {
				raw = 1
			} else {
				raw = 0
			}
		} else {
			scalar := UnderlyingOf(&field.TypeOptions)
			v, err := ToBigIntField(row[field.Name], field.Name)
			if err != nil {
				return err
			}
			raw = v
			if IsSignedScalar(scalar) {
				min := -(int64(1) << uint(width-1))
				max := (int64(1) << uint(width-1)) - 1
				if raw < min || raw > max {
					return formatErrorf("Bit field '%s' value %d does not fit in %d signed bit(s).", field.Name, raw, width)
				}
			} else {
				max := (uint64(1) << uint(width)) - 1
				if raw < 0 || uint64(raw) > max {
					return formatErrorf("Bit field '%s' value %d does not fit in %d unsigned bit(s).", field.Name, raw, width)
				}
			}
		}
		mask := (uint64(1) << uint(width)) - 1
		unit |= (uint64(raw) & mask) << uint(offset)
	}
	switch unitBits {
	case 8:
		w.WriteUInt8(uint8(unit))
	case 16:
		w.WriteUInt16(uint16(unit), endian)
	case 32:
		w.WriteUInt32(uint32(unit), endian)
	default:
		w.WriteUInt64(unit, endian)
	}
	return nil
}

func readBitGroup(r *WireReader, group []FieldDef, model *ModelDef, row map[string]any) error {
	endian := ResolveEndian(&group[0].TypeOptions, model)
	unitBits := bitGroupUnitBits(group)
	var unit uint64
	var err error
	switch unitBits {
	case 8:
		var v uint8
		v, err = r.ReadUInt8()
		unit = uint64(v)
	case 16:
		var v uint16
		v, err = r.ReadUInt16(endian)
		unit = uint64(v)
	case 32:
		var v uint32
		v, err = r.ReadUInt32(endian)
		unit = uint64(v)
	default:
		unit, err = r.ReadUInt64(endian)
	}
	if err != nil {
		return err
	}
	for i := range group {
		field := &group[i]
		width := field.BitWidth
		offset := field.BitOffset
		mask := (uint64(1) << uint(width)) - 1
		raw := (unit >> uint(offset)) & mask
		scalar := UnderlyingOf(&field.TypeOptions)
		signed := false
		if field.Type == TypeBool {
			row[field.Name] = raw != 0
			continue
		}
		if IsSignedScalar(scalar) && width >= 1 && raw >= (uint64(1)<<uint(width-1)) {
			signed = true
		}
		_ = signed
		var sv int64
		if signed {
			sv = int64(raw) - (int64(1) << uint(width))
		} else {
			sv = int64(raw)
		}
		switch scalar {
		case TypeInt64:
			row[field.Name] = sv
		case TypeUInt64:
			row[field.Name] = raw
		case TypeSByte:
			row[field.Name] = int8(sv)
		case TypeByte:
			row[field.Name] = uint8(raw)
		case TypeInt16:
			row[field.Name] = int16(sv)
		case TypeUInt16:
			row[field.Name] = uint16(raw)
		case TypeUInt32:
			if signed {
				row[field.Name] = uint32(sv)
			} else {
				row[field.Name] = uint32(raw)
			}
		default: // int32 and enum underlying types
			row[field.Name] = int32(sv)
			if scalar == TypeUInt32 {
				row[field.Name] = uint32(raw)
			}
		}
		// Enum members keep the underlying sized type (matching ReadPrimitive).
		if field.Type == TypeEnum {
			row[field.Name] = enumBitValue(scalar, raw, sv)
		}
	}
	return nil
}

func enumBitValue(scalar string, raw uint64, sv int64) any {
	switch scalar {
	case TypeByte:
		return uint8(raw)
	case TypeSByte:
		return int8(sv)
	case TypeInt16:
		return int16(sv)
	case TypeUInt16:
		return uint16(raw)
	case TypeUInt32:
		return uint32(raw)
	case TypeInt64:
		return sv
	case TypeUInt64:
		return raw
	default:
		return int32(sv)
	}
}

// ValidateBitField checks one bit-field definition (offset/width ranges,
// bool width, and the no-other-options rule).
func ValidateBitField(field *FieldDef, modelName string) error {
	width := field.BitWidth
	offset := field.BitOffset
	if width < 1 || offset < 0 || offset+width > 64 {
		return formatErrorf("Bit field '%s' in model '%s' has invalid offset/width (%d+%d).", field.Name, modelName, offset, width)
	}
	if field.Type == TypeBool && width != 1 {
		return formatErrorf("Bit field '%s' in model '%s': bool bit fields are exactly 1 bit.", field.Name, modelName)
	}
	if field.Optional || field.CountFrom != "" || field.When != "" || field.PadAfter != 0 {
		return formatErrorf("Bit field '%s' in model '%s' takes no optional/CountFrom/When/PadAfter options.", field.Name, modelName)
	}
	return nil
}
