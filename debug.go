// Debug tooling mirroring ScribeDebug in .NET: wire baselines
// (DumpBaseline / VerifyBaseline / BaselinesMatch) and Inspect, the annotated
// hex-dump that decodes bytes member by member with byte spans.
package streamscribe

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Wire baseline (ScribeDebug.DumpBaseline / VerifyBaseline / BaselinesMatch).

type baselineCase struct {
	tag      int
	caseName string
}

type baselineEntry struct {
	members     map[string]int
	memberOrder []string
	cases       []baselineCase
}

type parsedBaseline struct {
	order   []string
	entries map[string]*baselineEntry
}

const baselineHeader1 = "# StreamScribe wire baseline v1. Lines: 'Type.Member: Order' and 'Type#tag: Case'."

const baselineHeader2 = "# Regenerate with ScribeDebug.DumpBaseline() only for intentional protocol changes and review the diff."

func parseBaselineInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	t := s
	if t[0] == '+' || t[0] == '-' {
		t = t[1:]
	}
	if t == "" {
		return 0, false
	}
	for i := 0; i < len(t); i++ {
		if t[i] < '0' || t[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseBaseline(text string) (*parsedBaseline, error) {
	result := &parsedBaseline{entries: make(map[string]*baselineEntry)}
	getEntry := func(name string) *baselineEntry {
		entry, ok := result.entries[name]
		if !ok {
			entry = &baselineEntry{members: make(map[string]int)}
			result.entries[name] = entry
			result.order = append(result.order, name)
		}
		return entry
	}
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			return nil, formatErrorf("Malformed baseline line %d: '%s'.", i+1, line)
		}
		left := strings.TrimSpace(line[:colon])
		right := strings.TrimSpace(line[colon+1:])
		if hash := strings.Index(left, "#"); hash >= 0 {
			unionTypeName := left[:hash]
			tag, ok := parseBaselineInt(strings.TrimSpace(left[hash+1:]))
			if !ok || right == "" {
				return nil, formatErrorf("Malformed baseline line %d: '%s'.", i+1, line)
			}
			entry := getEntry(unionTypeName)
			entry.cases = append(entry.cases, baselineCase{tag: tag, caseName: right})
		} else {
			dot := strings.LastIndex(left, ".")
			order, ok := parseBaselineInt(right)
			if dot < 0 || !ok {
				return nil, formatErrorf("Malformed baseline line %d: '%s'.", i+1, line)
			}
			memberTypeName := left[:dot]
			memberName := left[dot+1:]
			entry := getEntry(memberTypeName)
			if _, exists := entry.members[memberName]; !exists {
				entry.memberOrder = append(entry.memberOrder, memberName)
			}
			entry.members[memberName] = order
		}
	}
	return result, nil
}

func nestedPlanOf(t *TypeOptions) Plan {
	if t.Type == TypeModel {
		return t.Model
	}
	if t.Type == TypeUnion {
		return t.Union
	}
	if t.Type == TypeArray && t.Element != nil {
		return nestedPlanOf(t.Element)
	}
	return nil
}

func collectBaselinePlans(roots []Plan) []Plan {
	var ordered []Plan
	seen := make(map[string]bool)
	queue := []Plan{}
	tryAdd := func(plan Plan) {
		if plan == nil || planName(plan) == "" {
			return
		}
		if seen[planName(plan)] {
			return
		}
		seen[planName(plan)] = true
		ordered = append(ordered, plan)
		queue = append(queue, plan)
	}
	for _, root := range roots {
		tryAdd(root)
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if u, ok := current.(*UnionDef); ok {
			for _, tag := range sortedUnionCases(u) {
				tryAdd(u.Cases[tag])
			}
			continue
		}
		if m, ok := current.(*ModelDef); ok {
			for i := range m.Fields {
				tryAdd(nestedPlanOf(&m.Fields[i].TypeOptions))
			}
		}
	}
	return ordered
}

