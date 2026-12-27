// JSON projection of models (mirrors ScribeJson in .NET): member names
// become property names in declaration order; when-gated members are
// omitted when false; optional members are omitted when equal to the type
// default and default when absent; unknown/read-missing properties are
// lenient (JSON is self-describing). Unions are
// {"tag": "<CaseName>", "value": {...}}; byte slices are base64; enums are
// numbers; guid/datetime/timespan/datetimeoffset/char are strings;
// non-finite floats and converter members fail. The schema (row map) API
// is covered by SerializeJSON/DeserializeJSON; reflection structs are
// covered by SerializeJSONValue/UnmarshalJSONInto via the same mapping.
package streamscribe

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// jsonObject is an ordered JSON object (encoding/json sorts map keys, but
// the mapping requires declaration order).
type jsonObject []jsonMember

type jsonMember struct {
	name  string
	value any
}

// MarshalJSON writes the object with members in order.
func (o jsonObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(m.name)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		raw, err := marshalJSONValue(m.value)
		if err != nil {
			return nil, err
		}
		buf.Write(raw)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func marshalJSONValue(v any) ([]byte, error) {
	switch value := v.(type) {
	case json.RawMessage:
		return []byte(value), nil
	case jsonObject:
		return value.MarshalJSON()
	case []any:
		var buf bytes.Buffer
		buf.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				buf.WriteByte(',')
			}
			raw, err := marshalJSONValue(item)
			if err != nil {
				return nil, err
			}
			buf.Write(raw)
		}
		buf.WriteByte(']')
		return buf.Bytes(), nil
	default:
		return json.Marshal(v)
	}
}

func marshalJSONProjection(v any, indented bool) (string, error) {
	var raw []byte
	var err error
	if indented {
		raw, err = json.MarshalIndent(v, "", "  ")
	} else {
		raw, err = marshalJSONValue(v)
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// SerializeJSON serializes a row map to JSON text (see the package comment
// for the mapping). SerializeJSONIndent pretty-prints with two-space
// indentation.
func SerializeJSON(model *ModelDef, row map[string]any) (string, error) {
	return serializeJSONModel(model, row, false)
}

// SerializeJSONIndent serializes a row map to indented JSON text.
func SerializeJSONIndent(model *ModelDef, row map[string]any) (string, error) {
	return serializeJSONModel(model, row, true)
}

func serializeJSONModel(model *ModelDef, row map[string]any, indented bool) (string, error) {
	if model == nil {
		return "", formatErrorf("SerializeJSON expects a non-nil model.")
	}
	if row == nil {
		return "", formatErrorf("SerializeJSON expects a non-nil row.")
	}
	projected, err := writeJSONModel(model, row)
	if err != nil {
		return "", err
	}
	return marshalJSONProjection(projected, indented)
}

// SerializeJSONUnion serializes a union value to JSON text.
func SerializeJSONUnion(union *UnionDef, value UnionValue) (string, error) {
	if union == nil {
		return "", formatErrorf("SerializeJSONUnion expects a non-nil union.")
	}
	projected, err := writeJSONUnion(union, value, union.Name)
	if err != nil {
		return "", err
	}
	return marshalJSONProjection(projected, false)
}

// DeserializeJSON deserializes JSON text into a row map. Literal null
// yields a nil row.
func DeserializeJSON(model *ModelDef, data []byte) (map[string]any, error) {
	row, _, err := deserializeJSONRow(model, data)
	return row, err
}

// DeserializeJSONUnion deserializes JSON text into a union value.
func DeserializeJSONUnion(union *UnionDef, data []byte) (UnionValue, error) {
	if union == nil {
		return UnionValue{}, formatErrorf("DeserializeJSONUnion expects a non-nil union.")
	}
	parsed, err := parseJSONDocument(data)
	if err != nil {
		return UnionValue{}, err
	}
	if parsed == nil {
		return UnionValue{}, nil
	}
	obj, err := asJSONObject(parsed, union.Name)
	if err != nil {
		return UnionValue{}, err
	}
	return readJSONUnion(union, obj, union.Name)
}

func parseJSONDocument(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return nil, formatErrorf("Invalid JSON: %v.", err)
	}
	// Reject trailing tokens after the first document.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, formatErrorf("Invalid JSON: trailing data after the document.")
		}
		return nil, formatErrorf("Invalid JSON: %v.", err)
	}
	return parsed, nil
}

