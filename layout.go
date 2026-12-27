// Wire-layout introspection (mirrors ScribeDebug.DumpLayout / LayoutHash and
// ScribeProtocol in .NET): a human-readable layout dump and a stable FNV-1a
// fingerprint of everything that affects the bytes on the wire. Hash parity
// with .NET holds when model/enum names are the .NET full type names and
// scalar members use the CLR type names below (see README).
package streamscribe

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
)

// ScribeHandshakeError is returned by EnsureCompatible when a remote fingerprint
// differs (ScribeHandshakeException analogue).
type ScribeHandshakeError struct {
	Msg               string
	LocalFingerprint  string
	RemoteFingerprint string
}

// Error returns the error message.
func (e *ScribeHandshakeError) Error() string { return e.Msg }

// ---------------------------------------------------------------------------
// Stable (.NET) names and enum ordinals — the hash canonical form.

var clrScalarNames = map[string]string{
	TypeBool:           "System.Boolean",
	TypeByte:           "System.Byte",
	TypeSByte:          "System.SByte",
	TypeInt16:          "System.Int16",
	TypeUInt16:         "System.UInt16",
	TypeChar:           "System.Char",
	TypeInt32:          "System.Int32",
	TypeUInt32:         "System.UInt32",
	TypeInt64:          "System.Int64",
	TypeUInt64:         "System.UInt64",
	TypeFloat16:        "System.Half",
	TypeFloat32:        "System.Single",
	TypeFloat64:        "System.Double",
	TypeGuid:           "System.Guid",
	TypeDateTime:       "System.DateTime",
	TypeTimeSpan:       "System.TimeSpan",
	TypeDateTimeOffset: "System.ScribeDateTimeOffset",
	TypeDecimal:        "System.ScribeDecimal",
}

const objectTypeName = "System.Object"

// ScribeMemberKind ordinals (mirrors .NET).
const (
	kindPrimitive = 0
	kindString    = 1
	kindBytes     = 2
	kindArray     = 3
	kindList      = 4
	kindNested    = 5
)

var formatInts = map[IntFormat]int{
	FormatDefault:   0,
	FormatUInt24:    1,
	FormatInt24:     2,
	FormatUInt48:    3,
	FormatInt48:     4,
	FormatVarUInt32: 5,
	FormatVarInt32:  6,
	FormatSevenBit:  7,
}

var formatNames = map[IntFormat]string{
	FormatDefault:   "Default",
	FormatUInt24:    "UInt24",
	FormatInt24:     "Int24",
	FormatUInt48:    "UInt48",
	FormatInt48:     "Int48",
	FormatVarUInt32: "VarUInt32",
	FormatVarInt32:  "VarInt32",
	FormatSevenBit:  "SevenBit",
}

var prefixInts = map[ScribeLengthPrefix]int{
	PrefixNone:      1,
	PrefixU8:        2,
	PrefixU16:       3,
	PrefixU32:       4,
	PrefixVarUInt32: 5,
}

var prefixNamesByInt = map[int]string{1: "None", 2: "U8", 3: "U16", 4: "U32", 5: "VarUInt32"}

var prefixNames = map[ScribeLengthPrefix]string{
	PrefixVarUInt32: "VarUInt32",
	PrefixU8:        "U8",
	PrefixU16:       "U16",
	PrefixU32:       "U32",
	PrefixNone:      "None",
}

var encodingInts = map[ScribeTextEncoding]int{
	EncUTF8:   0,
	EncASCII:  1,
	EncLatin1: 2,
	EncUTF16:  3,
}

var encodingNames = map[ScribeTextEncoding]string{
	EncUTF8:   "Utf8",
	EncASCII:  "Ascii",
	EncLatin1: "Latin1",
	EncUTF16:  "Utf16",
}

func sortedModelFields(model *ModelDef) []FieldDef {
	return sortFields(model.Fields)
}

func enumStableName(t *TypeOptions) string {
	if t.Enum != nil && t.Enum.Name != "" {
		return t.Enum.Name
	}
	underlying := TypeInt32
	if t.Enum != nil && t.Enum.Underlying != "" {
		underlying = t.Enum.Underlying
	}
	if name, ok := clrScalarNames[underlying]; ok {
		return name
	}
	return objectTypeName
}

