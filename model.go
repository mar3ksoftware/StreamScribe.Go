// Model definitions and the serialize/deserialize walk (WIRE-SPEC
// sections 1, 6, 8, 10, 12): fields in ascending order, bit groups,
// When-gated members, trailing Optionals, PadAfter, depth/length caps.
//
// Row values are map[string]any keyed by member name; nested models are
// nested maps, collections are []any and unions are UnionValue.
package streamscribe

import "sort"

func sortFields(fields []FieldDef) []FieldDef {
	out := make([]FieldDef, len(fields))
	copy(out, fields)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].BitOffset < out[j].BitOffset
	})
	return out
}

func groupFields(fields []FieldDef) [][]FieldDef {
	var groups [][]FieldDef
	for _, field := range fields {
		if len(groups) > 0 {
			last := groups[len(groups)-1]
			if last[0].Order == field.Order && field.BitWidth > 0 {
				groups[len(groups)-1] = append(last, field)
				continue
			}
		}
		groups = append(groups, []FieldDef{field})
	}
	return groups
}

// DefineModel validates a model definition (member order, bit groups, When
// sources and type-specific requirements), sorts its fields, and returns
// the definition to pass to Serialize/Deserialize. Light-weight plain
// definitions without DefineModel also work; this mainly fails fast on
// model mistakes.
func DefineModel(def ModelDef) (ModelDef, error) {
	fields := sortFields(def.Fields)
	names := make(map[string]bool, len(fields))
	sorted := def
	sorted.Fields = fields
	for i := range fields {
		field := &fields[i]
		if names[field.Name] {
			return ModelDef{}, formatErrorf("Duplicate member name '%s' in model '%s'.", field.Name, def.Name)
		}
		names[field.Name] = true
		if err := validateTypeReady(&field.TypeOptions, def.Name, field); err != nil {
			return ModelDef{}, err
		}
		if field.When != "" {
			cond, err := GetWhen(field, &sorted)
			if err != nil {
				return ModelDef{}, err
			}
			var source *FieldDef
			for j := range fields {
				if fields[j].Name == cond.Source {
					source = &fields[j]
					break
				}
			}
			if source != nil && source.Order >= field.Order {
				return ModelDef{}, formatErrorf("When on member '%s' refers to '%s', which must have a lower order.", field.Name, cond.Source)
			}
		}
	}
	for _, group := range groupFields(fields) {
		orders := group[0].Order
		if len(group) > 1 {
			for i := range group {
				field := &group[i]
				if field.BitWidth <= 0 {
					return ModelDef{}, formatErrorf("Order %d in model '%s' mixes bit fields with whole members.", orders, def.Name)
				}
				if err := ValidateBitField(field, def.Name); err != nil {
					return ModelDef{}, err
				}
			}
			endian := ResolveEndian(&group[0].TypeOptions, &def)
			for i := range group {
				if ResolveEndian(&group[i].TypeOptions, &def) != endian {
					return ModelDef{}, formatErrorf("Bit group at order %d in model '%s' mixes endiannesses.", orders, def.Name)
				}
			}
		} else if group[0].BitWidth > 0 {
			if err := ValidateBitField(&group[0], def.Name); err != nil {
				return ModelDef{}, err
			}
		}
	}
	// duplicate whole-member orders
	seenOrders := make(map[int]bool)
	for _, group := range groupFields(fields) {
		if len(group) > 1 || group[0].BitWidth > 0 {
			continue
		}
		if seenOrders[group[0].Order] {
			return ModelDef{}, formatErrorf("Duplicate order %d in model '%s'.", group[0].Order, def.Name)
		}
		seenOrders[group[0].Order] = true
	}
	return sorted, nil
}

