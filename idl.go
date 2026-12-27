// Schema IDL parser (mirrors ScribeIdl.Parse in .NET): a small text
// grammar —
//
//	enum Name : underlying { A = 1, B = 2 }
//	model Name { order: type name (options); ... }
//	union Name { tag: CaseModel; ... }
//
// Semicolons are optional and '#' starts a line comment. Field types are
// the scalar names (bool, byte, ..., float, double, half, char, string,
// bytes, guid, datetime, timespan, datetimeoffset, decimal; int32-style
// aliases accepted), a declared enum/model/union name, T[] for arrays or
// list<T> for lists ('bytes' may not be a collection element). Options
// mirror FieldDef: format, endian (little|big), prefix, encoding,
// fixedLength, countFrom, when (quoted), optional, padAfter, bitOffset,
// bitWidth. All failures are *ScribeError with the line number; the
// resulting definitions feed SerializeModel/DeserializeModel and every
// schema exporter in schema.go/schema_langs.go.
package streamscribe

import (
	"fmt"
	"strconv"
	"strings"
)

// ScribeIdlDocument is a parsed IDL document: model, enum and union definitions
// in source order per kind.
type ScribeIdlDocument struct {
	// Models are the declared model definitions.
	Models []*ModelDef
	// Enums are the declared enum definitions.
	Enums []*EnumDef
	// Unions are the declared union definitions (cases reference Models).
	Unions []*UnionDef
}

var idlScalars = map[string]string{
	"bool": TypeBool, "byte": TypeByte, "sbyte": TypeSByte,
	"short": TypeInt16, "int16": TypeInt16, "ushort": TypeUInt16, "uint16": TypeUInt16,
	"int": TypeInt32, "int32": TypeInt32, "uint": TypeUInt32, "uint32": TypeUInt32,
	"long": TypeInt64, "int64": TypeInt64, "ulong": TypeUInt64, "uint64": TypeUInt64,
	"float": TypeFloat32, "double": TypeFloat64, "half": TypeFloat16,
	"char": TypeChar, "string": TypeString, "guid": TypeGuid,
	"datetime": TypeDateTime, "timespan": TypeTimeSpan, "datetimeoffset": TypeDateTimeOffset,
	"decimal": TypeDecimal,
}

var idlIntegral = map[string]bool{
	"byte": true, "sbyte": true, "short": true, "int16": true, "ushort": true, "uint16": true,
	"int": true, "int32": true, "uint": true, "uint32": true, "long": true, "int64": true, "ulong": true, "uint64": true,
}

type idlTokenKind int

const (
	idlTokIdent idlTokenKind = iota
	idlTokNumber
	idlTokString
	idlTokPunct
	idlTokEOF
)

type idlToken struct {
	kind idlTokenKind
	text string
	line int
}

func idlFail(line int, format string, args ...any) error {
	return formatErrorf("IDL line %d: %s", line, fmt.Sprintf(format, args...))
}

func tokenizeIDL(text string) ([]idlToken, error) {
	var tokens []idlToken
	line := 1
	i := 0
	for i < len(text) {
		ch := text[i]
		switch {
		case ch == '\n':
			line++
			i++
		case ch == ' ' || ch == '\t' || ch == '\r':
			i++
		case ch == '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case ch == '"':
			startLine := line
			i++
			var value strings.Builder
			closed := false
			for i < len(text) {
				c := text[i]
				if c == '"' {
					closed = true
					i++
					break
				}
				if c == '\n' {
					line++
				}
				if c == '\\' && i+1 < len(text) {
					next := text[i+1]
					switch next {
					case 'n':
						value.WriteByte('\n')
					case 't':
						value.WriteByte('\t')
					default:
						value.WriteByte(next)
					}
					i += 2
					continue
				}
				value.WriteByte(c)
				i++
			}
			if !closed {
				return nil, idlFail(startLine, "unterminated string literal.")
			}
			tokens = append(tokens, idlToken{kind: idlTokString, text: value.String(), line: startLine})
		case isIDLIdentStart(ch):
			start := i
			for i < len(text) && isIDLIdentPart(text[i]) {
				i++
			}
			tokens = append(tokens, idlToken{kind: idlTokIdent, text: text[start:i], line: line})
		case ch >= '0' && ch <= '9':
			start := i
			for i < len(text) && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			tokens = append(tokens, idlToken{kind: idlTokNumber, text: text[start:i], line: line})
		default:
			tokens = append(tokens, idlToken{kind: idlTokPunct, text: string(ch), line: line})
			i++
		}
	}
	tokens = append(tokens, idlToken{kind: idlTokEOF, text: "", line: line})
	return tokens, nil
}