func asJSONObject(v any, label string) (map[string]any, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, formatErrorf("Member '%s' must be a JSON object.", label)
	}
	return obj, nil
}

func deserializeJSONRow(model *ModelDef, data []byte) (map[string]any, map[string]bool, error) {
	if model == nil {
		return nil, nil, formatErrorf("DeserializeJSON expects a non-nil model.")
	}
	parsed, err := parseJSONDocument(data)
	if err != nil {
		return nil, nil, err
	}
	if parsed == nil {
		return nil, nil, nil
	}
	obj, err := asJSONObject(parsed, model.Name)
	if err != nil {
		return nil, nil, err
	}
	row, err := readJSONModel(model, obj)
	if err != nil {
		return nil, nil, err
	}
	present := make(map[string]bool, len(obj))
	for key := range obj {
		present[key] = true
	}
	return row, present, nil
}

// SerializeJSONValue serializes a reflection struct (scribe tags) to JSON
// text using the same mapping as SerializeJSON.
func SerializeJSONValue(v any) (string, error) {
	rv, rm, err := structValueOf(v)
	if err != nil {
		return "", err
	}
	row, _, err := rm.toRow(rv)
	if err != nil {
		return "", err
	}
	return SerializeJSON(rm.def, row)
}

// UnmarshalJSONInto decodes JSON text into out, which must be a non-nil
// pointer to a struct with scribe tags.
func UnmarshalJSONInto(data []byte, out any) error {
	if out == nil {
		return formatErrorf("UnmarshalJSONInto expects a non-nil pointer to a struct.")
	}
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return formatErrorf("UnmarshalJSONInto expects a non-nil pointer to a struct, got %s.", rv.Type().String())
	}
	dst := rv.Elem()
	for dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		dst = dst.Elem()
	}
	if dst.Kind() != reflect.Struct {
		return formatErrorf("UnmarshalJSONInto expects a struct type, got %s.", dst.Type().String())
	}
	rm, err := reflectModelFor(dst.Type(), map[reflect.Type]bool{})
	if err != nil {
		return err
	}
	row, present, err := deserializeJSONRow(rm.def, data)
	if err != nil {
		return err
	}
	if row == nil {
		return nil
	}
	return rm.assignRow(dst, row, present)
}

// ---------------------------------------------------------------------------
// Write walk
// ---------------------------------------------------------------------------

func jsonThrowIfConverter(field *FieldDef, t *TypeOptions, label string) error {
	if t.ScribeConverter != nil || (field != nil && field.ConverterName != "") || t.Type == TypeCustom {
		return formatErrorf("Member '%s' uses a converter, which JSON serialization does not support.", label)
	}
	return nil
}

func jsonIsDefault(t *TypeOptions, value any) bool {
	if value == nil {
		return DefaultValueFor(t) == nil
	}
	switch t.Type {
	case TypeBytes:
		if b, ok := value.([]byte); ok {
			return len(b) == 0
		}
		return false
	case TypeArray:
		rv := reflect.ValueOf(value)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return false
		}
		return rv.Len() == 0
	}
	fallback := DefaultValueFor(t)
	if reflect.DeepEqual(value, fallback) {
		return true
	}
	// Numeric rows often carry wider Go types than the canonical default.
	if _, isFloat := value.(float64); isFloat {
		if f, err := toFloat64Value(value, "value"); err == nil {
			if ff, ok := fallback.(float64); ok {
				return f == ff
			}
			if ff, ok := fallback.(float32); ok {
				return f == float64(ff)
			}
		}
	}
	if i, err := toInt64Value(value, "value"); err == nil {
		if j, jerr := toInt64Value(fallback, "value"); jerr == nil {
			return i == j
		}
	}
	if u, err := toUint64Value(value, "value"); err == nil {
		if j, jerr := toUint64Value(fallback, "value"); jerr == nil {
			return u == j
		}
	}
	return false
}

