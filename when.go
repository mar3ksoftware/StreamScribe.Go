// Conditional members (WIRE-SPEC section 8): grammar is a bare member name
// (bool true / integral non-zero) or "Member == literal" / "Member !=
// literal", where literals are booleans, enum member names, or integers
// (decimal or 0x hex).
package streamscribe

import (
	"regexp"
	"strconv"
	"strings"
)

// WhenCondition is a parsed When clause.
type WhenCondition struct {
	Source  string
	Op      string // "eq", "ne" or "truthy"
	Literal any    // bool, int64 or uint64
}

var whenRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*(?:(==|!=)\s*(.+?)\s*)?$`)

func parseWhenLiteral(text string, source *FieldDef) (any, error) {
	t := strings.TrimSpace(text)
	if source.Type == TypeBool {
		if t == "true" {
			return true, nil
		}
		if t == "false" {
			return false, nil
		}
		return nil, formatErrorf("When literal '%s' is not a boolean (member '%s').", t, source.Name)
	}
	if source.Type == TypeEnum && source.Enum != nil && source.Enum.Values != nil {
		if v, ok := source.Enum.Values[t]; ok {
			return v, nil
		}
	}
	if isHexLiteral(t) {
		neg := strings.HasPrefix(t, "-")
		digits := strings.TrimPrefix(strings.TrimPrefix(t, "-"), "0x")
		u, err := strconv.ParseUint(digits, 16, 64)
		if err != nil {
			return nil, formatErrorf("When literal '%s' is not an integer (member '%s').", t, source.Name)
		}
		if neg {
			return -int64(u), nil
		}
		return u, nil
	}
	if isDecimalLiteral(t) {
		if i, err := strconv.ParseInt(t, 10, 64); err == nil {
			return i, nil
		}
		if u, err := strconv.ParseUint(t, 10, 64); err == nil {
			return u, nil
		}
		return nil, formatErrorf("When literal '%s' is not an integer (member '%s').", t, source.Name)
	}
	if source.Type == TypeEnum {
		underlying := "enum"
		if source.Enum != nil && source.Enum.Underlying != "" {
			underlying = source.Enum.Underlying
		}
		return nil, formatErrorf("When literal '%s' is not a known %s member name or number (member '%s').", t, underlying, source.Name)
	}
	return nil, formatErrorf("When literal '%s' is not an integer (member '%s').", t, source.Name)
}

func isHexLiteral(t string) bool {
	s := strings.TrimPrefix(t, "-")
	if len(s) < 3 || s[:2] != "0x" {
		return false
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isDecimalLiteral(t string) bool {
	s := strings.TrimPrefix(t, "-")
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// GetWhen parses a field's When clause against a model. The field must have
// a non-empty When.
func GetWhen(field *FieldDef, model *ModelDef) (WhenCondition, error) {
	m := whenRe.FindStringSubmatch(strings.TrimSpace(field.When))
	if m == nil {
		return WhenCondition{}, formatErrorf("Invalid When condition '%s' on member '%s'.", field.When, field.Name)
	}
	sourceName := m[1]
	var source *FieldDef
	for i := range model.Fields {
		if model.Fields[i].Name == sourceName {
			source = &model.Fields[i]
			break
		}
	}
	if source == nil {
		return WhenCondition{}, formatErrorf("When on member '%s' refers to unknown member '%s'.", field.Name, sourceName)
	}
	if m[2] == "" {
		return WhenCondition{Source: sourceName, Op: "truthy"}, nil
	}
	lit, err := parseWhenLiteral(m[3], source)
	if err != nil {
		return WhenCondition{}, err
	}
	op := "eq"
	if m[2] == "!=" {
		op = "ne"
	}
	return WhenCondition{Source: sourceName, Op: op, Literal: lit}, nil
}

func whenValuesEqual(a, b any) bool {
	if ab, ok := a.(bool); ok {
		bb, bok := b.(bool)
		return bok && ab == bb
	}
	if _, ok := b.(bool); ok {
		return false
	}
	// Numeric comparison across Go integer widths (and integral floats).
	ai, aErr := toInt64Value(a, "value")
	bi, bErr := toInt64Value(b, "value")
	if aErr == nil && bErr == nil {
		return ai == bi
	}
	au, aUErr := toUint64Value(a, "value")
	bu, bUErr := toUint64Value(b, "value")
	if aUErr == nil && bUErr == nil {
		return au == bu
	}
	af, afErr := toFloat64Value(a, "value")
	bf, bfErr := toFloat64Value(b, "value")
	return afErr == nil && bfErr == nil && af == bf
}

// EvaluateWhen evaluates a parsed condition against a row (member values by
// name).
func EvaluateWhen(cond WhenCondition, row map[string]any) bool {
	v := row[cond.Source]
	if cond.Op == "truthy" {
		if b, ok := v.(bool); ok {
			return b
		}
		if v == nil {
			return false
		}
		i, err := toInt64Value(v, "value")
		if err == nil {
			return i != 0
		}
		u, uerr := toUint64Value(v, "value")
		if uerr == nil {
			return u != 0
		}
		return true
	}
	eq := whenValuesEqual(v, cond.Literal)
	if cond.Op == "eq" {
		return eq
	}
	return !eq
}