func isIDLIdentStart(ch byte) bool {
	return ch == '_' || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')
}

func isIDLIdentPart(ch byte) bool {
	return isIDLIdentStart(ch) || (ch >= '0' && ch <= '9')
}

type rawIdlField struct {
	order    int
	typeText string
	isList   bool
	isArray  bool
	name     string
	options  map[string]string
	line     int
}

type rawIdlModel struct {
	name   string
	fields []rawIdlField
	line   int
}

type rawIdlEnumMember struct {
	name  string
	value int
	line  int
}

type rawIdlEnum struct {
	name       string
	underlying string
	members    []rawIdlEnumMember
	line       int
}

type rawIdlUnionCase struct {
	tag      int
	typeName string
	line     int
}

type rawIdlUnion struct {
	name  string
	cases []rawIdlUnionCase
	line  int
}

type idlParser struct {
	tokens []idlToken
	pos    int
}

func (p *idlParser) peek() idlToken { return p.tokens[p.pos] }

func (p *idlParser) next() idlToken {
	tok := p.tokens[p.pos]
	p.pos++
	return tok
}

func (p *idlParser) describe(tok idlToken) string {
	if tok.kind == idlTokEOF {
		return "end of input"
	}
	return "'" + tok.text + "'"
}

func (p *idlParser) expectPunct(s string) (idlToken, error) {
	tok := p.next()
	if tok.kind != idlTokPunct || tok.text != s {
		return tok, idlFail(tok.line, "expected '%s' but found %s.", s, p.describe(tok))
	}
	return tok, nil
}

func (p *idlParser) expectIdent(what string) (idlToken, error) {
	tok := p.next()
	if tok.kind != idlTokIdent {
		return tok, idlFail(tok.line, "expected %s but found %s.", what, p.describe(tok))
	}
	return tok, nil
}

func (p *idlParser) expectNumber(what string) (idlToken, error) {
	tok := p.next()
	if tok.kind != idlTokNumber {
		return tok, idlFail(tok.line, "expected %s but found %s.", what, p.describe(tok))
	}
	return tok, nil
}

func (p *idlParser) skipSep() {
	for p.peek().kind == idlTokPunct && (p.peek().text == ";" || p.peek().text == ",") {
		p.pos++
	}
}

func (p *idlParser) atPunct(s string) bool {
	tok := p.peek()
	return tok.kind == idlTokPunct && tok.text == s
}

// ParseIDL parses IDL text into model/enum/union definitions usable with
// SerializeModel/DeserializeModel and every schema exporter.
func ParseIDL(text string) (*ScribeIdlDocument, error) {
	tokens, err := tokenizeIDL(text)
	if err != nil {
		return nil, err
	}
	p := &idlParser{tokens: tokens}
	var rawModels []rawIdlModel
	var rawEnums []rawIdlEnum
	var rawUnions []rawIdlUnion
	for p.peek().kind != idlTokEOF {
		keyword, err := p.expectIdent("a declaration ('enum', 'model' or 'union')")
		if err != nil {
			return nil, err
		}
		switch keyword.text {
		case "enum":
			raw, err := p.parseEnum(keyword)
			if err != nil {
				return nil, err
			}
			rawEnums = append(rawEnums, raw)
		case "model":
			raw, err := p.parseModel(keyword)
			if err != nil {
				return nil, err
			}
			rawModels = append(rawModels, raw)
		case "union":
			raw, err := p.parseUnion(keyword)
			if err != nil {
				return nil, err
			}
			rawUnions = append(rawUnions, raw)
		default:
			return nil, idlFail(keyword.line, "expected 'enum', 'model' or 'union' but found '%s'.", keyword.text)
		}
	}
	return resolveIDL(rawModels, rawEnums, rawUnions)
}