func writeJSONModel(model *ModelDef, row map[string]any) (jsonObject, error) {
	fields := sortFields(model.Fields)
	out := make(jsonObject, 0, len(fields))
	for i := range fields {
		field := &fields[i]
		label := model.Name + "." + field.Name
		if err := jsonThrowIfConverter(field, &field.TypeOptions, label); err != nil {
			return nil, err
		}
		if field.When != "" {
			cond, err := GetWhen(field, model)
			if err != nil {
				return nil, err
			}
			if !EvaluateWhen(cond, row) {
				continue
			}
		}
		raw, ok := row[field.Name]
		if field.Optional && (!ok || jsonIsDefault(&field.TypeOptions, raw)) {
			continue
		}
		value := raw
		if !ok {
			value = DefaultValueFor(&field.TypeOptions)
		}
		projected, err := writeJSONValue(&field.TypeOptions, value, label)
		if err != nil {
			return nil, err
		}
		out = append(out, jsonMember{name: field.Name, value: projected})
	}
	return out, nil
}

func writeJSONValue(t *TypeOptions, value any, label string) (any, error) {
	if err := jsonThrowIfConverter(nil, t, label); err != nil {
		return nil, err
	}
	if value == nil {
		if t.Type == TypeModel || t.Type == TypeUnion {
			return nil, formatErrorf("Member '%s' is null. Nested model members must be non-null when serializing to JSON.", label)
		}
		value = DefaultValueFor(t)
	}
	switch t.Type {
	case TypeString:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a string.", label)
		}
		return s, nil
	case TypeBytes:
		b, ok := value.([]byte)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a []byte.", label)
		}
		if b == nil {
			b = []byte{}
		}
		return base64.StdEncoding.EncodeToString(b), nil
	case TypeArray:
		rv := reflect.ValueOf(value)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return nil, formatErrorf("Member '%s' must be an array.", label)
		}
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			projected, err := writeJSONElement(t.Element, rv.Index(i).Interface(), label)
			if err != nil {
				return nil, err
			}
			out = append(out, projected)
		}
		return out, nil
	case TypeModel:
		row, ok := value.(map[string]any)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a row map.", label)
		}
		return writeJSONModel(t.Model, row)
	case TypeUnion:
		uv, err := unionValueOf(value, label)
		if err != nil {
			return nil, err
		}
		return writeJSONUnion(t.Union, uv, label)
	case TypeCustom:
		return nil, formatErrorf("Member '%s' uses a converter, which JSON serialization does not support.", label)
	default:
		return writeJSONScalar(t, value, label)
	}
}

func writeJSONElement(t *TypeOptions, value any, label string) (any, error) {
	if t == nil {
		return nil, formatErrorf("Member '%s' has no element type.", label)
	}
	if err := jsonThrowIfConverter(nil, t, label); err != nil {
		return nil, err
	}
	if value == nil {
		return nil, formatErrorf("Member '%s' is null.", label)
	}
	switch t.Type {
	case TypeString:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a string.", label)
		}
		return s, nil
	case TypeBytes:
		b, ok := value.([]byte)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a []byte.", label)
		}
		return base64.StdEncoding.EncodeToString(b), nil
	case TypeArray:
		rv := reflect.ValueOf(value)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return nil, formatErrorf("Member '%s' must be an array.", label)
		}
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			projected, err := writeJSONElement(t.Element, rv.Index(i).Interface(), label)
			if err != nil {
				return nil, err
			}
			out = append(out, projected)
		}
		return out, nil
	case TypeModel:
		row, ok := value.(map[string]any)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a row map.", label)
		}
		return writeJSONModel(t.Model, row)
	case TypeUnion:
		uv, err := unionValueOf(value, label)
		if err != nil {
			return nil, err
		}
		return writeJSONUnion(t.Union, uv, label)
	case TypeCustom:
		return nil, formatErrorf("Member '%s' uses a converter, which JSON serialization does not support.", label)
	default:
		return writeJSONScalar(t, value, label)
	}
}

