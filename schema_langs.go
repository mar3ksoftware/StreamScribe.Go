// Python/Go/Rust/Dart/Kotlin schema generators (mirrors
// ScribeSchema.ToPython/ToGo/ToRust/ToDart/ToKotlin in .NET): the same JSON
// projection as ToJSONSchema/ToTypeScript, in each target language's idiom.
package streamscribe

import (
	"fmt"
	"sort"
	"strings"
)

type enumPair struct {
	name  string
	value string
}

func enumPairs(def *EnumDef) []enumPair {
	if def == nil || len(def.Values) == 0 {
		return nil
	}
	pairs := make([]enumPair, 0, len(def.Values))
	names := make([]string, 0, len(def.Values))
	for name := range def.Values {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return enumValueLess(def.Values[names[i]], def.Values[names[j]])
	})
	for _, name := range names {
		pairs = append(pairs, enumPair{name: name, value: fmt.Sprintf("%v", def.Values[name])})
	}
	return pairs
}

func langOptional(f *FieldDef) bool {
	return f.Optional || f.When != ""
}

func langPrimitive(lang, typeName, enumName string) string {
	if enumName != "" {
		return enumName
	}
	switch lang {
	case "python":
		switch typeName {
		case TypeBool:
			return "bool"
		case TypeFloat16, TypeFloat32, TypeFloat64, TypeDecimal:
			return "float"
		case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
			return "str"
		}
		return "int"
	case "go":
		switch typeName {
		case TypeBool:
			return "bool"
		case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
			return "string"
		case TypeByte:
			return "uint8"
		case TypeSByte:
			return "int8"
		case TypeInt16:
			return "int16"
		case TypeUInt16:
			return "uint16"
		case TypeUInt32:
			return "uint32"
		case TypeInt64:
			return "int64"
		case TypeUInt64:
			return "uint64"
		case TypeFloat16, TypeFloat32:
			return "float32"
		case TypeFloat64, TypeDecimal:
			return "float64"
		}
		return "int32"
	case "rust":
		switch typeName {
		case TypeBool:
			return "bool"
		case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
			return "String"
		case TypeByte:
			return "u8"
		case TypeSByte:
			return "i8"
		case TypeInt16:
			return "i16"
		case TypeUInt16:
			return "u16"
		case TypeUInt32:
			return "u32"
		case TypeInt64:
			return "i64"
		case TypeUInt64:
			return "u64"
		case TypeFloat16, TypeFloat32:
			return "f32"
		case TypeFloat64, TypeDecimal:
			return "f64"
		}
		return "i32"
	case "dart":
		switch typeName {
		case TypeBool:
			return "bool"
		case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
			return "String"
		case TypeFloat16, TypeFloat32, TypeFloat64, TypeDecimal:
			return "double"
		}
		return "int"
	default: // kotlin
		switch typeName {
		case TypeBool:
			return "Boolean"
		case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
			return "String"
		case TypeByte:
			return "UByte"
		case TypeSByte:
			return "Byte"
		case TypeInt16:
			return "Short"
		case TypeUInt16:
			return "UShort"
		case TypeUInt32:
			return "UInt"
		case TypeInt64:
			return "Long"
		case TypeUInt64:
			return "ULong"
		case TypeFloat16, TypeFloat32:
			return "Float"
		case TypeFloat64, TypeDecimal:
			return "Double"
		}
		return "Int"
	}
}

func langType(lang string, t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		if lang == "python" {
			return "str"
		}
		if lang == "go" {
			return "string"
		}
		return "String"
	case TypeBytes:
		switch lang {
		case "python":
			return "bytes"
		case "go":
			return "[]byte"
		case "rust":
			return "Vec<u8>"
		case "dart":
			return "Uint8List"
		}
		return "ByteArray"
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		el := langType(lang, element)
		switch lang {
		case "python":
			return "list[" + el + "]"
		case "go":
			return "[]" + el
		case "rust":
			return "Vec<" + el + ">"
		}
		return "List<" + el + ">"
	case TypeModel:
		if t.Model != nil {
			return ShortName(t.Model.Name)
		}
		return langPrimitive(lang, TypeInt32, "")
	case TypeUnion:
		if t.Union != nil {
			return ShortName(t.Union.Name)
		}
		return langPrimitive(lang, TypeInt32, "")
	case TypeEnum:
		if t.Enum != nil && t.Enum.Name != "" {
			return ShortName(t.Enum.Name)
		}
		underlying := TypeInt32
		if t.Enum != nil && t.Enum.Underlying != "" {
			underlying = t.Enum.Underlying
		}
		return langPrimitive(lang, underlying, "")
	case TypeCustom:
		return langPrimitive(lang, TypeInt32, "")
	default:
		return langPrimitive(lang, t.Type, "")
	}
}

