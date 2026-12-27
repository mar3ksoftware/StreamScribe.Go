// JSON-Schema and TypeScript export of a model's JSON projection (mirrors
// ScribeSchema in .NET): property names and JSON/TS types, not byte layout.
// Optional and When-gated members are not required / become optional (?).
package streamscribe

import (
	"fmt"
	"sort"
	"strings"
)

// Plan is either a *ModelDef or a *UnionDef accepted by the schema/layout
// introspection helpers.
type Plan = any

func planName(p Plan) string {
	switch m := p.(type) {
	case *ModelDef:
		return m.Name
	case *UnionDef:
		return m.Name
	}
	return ""
}

func isUnionPlan(p Plan) bool {
	_, ok := p.(*UnionDef)
	return ok
}

// ShortName returns the part after the last '.' (ModelDef.name.FullName -> Name).
func ShortName(fullName string) string {
	dot := strings.LastIndex(fullName, ".")
	if dot >= 0 {
		return fullName[dot+1:]
	}
	return fullName
}

func jsonStringValue(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "\"", "\\\"")
	return "\"" + v + "\""
}

func enumSortedValues(def *EnumDef) []any {
	if def == nil || len(def.Values) == 0 {
		return nil
	}
	values := make([]any, 0, len(def.Values))
	for _, v := range def.Values {
		values = append(values, v)
	}
	sort.Slice(values, func(i, j int) bool {
		return enumValueLess(values[i], values[j])
	})
	return values
}

func enumValueLess(a, b any) bool {
	ai, aok := enumValueToInt64(a)
	bi, bok := enumValueToInt64(b)
	if aok && bok {
		return ai < bi
	}
	au, auok := enumValueToUint64(a)
	bu, buok := enumValueToUint64(b)
	if auok && buok {
		return au < bu
	}
	return fmt.Sprintf("%v", a) < fmt.Sprintf("%v", b)
}

func enumValueToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	}
	return 0, false
}

func enumValueToUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint:
		return uint64(n), true
	case uint8:
		return uint64(n), true
	case uint16:
		return uint64(n), true
	case uint32:
		return uint64(n), true
	case uint64:
		return n, true
	case int64:
		if n >= 0 {
			return uint64(n), true
		}
	}
	return 0, false
}

func enumValueString(v any) string {
	return fmt.Sprintf("%v", v)
}

func primitiveSchema(t string) string {
	switch t {
	case TypeBool:
		return `{"type":"boolean"}`
	case TypeChar:
		return `{"type":"string"}`
	case TypeGuid:
		return `{"type":"string","format":"uuid"}`
	case TypeDateTime, TypeDateTimeOffset:
		return `{"type":"string","format":"date-time"}`
	case TypeTimeSpan:
		return `{"type":"string","format":"duration"}`
	case TypeFloat16, TypeFloat32, TypeFloat64, TypeDecimal:
		return `{"type":"number"}`
	case TypeByte, TypeUInt16, TypeUInt32, TypeUInt64:
		return `{"type":"integer","minimum":0}`
	default:
		return `{"type":"integer"}`
	}
}

func enumSchema(def *EnumDef) string {
	values := enumSortedValues(def)
	if len(values) == 0 {
		return `{"type":"integer"}`
	}
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = enumValueString(v)
	}
	return fmt.Sprintf(`{"type":"integer","enum":[%s]}`, strings.Join(parts, ","))
}

func nestedModelOf(t *TypeOptions) *ModelDef {
	if t.Type == TypeModel {
		return t.Model
	}
	if t.Type == TypeArray && t.Element != nil {
		return nestedModelOf(t.Element)
	}
	return nil
}

func appendTypeSchema(t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		return `{"type":"string"}`
	case TypeBytes:
		return `{"type":"string","contentEncoding":"base64"}`
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		return fmt.Sprintf(`{"type":"array","items":%s}`, appendTypeSchema(element))
	case TypeModel:
		name := ""
		if t.Model != nil {
			name = ShortName(t.Model.Name)
		}
		return fmt.Sprintf(`{"$ref":"#/$defs/%s"}`, name)
	case TypeUnion:
		name := ""
		if t.Union != nil {
			name = ShortName(t.Union.Name)
		}
		return fmt.Sprintf(`{"$ref":"#/$defs/%s"}`, name)
	case TypeEnum:
		enumDef := t.Enum
		if enumDef == nil {
			enumDef = &EnumDef{Underlying: TypeInt32}
		}
		return enumSchema(enumDef)
	case TypeCustom:
		return `{}`
	default:
		return primitiveSchema(t.Type)
	}
}