// DumpBaseline dumps the wire baseline for protocol entry points: one sorted
// line per member (`Type.Member: Order`) and per union case (`Type#tag:
// Case`), with nested and case types followed transitively. LF endings, no
// trailing newline. Roots are *ModelDef / *UnionDef values.
func DumpBaseline(roots ...any) (string, error) {
	plans := make([]Plan, 0, len(roots))
	for _, r := range roots {
		switch r.(type) {
		case *ModelDef, *UnionDef:
			plans = append(plans, r)
		default:
			return "", formatErrorf("DumpBaseline expects *ModelDef or *UnionDef roots, got %s.", valueTypeName(r))
		}
	}
	ordered := collectBaselinePlans(plans)
	sort.Slice(ordered, func(i, j int) bool { return planName(ordered[i]) < planName(ordered[j]) })
	lines := []string{baselineHeader1, baselineHeader2}
	for _, plan := range ordered {
		if u, ok := plan.(*UnionDef); ok {
			for _, tag := range sortedUnionCases(u) {
				lines = append(lines, fmt.Sprintf("%s#%d: %s", u.Name, tag, u.Cases[tag].Name))
			}
			continue
		}
		m := plan.(*ModelDef)
		members := sortFields(m.Fields)
		sort.SliceStable(members, func(i, j int) bool {
			if members[i].Order != members[j].Order {
				return members[i].Order < members[j].Order
			}
			return members[i].Name < members[j].Name
		})
		for _, member := range members {
			lines = append(lines, fmt.Sprintf("%s.%s: %d", m.Name, member.Name, member.Order))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func formatCases(cases map[int]string) string {
	tags := make([]int, 0, len(cases))
	for tag := range cases {
		tags = append(tags, tag)
	}
	sort.Ints(tags)
	parts := make([]string, len(tags))
	for i, tag := range tags {
		parts[i] = fmt.Sprintf("%d:%s", tag, cases[tag])
	}
	return strings.Join(parts, ",")
}

// VerifyBaseline verifies a checked-in baseline against the current models.
// Removing a type or member, renumbering, changing a union case set, or
// adding a required member fails; adding an optional member and new model
// types are allowed.
func VerifyBaseline(baselineText string, roots ...any) error {
	plans := make([]Plan, 0, len(roots))
	for _, r := range roots {
		switch r.(type) {
		case *ModelDef, *UnionDef:
			plans = append(plans, r)
		default:
			return formatErrorf("VerifyBaseline expects *ModelDef or *UnionDef roots, got %s.", valueTypeName(r))
		}
	}
	baseline, err := parseBaseline(baselineText)
	if err != nil {
		return err
	}
	current := make(map[string]Plan)
	for _, plan := range collectBaselinePlans(plans) {
		current[planName(plan)] = plan
	}

	var problems []string
	for _, typeName := range baseline.order {
		baseEntry := baseline.entries[typeName]
		plan, ok := current[typeName]
		if !ok {
			problems = append(problems, fmt.Sprintf("Type '%s' is in the baseline but no longer reachable from the protocol roots.", typeName))
			continue
		}
		var fields []FieldDef
		if m, isModel := plan.(*ModelDef); isModel {
			fields = m.Fields
		}
		byName := make(map[string]*FieldDef, len(fields))
		for i := range fields {
			byName[fields[i].Name] = &fields[i]
		}
		for _, memberName := range baseEntry.memberOrder {
			baseOrder := baseEntry.members[memberName]
			member, exists := byName[memberName]
			if !exists {
				problems = append(problems, fmt.Sprintf("Member '%s.%s' was removed (baseline order %d).", typeName, memberName, baseOrder))
			} else if member.Order != baseOrder {
				problems = append(problems, fmt.Sprintf("Member '%s.%s' moved from order %d to %d. Renumbering breaks the wire format.", typeName, memberName, baseOrder, member.Order))
			}
		}
		for i := range fields {
			member := &fields[i]
			if _, exists := baseEntry.members[member.Name]; !exists && !member.Optional {
				problems = append(problems, fmt.Sprintf("Member '%s.%s' (order %d) is new and required. Only optional members may be added.", typeName, member.Name, member.Order))
			}
		}
		baseCases := make(map[int]string)
		for _, c := range baseEntry.cases {
			baseCases[c.tag] = c.caseName
		}
		currentCases := make(map[int]string)
		if u, isUnion := plan.(*UnionDef); isUnion {
			for tag, caseModel := range u.Cases {
				currentCases[int(tag)] = caseModel.Name
			}
		}
		equal := len(baseCases) == len(currentCases)
		if equal {
			for tag, name := range baseCases {
				if currentCases[tag] != name {
					equal = false
					break
				}
			}
		}
		if !equal {
			problems = append(problems, fmt.Sprintf("Union '%s' changed case set (baseline [%s], now [%s]). Case changes break the wire format.", typeName, formatCases(baseCases), formatCases(currentCases)))
		}
	}
	if len(problems) > 0 {
		return formatErrorf("Wire baseline drift detected:\n- %s", strings.Join(problems, "\n- "))
	}
	return nil
}

// BaselinesMatch checks whether two saved baselines record the same member
// orders and union case sets (ignores line order and comments).
func BaselinesMatch(expected, actual string) (bool, error) {
	left, err := parseBaseline(expected)
	if err != nil {
		return false, err
	}
	right, err := parseBaseline(actual)
	if err != nil {
		return false, err
	}
	if len(left.entries) != len(right.entries) {
		return false, nil
	}
	for typeName, entry := range left.entries {
		other, ok := right.entries[typeName]
		if !ok || len(entry.members) != len(other.members) {
			return false, nil
		}
		for member, order := range entry.members {
			if other.members[member] != order {
				return false, nil
			}
		}
		aCases := append([]baselineCase(nil), entry.cases...)
		bCases := append([]baselineCase(nil), other.cases...)
		byTagName := func(cases []baselineCase) {
			sort.Slice(cases, func(i, j int) bool {
				if cases[i].tag != cases[j].tag {
					return cases[i].tag < cases[j].tag
				}
				return cases[i].caseName < cases[j].caseName
			})
		}
		byTagName(aCases)
		byTagName(bCases)
		if len(aCases) != len(bCases) {
			return false, nil
		}
		for i := range aCases {
			if aCases[i] != bCases[i] {
				return false, nil
			}
		}
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// Inspect: annotated hex-dump walk (ScribeDebug.Inspect).

const maxInspectLines = 20000

const maxInspectHexBytes = 16

const maxInspectPreviewChars = 48

var clrShortNames = map[string]string{
	TypeBool:           "Boolean",
	TypeByte:           "Byte",
	TypeSByte:          "SByte",
	TypeInt16:          "Int16",
	TypeUInt16:         "UInt16",
	TypeChar:           "Char",
	TypeInt32:          "Int32",
	TypeUInt32:         "UInt32",
	TypeInt64:          "Int64",
	TypeUInt64:         "UInt64",
	TypeFloat16:        "Half",
	TypeFloat32:        "Single",
	TypeFloat64:        "Double",
	TypeGuid:           "Guid",
	TypeDateTime:       "DateTime",
	TypeTimeSpan:       "TimeSpan",
	TypeDateTimeOffset: "DateTimeOffset",
	TypeDecimal:        "Decimal",
}

type fatalInspectError struct{ msg string }

// Error returns the fatal inspect message.
func (e *fatalInspectError) Error() string { return e.msg }

func inspectEndianName(e Endian) string {
	if e == EndianBig {
		return "Big"
	}
	return "Little"
}

func truncatePreview(text string) string {
	r := []rune(text)
	// The TypeScript port truncates by UTF-16 code units; rune truncation is
	// the Go analogue and matches for ASCII previews.
	if len(r) > maxInspectPreviewChars {
		return string(r[:maxInspectPreviewChars]) + "…"
	}
	return text
}

func hexPreview(bs []byte) string {
	if len(bs) == 0 {
		return "<empty>"
	}
	shown := bs
	if len(shown) > 8 {
		shown = shown[:8]
	}
	h := HexString(shown)
	if len(bs) > 8 {
		return h + "…"
	}
	return h
}

// formatJSFloat formats a float like JavaScript's String(number) for the
// common cases (shortest round-trip decimal). BitSize 32/64 selects the
// precision source. Tiny exponent-format differences vs JS remain possible
// for extreme magnitudes.
func formatJSFloat(f float64, bitSize int) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	s := strconv.FormatFloat(f, 'g', -1, bitSize)
	// Go pads exponents to two digits ("1e+07"); JS does not ("1e+7" only
	// appears for >=1e21 anyway, where Go agrees). Normalize anyway.
	if idx := strings.IndexByte(s, 'e'); idx >= 0 {
		mant := s[:idx]
		exp := s[idx+1:]
		sign := ""
		if strings.HasPrefix(exp, "+") || strings.HasPrefix(exp, "-") {
			sign = exp[:1]
			exp = exp[1:]
		}
		exp = strings.TrimLeft(exp, "0")
		if exp == "" {
			exp = "0"
		}
		s = mant + "e" + sign + exp
	}
	return s
}

func previewValue(value any, hint string) string {
	if value == nil {
		return "null"
	}
	// char values decode as rune, which is indistinguishable from int32 in a
	// type switch (rune is an alias) — the hint decides the rendering.
	if hint == TypeChar {
		if r, ok := value.(rune); ok {
			return truncatePreview(string(r))
		}
	}
	switch n := value.(type) {
	case []byte:
		return fmt.Sprintf("byte[%d] %s", len(n), hexPreview(n))
	case string:
		if hint == TypeDecimal || hint == TypeGuid || hint == TypeChar {
			return truncatePreview(n)
		}
		escaped := strings.ReplaceAll(n, "\\", "\\\\")
		escaped = strings.ReplaceAll(escaped, "\"", "\\\"")
		return "\"" + truncatePreview(escaped) + "\""
	case bool:
		if n {
			return "True"
		}
		return "False"
	case int64:
		if hint == TypeTimeSpan {
			return truncatePreview(formatTimeSpanTicks(n))
		}
		return strconv.FormatInt(n, 10)
	case uint64:
		return strconv.FormatUint(n, 10)
	case int:
		return strconv.FormatInt(int64(n), 10)
	case int8:
		return strconv.FormatInt(int64(n), 10)
	case uint8:
		return strconv.FormatUint(uint64(n), 10)
	case int16:
		return strconv.FormatInt(int64(n), 10)
	case uint16:
		return strconv.FormatUint(uint64(n), 10)
	case int32:
		return strconv.FormatInt(int64(n), 10)
	case uint32:
		return strconv.FormatUint(uint64(n), 10)
	case Float16:
		return truncatePreview(formatJSFloat(n.Float64(), 32))
	case float32:
		return truncatePreview(formatJSFloat(float64(n), 32))
	case float64:
		return truncatePreview(formatJSFloat(n, 64))
	case ScribeDecimal:
		return truncatePreview(n.String())
	case Guid:
		return truncatePreview(n.String())
	case TimeSpan:
		return truncatePreview(formatTimeSpanTicks(int64(n)))
	case ScribeDateTimeOffset:
		return truncatePreview(n.String())
	case time.Time:
		ticks := n.UnixMilli()*TicksPerMillisecond + Epoch1970Ticks
		return truncatePreview(formatDateTimeTicks(ticks))
	default:
		return truncatePreview(fmt.Sprintf("%v", value))
	}
}

// ScribeInspectEntry is one structured row of an inspect walk: a decoded member
// (or a marker for absent/truncated data) with its byte span in the
// inspected buffer. It is the data behind Inspect's text dump, for callers
// that render, filter, or navigate the decode themselves. Spans are
// half-open [Offset, EndOffset) ranges; nested members repeat the parent
// span or their own sub-range exactly as the text dump reports them.
type ScribeInspectEntry struct {
	// Offset is the byte offset where this entry starts, or -1 for
	// markers, which consume no bytes and have no span.
	Offset int
	// EndOffset is the end offset (exclusive), or -1 for markers.
	EndOffset int
	// Path is the dotted member path (for example "Packet.Nested.X" or
	// "Packet.Scores[2]"). Empty only for the too-many-entries cap marker.
	Path string
	// Description is the encoding description (for example
	// "Int32 (Little)"), or, for markers, the marker note without the
	// surrounding angle brackets (for example "absent: end of input").
	Description string
	// Preview is the decoded-value preview exactly as the text dump renders
	// it (for example "42"), or "" when the entry carries no value
	// (collections, nested introductions, padding, markers).
	Preview string
	// IsMarker reports whether this entry is a marker (absent optional/when
	// member, truncated or malformed tail, too-many-entries cap) rather
	// than a decoded member. Markers have Offset and EndOffset of -1.
	IsMarker bool
}

type inspectWalk struct {
	output  strings.Builder
	entries []ScribeInspectEntry
	lines   int
	capped  bool
	reader  *WireReader
	data    []byte
	options ScribeOptions
}

func (w *inspectWalk) hexSpan(start, end int) string {
	from := start
	if from > len(w.data) {
		from = len(w.data)
	}
	to := end
	if to > len(w.data) {
		to = len(w.data)
	}
	if to <= from {
		return ""
	}
	slice := w.data[from:to]
	shown := slice
	if len(shown) > maxInspectHexBytes {
		shown = shown[:maxInspectHexBytes]
	}
	h := HexString(shown)
	if len(slice) > maxInspectHexBytes {
		return h + "…"
	}
	return h
}

func (w *inspectWalk) line(start, end int, path, description string, preview *string) {
	if w.capped {
		return
	}
	if w.lines >= maxInspectLines {
		w.capped = true
		w.output.WriteString("<... truncated: too many entries>\n")
		w.entries = append(w.entries, ScribeInspectEntry{Offset: -1, EndOffset: -1, Path: "", Description: "truncated: too many entries", Preview: "", IsMarker: true})
		return
	}
	w.lines++
	previewText := ""
	if preview != nil {
		previewText = *preview
	}
	w.entries = append(w.entries, ScribeInspectEntry{Offset: start, EndOffset: end, Path: path, Description: description, Preview: previewText, IsMarker: false})
	text := fmt.Sprintf("%04x..%04x  %s : %s", start, end, path, description)
	if preview != nil {
		text += " = " + *preview
	}
	if hex := w.hexSpan(start, end); hex != "" {
		text += "  | " + hex
	}
	w.output.WriteString(text + "\n")
}

func (w *inspectWalk) marker(path, note string) {
	if w.capped {
		return
	}
	if w.lines >= maxInspectLines {
		w.capped = true
		w.output.WriteString("<... truncated: too many entries>\n")
		w.entries = append(w.entries, ScribeInspectEntry{Offset: -1, EndOffset: -1, Path: "", Description: "truncated: too many entries", Preview: "", IsMarker: true})
		return
	}
	w.lines++
	w.entries = append(w.entries, ScribeInspectEntry{Offset: -1, EndOffset: -1, Path: path, Description: note, Preview: "", IsMarker: true})
	w.output.WriteString(fmt.Sprintf("----..----  %s : <%s>\n", path, note))
}

func strPtr(s string) *string { return &s }

func (w *inspectWalk) plan(plan Plan, path string, depth int) error {
	if depth > w.options.MaxDepth {
		return &fatalInspectError{msg: fmt.Sprintf("Maximum deserialization depth %d exceeded at '%s'. The data is nested deeper than allowed.", w.options.MaxDepth, path)}
	}
	if u, ok := plan.(*UnionDef); ok {
		return w.planUnion(u, path, depth)
	}
	model := plan.(*ModelDef)
	fields := sortFields(model.Fields)
	values := make([]any, len(fields))
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if field.BitWidth > 0 {
			var group []FieldDef
			for _, f := range fields {
				if f.Order == field.Order && f.BitWidth > 0 {
					group = append(group, f)
				}
			}
			endian := ResolveEndian(&group[0].TypeOptions, model)
			storage := bitStorage(group)
			start := w.reader.Position()
			packed, err := w.readUnit(storage, endian)
			if err != nil {
				return err
			}
			end := w.reader.Position()
			for k, gf := range group {
				value := decodeBits(packed, &gf)
				values[i+k] = value
				w.line(start, end, path+"."+gf.Name,
					fmt.Sprintf("bits %d+%d of %d (%s)", gf.BitOffset, gf.BitWidth, storage, inspectEndianName(endian)),
					strPtr(previewValue(value, UnderlyingOf(&gf.TypeOptions))))
			}
			i += len(group) - 1
			continue
		}
		if field.Optional && w.reader.Remaining() == 0 {
			w.marker(path+"."+field.Name, "absent: end of input")
			break
		}
		if field.When != "" {
			cond, err := GetWhen(&field, model)
			if err != nil {
				return err
			}
			owner := make(map[string]any, len(fields))
			for idx, f := range fields {
				owner[f.Name] = values[idx]
			}
			if !EvaluateWhen(cond, owner) {
				canonical, err := CanonicalWhen(&field, model)
				if err != nil {
					return err
				}
				note := fmt.Sprintf("absent: condition '%s' was not satisfied", canonical)
				if cond.Op == "truthy" {
					note = fmt.Sprintf("absent: When '%s' was not true", canonical)
				}
				w.marker(path+"."+field.Name, note)
				continue
			}
		}
		v, err := w.member(&field, model, path, values, fields, depth)
		if err != nil {
			return err
		}
		values[i] = v
		if field.PadAfter > 0 {
			padStart := w.reader.Position()
			if err := w.reader.Skip(field.PadAfter); err != nil {
				return err
			}
			w.line(padStart, w.reader.Position(), path+"."+field.Name, fmt.Sprintf("pad %d", field.PadAfter), nil)
		}
	}
	return nil
}

func (w *inspectWalk) planUnion(u *UnionDef, path string, depth int) error {
	start := w.reader.Position()
	tag, err := w.reader.ReadVarUInt32()
	if err != nil {
		return err
	}
	end := w.reader.Position()
	caseModel := u.Cases[tag]
	if caseModel == nil {
		return &fatalInspectError{msg: fmt.Sprintf("Unknown union tag %d for '%s'. The peer speaks a newer protocol version; update this end.", tag, u.Name)}
	}
	w.line(start, end, path, "union tag", strPtr(fmt.Sprintf("%d (%s)", tag, caseModel.Name)))
	return w.plan(caseModel, path, depth+1)
}

func (w *inspectWalk) readUnit(storage int, endian Endian) (uint64, error) {
	switch storage {
	case 8:
		v, err := w.reader.ReadUInt8()
		return uint64(v), err
	case 16:
		v, err := w.reader.ReadUInt16(endian)
		return uint64(v), err
	case 32:
		v, err := w.reader.ReadUInt32(endian)
		return uint64(v), err
	default:
		return w.reader.ReadUInt64(endian)
	}
}

func (w *inspectWalk) countFromValue(field *FieldDef, fields []FieldDef, values []any) (int, error) {
	idx := -1
	for i, f := range fields {
		if f.Name == field.CountFrom {
			idx = i
			break
		}
	}
	var raw any
	if idx >= 0 {
		raw = values[idx]
	}
	n, err := toInt64Value(raw, "count")
	if err != nil {
		return 0, err
	}
	return w.reader.CheckLength(int(n))
}

func (w *inspectWalk) framing(field *FieldDef, model *ModelDef) string {
	if field.FixedLength > 0 {
		return fmt.Sprintf("fixed %d", field.FixedLength)
	}
	if field.CountFrom != "" {
		return "count from " + field.CountFrom
	}
	return "prefix " + prefixNames[ResolvePrefix(&field.TypeOptions, model)]
}

func (w *inspectWalk) member(field *FieldDef, model *ModelDef, path string, values []any, fields []FieldDef, depth int) (any, error) {
	at := path + "." + field.Name
	endian := ResolveEndian(&field.TypeOptions, model)
	hint := ""
	if field.Type == TypeEnum || isScalarTypeName(field.Type) {
		hint = UnderlyingOf(&field.TypeOptions)
	}

	if field.ConverterName != "" && field.ScribeConverter == nil {
		start := w.reader.Position()
		converter, err := ResolveNamedConverter(field.ConverterName, field.Type, field.Name)
		if err != nil {
			return nil, err
		}
		value, err := converter.Read(w.reader, ConverterContext{Endian: endian, Options: w.options})
		if err != nil {
			return nil, err
		}
		w.line(start, w.reader.Position(), at, fmt.Sprintf("inline converter '%s'", field.ConverterName), strPtr(previewValue(value, hint)))
		return value, nil
	}
	if field.ScribeConverter != nil {
		start := w.reader.Position()
		value, err := field.ScribeConverter.Read(w.reader, ConverterContext{Endian: endian, Options: w.options})
		if err != nil {
			return nil, err
		}
		name := field.ScribeConverter.Name()
		if name == "" {
			name = "custom"
		}
		w.line(start, w.reader.Position(), at, "converter "+name, strPtr(previewValue(value, hint)))
		return value, nil
	}

	switch field.Type {
	case TypeString:
		start := w.reader.Position()
		text, err := w.readStringLike(field, model, fields, values, endian)
		if err != nil {
			return nil, err
		}
		enc := field.TextEncoding
		if enc == "" {
			enc = EncUTF8
		}
		w.line(start, w.reader.Position(), at,
			fmt.Sprintf("string (%s, %s)", encodingNames[enc], w.framing(field, model)),
			strPtr(previewValue(text, "")))
		return text, nil
	case TypeBytes:
		start := w.reader.Position()
		bs, err := w.readBytesLike(field, model, fields, values, endian)
		if err != nil {
			return nil, err
		}
		w.line(start, w.reader.Position(), at, fmt.Sprintf("bytes (%s)", w.framing(field, model)), strPtr(previewValue(bs, "")))
		return bs, nil
	case TypeArray:
		if depth+1 > w.options.MaxDepth {
			return nil, &fatalInspectError{msg: fmt.Sprintf("Maximum deserialization depth %d exceeded at '%s'. The data is nested deeper than allowed.", w.options.MaxDepth, at)}
		}
		countStart := w.reader.Position()
		var count int
		var err error
		if field.FixedLength > 0 {
			count, err = w.reader.CheckLength(field.FixedLength)
		} else if field.CountFrom != "" {
			count, err = w.countFromValue(field, fields, values)
		} else {
			count, err = w.reader.ReadLengthPrefix(ResolvePrefix(&field.TypeOptions, model), endian)
		}
		if err != nil {
			return nil, err
		}
		kindName := "array"
		if field.Collection == CollectionList {
			kindName = "list"
		}
		w.line(countStart, w.reader.Position(), at, fmt.Sprintf("%s of %s [%d]", kindName, describeElement(field, model), count), nil)
		for n := 0; n < count; n++ {
			if err := w.element(field, model, fmt.Sprintf("%s[%d]", at, n), depth+1); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case TypeModel:
		w.line(w.reader.Position(), w.reader.Position(), at, "nested "+field.Model.Name, nil)
		if err := w.plan(field.Model, at, depth+1); err != nil {
			return nil, err
		}
		return nil, nil
	case TypeUnion:
		w.line(w.reader.Position(), w.reader.Position(), at, "nested "+field.Union.Name, nil)
		if err := w.plan(field.Union, at, depth+1); err != nil {
			return nil, err
		}
		return nil, nil
	default:
		start := w.reader.Position()
		value, err := ReadPrimitive(w.reader, &field.TypeOptions, endian)
		if err != nil {
			return nil, err
		}
		w.line(start, w.reader.Position(), at, describePrimitive(field, model), strPtr(previewValue(value, hint)))
		return value, nil
	}
}

func (w *inspectWalk) readStringLike(field *FieldDef, model *ModelDef, fields []FieldDef, values []any, endian Endian) (string, error) {
	encoding := field.TextEncoding
	if encoding == "" {
		encoding = EncUTF8
	}
	if field.FixedLength > 0 {
		if _, err := w.reader.CheckLength(field.FixedLength); err != nil {
			return "", err
		}
		b, err := w.reader.ReadFixedBytes(field.FixedLength)
		if err != nil {
			return "", err
		}
		return DecodeFixedText(b, encoding, endian), nil
	}
	var count int
	var err error
	if field.CountFrom != "" {
		count, err = w.countFromValue(field, fields, values)
	} else {
		count, err = w.reader.ReadLengthPrefix(ResolvePrefix(&field.TypeOptions, model), endian)
	}
	if err != nil {
		return "", err
	}
	b, err := w.reader.ReadBytesExact(count)
	if err != nil {
		return "", err
	}
	return DecodeText(b, encoding, endian), nil
}

func (w *inspectWalk) readBytesLike(field *FieldDef, model *ModelDef, fields []FieldDef, values []any, endian Endian) ([]byte, error) {
	if field.FixedLength > 0 {
		if _, err := w.reader.CheckLength(field.FixedLength); err != nil {
			return nil, err
		}
		return w.reader.ReadFixedBytes(field.FixedLength)
	}
	var count int
	var err error
	if field.CountFrom != "" {
		count, err = w.countFromValue(field, fields, values)
	} else {
		count, err = w.reader.ReadLengthPrefix(ResolvePrefix(&field.TypeOptions, model), endian)
	}
	if err != nil {
		return nil, err
	}
	return w.reader.ReadBytesExact(count)
}

func (w *inspectWalk) element(field *FieldDef, model *ModelDef, path string, depth int) error {
	el := field.Element
	endian := ResolveEndian(&field.TypeOptions, model)
	if el.Type == TypeModel {
		w.line(w.reader.Position(), w.reader.Position(), path, "nested "+el.Model.Name, nil)
		return w.plan(el.Model, path, depth)
	}
	if el.Type == TypeUnion {
		w.line(w.reader.Position(), w.reader.Position(), path, "nested "+el.Union.Name, nil)
		return w.plan(el.Union, path, depth)
	}
	if el.Type == TypeString {
		start := w.reader.Position()
		count, err := w.reader.ReadLengthPrefix(ResolvePrefix(&field.TypeOptions, model), endian)
		if err != nil {
			return err
		}
		b, err := w.reader.ReadBytesExact(count)
		if err != nil {
			return err
		}
		enc := el.TextEncoding
		if enc == "" {
			enc = EncUTF8
		}
		text := DecodeText(b, enc, endian)
		w.line(start, w.reader.Position(), path, "string element", strPtr(previewValue(text, "")))
		return nil
	}
	start := w.reader.Position()
	value, err := ReadPrimitive(w.reader, el, endian)
	if err != nil {
		return err
	}
	format := ""
	if field.Format != "" && field.Format != FormatDefault {
		format = ", " + formatNames[field.Format]
	}
	description := fmt.Sprintf("%s (%s%s)", describeElement(field, model), inspectEndianName(endian), format)
	hint := ""
	if isScalarTypeName(el.Type) || el.Type == TypeEnum {
		hint = UnderlyingOf(el)
	}
	w.line(start, w.reader.Position(), path, description, strPtr(previewValue(value, hint)))
	return nil
}

func isScalarTypeName(t string) bool {
	switch t {
	case TypeString, TypeBytes, TypeEnum, TypeModel, TypeUnion, TypeArray, TypeCustom:
		return false
	}
	return true
}

func bitStorage(group []FieldDef) int {
	highest := 0
	for _, f := range group {
		if e := f.BitOffset + f.BitWidth; e > highest {
			highest = e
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

func decodeBits(unit uint64, field *FieldDef) any {
	width := field.BitWidth
	offset := field.BitOffset
	mask := (uint64(1) << uint(width)) - 1
	raw := (unit >> uint(offset)) & mask
	scalar := UnderlyingOf(&field.TypeOptions)
	if field.Type == TypeBool {
		return raw != 0
	}
	var sv int64
	if IsSignedScalar(scalar) && width >= 1 && raw >= (uint64(1)<<uint(width-1)) {
		sv = int64(raw) - (int64(1) << uint(width))
	} else {
		sv = int64(raw)
	}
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

func enumShortName(field *TypeOptions) string {
	if field.Enum != nil && field.Enum.Name != "" {
		return ShortName(field.Enum.Name)
	}
	underlying := TypeInt32
	if field.Enum != nil && field.Enum.Underlying != "" {
		underlying = field.Enum.Underlying
	}
	return clrShortNames[underlying]
}

func describePrimitive(field *FieldDef, model *ModelDef) string {
	var codec string
	if field.Type == TypeEnum {
		underlying := TypeInt32
		if field.Enum != nil && field.Enum.Underlying != "" {
			underlying = field.Enum.Underlying
		}
		codec = fmt.Sprintf("enum %s as %s", enumShortName(&field.TypeOptions), clrShortNames[underlying])
	} else {
		codec = clrShortNames[UnderlyingOf(&field.TypeOptions)]
	}
	format := ""
	if field.Format != "" && field.Format != FormatDefault {
		format = ", " + formatNames[field.Format]
	}
	return fmt.Sprintf("%s (%s%s)", codec, inspectEndianName(ResolveEndian(&field.TypeOptions, model)), format)
}

func describeElement(field *FieldDef, model *ModelDef) string {
	el := field.Element
	_ = model
	switch el.Type {
	case TypeModel:
		return el.Model.Name
	case TypeUnion:
		return el.Union.Name
	case TypeString:
		return "string"
	case TypeEnum:
		underlying := TypeInt32
		if el.Enum != nil && el.Enum.Underlying != "" {
			underlying = el.Enum.Underlying
		}
		return fmt.Sprintf("enum %s as %s", enumShortName(el), clrShortNames[underlying])
	default:
		return clrShortNames[UnderlyingOf(el)]
	}
}

// Inspect decodes data as plan (a *ModelDef or *UnionDef) and describes
// every member's byte span, encoding and decoded value (annotated hex-dump,
// LF endings, no trailing newline). Absent Optional/When members appear as
// `<absent: ...>` markers; truncated or malformed input ends the dump with
// a `<truncated: ...>` / `<malformed: ...>` marker instead of failing.
// Unknown union tags and depth-cap violations are returned as errors.
func Inspect(plan Plan, data []byte, options *ScribeOptions) (string, error) {
	walk, err := inspectCore(plan, data, options)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(walk.output.String(), "\n\r"), nil
}

// InspectEntries decodes data as plan (a *ModelDef or *UnionDef) and returns
// the structured equivalent of Inspect: one ScribeInspectEntry per member, in
// stream order, with markers for absent/truncated data. Text rendering and
// error behavior are identical to Inspect.
func InspectEntries(plan Plan, data []byte, options *ScribeOptions) ([]ScribeInspectEntry, error) {
	walk, err := inspectCore(plan, data, options)
	if err != nil {
		return nil, err
	}
	return walk.entries, nil
}

// inspectCore runs the inspect walk shared by Inspect and InspectEntries.
func inspectCore(plan Plan, data []byte, options *ScribeOptions) (*inspectWalk, error) {
	switch plan.(type) {
	case *ModelDef, *UnionDef:
	default:
		return nil, formatErrorf("Inspect expects a *ModelDef or *UnionDef, got %s.", valueTypeName(plan))
	}
	opts := ResolveOptions(options)
	reader := NewWireReaderWithMax(data, opts.MaxArrayLength)
	walk := &inspectWalk{reader: reader, data: data, options: opts}
	label := planName(plan)
	incomplete := false
	err := walk.plan(plan, label, 0)
	if err != nil {
		var fatal *fatalInspectError
		var trunc *ScribeTruncatedInputError
		if errors.As(err, &fatal) {
			return nil, err
		} else if errors.As(err, &trunc) {
			walk.marker(label, "truncated: "+trunc.Msg)
			incomplete = true
		} else if se, ok := err.(*ScribeError); ok && !strings.Contains(se.Msg, "exceeds the maximum") {
			walk.marker(label, "malformed: "+se.Msg)
			incomplete = true
		} else {
			return nil, err
		}
	}
	if !incomplete && !walk.capped && reader.Remaining() > 0 {
		walk.line(reader.Position(), len(data), label+".<end>", fmt.Sprintf("trailing %d byte(s) ignored", reader.Remaining()), nil)
	}
	return walk, nil
}