func unionValueOf(value any, label string) (UnionValue, error) {
	switch v := value.(type) {
	case UnionValue:
		return v, nil
	case *UnionValue:
		if v == nil {
			return UnionValue{}, formatErrorf("Member '%s' is null.", label)
		}
		return *v, nil
	case map[string]any:
		tagRaw, ok := v["tag"]
		if !ok {
			return UnionValue{}, formatErrorf("Member '%s' union value is missing its tag.", label)
		}
		tag, err := toUint64Value(tagRaw, label)
		if err != nil {
			return UnionValue{}, err
		}
		inner, _ := v["value"].(map[string]any)
		return UnionValue{Tag: uint32(tag), Value: inner}, nil
	default:
		return UnionValue{}, formatErrorf("Member '%s' expects a union value (UnionValue{Tag, Value}).", label)
	}
}

func writeJSONUnion(union *UnionDef, value UnionValue, label string) (any, error) {
	caseModel, ok := union.Cases[value.Tag]
	if !ok || caseModel == nil {
		return nil, formatErrorf("Member '%s' has unknown union tag %d for union '%s'.", label, value.Tag, union.Name)
	}
	inner := value.Value
	if inner == nil {
		inner = map[string]any{}
	}
	projected, err := writeJSONModel(caseModel, inner)
	if err != nil {
		return nil, err
	}
	return jsonObject{
		{name: "tag", value: ShortName(caseModel.Name)},
		{name: "value", value: projected},
	}, nil
}

func writeJSONScalar(t *TypeOptions, value any, label string) (any, error) {
	scalar := UnderlyingOf(t)
	switch scalar {
	case TypeBool:
		b, ok := value.(bool)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a boolean.", label)
		}
		return b, nil
	case TypeByte, TypeUInt16, TypeUInt32:
		n, err := toUint64Value(value, label)
		if err != nil {
			return nil, err
		}
		return n, nil
	case TypeUInt64:
		n, err := toUint64Value(value, label)
		if err != nil {
			return nil, err
		}
		return n, nil
	case TypeSByte, TypeInt16, TypeInt32, TypeInt64:
		n, err := toInt64Value(value, label)
		if err != nil {
			return nil, err
		}
		return n, nil
	case TypeFloat16, TypeFloat32, TypeFloat64:
		f, err := toFloat64Value(value, label)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, formatErrorf("Member '%s' has a non-finite floating-point value, which JSON cannot represent.", label)
		}
		return f, nil
	case TypeChar:
		switch v := value.(type) {
		case rune:
			return string(v), nil
		case string:
			if _, size := utf8.DecodeRuneInString(v); size == len(v) && len(v) > 0 {
				return v, nil
			}
			return nil, formatErrorf("Member '%s' must be a single-character string.", label)
		default:
			n, err := toInt64Value(value, label)
			if err != nil {
				return nil, err
			}
			return string(rune(n)), nil
		}
	case TypeGuid:
		g, err := toGuidValue(value, label)
		if err != nil {
			return nil, err
		}
		return g.String(), nil
	case TypeDateTime:
		tm, err := toTimeValue(value, label)
		if err != nil {
			return nil, err
		}
		return formatJSONDateTime(tm), nil
	case TypeTimeSpan:
		ts, err := toTimeSpanValue(value, label)
		if err != nil {
			return nil, err
		}
		return formatTimeSpanTicks(int64(ts)), nil
	case TypeDateTimeOffset:
		dto, err := toDateTimeOffsetValue(value, label)
		if err != nil {
			return nil, err
		}
		return formatJSONDateTimeOffset(dto), nil
	case TypeDecimal:
		dec, err := toDecimalValue(value, label)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(dec.String()), nil
	default:
		return nil, formatErrorf("Member '%s' has unsupported type '%s'.", label, scalar)
	}
}