func dartFromJSONExpr(field *FieldDef, expr string, optional bool) string {
	var core string
	switch field.Type {
	case TypeString:
		core = expr + " as String"
	case TypeBytes:
		core = "Uint8List.fromList((" + expr + " as List<dynamic>).cast<int>())"
	case TypeArray:
		el := field.Element
		if el == nil {
			el = &TypeOptions{Type: TypeInt32}
		}
		if el.Type == TypeModel && el.Model != nil {
			core = "(" + expr + " as List<dynamic>).map((e) => " + ShortName(el.Model.Name) + ".fromJson(e as Map<String, dynamic>)).toList()"
		} else if el.Type == TypeEnum && el.Enum != nil && el.Enum.Name != "" {
			core = "(" + expr + " as List<dynamic>).map((e) => " + ShortName(el.Enum.Name) + ".values.firstWhere((v) => v.value == e as int)).toList()"
		} else {
			core = "(" + expr + " as List<dynamic>).cast<" + langType("dart", el) + ">().toList()"
		}
	case TypeModel:
		if field.Model != nil {
			core = ShortName(field.Model.Name) + ".fromJson(" + expr + " as Map<String, dynamic>)"
		} else {
			core = expr + " as int"
		}
	case TypeEnum:
		if field.Enum != nil && field.Enum.Name != "" {
			core = ShortName(field.Enum.Name) + ".values.firstWhere((v) => v.value == " + expr + " as int)"
		} else {
			core = expr + " as int"
		}
	case TypeFloat16, TypeFloat32, TypeFloat64, TypeDecimal:
		core = "(" + expr + " as num).toDouble()"
	case TypeBool:
		core = expr + " as bool"
	case TypeChar, TypeGuid, TypeDateTime, TypeDateTimeOffset, TypeTimeSpan:
		core = expr + " as String"
	default:
		core = expr + " as int"
	}
	if optional {
		return expr + " == null ? null : " + core
	}
	return core
}

func schemaLangsError(fn string, plan Plan) error {
	return formatErrorf("%s expects a *ModelDef or *UnionDef, got %s.", fn, valueTypeName(plan))
}