func (p *idlParser) parseEnum(keyword idlToken) (rawIdlEnum, error) {
	nameTok, err := p.expectIdent("an enum name")
	if err != nil {
		return rawIdlEnum{}, err
	}
	if _, err := p.expectPunct(":"); err != nil {
		return rawIdlEnum{}, err
	}
	underlyingTok, err := p.expectIdent("an enum underlying type")
	if err != nil {
		return rawIdlEnum{}, err
	}
	if _, err := p.expectPunct("{"); err != nil {
		return rawIdlEnum{}, err
	}
	raw := rawIdlEnum{name: nameTok.text, underlying: underlyingTok.text, line: keyword.line}
	for !p.atPunct("}") {
		if p.peek().kind == idlTokEOF {
			return rawIdlEnum{}, idlFail(p.peek().line, "enum '%s' is missing its closing '}'.", nameTok.text)
		}
		memberTok, err := p.expectIdent("an enum member name")
		if err != nil {
			return rawIdlEnum{}, err
		}
		if _, err := p.expectPunct("="); err != nil {
			return rawIdlEnum{}, err
		}
		negative := p.atPunct("-")
		if negative {
			p.pos++
		}
		valueTok, err := p.expectNumber("an enum member value")
		if err != nil {
			return rawIdlEnum{}, err
		}
		value, _ := strconv.Atoi(valueTok.text)
		if negative {
			value = -value
		}
		raw.members = append(raw.members, rawIdlEnumMember{name: memberTok.text, value: value, line: memberTok.line})
		p.skipSep()
	}
	if _, err := p.expectPunct("}"); err != nil {
		return rawIdlEnum{}, err
	}
	return raw, nil
}

func (p *idlParser) parseModel(keyword idlToken) (rawIdlModel, error) {
	nameTok, err := p.expectIdent("a model name")
	if err != nil {
		return rawIdlModel{}, err
	}
	if _, err := p.expectPunct("{"); err != nil {
		return rawIdlModel{}, err
	}
	raw := rawIdlModel{name: nameTok.text, line: keyword.line}
	for !p.atPunct("}") {
		if p.peek().kind == idlTokEOF {
			return rawIdlModel{}, idlFail(p.peek().line, "model '%s' is missing its closing '}'.", nameTok.text)
		}
		orderTok, err := p.expectNumber("a field order")
		if err != nil {
			return rawIdlModel{}, err
		}
		if _, err := p.expectPunct(":"); err != nil {
			return rawIdlModel{}, err
		}
		typeTok, err := p.expectIdent("a field type")
		if err != nil {
			return rawIdlModel{}, err
		}
		typeText := typeTok.text
		isList := false
		isArray := false
		if typeText == "list" && p.atPunct("<") {
			p.pos++
			innerTok, err := p.expectIdent("a list element type")
			if err != nil {
				return rawIdlModel{}, err
			}
			typeText = innerTok.text
			if _, err := p.expectPunct(">"); err != nil {
				return rawIdlModel{}, err
			}
			isList = true
		}
		if p.atPunct("[") {
			p.pos++
			if _, err := p.expectPunct("]"); err != nil {
				return rawIdlModel{}, err
			}
			isArray = true
		}
		fieldNameTok, err := p.expectIdent("a field name")
		if err != nil {
			return rawIdlModel{}, err
		}
		options := map[string]string{}
		if p.atPunct("(") {
			p.pos++
			for {
				optTok, err := p.expectIdent("an option name")
				if err != nil {
					return rawIdlModel{}, err
				}
				if p.atPunct("=") {
					p.pos++
					valueTok := p.next()
					if valueTok.kind != idlTokIdent && valueTok.kind != idlTokString && valueTok.kind != idlTokNumber {
						return rawIdlModel{}, idlFail(valueTok.line, "expected a value for option '%s'.", optTok.text)
					}
					options[optTok.text] = valueTok.text
				} else {
					options[optTok.text] = "true"
				}
				if p.atPunct(",") {
					p.pos++
					continue
				}
				break
			}
			if _, err := p.expectPunct(")"); err != nil {
				return rawIdlModel{}, err
			}
		}
		order, _ := strconv.Atoi(orderTok.text)
		raw.fields = append(raw.fields, rawIdlField{
			order: order, typeText: typeText, isList: isList, isArray: isArray,
			name: fieldNameTok.text, options: options, line: orderTok.line,
		})
		p.skipSep()
	}
	if _, err := p.expectPunct("}"); err != nil {
		return rawIdlModel{}, err
	}
	return raw, nil
}