func appendMemberSchema(field *FieldDef) string {
	// ScribeConverter members are Primitive-kind in .NET: schema follows the
	// member type.
	if (field.ScribeConverter != nil || field.ConverterName != "") && field.Type != TypeCustom {
		rest := field.TypeOptions
		rest.ScribeConverter = nil
		return appendTypeSchema(&rest)
	}
	return appendTypeSchema(&field.TypeOptions)
}

func objectSchema(model *ModelDef) string {
	fields := sortFields(model.Fields)
	var b strings.Builder
	b.WriteString(`"type":"object","properties":{`)
	for i, field := range fields {
		if i > 0 {
			b.WriteString(",")
		}
		f := field
		b.WriteString(jsonStringValue(f.Name))
		b.WriteString(":")
		b.WriteString(appendMemberSchema(&f))
	}
	b.WriteString("}")
	var required []string
	for _, f := range fields {
		if !f.Optional && f.When == "" {
			required = append(required, f.Name)
		}
	}
	if len(required) > 0 {
		b.WriteString(`,"required":[`)
		for i, name := range required {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(jsonStringValue(name))
		}
		b.WriteString("]")
	}
	return b.String()
}

func sortedCasesList(u *UnionDef) []uint32 { return sortedUnionCases(u) }

func collectDefs(root Plan) map[string]Plan {
	defs := make(map[string]Plan)
	var visitModel func(model *ModelDef)
	var visitType func(t *TypeOptions)
	var visitCase func(model *ModelDef)
	visitCase = func(model *ModelDef) {
		if _, ok := defs[model.Name]; !ok {
			defs[model.Name] = model
			visitModel(model)
		}
	}
	visitType = func(t *TypeOptions) {
		if t.Type == TypeUnion && t.Union != nil {
			// .NET CollectDefs adds the union plan itself, then its cases.
			if _, ok := defs[t.Union.Name]; !ok {
				defs[t.Union.Name] = t.Union
			}
			for _, tag := range sortedCasesList(t.Union) {
				visitCase(t.Union.Cases[tag])
			}
			return
		}
		if nested := nestedModelOf(t); nested != nil {
			visitCase(nested)
		}
	}
	visitModel = func(model *ModelDef) {
		for i := range model.Fields {
			visitType(&model.Fields[i].TypeOptions)
		}
	}
	if u, ok := root.(*UnionDef); ok {
		for _, tag := range sortedCasesList(u) {
			visitCase(u.Cases[tag])
		}
	} else if m, ok := root.(*ModelDef); ok {
		visitModel(m)
	}
	return defs
}

// ToJSONSchema returns JSON Schema (draft 2020-12) of the model's JSON
// projection, compact form. Nested models land in $defs; union roots export
// as oneOf $refs. plan must be a *ModelDef or *UnionDef.
func ToJSONSchema(plan Plan) (string, error) {
	name := planName(plan)
	defs := collectDefs(plan)
	var b strings.Builder
	b.WriteString(`{"$schema":"https://json-schema.org/draft/2020-12/schema",`)
	b.WriteString(`"$id":` + jsonStringValue("https://streamscribe/"+name) + ",")
	b.WriteString(`"title":` + jsonStringValue(ShortName(name)) + ",")
	if u, ok := plan.(*UnionDef); ok {
		b.WriteString(`"oneOf":[`)
		for i, tag := range sortedCasesList(u) {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(fmt.Sprintf(`{"$ref":"#/$defs/%s"}`, ShortName(u.Cases[tag].Name)))
		}
		b.WriteString("]")
	} else if m, ok := plan.(*ModelDef); ok {
		b.WriteString(objectSchema(m))
	} else {
		return "", formatErrorf("ToJSONSchema expects a *ModelDef or *UnionDef, got %s.", valueTypeName(plan))
	}
	if len(defs) > 0 {
		names := make([]string, 0, len(defs))
		for defName := range defs {
			names = append(names, defName)
		}
		sort.Strings(names)
		b.WriteString(`,"$defs":{`)
		for i, defName := range names {
			if i > 0 {
				b.WriteString(",")
			}
			entry := defs[defName]
			body := ""
			if isUnionPlan(entry) {
				body = `"type":"object","properties":{}`
			} else {
				body = objectSchema(entry.(*ModelDef))
			}
			b.WriteString(jsonStringValue(ShortName(defName)))
			b.WriteString(":{")
			b.WriteString(body)
			b.WriteString("}")
		}
		b.WriteString("}")
	}
	b.WriteString("}")
	return b.String(), nil
}

// ---------------------------------------------------------------------------
// TypeScript interfaces.