func formatJSONDateTime(tm time.Time) string {
	return tm.UTC().Format("2006-01-02T15:04:05.0000000Z")
}

func formatJSONDateTimeOffset(dto ScribeDateTimeOffset) string {
	return dto.Time().Format("2006-01-02T15:04:05.0000000-07:00")
}

// ---------------------------------------------------------------------------
// Read walk
// ---------------------------------------------------------------------------

func jsonIsReferenceType(t *TypeOptions) bool {
	switch t.Type {
	case TypeString, TypeBytes, TypeArray, TypeModel, TypeUnion:
		return true
	}
	return false
}

func readJSONModel(model *ModelDef, obj map[string]any) (map[string]any, error) {
	fields := sortFields(model.Fields)
	row := make(map[string]any, len(fields))
	for i := range fields {
		field := &fields[i]
		row[field.Name] = DefaultValueFor(&field.TypeOptions)
	}
	for i := range fields {
		field := &fields[i]
		label := model.Name + "." + field.Name
		if err := jsonThrowIfConverter(field, &field.TypeOptions, label); err != nil {
			return nil, err
		}
		raw, present := obj[field.Name]
		if !present {
			continue
		}
		value, err := readJSONValue(&field.TypeOptions, raw, label)
		if err != nil {
			return nil, err
		}
		row[field.Name] = value
	}
	return row, nil
}

func readJSONValue(t *TypeOptions, value any, label string) (any, error) {
	if err := jsonThrowIfConverter(nil, t, label); err != nil {
		return nil, err
	}
	if value == nil {
		if jsonIsReferenceType(t) {
			return nil, nil
		}
		return nil, formatErrorf("Member '%s' must not be null.", label)
	}
	switch t.Type {
	case TypeString:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a string.", label)
		}
		return s, nil
	case TypeBytes:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a base64 string.", label)
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be a base64 string.", label)
		}
		return b, nil
	case TypeArray:
		arr, ok := value.([]any)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a JSON array.", label)
		}
		out := make([]any, 0, len(arr))
		for _, item := range arr {
			v, err := readJSONElement(t.Element, item, label)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case TypeModel:
		obj, err := asJSONObject(value, label)
		if err != nil {
			return nil, err
		}
		return readJSONModel(t.Model, obj)
	case TypeUnion:
		obj, err := asJSONObject(value, label)
		if err != nil {
			return nil, err
		}
		return readJSONUnion(t.Union, obj, label)
	case TypeCustom:
		return nil, formatErrorf("Member '%s' uses a converter, which JSON serialization does not support.", label)
	default:
		return readJSONScalar(t, value, label)
	}
}

func readJSONElement(t *TypeOptions, value any, label string) (any, error) {
	if t == nil {
		return nil, formatErrorf("Member '%s' has no element type.", label)
	}
	if err := jsonThrowIfConverter(nil, t, label); err != nil {
		return nil, err
	}
	if value == nil {
		if jsonIsReferenceType(t) {
			return nil, nil
		}
		return nil, formatErrorf("Member '%s' must not be null.", label)
	}
	switch t.Type {
	case TypeString:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a string.", label)
		}
		return s, nil
	case TypeBytes:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a base64 string.", label)
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be a base64 string.", label)
		}
		return b, nil
	case TypeArray:
		arr, ok := value.([]any)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a JSON array.", label)
		}
		out := make([]any, 0, len(arr))
		for _, item := range arr {
			v, err := readJSONElement(t.Element, item, label)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case TypeModel:
		obj, err := asJSONObject(value, label)
		if err != nil {
			return nil, err
		}
		return readJSONModel(t.Model, obj)
	case TypeUnion:
		obj, err := asJSONObject(value, label)
		if err != nil {
			return nil, err
		}
		return readJSONUnion(t.Union, obj, label)
	case TypeCustom:
		return nil, formatErrorf("Member '%s' uses a converter, which JSON serialization does not support.", label)
	default:
		return readJSONScalar(t, value, label)
	}
}