func (p *idlParser) parseUnion(keyword idlToken) (rawIdlUnion, error) {
	nameTok, err := p.expectIdent("a union name")
	if err != nil {
		return rawIdlUnion{}, err
	}
	if _, err := p.expectPunct("{"); err != nil {
		return rawIdlUnion{}, err
	}
	raw := rawIdlUnion{name: nameTok.text, line: keyword.line}
	for !p.atPunct("}") {
		if p.peek().kind == idlTokEOF {
			return rawIdlUnion{}, idlFail(p.peek().line, "union '%s' is missing its closing '}'.", nameTok.text)
		}
		tagTok, err := p.expectNumber("a union tag")
		if err != nil {
			return rawIdlUnion{}, err
		}
		if _, err := p.expectPunct(":"); err != nil {
			return rawIdlUnion{}, err
		}
		caseTok, err := p.expectIdent("a union case model name")
		if err != nil {
			return rawIdlUnion{}, err
		}
		tag, _ := strconv.Atoi(tagTok.text)
		raw.cases = append(raw.cases, rawIdlUnionCase{tag: tag, typeName: caseTok.text, line: tagTok.line})
		p.skipSep()
	}
	if _, err := p.expectPunct("}"); err != nil {
		return rawIdlUnion{}, err
	}
	return raw, nil
}