func primitiveTsType(t string) string {
	switch t {
	case TypeBool:
		return "boolean"
	case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
		return "string"
	case TypeInt64, TypeUInt64:
		return "bigint"
	default:
		return "number"
	}
}

func tsTypeOf(t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		return "string"
	case TypeBytes:
		return "Uint8Array"
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		return tsTypeOf(element) + "[]"
	case TypeModel:
		if t.Model != nil {
			return ShortName(t.Model.Name)
		}
		return "unknown"
	case TypeUnion:
		if t.Union != nil {
			return ShortName(t.Union.Name)
		}
		return "unknown"
	case TypeEnum:
		if t.Enum != nil && t.Enum.Name != "" {
			return ShortName(t.Enum.Name)
		}
		return "number"
	case TypeCustom:
		return "unknown"
	default:
		return primitiveTsType(t.Type)
	}
}

func collectOrdered(root Plan) []Plan {
	ordered := []Plan{root}
	seen := map[string]bool{planName(root): true}
	var visitModel func(model *ModelDef)
	var visitType func(t *TypeOptions)
	var visitCase func(model *ModelDef)
	visitCase = func(model *ModelDef) {
		if !seen[model.Name] {
			seen[model.Name] = true
			ordered = append(ordered, model)
			visitModel(model)
		}
	}
	visitType = func(t *TypeOptions) {
		if t.Type == TypeUnion && t.Union != nil {
			if !seen[t.Union.Name] {
				seen[t.Union.Name] = true
				ordered = append(ordered, t.Union)
				for _, tag := range sortedCasesList(t.Union) {
					visitCase(t.Union.Cases[tag])
				}
			}
			return
		}
		if nested := nestedModelOf(t); nested != nil {
			visitCase(nested)
		}
	}
	visitModel = func(model *ModelDef) {
		for _, f := range sortFields(model.Fields) {
			field := f
			visitType(&field.TypeOptions)
		}
	}
	if u, ok := root.(*UnionDef); ok {
		for _, tag := range sortedCasesList(u) {
			visitCase(u.Cases[tag])
		}
	} else if m, ok := root.(*ModelDef); ok {
		visitModel(m)
	}
	return ordered
}

func collectEnums(models []Plan) []struct {
	name string
	def  *EnumDef
} {
	byName := make(map[string]*EnumDef)
	var visitType func(t *TypeOptions)
	visitType = func(t *TypeOptions) {
		if t.Type == TypeEnum && t.Enum != nil && t.Enum.Name != "" {
			if _, ok := byName[t.Enum.Name]; !ok {
				byName[t.Enum.Name] = t.Enum
			}
		}
		if t.Type == TypeArray && t.Element != nil {
			visitType(t.Element)
		}
	}
	for _, entry := range models {
		if m, ok := entry.(*ModelDef); ok {
			for i := range m.Fields {
				visitType(&m.Fields[i].TypeOptions)
			}
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]struct {
		name string
		def  *EnumDef
	}, 0, len(names))
	for _, name := range names {
		out = append(out, struct {
			name string
			def  *EnumDef
		}{name, byName[name]})
	}
	return out
}

// ToTypeScript returns TypeScript source: one `export interface` per model,
// one `export type` per union root and per named enum, mirroring
// ScribeSchema.ToTypeScript. plan must be a *ModelDef or *UnionDef.
func ToTypeScript(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", formatErrorf("ToTypeScript expects a *ModelDef or *UnionDef, got %s.", valueTypeName(plan))
	}
	ordered := collectOrdered(plan)
	var b strings.Builder
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString(fmt.Sprintf("export type %s = %s;\n", ShortName(u.Name), strings.Join(names, " | ")))
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString(fmt.Sprintf("export interface %s {\n", ShortName(m.Name)))
		for _, f := range sortFields(m.Fields) {
			field := f
			optionalMark := ""
			if field.Optional || field.When != "" {
				optionalMark = "?"
			}
			b.WriteString(fmt.Sprintf("  %s%s: %s;\n", field.Name, optionalMark, tsTypeOf(&field.TypeOptions)))
		}
		b.WriteString("}\n")
	}
	for _, e := range collectEnums(ordered) {
		values := enumSortedValues(e.def)
		if len(values) > 0 {
			parts := make([]string, len(values))
			for i, v := range values {
				parts[i] = enumValueString(v)
			}
			b.WriteString(fmt.Sprintf("export type %s = %s;\n", ShortName(e.name), strings.Join(parts, " | ")))
		} else {
			b.WriteString(fmt.Sprintf("export type %s = number;\n", ShortName(e.name)))
		}
	}
	return b.String(), nil
}