// ToPython returns Python source: one @dataclass per model, one IntEnum per
// enum, mirroring ScribeSchema.ToPython. plan must be a *ModelDef or *UnionDef.
func ToPython(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToPython", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	needsOptional := false
	needsUnion := false
	anyModel := false
	for _, entry := range ordered {
		if isUnionPlan(entry) {
			needsUnion = true
			continue
		}
		anyModel = true
		for _, f := range entry.(*ModelDef).Fields {
			field := f
			if langOptional(&field) {
				needsOptional = true
			}
		}
	}
	var b strings.Builder
	b.WriteString("# Generated by ScribeSchema.ToPython — describes the JSON projection, not the wire bytes.\n")
	b.WriteString("# Optional members (Optional / When) are Optional[...] with no default: pass None explicitly when constructing.\n")
	b.WriteString("from __future__ import annotations\n\n")
	if anyModel {
		b.WriteString("from dataclasses import dataclass\n")
	}
	if len(enums) > 0 {
		b.WriteString("from enum import IntEnum\n")
	}
	var typing []string
	if needsOptional {
		typing = append(typing, "Optional")
	}
	if needsUnion {
		typing = append(typing, "Union")
	}
	if len(typing) > 0 {
		b.WriteString("from typing import " + strings.Join(typing, ", ") + "\n")
	}
	b.WriteString("\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString(ShortName(u.Name) + " = Union[" + strings.Join(names, ", ") + "]\n\n")
			continue
		}
		m := entry.(*ModelDef)
		fields := sortFields(m.Fields)
		b.WriteString("@dataclass\n")
		b.WriteString("class " + ShortName(m.Name) + ":\n")
		if len(fields) == 0 {
			b.WriteString("    pass\n")
		}
		for _, f := range fields {
			field := f
			ft := langType("python", &field.TypeOptions)
			if langOptional(&field) {
				ft = "Optional[" + ft + "]"
			}
			b.WriteString("    " + field.Name + ": " + ft + "\n")
		}
		b.WriteString("\n")
	}
	for _, e := range enums {
		b.WriteString("class " + ShortName(e.name) + "(IntEnum):\n")
		pairs := enumPairs(e.def)
		if len(pairs) == 0 {
			b.WriteString("    pass\n")
		}
		for _, p := range pairs {
			b.WriteString("    " + p.name + " = " + p.value + "\n")
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// ToGo returns Go source in package schema: one struct per model, typed
// constants per enum, mirroring ScribeSchema.ToGo. plan must be a *ModelDef
// or *UnionDef.
func ToGo(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToGo", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToGo — describes the JSON projection, not the wire bytes. DO NOT EDIT.\n")
	b.WriteString("package schema\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString("// " + ShortName(u.Name) + " is a union of: " + strings.Join(names, ", ") + ". On the wire it is discriminated by tag; there is no single Go type.\n")
			b.WriteString("type " + ShortName(u.Name) + " interface{}\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("type " + ShortName(m.Name) + " struct {\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			optional := langOptional(&field)
			ft := langType("go", &field.TypeOptions)
			if optional {
				ft = "*" + ft
			}
			tag := field.Name
			if optional {
				tag += ",omitempty"
			}
			b.WriteString("\t" + field.Name + " " + ft + " `json:\"" + tag + "\"`\n")
		}
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		en := ShortName(e.name)
		b.WriteString("type " + en + " " + langPrimitive("go", e.def.Underlying, "") + "\n")
		b.WriteString("const (\n")
		for _, p := range enumPairs(e.def) {
			b.WriteString("\t" + en + p.name + " " + en + " = " + p.value + "\n")
		}
		b.WriteString(")\n\n")
	}
	return b.String(), nil
}

// ToRust returns Rust source: serde structs per model, repr enums per enum,
// mirroring ScribeSchema.ToRust. plan must be a *ModelDef or *UnionDef.
func ToRust(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToRust", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToRust — describes the JSON projection, not the wire bytes. DO NOT EDIT.\n")
	b.WriteString("use serde::{Deserialize, Serialize};\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			b.WriteString("#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]\n")
			b.WriteString("#[serde(untagged)]\n")
			b.WriteString("pub enum " + ShortName(u.Name) + " {\n")
			for _, tag := range sortedCasesList(u) {
				cn := ShortName(u.Cases[tag].Name)
				b.WriteString("    " + cn + "(Box<" + cn + ">),\n")
			}
			b.WriteString("}\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]\n")
		b.WriteString("#[allow(non_snake_case)]\n")
		b.WriteString("pub struct " + ShortName(m.Name) + " {\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			ft := langType("rust", &field.TypeOptions)
			if langOptional(&field) {
				ft = "Option<" + ft + ">"
			}
			b.WriteString("    pub " + field.Name + ": " + ft + ",\n")
		}
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		b.WriteString("#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]\n")
		b.WriteString("#[repr(" + langPrimitive("rust", e.def.Underlying, "") + ")]\n")
		b.WriteString("pub enum " + ShortName(e.name) + " {\n")
		for _, p := range enumPairs(e.def) {
			b.WriteString("    " + p.name + " = " + p.value + ",\n")
		}
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

// ToDart returns Dart source: one class with fromJson/toJson per model,
// mirroring ScribeSchema.ToDart. plan must be a *ModelDef or *UnionDef.
func ToDart(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToDart", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToDart — describes the JSON projection, not the wire bytes. DO NOT EDIT.\n")
	needsBytes := false
	for _, entry := range ordered {
		if m, ok := entry.(*ModelDef); ok {
			for _, f := range m.Fields {
				if f.Type == TypeBytes {
					needsBytes = true
				}
			}
		}
	}
	if needsBytes {
		b.WriteString("import 'dart:typed_data';\n")
	}
	b.WriteString("\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString("// " + ShortName(u.Name) + " is a union of: " + strings.Join(names, ", ") + ". On the wire it is discriminated by tag; there is no single Dart type.\n")
			b.WriteString("typedef " + ShortName(u.Name) + " = Object;\n\n")
			continue
		}
		m := entry.(*ModelDef)
		name := ShortName(m.Name)
		fields := sortFields(m.Fields)
		b.WriteString("class " + name + " {\n")
		for _, f := range fields {
			field := f
			ft := langType("dart", &field.TypeOptions)
			if langOptional(&field) {
				ft += "?"
			}
			b.WriteString("  final " + ft + " " + field.Name + ";\n")
		}
		params := make([]string, 0, len(fields))
		for _, f := range fields {
			field := f
			prefix := ""
			if !langOptional(&field) {
				prefix = "required "
			}
			params = append(params, prefix+"this."+field.Name)
		}
		b.WriteString("  const " + name + "({" + strings.Join(params, ", ") + "});\n\n")
		b.WriteString("  factory " + name + ".fromJson(Map<String, dynamic> json) =>\n")
		args := make([]string, 0, len(fields))
		for _, f := range fields {
			field := f
			args = append(args, field.Name+": "+dartFromJSONExpr(&field, "json['"+field.Name+"']", langOptional(&field)))
		}
		b.WriteString("      " + name + "(" + strings.Join(args, ", ") + ");\n\n")
		b.WriteString("  Map<String, dynamic> toJson() => <String, dynamic>{\n")
		for _, f := range fields {
			field := f
			v := field.Name
			if field.Type == TypeEnum {
				v += ".value"
			}
			b.WriteString("        '" + field.Name + "': " + v + ",\n")
		}
		b.WriteString("      };\n")
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		en := ShortName(e.name)
		pairs := enumPairs(e.def)
		b.WriteString("enum " + en + " {\n")
		for _, p := range pairs {
			b.WriteString("  " + p.name + ",\n")
		}
		b.WriteString("}\n")
		b.WriteString("extension " + en + "Value on " + en + " {\n")
		b.WriteString("  int get value => switch (this) {\n")
		for _, p := range pairs {
			b.WriteString("        " + en + "." + p.name + " => " + p.value + ",\n")
		}
		b.WriteString("      };\n")
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

// ToKotlin returns Kotlin source: kotlinx.serialization data classes,
// mirroring ScribeSchema.ToKotlin. plan must be a *ModelDef or *UnionDef.
func ToKotlin(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToKotlin", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToKotlin — describes the JSON projection, not the wire bytes. DO NOT EDIT.\n")
	b.WriteString("import kotlinx.serialization.Serializable\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString("// " + ShortName(u.Name) + " is a union of: " + strings.Join(names, ", ") + ". On the wire it is discriminated by tag; there is no single Kotlin type.\n")
			b.WriteString("typealias " + ShortName(u.Name) + " = Any\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("@Serializable\n")
		b.WriteString("data class " + ShortName(m.Name) + "(\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			optional := langOptional(&field)
			ft := langType("kotlin", &field.TypeOptions)
			suffix := ""
			if optional {
				suffix = "? = null"
			} else if field.Type == TypeArray {
				suffix = " = emptyList()"
			}
			b.WriteString("    val " + field.Name + ": " + ft + suffix + ",\n")
		}
		b.WriteString(")\n\n")
	}
	for _, e := range enums {
		b.WriteString("@Serializable\n")
		b.WriteString("enum class " + ShortName(e.name) + "(val value: Int) {\n")
		for _, p := range enumPairs(e.def) {
			b.WriteString("    " + p.name + "(" + p.value + "),\n")
		}
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

// CSharp/Proto schema generators (mirrors ScribeSchema.ToCSharp/ToProto in
// .NET): annotated model classes carrying the wire attributes, and a proto3
// schema describing the field layout.

func csharpPrimitive(typeName, enumName string) string {
	if enumName != "" {
		return enumName
	}
	switch typeName {
	case TypeBool:
		return "bool"
	case TypeByte, "uint8":
		return "byte"
	case TypeSByte, "int8":
		return "sbyte"
	case TypeInt16:
		return "short"
	case TypeUInt16:
		return "ushort"
	case TypeInt32:
		return "int"
	case TypeUInt32:
		return "uint"
	case TypeInt64:
		return "long"
	case TypeUInt64:
		return "ulong"
	case TypeFloat16:
		return "Half"
	case TypeFloat32:
		return "float"
	case TypeFloat64:
		return "double"
	case TypeDecimal:
		return "decimal"
	case TypeChar:
		return "char"
	case TypeGuid:
		return "Guid"
	case TypeDateTime:
		return "DateTime"
	case TypeDateTimeOffset:
		return "DateTimeOffset"
	case TypeTimeSpan:
		return "TimeSpan"
	}
	return "int"
}

func csharpType(t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		return "string"
	case TypeBytes:
		return "byte[]"
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		el := csharpType(element)
		if t.Collection == "list" {
			return "List<" + el + ">"
		}
		return el + "[]"
	case TypeModel:
		if t.Model != nil {
			return ShortName(t.Model.Name)
		}
		return csharpPrimitive(TypeInt32, "")
	case TypeUnion:
		if t.Union != nil {
			return ShortName(t.Union.Name)
		}
		return csharpPrimitive(TypeInt32, "")
	case TypeEnum:
		if t.Enum != nil && t.Enum.Name != "" {
			return ShortName(t.Enum.Name)
		}
		underlying := TypeInt32
		if t.Enum != nil && t.Enum.Underlying != "" {
			underlying = t.Enum.Underlying
		}
		return csharpPrimitive(underlying, "")
	case TypeCustom:
		return csharpPrimitive(TypeInt32, "")
	default:
		return csharpPrimitive(t.Type, "")
	}
}

func csharpFormatName(f IntFormat) string {
	switch f {
	case FormatUInt24:
		return "UInt24"
	case FormatInt24:
		return "Int24"
	case FormatUInt48:
		return "UInt48"
	case FormatInt48:
		return "Int48"
	case FormatVarUInt32:
		return "VarUInt32"
	case FormatVarInt32:
		return "VarInt32"
	case FormatSevenBit:
		return "SevenBit"
	}
	return ""
}

func csharpPrefixName(p LengthPrefix) string {
	switch p {
	case PrefixNone:
		return "None"
	case PrefixU8:
		return "U8"
	case PrefixU16:
		return "U16"
	case PrefixU32:
		return "U32"
	case PrefixVarUInt32:
		return "VarUInt32"
	}
	return ""
}

func csharpTextEncodingName(e TextEncoding) string {
	switch e {
	case EncASCII:
		return "Ascii"
	case EncLatin1:
		return "Latin1"
	case EncUTF16:
		return "Utf16"
	}
	return ""
}

func csharpFieldAttr(f *FieldDef) string {
	parts := []string{fmt.Sprintf("%d", f.Order)}
	if f.BitWidth > 0 {
		if f.BitOffset != 0 {
			parts = append(parts, fmt.Sprintf("BitOffset = %d", f.BitOffset))
		}
		parts = append(parts, fmt.Sprintf("BitWidth = %d", f.BitWidth))
	}
	if f.When != "" {
		if strings.Contains(f.When, "==") || strings.Contains(f.When, "!=") {
			escaped := strings.ReplaceAll(strings.ReplaceAll(f.When, "\\", "\\\\"), "\"", "\\\"")
			parts = append(parts, "When = \""+escaped+"\"")
		} else {
			parts = append(parts, "When = nameof("+f.When+")")
		}
	}
	if f.CountFrom != "" {
		parts = append(parts, "CountFrom = nameof("+f.CountFrom+")")
	}
	if f.Optional {
		parts = append(parts, "Optional = true")
	}
	if f.PadAfter > 0 {
		parts = append(parts, fmt.Sprintf("PadAfter = %d", f.PadAfter))
	}
	if f.FixedLength > 0 {
		parts = append(parts, fmt.Sprintf("FixedLength = %d", f.FixedLength))
	}
	// Format/LengthPrefix/TextEncoding: only when explicitly set on the field
	// (the resolved framing default is never stamped).
	if name := csharpFormatName(f.Format); name != "" {
		parts = append(parts, "Format = ScribeFormat."+name)
	}
	if name := csharpPrefixName(f.LengthPrefix); name != "" {
		parts = append(parts, "LengthPrefix = ScribeLengthPrefix."+name)
	}
	if name := csharpTextEncodingName(f.TextEncoding); name != "" {
		parts = append(parts, "TextEncoding = ScribeTextEncoding."+name)
	}
	return "[ScribeField(" + strings.Join(parts, ", ") + ")]"
}

// ToCSharp returns C# annotated model classes mirroring ScribeSchema.ToCSharp.
// plan must be a *ModelDef or *UnionDef.
func ToCSharp(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToCSharp", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToCSharp — annotated model classes mirroring the StreamScribe wire layout. DO NOT EDIT.\n")
	b.WriteString("using System;\nusing System.Collections.Generic;\nusing StreamScribe.Serialization;\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString("// " + ShortName(u.Name) + " is a union of: " + strings.Join(names, ", ") + ". On the wire it is discriminated by tag; there is no single C# class.\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("[ScribeSerializable]\n")
		b.WriteString("public sealed partial class " + ShortName(m.Name) + "\n{\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			init := ""
			switch field.Type {
			case TypeString:
				init = " = \"\";"
			case TypeBytes:
				init = " = [];"
			case TypeModel:
				init = " = new();"
			case TypeArray:
				if field.Collection == "list" {
					init = " = new();"
				} else {
					init = " = [];"
				}
			}
			b.WriteString("    " + csharpFieldAttr(&field) + " public " + csharpType(&field.TypeOptions) + " " + field.Name + " { get; set; }" + init + "\n")
		}
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		b.WriteString("public enum " + ShortName(e.name) + "\n{\n")
		for _, p := range enumPairs(e.def) {
			b.WriteString("    " + p.name + " = " + p.value + ",\n")
		}
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

func protoPrimitive(typeName, enumName string) string {
	if enumName != "" {
		return enumName
	}
	switch typeName {
	case TypeBool:
		return "bool"
	case TypeSByte, "int8", TypeInt16, TypeInt32:
		return "int32"
	case TypeByte, "uint8", TypeUInt16, TypeUInt32, TypeChar:
		return "uint32"
	case TypeInt64:
		return "int64"
	case TypeUInt64:
		return "uint64"
	case TypeFloat16, TypeFloat32:
		return "float"
	case TypeFloat64:
		return "double"
	}
	return "string"
}

func protoType(t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		return "string"
	case TypeBytes:
		return "bytes"
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		return protoType(element)
	case TypeModel:
		if t.Model != nil {
			return ShortName(t.Model.Name)
		}
		return protoPrimitive(TypeInt32, "")
	case TypeUnion:
		if t.Union != nil {
			return ShortName(t.Union.Name)
		}
		return protoPrimitive(TypeInt32, "")
	case TypeEnum:
		if t.Enum != nil && t.Enum.Name != "" {
			return ShortName(t.Enum.Name)
		}
		underlying := TypeInt32
		if t.Enum != nil && t.Enum.Underlying != "" {
			underlying = t.Enum.Underlying
		}
		return protoPrimitive(underlying, "")
	case TypeCustom:
		return protoPrimitive(TypeInt32, "")
	default:
		return protoPrimitive(t.Type, "")
	}
}

func protoWhenName(when string) string {
	end := len(when)
	for i, r := range when {
		if r == ' ' || r == '=' || r == '!' || r == '\t' {
			end = i
			break
		}
	}
	return when[:end]
}

// ToProto returns a proto3 schema mirroring ScribeSchema.ToProto.
// plan must be a *ModelDef or *UnionDef.
func ToProto(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToProto", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("syntax = \"proto3\";\n\n")
	b.WriteString("// Code generated by ScribeSchema.ToProto — describes the field layout, not the StreamScribe wire bytes (which are not protobuf encoding). DO NOT EDIT.\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			unionName := ShortName(u.Name)
			tags := sortedCasesList(u)
			for _, tag := range tags {
				caseName := ShortName(u.Cases[tag].Name)
				b.WriteString("message " + unionName + "_" + caseName + " {\n")
				b.WriteString("  " + caseName + " " + caseName + " = 1;\n")
				b.WriteString("}\n\n")
			}
			b.WriteString("message " + unionName + " {\n")
			b.WriteString("  oneof value {\n")
			for i, tag := range tags {
				caseName := ShortName(u.Cases[tag].Name)
				b.WriteString(fmt.Sprintf("    %s_%s %s = %d;\n", unionName, caseName, caseName, i+1))
			}
			b.WriteString("  }\n}\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("message " + ShortName(m.Name) + " {\n")
		for i, f := range sortFields(m.Fields) {
			field := f
			repeated := field.Type == TypeArray
			optional := (field.Optional || field.When != "") && field.Type != TypeArray && field.Type != TypeModel && field.Type != TypeUnion
			line := "  "
			if repeated {
				line += "repeated "
			} else if optional {
				line += "optional "
			}
			line += protoType(&field.TypeOptions) + " " + field.Name + " = " + fmt.Sprintf("%d", i+1) + ";"
			if field.When != "" {
				line += " // present when " + protoWhenName(field.When)
			} else if field.BitWidth > 0 {
				line += fmt.Sprintf(" // bit field at offset %d, width %d (packed on the StreamScribe wire)", field.BitOffset, field.BitWidth)
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		en := ShortName(e.name)
		pairs := enumPairs(e.def)
		b.WriteString("enum " + en + " {\n")
		hasZero := false
		for _, p := range pairs {
			if p.value == "0" {
				hasZero = true
			}
		}
		if !hasZero {
			b.WriteString("  " + en + "_UNSPECIFIED = 0;\n")
		}
		for _, p := range pairs {
			b.WriteString("  " + p.name + " = " + p.value + ";\n")
		}
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

// ToGoModel returns Go structs with scribe tags mirroring the wire layout,
// mirroring ScribeSchema.ToGoModel. plan must be a *ModelDef or *UnionDef.
func ToGoModel(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToGoModel", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToGoModel — StreamScribe structs with scribe tags mirroring the wire layout. DO NOT EDIT.\n")
	b.WriteString("package schema\n\n")
	for _, entry := range ordered {
		if u, ok := entry.(*UnionDef); ok {
			names := make([]string, 0, len(u.Cases))
			for _, tag := range sortedCasesList(u) {
				names = append(names, ShortName(u.Cases[tag].Name))
			}
			b.WriteString("// " + ShortName(u.Name) + " is a union of: " + strings.Join(names, ", ") + ". On the wire it is discriminated by tag; there is no single Go struct (register the case structs with the streamscribe package's union registry).\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("type " + ShortName(m.Name) + " struct {\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			optional := langOptional(&field)
			ft := langType("go", &field.TypeOptions)
			if optional {
				ft = "*" + ft
			}
			b.WriteString("\t" + field.Name + " " + ft + " `scribe:\"" + goModelTag(&field) + "\"`\n")
		}
		b.WriteString("}\n\n")
	}
	for _, e := range enums {
		en := ShortName(e.name)
		b.WriteString("type " + en + " " + langPrimitive("go", e.def.Underlying, "") + "\n")
		b.WriteString("const (\n")
		for _, p := range enumPairs(e.def) {
			b.WriteString("\t" + en + p.name + " " + en + " = " + p.value + "\n")
		}
		b.WriteString(")\n\n")
	}
	return b.String(), nil
}

func goModelTag(f *FieldDef) string {
	tokens := []string{fmt.Sprintf("%d", f.Order)}
	if f.BitWidth > 0 {
		if f.BitOffset != 0 {
			tokens = append(tokens, fmt.Sprintf("bitoffset=%d", f.BitOffset))
		}
		tokens = append(tokens, fmt.Sprintf("bitwidth=%d", f.BitWidth))
	}
	if f.When != "" {
		tokens = append(tokens, "when="+f.When)
	}
	if f.CountFrom != "" {
		tokens = append(tokens, "countfrom="+f.CountFrom)
	}
	if f.Optional {
		tokens = append(tokens, "optional")
	}
	if f.PadAfter > 0 {
		tokens = append(tokens, fmt.Sprintf("pad=%d", f.PadAfter))
	}
	if f.FixedLength > 0 {
		tokens = append(tokens, fmt.Sprintf("fixed=%d", f.FixedLength))
	}
	if f.Format != "" && f.Format != FormatDefault {
		tokens = append(tokens, "format="+strings.ToLower(string(f.Format)))
	}
	if f.LengthPrefix != "" {
		tokens = append(tokens, "prefix="+strings.ToLower(string(f.LengthPrefix)))
	}
	if f.TextEncoding != "" && f.TextEncoding != EncUTF8 {
		tokens = append(tokens, "encoding="+strings.ToLower(string(f.TextEncoding)))
	}
	if f.Endian == EndianBig {
		tokens = append(tokens, "endian=big")
	}
	if f.ConverterName != "" {
		tokens = append(tokens, "converter="+f.ConverterName)
	}
	if f.Type == TypeUnion && f.Union != nil {
		tokens = append(tokens, "union="+ShortName(f.Union.Name))
	}
	if f.Type == TypeArray && f.Collection == "list" {
		tokens = append(tokens, "collection=list")
	}
	if f.Type == TypeChar {
		tokens = append(tokens, "kind=char")
	}
	return strings.Join(tokens, ",")
}

// ---------------------------------------------------------------------------
// TypeScript defineModel and Python @scribe_model definitions
// (ScribeSchema.ToTypeScriptModel / ToPythonModel mirrors).

func tsModelEnumLiteral(def *EnumDef) string {
	parts := []string{}
	if def.Name != "" {
		parts = append(parts, "name: '"+ShortName(def.Name)+"'")
	}
	parts = append(parts, "underlying: '"+def.Underlying+"'")
	entries := []string{}
	for _, p := range enumPairs(def) {
		entries = append(entries, p.name+": "+p.value)
	}
	parts = append(parts, "values: { "+strings.Join(entries, ", ")+" }")
	return "{ " + strings.Join(parts, ", ") + " }"
}

func tsModelElementOptions(t *TypeOptions) string {
	if t == nil {
		return "{ type: 'int32' }"
	}
	switch t.Type {
	case TypeEnum:
		if t.Enum != nil {
			return "{ type: 'enum', enumType: " + tsModelEnumLiteral(t.Enum) + " }"
		}
		return "{ type: 'enum', enumType: { underlying: 'int32' } }"
	case TypeModel:
		if t.Model != nil {
			return "{ type: 'model', model: " + ShortName(t.Model.Name) + " }"
		}
		return "{ type: 'model' }"
	case TypeUnion:
		if t.Union != nil {
			return "{ type: 'union', union: " + ShortName(t.Union.Name) + " }"
		}
		return "{ type: 'union' }"
	case TypeArray:
		return "{ type: 'array', element: " + tsModelElementOptions(t.Element) + " }"
	default:
		return "{ type: '" + t.Type + "' }"
	}
}

func tsModelFieldParts(f *FieldDef) []string {
	parts := []string{"name: '" + f.Name + "'", fmt.Sprintf("order: %d", f.Order)}
	switch f.Type {
	case TypeArray:
		parts = append(parts, "type: 'array'")
		parts = append(parts, "element: "+tsModelElementOptions(f.Element))
		if f.Collection == "list" {
			parts = append(parts, "collection: 'list'")
		}
	case TypeModel:
		parts = append(parts, "type: 'model'")
		if f.Model != nil {
			parts = append(parts, "model: "+ShortName(f.Model.Name))
		}
	case TypeUnion:
		parts = append(parts, "type: 'union'")
		if f.Union != nil {
			parts = append(parts, "union: "+ShortName(f.Union.Name))
		}
	case TypeEnum:
		parts = append(parts, "type: 'enum'")
		if f.Enum != nil {
			parts = append(parts, "enumType: "+tsModelEnumLiteral(f.Enum))
		}
	default:
		parts = append(parts, "type: '"+f.Type+"'")
	}
	if f.Endian == EndianBig {
		parts = append(parts, "endian: 'big'")
	}
	if f.Format != "" && f.Format != FormatDefault {
		parts = append(parts, "format: '"+string(f.Format)+"'")
	}
	if f.LengthPrefix != "" {
		parts = append(parts, "lengthPrefix: '"+string(f.LengthPrefix)+"'")
	}
	if f.TextEncoding != "" && f.TextEncoding != EncUTF8 {
		parts = append(parts, "textEncoding: '"+string(f.TextEncoding)+"'")
	}
	if f.FixedLength > 0 {
		parts = append(parts, fmt.Sprintf("fixedLength: %d", f.FixedLength))
	}
	if f.ConverterName != "" {
		parts = append(parts, "converterName: '"+f.ConverterName+"'")
	}
	if f.BitWidth > 0 {
		if f.BitOffset != 0 {
			parts = append(parts, fmt.Sprintf("bitOffset: %d", f.BitOffset))
		}
		parts = append(parts, fmt.Sprintf("bitWidth: %d", f.BitWidth))
	}
	if f.CountFrom != "" {
		parts = append(parts, "countFrom: '"+f.CountFrom+"'")
	}
	if f.When != "" {
		w := strings.ReplaceAll(f.When, "\\", "\\\\")
		w = strings.ReplaceAll(w, "'", "\\'")
		parts = append(parts, "when: '"+w+"'")
	}
	if f.Optional {
		parts = append(parts, "optional: true")
	}
	if f.PadAfter > 0 {
		parts = append(parts, fmt.Sprintf("padAfter: %d", f.PadAfter))
	}
	return parts
}

// ToTypeScriptModel renders TypeScript defineModel definitions mirroring the
// wire layout (mirrors ScribeSchema.ToTypeScriptModel).
func ToTypeScriptModel(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToTypeScriptModel", plan)
	}
	ordered := collectOrdered(plan)
	var b strings.Builder
	b.WriteString("// Code generated by ScribeSchema.ToTypeScriptModel — StreamScribe defineModel definitions mirroring the wire layout. DO NOT EDIT.\n")
	b.WriteString("import { defineModel } from '@mar3ksoftware/streamscribe';\n\n")
	// Nested models first: field options reference the nested consts.
	for i := len(ordered) - 1; i >= 0; i-- {
		entry := ordered[i]
		if u, ok := entry.(*UnionDef); ok {
			parts := []string{}
			for _, tag := range sortedCasesList(u) {
				parts = append(parts, fmt.Sprintf("%d: %s", tag, ShortName(u.Cases[tag].Name)))
			}
			b.WriteString("export const " + ShortName(u.Name) + " = {\n  name: '" + ShortName(u.Name) + "',\n  cases: { " + strings.Join(parts, ", ") + " },\n};\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("export const " + ShortName(m.Name) + " = defineModel({\n  name: '" + ShortName(m.Name) + "',\n  fields: [\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			b.WriteString("    { " + strings.Join(tsModelFieldParts(&field), ", ") + " },\n")
		}
		b.WriteString("  ],\n});\n\n")
	}
	return b.String(), nil
}

var pyModelDefaultWire = map[string]bool{
	"bool": true, "string": true, "bytes": true, "int32": true,
	"float64": true, "decimal": true, "guid": true, "datetime": true,
}

func pyModelAnnotation(t *TypeOptions) string {
	if t == nil {
		return "int"
	}
	switch t.Type {
	case TypeString, TypeChar:
		return "str"
	case TypeBytes:
		return "bytes"
	case TypeBool:
		return "bool"
	case TypeArray:
		return "list[" + pyModelAnnotation(t.Element) + "]"
	case TypeModel:
		if t.Model != nil {
			return ShortName(t.Model.Name)
		}
		return "object"
	case TypeUnion:
		if t.Union != nil {
			return ShortName(t.Union.Name)
		}
		return "object"
	case TypeEnum:
		if t.Enum != nil && t.Enum.Name != "" {
			return ShortName(t.Enum.Name)
		}
		return "int"
	case TypeGuid:
		return "UUID"
	case TypeDecimal:
		return "Decimal"
	case TypeDateTime, TypeDateTimeOffset:
		return "datetime"
	case TypeFloat16, TypeFloat32, TypeFloat64:
		return "float"
	case TypeCustom:
		return "object"
	default:
		return "int"
	}
}

func pyModelTypeOverride(t *TypeOptions) string {
	if t == nil || pyModelDefaultWire[t.Type] {
		return ""
	}
	switch t.Type {
	case TypeModel, TypeUnion, TypeEnum, TypeArray:
		return ""
	}
	return t.Type
}

func pyModelFieldOptions(f *FieldDef) []string {
	options := []string{fmt.Sprintf("order = %d", f.Order)}
	if f.Type == TypeArray {
		el := f.Element
		if el != nil && el.Type != TypeModel && el.Type != TypeUnion && el.Type != TypeEnum && el.Type != TypeArray {
			if ov := pyModelTypeOverride(el); ov != "" {
				options = append(options, "element_metadata = {\"type\": \""+ov+"\"}")
			}
		}
		if f.Collection == "list" {
			options = append(options, "collection = \"list\"")
		}
	} else if f.Type == TypeUnion {
		options = append(options, "type = \"union\"")
		if f.Union != nil {
			options = append(options, "union = "+ShortName(f.Union.Name))
		}
	} else if f.Type == TypeCustom {
		options = append(options, "type = \"custom\"")
	} else if f.Type != TypeModel && f.Type != TypeEnum {
		if ov := pyModelTypeOverride(&f.TypeOptions); ov != "" {
			options = append(options, "type = \""+ov+"\"")
		}
	}
	if f.Endian == EndianBig {
		options = append(options, "endian = \"big\"")
	}
	if f.Format != "" && f.Format != FormatDefault {
		options = append(options, "format = \""+string(f.Format)+"\"")
	}
	if f.LengthPrefix != "" {
		options = append(options, "length_prefix = \""+string(f.LengthPrefix)+"\"")
	}
	if f.TextEncoding != "" && f.TextEncoding != EncUTF8 {
		options = append(options, "text_encoding = \""+string(f.TextEncoding)+"\"")
	}
	if f.FixedLength > 0 {
		options = append(options, fmt.Sprintf("fixed_length = %d", f.FixedLength))
	}
	if f.BitWidth > 0 {
		if f.BitOffset != 0 {
			options = append(options, fmt.Sprintf("bit_offset = %d", f.BitOffset))
		}
		options = append(options, fmt.Sprintf("bit_width = %d", f.BitWidth))
	}
	if f.CountFrom != "" {
		options = append(options, "count_from = \""+f.CountFrom+"\"")
	}
	if f.When != "" {
		w := strings.ReplaceAll(f.When, "\\", "\\\\")
		w = strings.ReplaceAll(w, "\"", "\\\"")
		options = append(options, "when = \""+w+"\"")
	}
	if f.Optional {
		options = append(options, "optional = True")
	}
	if f.PadAfter > 0 {
		options = append(options, fmt.Sprintf("pad_after = %d", f.PadAfter))
	}
	if f.ConverterName != "" {
		options = append(options, "converter_name = \""+f.ConverterName+"\"")
	}
	return options
}

// ToPythonModel renders Python @scribe_model dataclasses mirroring the wire
// layout (mirrors ScribeSchema.ToPythonModel).
func ToPythonModel(plan Plan) (string, error) {
	if planName(plan) == "" {
		return "", schemaLangsError("ToPythonModel", plan)
	}
	ordered := collectOrdered(plan)
	enums := collectEnums(ordered)
	hasType := func(want string) bool {
		for _, entry := range ordered {
			m, ok := entry.(*ModelDef)
			if !ok {
				continue
			}
			for _, f := range m.Fields {
				if f.Type == want {
					return true
				}
				if f.Element != nil && f.Element.Type == want {
					return true
				}
			}
		}
		return false
	}
	needsOptional := false
	needsUnion := false
	for _, entry := range ordered {
		if _, ok := entry.(*UnionDef); ok {
			needsUnion = true
			continue
		}
		m := entry.(*ModelDef)
		for _, f := range m.Fields {
			if f.Optional || f.When != "" {
				needsOptional = true
			}
		}
	}
	var b strings.Builder
	b.WriteString("# Generated by ScribeSchema.ToPythonModel — StreamScribe @scribe_model dataclasses mirroring the wire layout. DO NOT EDIT.\n")
	b.WriteString("from __future__ import annotations\n")
	b.WriteString("from dataclasses import dataclass\n")
	if hasType(TypeDecimal) {
		b.WriteString("from decimal import Decimal\n")
	}
	if hasType(TypeDateTime) || hasType(TypeDateTimeOffset) {
		b.WriteString("from datetime import datetime\n")
	}
	if len(enums) > 0 {
		b.WriteString("from enum import IntEnum\n")
	}
	if needsOptional {
		b.WriteString("from typing import Optional\n")
	}
	if hasType(TypeGuid) {
		b.WriteString("from uuid import UUID\n")
	}
	if needsUnion {
		b.WriteString("from streamscribe import define_union, scribe_field, scribe_model\n\n")
	} else {
		b.WriteString("from streamscribe import scribe_field, scribe_model\n\n")
	}
	for _, e := range enums {
		b.WriteString("class " + ShortName(e.name) + "(IntEnum):\n")
		pairs := enumPairs(e.def)
		if len(pairs) == 0 {
			b.WriteString("    pass\n")
		}
		for _, p := range pairs {
			b.WriteString("    " + p.name + " = " + p.value + "\n")
		}
		b.WriteString("\n")
	}
	// Nested models first: @scribe_model resolves annotations at decoration
	// time. Unions are emitted at their reversed-order position.
	for i := len(ordered) - 1; i >= 0; i-- {
		entry := ordered[i]
		if u, ok := entry.(*UnionDef); ok {
			parts := []string{}
			for _, tag := range sortedCasesList(u) {
				parts = append(parts, fmt.Sprintf("%d: %s", tag, ShortName(u.Cases[tag].Name)))
			}
			b.WriteString(ShortName(u.Name) + " = define_union(\"" + ShortName(u.Name) + "\", {" + strings.Join(parts, ", ") + "})\n\n")
			continue
		}
		m := entry.(*ModelDef)
		b.WriteString("@scribe_model\n@dataclass\n")
		b.WriteString("class " + ShortName(m.Name) + ":\n")
		for _, f := range sortFields(m.Fields) {
			field := f
			ft := pyModelAnnotation(&field.TypeOptions)
			if langOptional(&field) {
				ft = "Optional[" + ft + "]"
			}
			b.WriteString("    " + field.Name + ": " + ft + " = scribe_field(" + strings.Join(pyModelFieldOptions(&field), ", ") + ")\n")
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