func validateTypeReady(t *TypeOptions, label string, field *FieldDef) error {
	switch t.Type {
	case TypeModel:
		if t.Model == nil {
			return formatErrorf("%s: type 'model' needs a model definition.", label)
		}
	case TypeUnion:
		if t.Union == nil {
			return formatErrorf("%s: type 'union' needs a union definition.", label)
		}
	case TypeEnum:
		if t.Enum == nil {
			return formatErrorf("%s: type 'enum' needs an enum definition.", label)
		}
	case TypeArray:
		if t.Element == nil {
			return formatErrorf("%s: type 'array' needs an element type.", label)
		}
		return validateTypeReady(t.Element, label+"[]", nil)
	case TypeCustom:
		hasName := field != nil && field.ConverterName != ""
		if t.ScribeConverter == nil && !hasName {
			return formatErrorf("%s: type 'custom' needs a converter.", label)
		}
	}
	return nil
}

func writeField(w *WireWriter, field *FieldDef, row map[string]any, model *ModelDef, ctx codecContext) error {
	if field.When != "" {
		cond, err := GetWhen(field, model)
		if err != nil {
			return err
		}
		if !EvaluateWhen(cond, row) {
			return nil
		}
	}
	env := typedEnv{endian: ResolveEndian(&field.TypeOptions, model), prefix: ResolvePrefix(&field.TypeOptions, model)}
	if err := writeTyped(w, &field.TypeOptions, row[field.Name], env, ctx, row, field); err != nil {
		return err
	}
	if field.PadAfter > 0 {
		return w.WritePadding(field.PadAfter)
	}
	return nil
}