// stableTypeName returns the stable .NET-style type name of a member type
// (ScribeTypePlan MemberType).
func stableTypeName(t *TypeOptions) string {
	switch t.Type {
	case TypeString:
		return "System.String"
	case TypeBytes:
		return "System.Byte[]"
	case TypeArray:
		element := t.Element
		if element == nil {
			element = &TypeOptions{Type: TypeInt32}
		}
		return stableTypeName(element) + "[]"
	case TypeModel:
		if t.Model != nil {
			return t.Model.Name
		}
		return objectTypeName
	case TypeUnion:
		if t.Union != nil {
			return t.Union.Name
		}
		return objectTypeName
	case TypeEnum:
		return enumStableName(t)
	case TypeCustom:
		return objectTypeName
	default:
		if name, ok := clrScalarNames[t.Type]; ok {
			return name
		}
		return objectTypeName
	}
}

// CanonicalWhen returns the canonical When text (ScribeTypePlan stores the
// resolved/canonical form).
func CanonicalWhen(field *FieldDef, model *ModelDef) (string, error) {
	cond, err := GetWhen(field, model)
	if err != nil {
		return "", err
	}
	var source *FieldDef
	for i := range model.Fields {
		if model.Fields[i].Name == cond.Source {
			source = &model.Fields[i]
			break
		}
	}
	if source != nil && source.Type == TypeBool {
		if cond.Op == "truthy" {
			return cond.Source, nil
		}
		lit := "false"
		if b, ok := cond.Literal.(bool); ok && b {
			lit = "true"
		}
		op := "=="
		if cond.Op == "ne" {
			op = "!="
		}
		return fmt.Sprintf("%s %s %s", cond.Source, op, lit), nil
	}
	if cond.Op == "truthy" {
		return cond.Source + " != 0", nil
	}
	op := "=="
	if cond.Op == "ne" {
		op = "!="
	}
	return fmt.Sprintf("%s %s %s", cond.Source, op, whenLiteralString(cond.Literal)), nil
}

func whenLiteralString(lit any) string {
	switch n := lit.(type) {
	case bool:
		if n {
			return "true"
		}
		return "false"
	case string:
		return n
	default:
		return fmt.Sprintf("%v", lit)
	}
}

type resolvedMember struct {
	field           FieldDef
	kind            int
	memberType      string
	codecType       string
	isEnum          bool
	endian          Endian
	format          IntFormat
	prefixInt       int
	fixedLength     int
	bitOffset       int
	bitWidth        int
	isBitField      bool
	countFrom       string
	when            string
	hasWhen         bool
	optional        bool
	padAfter        int
	textEncoding    ScribeTextEncoding
	converterSeg    string
	inlineConverter string
	hasInline       bool
}

