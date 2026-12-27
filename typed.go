// Typed-value codec: strings/blobs framing, collections, nested models,
// unions and custom converters (WIRE-SPEC sections 4-5, 7, 9, 11). Nested
// model traversal stays inside this package's model walker.
package streamscribe

// typedEnv carries the resolved endianness/prefix a value is coded under.
type typedEnv struct {
	endian Endian
	prefix ScribeLengthPrefix
}

func converterFor(t *TypeOptions, field *FieldDef) (ScribeConverter, error) {
	if t.ScribeConverter != nil {
		return t.ScribeConverter, nil
	}
	if field != nil && field.ConverterName != "" {
		return ResolveNamedConverter(field.ConverterName, t.Type, field.Name)
	}
	return nil, nil
}

func writeTyped(w *WireWriter, t *TypeOptions, value any, env typedEnv, ctx codecContext, owner map[string]any, field *FieldDef) error {
	endian := t.Endian
	if endian == "" {
		endian = env.endian
	}
	label := "element"
	if field != nil {
		label = "member '" + field.Name + "'"
	}

	if conv, err := converterFor(t, field); err != nil {
		return err
	} else if conv != nil {
		return conv.Write(w, value, ConverterContext{Endian: endian, Options: ctx.options})
	}

	switch t.Type {
	case TypeString:
		s, err := toStringValue(value, label)
		if err != nil {
			return err
		}
		payload := EncodeText(s, textEncodingOf(t), endian)
		return writeFramedPayload(w, payload, t, env, endian, owner, field, label)
	case TypeBytes:
		payload, err := toBytesMember(value, label)
		if err != nil {
			return err
		}
		return writeFramedPayload(w, payload, t, env, endian, owner, field, label)
	case TypeArray:
		arr, err := toAnySlice(value, label)
		if err != nil {
			return err
		}
		element := t.Element
		if element == nil {
			return formatErrorf("%s: type 'array' needs an element type.", label)
		}
		effectivePrefix := t.LengthPrefix
		if effectivePrefix == "" {
			effectivePrefix = env.prefix
		}
		if field != nil && field.FixedLength > 0 {
			if len(arr) != field.FixedLength {
				return formatErrorf("%s expects exactly %d elements but has %d.", label, field.FixedLength, len(arr))
			}
		} else if field != nil && field.CountFrom != "" {
			expected, cerr := countFromInt(owner, field.CountFrom, label)
			if cerr != nil {
				return cerr
			}
			if expected != len(arr) {
				return formatErrorf("%s CountFrom '%s' is %d but the array has %d element(s).", label, field.CountFrom, expected, len(arr))
			}
		} else {
			if err := w.WriteLengthPrefix(len(arr), effectivePrefix, endian); err != nil {
				return err
			}
		}
		elemEnv := typedEnv{endian: endian, prefix: effectivePrefix}
		for _, item := range arr {
			if err := writeTyped(w, element, item, elemEnv, ctx, nil, nil); err != nil {
				return err
			}
		}
		return nil
	case TypeModel:
		row, ok := value.(map[string]any)
		if !ok || t.Model == nil {
			return formatErrorf("%s expects a nested model value (map[string]any).", label)
		}
		return writeModel(w, t.Model, row, codecContext{options: ctx.options, depth: ctx.depth + 1})
	case TypeUnion:
		wrapped, ok := value.(UnionValue)
		if !ok || t.Union == nil {
			return formatErrorf("%s expects a union value (UnionValue{Tag, Value}).", label)
		}
		caseModel := t.Union.Cases[wrapped.Tag]
		if caseModel == nil {
			return formatErrorf("%s: unknown union tag %d for union '%s'.", label, wrapped.Tag, t.Union.Name)
		}
		w.WriteVarUInt32(wrapped.Tag)
		return writeModel(w, caseModel, wrapped.Value, codecContext{options: ctx.options, depth: ctx.depth + 1})
	case TypeCustom:
		return formatErrorf("%s: type 'custom' needs a converter.", label)
	default:
		return WritePrimitive(w, t, value, endian)
	}
}

func textEncodingOf(t *TypeOptions) ScribeTextEncoding {
	if t.TextEncoding != "" {
		return t.TextEncoding
	}
	return EncUTF8
}

func toStringValue(value any, label string) (string, error) {
	switch n := value.(type) {
	case nil:
		return "", nil
	case string:
		return n, nil
	default:
		return "", formatErrorf("%s expects a string value, got %s.", label, valueTypeName(value))
	}
}

func toBytesMember(value any, label string) ([]byte, error) {
	switch n := value.(type) {
	case nil:
		return []byte{}, nil
	case []byte:
		return n, nil
	default:
		return nil, formatErrorf("%s expects a []byte value, got %s.", label, valueTypeName(value))
	}
}

func toAnySlice(value any, label string) ([]any, error) {
	switch n := value.(type) {
	case nil:
		return []any{}, nil
	case []any:
		return n, nil
	default:
		return nil, formatErrorf("%s expects an array value ([]any), got %s.", label, valueTypeName(value))
	}
}

func countFromInt(owner map[string]any, name, label string) (int, error) {
	if owner == nil {
		return 0, formatErrorf("%s CountFrom '%s' has no owner value.", label, name)
	}
	v, err := toInt64Value(owner[name], label)
	if err != nil {
		return 0, formatErrorf("%s CountFrom '%s' is not a valid count (%v).", label, name, owner[name])
	}
	return int(v), nil
}