func readJSONUnion(union *UnionDef, obj map[string]any, label string) (UnionValue, error) {
	tagRaw, ok := obj["tag"]
	if !ok {
		return UnionValue{}, formatErrorf("Union '%s' is missing its \"tag\" property.", label)
	}
	tagName, ok := tagRaw.(string)
	if !ok {
		return UnionValue{}, formatErrorf("Union '%s' is missing its \"tag\" property.", label)
	}
	var matchTag uint32
	var caseModel *ModelDef
	for tag, model := range union.Cases {
		if model != nil && ShortName(model.Name) == tagName {
			matchTag = tag
			caseModel = model
			break
		}
	}
	if caseModel == nil {
		return UnionValue{}, formatErrorf("Unknown union case '%s' for '%s'.", tagName, union.Name)
	}
	valueRaw, ok := obj["value"]
	if !ok {
		return UnionValue{}, formatErrorf("Union case '%s' is missing its \"value\" property.", tagName)
	}
	inner, err := asJSONObject(valueRaw, label)
	if err != nil {
		return UnionValue{}, err
	}
	row, err := readJSONModel(caseModel, inner)
	if err != nil {
		return UnionValue{}, err
	}
	return UnionValue{Tag: matchTag, Value: row}, nil
}

func jsonNumber(value any, label string) (json.Number, error) {
	num, ok := value.(json.Number)
	if !ok {
		return "", formatErrorf("Member '%s' must be a JSON number.", label)
	}
	return num, nil
}

func readJSONScalar(t *TypeOptions, value any, label string) (any, error) {
	scalar := UnderlyingOf(t)
	switch scalar {
	case TypeBool:
		b, ok := value.(bool)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a JSON boolean.", label)
		}
		return b, nil
	case TypeByte:
		n, err := readJSONUint(value, label, 0xff)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeSByte:
		n, err := readJSONInt(value, label, -128, 127)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeInt16:
		n, err := readJSONInt(value, label, -32768, 32767)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeUInt16:
		n, err := readJSONUint(value, label, 65535)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeInt32:
		n, err := readJSONInt(value, label, -2147483648, 2147483647)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeUInt32:
		n, err := readJSONUint(value, label, 4294967295)
		if err != nil {
			return nil, err
		}
		return canonicalScalarValue(scalar, uint32(n)), nil
	case TypeInt64:
		n, err := readJSONInt(value, label, -9223372036854775807-1, 9223372036854775807)
		if err != nil {
			return nil, err
		}
		return n, nil
	case TypeUInt64:
		n, err := readJSONUint(value, label, ^uint64(0))
		if err != nil {
			return nil, err
		}
		return n, nil
	case TypeFloat16:
		f, err := readJSONFloat(value, label)
		if err != nil {
			return nil, err
		}
		return Float16FromFloat64(f), nil
	case TypeFloat32:
		f, err := readJSONFloat(value, label)
		if err != nil {
			return nil, err
		}
		return float32(f), nil
	case TypeFloat64:
		return readJSONFloat(value, label)
	case TypeChar:
		s, ok := value.(string)
		if !ok || utf8.RuneCountInString(s) != 1 {
			return nil, formatErrorf("Member '%s' must be a single-character string.", label)
		}
		r, _ := utf8.DecodeRuneInString(s)
		return r, nil
	case TypeGuid:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a GUID string.", label)
		}
		g, err := ParseGuid(s)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be a GUID string.", label)
		}
		return g, nil
	case TypeDateTime:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be an ISO 8601 date-time string.", label)
		}
		tm, err := parseJSONDateTime(s)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be an ISO 8601 date-time string.", label)
		}
		return tm, nil
	case TypeTimeSpan:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be a TimeSpan string.", label)
		}
		ts, err := parseJSONTimeSpan(s, label)
		if err != nil {
			return nil, err
		}
		return ts, nil
	case TypeDateTimeOffset:
		s, ok := value.(string)
		if !ok {
			return nil, formatErrorf("Member '%s' must be an ISO 8601 date-time string.", label)
		}
		tm, err := parseJSONDateTime(s)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be an ISO 8601 date-time string.", label)
		}
		return DateTimeOffsetFromTime(tm), nil
	case TypeDecimal:
		num, err := jsonNumber(value, label)
		if err != nil {
			return nil, formatErrorf("Member '%s' must be a JSON number in decimal range.", label)
		}
		dec, err := ParseDecimal(num.String())
		if err != nil {
			return nil, formatErrorf("Member '%s' must be a JSON number in decimal range.", label)
		}
		return dec, nil
	default:
		return nil, formatErrorf("Member '%s' has unsupported type '%s'.", label, scalar)
	}
}