func resolveMember(field FieldDef, model *ModelDef) (resolvedMember, error) {
	memberType := stableTypeName(&field.TypeOptions)
	isBitField := field.BitWidth > 0
	isEnum := field.Type == TypeEnum
	var kind int
	var codecType string
	if isBitField {
		kind = kindPrimitive
		if isEnum {
			underlying := TypeInt32
			if field.Enum != nil && field.Enum.Underlying != "" {
				underlying = field.Enum.Underlying
			}
			codecType = clrScalarNames[underlying]
		} else {
			codecType = memberType
		}
	} else if field.ScribeConverter != nil || field.ConverterName != "" {
		kind = kindPrimitive
		codecType = memberType
	} else {
		switch field.Type {
		case TypeString:
			kind = kindString
			codecType = objectTypeName
		case TypeBytes:
			kind = kindBytes
			codecType = objectTypeName
		case TypeArray:
			if field.Collection == CollectionList {
				kind = kindList
			} else {
				kind = kindArray
			}
			codecType = objectTypeName
		case TypeModel, TypeUnion:
			kind = kindNested
			codecType = objectTypeName
		case TypeEnum:
			kind = kindPrimitive
			underlying := TypeInt32
			if field.Enum != nil && field.Enum.Underlying != "" {
				underlying = field.Enum.Underlying
			}
			codecType = clrScalarNames[underlying]
		case TypeCustom:
			kind = kindPrimitive
			codecType = objectTypeName
		default:
			kind = kindPrimitive
			codecType = memberType
		}
	}

	fixedLength := field.FixedLength
	var prefixInt int
	if kind == kindString || kind == kindBytes {
		if fixedLength > 0 {
			prefixInt = prefixInts[PrefixNone]
		} else {
			prefixInt = prefixInts[ResolvePrefix(&field.TypeOptions, model)]
		}
	} else if kind == kindArray || kind == kindList {
		prefixInt = prefixInts[ResolvePrefix(&field.TypeOptions, model)]
	} else {
		prefixInt = prefixInts[PrefixVarUInt32] // ScribeMemberPlan.Prefix field default.
	}

	format := field.Format
	if format == "" {
		format = FormatDefault
	}
	textEncoding := field.TextEncoding
	if textEncoding == "" {
		textEncoding = EncUTF8
	}
	converterSeg := "-"
	if field.ConverterName != "" {
		converterSeg = "named:" + field.ConverterName
	} else if field.ScribeConverter != nil {
		if n := field.ScribeConverter.Name(); n != "" {
			converterSeg = n
		} else {
			converterSeg = "custom"
		}
	}
	countFrom := "-"
	if field.CountFrom != "" {
		countFrom = field.CountFrom
	}
	whenText := "-"
	hasWhen := field.When != ""
	if hasWhen {
		cw, err := CanonicalWhen(&field, model)
		if err != nil {
			return resolvedMember{}, err
		}
		whenText = cw
	}
	return resolvedMember{
		field:           field,
		kind:            kind,
		memberType:      memberType,
		codecType:       codecType,
		isEnum:          isEnum,
		endian:          ResolveEndian(&field.TypeOptions, model),
		format:          format,
		prefixInt:       prefixInt,
		fixedLength:     fixedLength,
		bitOffset:       field.BitOffset,
		bitWidth:        field.BitWidth,
		isBitField:      isBitField,
		countFrom:       countFrom,
		when:            whenText,
		hasWhen:         hasWhen,
		optional:        field.Optional,
		padAfter:        field.PadAfter,
		textEncoding:    textEncoding,
		converterSeg:    converterSeg,
		inlineConverter: field.ConverterName,
		hasInline:       field.ConverterName != "",
	}, nil
}

func fnv1a64Hex(text string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	return fmt.Sprintf("%016x", h.Sum64())
}

func sortedUnionCases(u *UnionDef) []uint32 {
	tags := make([]uint32, 0, len(u.Cases))
	for tag := range u.Cases {
		tags = append(tags, tag)
	}
	sort.Slice(tags, func(i, j int) bool { return tags[i] < tags[j] })
	return tags
}

// LayoutHash returns the stable 64-bit layout hash (16 lowercase hex chars)
// covering everything that affects wire bytes. Member names are excluded
// except CountFrom/When targets. For .NET-interoperable fingerprints, name
// models/enums with their .NET full type names (e.g.
// 'MyApp.Messages.PlayerState').
func LayoutHash(model *ModelDef) (string, error) {
	var out strings.Builder
	out.WriteString(model.Name)
	out.WriteString(";")
	for _, field := range sortedModelFields(model) {
		m, err := resolveMember(field, model)
		if err != nil {
			return "", err
		}
		endianInt := 0
		if m.endian == EndianBig {
			endianInt = 1
		}
		enumInt := 0
		if m.isEnum {
			enumInt = 1
		}
		optInt := 0
		if m.optional {
			optInt = 1
		}
		fmt.Fprintf(&out, "%d|%d|%s|%s|%d|%d|%d|%d|%d|%d|%d|%s|%s|%d|%d|%d|%s;",
			field.Order, m.kind, m.memberType, m.codecType, enumInt, endianInt,
			formatInts[m.format], m.prefixInt, m.fixedLength, m.bitOffset, m.bitWidth,
			m.countFrom, m.when, optInt, m.padAfter, encodingInts[m.textEncoding], m.converterSeg)
	}
	return fnv1a64Hex(out.String()), nil
}

// UnionLayoutHash returns the layout hash of a union root (name + case set).
func UnionLayoutHash(u *UnionDef) string {
	var out strings.Builder
	out.WriteString(u.Name)
	out.WriteString(";union|")
	for _, tag := range sortedUnionCases(u) {
		fmt.Fprintf(&out, "%d:%s;", tag, u.Cases[tag].Name)
	}
	return fnv1a64Hex(out.String())
}