func writeFramedPayload(w *WireWriter, payload []byte, t *TypeOptions, env typedEnv, endian Endian, owner map[string]any, field *FieldDef, label string) error {
	if field != nil && field.FixedLength > 0 {
		return w.WriteFixedBytes(payload, field.FixedLength)
	}
	if field != nil && field.CountFrom != "" {
		expected, err := countFromInt(owner, field.CountFrom, label)
		if err != nil {
			return err
		}
		if expected != len(payload) {
			return formatErrorf("%s CountFrom '%s' is %d but the payload has %d byte(s).", label, field.CountFrom, expected, len(payload))
		}
		w.WriteBytes(payload)
		return nil
	}
	prefix := t.LengthPrefix
	if prefix == "" {
		prefix = env.prefix
	}
	if err := w.WriteLengthPrefix(len(payload), prefix, endian); err != nil {
		return err
	}
	w.WriteBytes(payload)
	return nil
}

func readTyped(r *WireReader, t *TypeOptions, env typedEnv, ctx codecContext, owner map[string]any, field *FieldDef) (any, error) {
	endian := t.Endian
	if endian == "" {
		endian = env.endian
	}
	label := "element"
	if field != nil {
		label = "member '" + field.Name + "'"
	}

	if conv, err := converterFor(t, field); err != nil {
		return nil, err
	} else if conv != nil {
		return conv.Read(r, ConverterContext{Endian: endian, Options: ctx.options})
	}

	switch t.Type {
	case TypeString:
		if field != nil && field.FixedLength > 0 {
			if _, err := r.CheckLength(field.FixedLength); err != nil {
				return nil, err
			}
			b, err := r.ReadFixedBytes(field.FixedLength)
			if err != nil {
				return nil, err
			}
			return DecodeFixedText(b, textEncodingOf(t), endian), nil
		}
		count, err := readCount(r, t, env, endian, owner, field, label)
		if err != nil {
			return nil, err
		}
		b, err := r.ReadBytesExact(count)
		if err != nil {
			return nil, err
		}
		return DecodeText(b, textEncodingOf(t), endian), nil
	case TypeBytes:
		if field != nil && field.FixedLength > 0 {
			if _, err := r.CheckLength(field.FixedLength); err != nil {
				return nil, err
			}
			return r.ReadFixedBytes(field.FixedLength)
		}
		count, err := readCount(r, t, env, endian, owner, field, label)
		if err != nil {
			return nil, err
		}
		return r.ReadBytesExact(count)
	case TypeArray:
		element := t.Element
		if element == nil {
			return nil, formatErrorf("%s: type 'array' needs an element type.", label)
		}
		effectivePrefix := t.LengthPrefix
		if effectivePrefix == "" {
			effectivePrefix = env.prefix
		}
		var count int
		var err error
		if field != nil && field.FixedLength > 0 {
			count, err = r.CheckLength(field.FixedLength)
		} else if field != nil && field.CountFrom != "" {
			var expected int
			expected, err = countFromInt(owner, field.CountFrom, label)
			if err == nil {
				count, err = r.CheckLength(expected)
			}
		} else {
			count, err = r.ReadLengthPrefix(effectivePrefix, endian)
		}
		if err != nil {
			return nil, err
		}
		elemEnv := typedEnv{endian: endian, prefix: effectivePrefix}
		out := make([]any, 0, count)
		for i := 0; i < count; i++ {
			v, err := readTyped(r, element, elemEnv, ctx, nil, nil)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case TypeModel:
		if t.Model == nil {
			return nil, formatErrorf("%s: type 'model' needs a model definition.", label)
		}
		return readModel(r, t.Model, codecContext{options: ctx.options, depth: ctx.depth + 1})
	case TypeUnion:
		if t.Union == nil {
			return nil, formatErrorf("%s: type 'union' needs a union definition.", label)
		}
		tag, err := r.ReadVarUInt32()
		if err != nil {
			return nil, err
		}
		caseModel := t.Union.Cases[tag]
		if caseModel == nil {
			return nil, formatErrorf("Unknown union tag %d for union '%s'.", tag, t.Union.Name)
		}
		value, err := readModel(r, caseModel, codecContext{options: ctx.options, depth: ctx.depth + 1})
		if err != nil {
			return nil, err
		}
		return UnionValue{Tag: tag, Value: value}, nil
	case TypeCustom:
		return nil, formatErrorf("%s: type 'custom' needs a converter.", label)
	default:
		return ReadPrimitive(r, t, endian)
	}
}

func readCount(r *WireReader, t *TypeOptions, env typedEnv, endian Endian, owner map[string]any, field *FieldDef, label string) (int, error) {
	if field != nil && field.CountFrom != "" {
		count, err := countFromInt(owner, field.CountFrom, label)
		if err != nil {
			return 0, err
		}
		if count < 0 {
			return 0, formatErrorf("%s CountFrom '%s' is not a valid count (%d).", label, field.CountFrom, count)
		}
		return r.CheckLength(count)
	}
	prefix := t.LengthPrefix
	if prefix == "" {
		prefix = env.prefix
	}
	if prefix == PrefixNone {
		return 0, formatErrorf("%s uses LengthPrefix.None without FixedLength/CountFrom; its length cannot be framed.", label)
	}
	return r.ReadLengthPrefix(prefix, endian)
}