func writeModel(w *WireWriter, model *ModelDef, row map[string]any, ctx codecContext) error {
	if ctx.depth > ctx.options.MaxDepth {
		return formatErrorf("Model '%s' exceeds the maximum nesting depth of %d.", model.Name, ctx.options.MaxDepth)
	}
	for _, group := range groupFields(sortFields(model.Fields)) {
		if len(group) > 1 || group[0].BitWidth > 0 {
			if err := writeBitGroup(w, group, row, model); err != nil {
				return err
			}
		} else {
			field := group[0]
			if err := writeField(w, &field, row, model, ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteObject serializes a row value directly into an existing writer
// instead of allocating bytes — the analogue of .NET's
// `ScribeStreamExtensions.WriteObject`.
func WriteObject(w *WireWriter, model *ModelDef, row map[string]any, options *ScribeOptions) error {
	return writeModel(w, model, row, codecContext{options: ResolveOptions(options), depth: 0})
}

// WriteObjectToStream serializes into a MutableStream at its cursor (the
// .NET WriteObject-over-MutableStream form).
func WriteObjectToStream(ms *MutableStream, model *ModelDef, row map[string]any, options *ScribeOptions) error {
	w := NewWireWriter()
	if err := WriteObject(w, model, row, options); err != nil {
		return err
	}
	return ms.spliceWrite(w.ToBytes())
}

// SerializeModel encodes a row value against a model definition to wire bytes.
// (The reflection backend's Serialize(value) is the struct form; this is
// the schema form, mirroring `serialize(model, value)` in TS/Python.)
func SerializeModel(model *ModelDef, row map[string]any, options *ScribeOptions) ([]byte, error) {
	w := NewWireWriter()
	if err := WriteObject(w, model, row, options); err != nil {
		return nil, err
	}
	return w.ToBytes(), nil
}

// SerializedSize returns the exact wire size of a row value under a model,
// in bytes (the analogue of .NET's `ScribeSerializer.GetSerializedSize`).
// Note: unlike the .NET counting pass this serializes into a scratch buffer
// and measures it, so it allocates the payload once.
func SerializedSize(model *ModelDef, row map[string]any, options *ScribeOptions) (int, error) {
	b, err := SerializeModel(model, row, options)
	if err != nil {
		return 0, err
	}
	return len(b), nil
}

func readModel(r *WireReader, model *ModelDef, ctx codecContext) (map[string]any, error) {
	if ctx.depth > ctx.options.MaxDepth {
		return nil, formatErrorf("Model '%s' exceeds the maximum nesting depth of %d.", model.Name, ctx.options.MaxDepth)
	}
	obj := make(map[string]any)
	groups := groupFields(sortFields(model.Fields))
outer:
	for gi, group := range groups {
		if len(group) > 1 || group[0].BitWidth > 0 {
			if err := readBitGroup(r, group, model, obj); err != nil {
				return nil, err
			}
			continue
		}
		field := group[0]
		if field.When != "" {
			cond, err := GetWhen(&field, model)
			if err != nil {
				return nil, err
			}
			if !EvaluateWhen(cond, obj) {
				obj[field.Name] = DefaultValueFor(&field.TypeOptions)
				continue
			}
		}
		if field.Optional && r.AtEnd() {
			// Trailing optionals are absent: fill defaults for this and all
			// later members.
			for gj := gi; gj < len(groups); gj++ {
				for _, rest := range groups[gj] {
					obj[rest.Name] = DefaultValueFor(&rest.TypeOptions)
				}
			}
			break outer
		}
		env := typedEnv{endian: ResolveEndian(&field.TypeOptions, model), prefix: ResolvePrefix(&field.TypeOptions, model)}
		v, err := readTyped(r, &field.TypeOptions, env, ctx, obj, &field)
		if err != nil {
			return nil, err
		}
		obj[field.Name] = v
		if field.PadAfter > 0 {
			if err := r.Skip(field.PadAfter); err != nil {
				return nil, err
			}
		}
	}
	return obj, nil
}

// ReadObject deserializes a value from an existing reader at its current
// cursor — the analogue of .NET's `ScribeStreamExtensions.ReadObject`.
// Length caps are the reader's own; options carries the depth/model limits.
func ReadObject(r *WireReader, model *ModelDef, options *ScribeOptions) (map[string]any, error) {
	return readModel(r, model, codecContext{options: ResolveOptions(options), depth: 0})
}

// ReadObjectFromStream deserializes from a MutableStream at its cursor,
// advancing the cursor past the consumed bytes.
func ReadObjectFromStream(ms *MutableStream, model *ModelDef, options *ScribeOptions) (map[string]any, error) {
	view := ms.remainingBytes()
	r := NewWireReaderWithOptions(view, options)
	// The stream's own cap wins when the caller passed no explicit reader.
	r.maxLen = ms.maxLen
	v, err := readModel(r, model, codecContext{options: ResolveOptions(options), depth: 0})
	if err != nil {
		return nil, err
	}
	ms.pos += r.Position()
	return v, nil
}

// DeserializeModel decodes wire bytes against a model definition into a row.
func DeserializeModel(model *ModelDef, data []byte, options *ScribeOptions) (map[string]any, error) {
	r := NewWireReaderWithOptions(data, options)
	return ReadObject(r, model, options)
}

// SerializeUnion serializes a union value ({Tag, Value}) against a UnionDef.
func SerializeUnion(union *UnionDef, value UnionValue, options *ScribeOptions) ([]byte, error) {
	caseModel := union.Cases[value.Tag]
	if caseModel == nil {
		return nil, formatErrorf("Unknown union tag %d for union '%s'.", value.Tag, union.Name)
	}
	w := NewWireWriter()
	w.WriteVarUInt32(value.Tag)
	if err := writeModel(w, caseModel, value.Value, codecContext{options: ResolveOptions(options), depth: 1}); err != nil {
		return nil, err
	}
	return w.ToBytes(), nil
}

// DeserializeUnion decodes a union value against a UnionDef.
func DeserializeUnion(union *UnionDef, data []byte, options *ScribeOptions) (UnionValue, error) {
	r := NewWireReaderWithOptions(data, options)
	tag, err := r.ReadVarUInt32()
	if err != nil {
		return UnionValue{}, err
	}
	caseModel := union.Cases[tag]
	if caseModel == nil {
		return UnionValue{}, formatErrorf("Unknown union tag %d for union '%s'.", tag, union.Name)
	}
	value, err := readModel(r, caseModel, codecContext{options: ResolveOptions(options), depth: 1})
	if err != nil {
		return UnionValue{}, err
	}
	return UnionValue{Tag: tag, Value: value}, nil
}