// Fingerprint is the .NET ScribeProtocol.Fingerprint name for LayoutHash.
func Fingerprint(model *ModelDef) (string, error) { return LayoutHash(model) }

// UnionFingerprint is the union form of Fingerprint.
func UnionFingerprint(u *UnionDef) string { return UnionLayoutHash(u) }

func handshakeError(modelName, local, remote string) error {
	return &ScribeHandshakeError{
		Msg: fmt.Sprintf("Protocol mismatch for '%s': local %s, remote %s. "+
			"One peer runs a different model version; update both ends to the same protocol.", modelName, local, remote),
		LocalFingerprint:  local,
		RemoteFingerprint: remote,
	}
}

// EnsureCompatible throws a *ScribeHandshakeError when the remote fingerprint
// differs from the local model's — the peer speaks another protocol version.
func EnsureCompatible(model *ModelDef, remoteFingerprint string) error {
	local, err := LayoutHash(model)
	if err != nil {
		return err
	}
	if local != remoteFingerprint {
		return handshakeError(model.Name, local, remoteFingerprint)
	}
	return nil
}

// EnsureUnionCompatible is EnsureCompatible for a union root.
func EnsureUnionCompatible(u *UnionDef, remoteFingerprint string) error {
	local := UnionLayoutHash(u)
	if local != remoteFingerprint {
		return handshakeError(u.Name, local, remoteFingerprint)
	}
	return nil
}

func bitStorageBits(members []resolvedMember, order int) int {
	highest := 0
	for _, m := range members {
		if m.isBitField && m.field.Order == order {
			if e := m.bitOffset + m.bitWidth; e > highest {
				highest = e
			}
		}
	}
	switch {
	case highest <= 8:
		return 8
	case highest <= 16:
		return 16
	case highest <= 32:
		return 32
	default:
		return 64
	}
}

// DumpLayout returns the human-readable resolved wire layout, mirroring
// ScribeDebug.DumpLayout: one line per member with order, type, endianness,
// framing and bit packing.
func DumpLayout(model *ModelDef) (string, error) {
	members := make([]resolvedMember, 0, len(model.Fields))
	for _, f := range sortedModelFields(model) {
		m, err := resolveMember(f, model)
		if err != nil {
			return "", err
		}
		members = append(members, m)
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("%s (%d members)", model.Name, len(members)))
	for _, m := range members {
		endianName := "Little"
		if m.endian == EndianBig {
			endianName = "Big"
		}
		details := m.memberType
		if m.isBitField {
			details += fmt.Sprintf(", bits %d+%d of %d (%s)", m.bitOffset, m.bitWidth, bitStorageBits(members, m.field.Order), endianName)
		} else if m.kind == kindNested {
			details += fmt.Sprintf(", nested (%s default)", endianName)
		} else {
			details += ", " + endianName
		}
		if m.format != FormatDefault {
			details += ", " + formatNames[m.format]
		}
		if m.kind == kindString || m.kind == kindBytes || m.kind == kindArray || m.kind == kindList {
			if m.fixedLength > 0 {
				details += fmt.Sprintf(", fixed %d", m.fixedLength)
			} else {
				details += ", prefix " + prefixNamesByInt[m.prefixInt]
			}
		}
		if m.countFrom != "-" {
			details += ", count from " + m.countFrom
		}
		if m.hasWhen {
			details += ", when " + m.when
		}
		if m.hasInline {
			details += fmt.Sprintf(", inline converter '%s'", m.inlineConverter)
		} else if m.field.ScribeConverter != nil {
			details += ", converter " + m.converterSeg
		}
		if m.textEncoding != EncUTF8 {
			details += ", " + encodingNames[m.textEncoding]
		}
		if m.optional {
			details += ", optional"
		}
		if m.padAfter > 0 {
			details += fmt.Sprintf(", pad %d", m.padAfter)
		}
		lines = append(lines, fmt.Sprintf("  [%d] %s : %s", m.field.Order, m.field.Name, details))
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// DumpUnionLayout returns the layout dump of a union root.
func DumpUnionLayout(u *UnionDef) string {
	lines := []string{fmt.Sprintf("%s (0 members)", u.Name)}
	for _, tag := range sortedUnionCases(u) {
		lines = append(lines, fmt.Sprintf("  [tag %d] %s", tag, u.Cases[tag].Name))
	}
	return strings.Join(lines, "\n") + "\n"
}