func readJSONInt(value any, label string, min, max int64) (int64, error) {
	num, ok := value.(json.Number)
	if !ok {
		return 0, formatErrorf("Member '%s' must be an integer.", label)
	}
	n, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil {
		return 0, formatErrorf("Member '%s' must be an integer.", label)
	}
	if err := checkIntRange(n, min, max, label); err != nil {
		return 0, err
	}
	return n, nil
}

func readJSONUint(value any, label string, max uint64) (uint64, error) {
	num, ok := value.(json.Number)
	if !ok {
		return 0, formatErrorf("Member '%s' must be an unsigned integer.", label)
	}
	n, err := strconv.ParseUint(num.String(), 10, 64)
	if err != nil {
		return 0, formatErrorf("Member '%s' must be an unsigned integer.", label)
	}
	if err := checkUintRange(n, max, label); err != nil {
		return 0, err
	}
	return n, nil
}

func readJSONFloat(value any, label string) (float64, error) {
	num, ok := value.(json.Number)
	if !ok {
		return 0, formatErrorf("Member '%s' must be a JSON number.", label)
	}
	f, err := num.Float64()
	if err != nil {
		return 0, formatErrorf("Member '%s' must be a JSON number.", label)
	}
	return f, nil
}

func parseJSONDateTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.0000000Z07:00", "2006-01-02T15:04:05Z07:00"} {
		if tm, err := time.Parse(layout, s); err == nil {
			return tm.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("not an ISO 8601 date-time: %q", s)
}

var jsonTimeSpanRe = regexp.MustCompile(`^(-)?(?:(\d+)\.)?(\d{1,2}):(\d{2}):(\d{2})(?:\.(\d{1,7}))?$`)

func parseJSONTimeSpan(s string, label string) (TimeSpan, error) {
	m := jsonTimeSpanRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, formatErrorf("Member '%s' must be a TimeSpan string.", label)
	}
	days, _ := strconv.ParseInt(emptyZero(m[2]), 10, 64)
	hours, _ := strconv.ParseInt(m[3], 10, 64)
	minutes, _ := strconv.ParseInt(m[4], 10, 64)
	seconds, _ := strconv.ParseInt(m[5], 10, 64)
	fracText := m[6]
	for len(fracText) < 7 {
		fracText += "0"
	}
	frac, _ := strconv.ParseInt(emptyZero(fracText), 10, 64)
	totalSeconds := ((days*24+hours)*60+minutes)*60 + seconds
	ticks := totalSeconds*TicksPerSecond + frac
	if m[1] == "-" {
		ticks = -ticks
	}
	return TimeSpan(ticks), nil
}

func emptyZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}