func resolveIDL(rawModels []rawIdlModel, rawEnums []rawIdlEnum, rawUnions []rawIdlUnion) (*ScribeIdlDocument, error) {
	declared := map[string]int{}
	declare := func(name string, line int) error {
		if _, exists := declared[name]; exists {
			return idlFail(line, "duplicate declaration '%s'.", name)
		}
		declared[name] = line
		return nil
	}
	for _, e := range rawEnums {
		if err := declare(e.name, e.line); err != nil {
			return nil, err
		}
	}
	for _, m := range rawModels {
		if err := declare(m.name, m.line); err != nil {
			return nil, err
		}
	}
	for _, u := range rawUnions {
		if err := declare(u.name, u.line); err != nil {
			return nil, err
		}
	}

	doc := &ScribeIdlDocument{}
	enumByName := map[string]*EnumDef{}
	for _, raw := range rawEnums {
		if !idlIntegral[raw.underlying] {
			return nil, idlFail(raw.line, "enum '%s' underlying type '%s' is not an integral type.", raw.name, raw.underlying)
		}
		values := map[string]any{}
		seenValues := map[int]string{}
		for _, member := range raw.members {
			if _, exists := values[member.name]; exists {
				return nil, idlFail(member.line, "duplicate member '%s' in enum '%s'.", member.name, raw.name)
			}
			if prev, exists := seenValues[member.value]; exists {
				return nil, idlFail(member.line, "duplicate value %d in enum '%s' ('%s' and '%s').", member.value, raw.name, prev, member.name)
			}
			values[member.name] = member.value
			seenValues[member.value] = member.name
		}
		defn := &EnumDef{Name: raw.name, Underlying: idlScalars[raw.underlying], Values: values}
		doc.Enums = append(doc.Enums, defn)
		enumByName[raw.name] = defn
	}

	modelByName := map[string]*ModelDef{}
	for _, raw := range rawModels {
		defn := &ModelDef{Name: raw.name, Fields: []FieldDef{}}
		doc.Models = append(doc.Models, defn)
		modelByName[raw.name] = defn
	}
	unionByName := map[string]*UnionDef{}
	for _, raw := range rawUnions {
		defn := &UnionDef{Name: raw.name, Cases: map[uint32]*ModelDef{}}
		doc.Unions = append(doc.Unions, defn)
		unionByName[raw.name] = defn
	}

	resolveElement := func(typeText string, line int, asElement bool) (TypeOptions, error) {
		if typeText == "bytes" {
			if asElement {
				return TypeOptions{}, idlFail(line, "'bytes' cannot be a collection element type.")
			}
			return TypeOptions{Type: TypeBytes}, nil
		}
		if scalar, ok := idlScalars[typeText]; ok {
			return TypeOptions{Type: scalar}, nil
		}
		if enumDef, ok := enumByName[typeText]; ok {
			return TypeOptions{Type: TypeEnum, Enum: enumDef}, nil
		}
		if modelDef, ok := modelByName[typeText]; ok {
			return TypeOptions{Type: TypeModel, Model: modelDef}, nil
		}
		if unionDef, ok := unionByName[typeText]; ok {
			return TypeOptions{Type: TypeUnion, Union: unionDef}, nil
		}
		return TypeOptions{}, idlFail(line, "unknown type '%s'.", typeText)
	}

	intOption := func(value, optName string, line int) (int, error) {
		n, err := strconv.Atoi(value)
		if err != nil {
			return 0, idlFail(line, "option '%s' expects an integer but found '%s'.", optName, value)
		}
		return n, nil
	}

	formats := map[string]IntFormat{
		"default": FormatDefault, "uint24": FormatUInt24, "int24": FormatInt24,
		"uint48": FormatUInt48, "int48": FormatInt48, "varuint32": FormatVarUInt32,
		"varint32": FormatVarInt32, "sevenbit": FormatSevenBit, "sevenbitencodedint": FormatSevenBit,
	}
	prefixes := map[string]ScribeLengthPrefix{
		"varuint32": PrefixVarUInt32, "u8": PrefixU8, "u16": PrefixU16, "u32": PrefixU32, "none": PrefixNone,
	}
	encodings := map[string]ScribeTextEncoding{
		"utf8": EncUTF8, "ascii": EncASCII, "latin1": EncLatin1, "utf16": EncUTF16,
	}

	for _, raw := range rawModels {
		model := modelByName[raw.name]
		fieldNames := map[string]bool{}
		orderGroups := map[int][]rawIdlField{}
		for _, field := range raw.fields {
			if fieldNames[field.name] {
				return nil, idlFail(field.line, "duplicate field name '%s' in model '%s'.", field.name, raw.name)
			}
			fieldNames[field.name] = true
			orderGroups[field.order] = append(orderGroups[field.order], field)
		}
		for order, group := range orderGroups {
			if len(group) > 1 {
				allBits := true
				for _, f := range group {
					if _, ok := f.options["bitWidth"]; !ok {
						allBits = false
						break
					}
				}
				if !allBits {
					return nil, idlFail(group[1].line, "duplicate order %d in model '%s' (only bit fields may share an order).", order, raw.name)
				}
			}
		}

		for _, field := range raw.fields {
			element, err := resolveElement(field.typeText, field.line, field.isList || field.isArray)
			if err != nil {
				return nil, err
			}
			defn := FieldDef{Name: field.name, Order: field.order, TypeOptions: element}
			if field.isArray {
				elemCopy := element
				defn.Type = TypeArray
				defn.Element = &elemCopy
				defn.Collection = CollectionArray
			}
			if field.isList {
				elemCopy := element
				defn.Type = TypeArray
				defn.Element = &elemCopy
				defn.Collection = CollectionList
			}
			for optName, optValue := range field.options {
				switch optName {
				case "format":
					format, ok := formats[strings.ToLower(optValue)]
					if !ok {
						return nil, idlFail(field.line, "unknown format '%s' on member '%s'.", optValue, field.name)
					}
					if format != FormatDefault {
						defn.Format = format
					}
				case "endian":
					if optValue != "little" && optValue != "big" {
						return nil, idlFail(field.line, "option 'endian' on member '%s' must be 'little' or 'big'.", field.name)
					}
					defn.Endian = Endian(optValue)
				case "prefix":
					prefix, ok := prefixes[strings.ToLower(optValue)]
					if !ok {
						return nil, idlFail(field.line, "unknown prefix '%s' on member '%s'.", optValue, field.name)
					}
					defn.LengthPrefix = prefix
				case "encoding":
					encoding, ok := encodings[strings.ToLower(strings.ReplaceAll(optValue, "-", ""))]
					if !ok {
						return nil, idlFail(field.line, "unknown encoding '%s' on member '%s'.", optValue, field.name)
					}
					defn.TextEncoding = encoding
				case "fixedLength":
					n, err := intOption(optValue, optName, field.line)
					if err != nil {
						return nil, err
					}
					defn.FixedLength = n
				case "padAfter":
					n, err := intOption(optValue, optName, field.line)
					if err != nil {
						return nil, err
					}
					defn.PadAfter = n
				case "bitOffset":
					n, err := intOption(optValue, optName, field.line)
					if err != nil {
						return nil, err
					}
					defn.BitOffset = n
				case "bitWidth":
					n, err := intOption(optValue, optName, field.line)
					if err != nil {
						return nil, err
					}
					defn.BitWidth = n
				case "countFrom":
					defn.CountFrom = optValue
				case "when":
					defn.When = optValue
				case "optional":
					if optValue == "true" {
						defn.Optional = true
					} else if optValue == "false" {
						defn.Optional = false
					} else {
						return nil, idlFail(field.line, "option 'optional' on member '%s' must be true or false.", field.name)
					}
				default:
					return nil, idlFail(field.line, "unknown option '%s' on member '%s'.", optName, field.name)
				}
			}
			model.Fields = append(model.Fields, defn)
		}
	}

	caseOwner := map[string]string{}
	for _, raw := range rawUnions {
		union := unionByName[raw.name]
		tags := map[int]bool{}
		for _, unionCase := range raw.cases {
			caseModel, ok := modelByName[unionCase.typeName]
			if !ok {
				return nil, idlFail(unionCase.line, "union '%s' case '%s' is not a declared model.", raw.name, unionCase.typeName)
			}
			if tags[unionCase.tag] {
				return nil, idlFail(unionCase.line, "duplicate tag %d in union '%s'.", unionCase.tag, raw.name)
			}
			tags[unionCase.tag] = true
			if owner, exists := caseOwner[unionCase.typeName]; exists && owner != raw.name {
				return nil, idlFail(unionCase.line, "model '%s' is a case of both '%s' and '%s'.", unionCase.typeName, owner, raw.name)
			}
			caseOwner[unionCase.typeName] = raw.name
			union.Cases[uint32(unionCase.tag)] = caseModel
		}
	}

	return doc, nil
}
