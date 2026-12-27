// Cross-language integration adapter (Go port).
//
// Driven by tools/cross-language/run.py in the StreamScribe (.NET) repo.
//   go run ./tools/cross-language encode <corpus.json> <out.json>
//   go run ./tools/cross-language verify <corpus.json> <exchangeDir> <out.json>
//
// encode: for every corpus case, encode the row and report the hex bytes,
// plus decodeOk (decode corpus hex -> re-encode == corpus hex) and shortOk
// (decode shortHex -> re-encode starts with shortHex; null when no short form).
// verify: for every <exchangeDir>/<sourcePort>/<case>.bin, decode with this
// port and re-encode; ok = re-encoded bytes == the file bytes. This is the
// port-vs-port leg: bytes written by other ports must decode and re-encode
// identically here.
package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	streamscribe "github.com/mar3ksoftware/streamscribe-go/v3"
)

const portName = "go"

// ---------------------------------------------------------------------------
// Corpus loading (numbers preserved as json.Number)
// ---------------------------------------------------------------------------

type corpus struct {
	Models map[string]modelSpec `json:"models"`
	Unions map[string]unionSpec `json:"unions"`
	Cases  []corpusCase         `json:"cases"`

	models   map[string]*streamscribe.ModelDef
	unions   map[string]*streamscribe.UnionDef
	modelRaw map[string]json.RawMessage
}

type corpusCase struct {
	Name     string          `json:"name"`
	Model    string          `json:"model"`
	Union    string          `json:"union"`
	Row      json.RawMessage `json:"row"`
	Hex      string          `json:"hex"`
	ShortHex string          `json:"shortHex"`
}

type modelSpec struct {
	Name   string          `json:"name"`
	Fields []map[string]any `json:"fields"`
}

type unionSpec struct {
	Name  string            `json:"name"`
	Cases map[string]string `json:"cases"`
}

func loadCorpus(path string) (*corpus, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &corpus{
		models:   map[string]*streamscribe.ModelDef{},
		unions:   map[string]*streamscribe.UnionDef{},
		modelRaw: map[string]json.RawMessage{},
	}
	var raw struct {
		Models map[string]json.RawMessage `json:"models"`
		Unions map[string]unionSpec       `json:"unions"`
		Cases  []corpusCase               `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	c.Unions = raw.Unions
	c.Cases = raw.Cases
	c.Models = map[string]modelSpec{}
	for name, msg := range raw.Models {
		c.modelRaw[name] = msg
		var spec modelSpec
		d := json.NewDecoder(bytes.NewReader(msg))
		d.UseNumber()
		if err := d.Decode(&spec); err != nil {
			return nil, fmt.Errorf("model %s: %w", name, err)
		}
		c.Models[name] = spec
	}
	return c, nil
}

// decodeRaw decodes a corpus JSON fragment keeping numbers as json.Number.
func decodeRaw(msg json.RawMessage) (any, error) {
	d := json.NewDecoder(bytes.NewReader(msg))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// ---------------------------------------------------------------------------
// Schema building
// ---------------------------------------------------------------------------

func strField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func intField(m map[string]any, key string) int {
	if n, ok := m[key].(json.Number); ok {
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func (c *corpus) buildUnion(name string) (*streamscribe.UnionDef, error) {
	if u, ok := c.unions[name]; ok {
		return u, nil
	}
	spec, ok := c.Unions[name]
	if !ok {
		return nil, fmt.Errorf("unknown union %q", name)
	}
	cases := map[uint32]*streamscribe.ModelDef{}
	for tagStr, modelName := range spec.Cases {
		tag, err := strconv.ParseUint(tagStr, 10, 32)
		if err != nil {
			return nil, err
		}
		m, err := c.buildModel(modelName)
		if err != nil {
			return nil, err
		}
		cases[uint32(tag)] = m
	}
	u := &streamscribe.UnionDef{Name: spec.Name, Cases: cases}
	c.unions[name] = u
	return u, nil
}

func (c *corpus) typeOptions(spec map[string]any) (*streamscribe.TypeOptions, error) {
	t := &streamscribe.TypeOptions{Type: strField(spec, "type")}
	if e := strField(spec, "endian"); e != "" {
		t.Endian = streamscribe.Endian(e)
	}
	if f := strField(spec, "format"); f != "" {
		t.Format = streamscribe.IntFormat(f)
	}
	if p := strField(spec, "lengthPrefix"); p != "" {
		t.LengthPrefix = streamscribe.ScribeLengthPrefix(p)
	}
	if enc := strField(spec, "textEncoding"); enc != "" {
		t.TextEncoding = streamscribe.ScribeTextEncoding(enc)
	}
	if n, ok := spec["fixedLength"].(json.Number); ok {
		i, _ := n.Int64()
		t.FixedLength = int(i)
	}
	switch t.Type {
	case streamscribe.TypeModel:
		m, err := c.buildModel(strField(spec, "model"))
		if err != nil {
			return nil, err
		}
		t.Model = m
	case streamscribe.TypeUnion:
		u, err := c.buildUnion(strField(spec, "union"))
		if err != nil {
			return nil, err
		}
		t.Union = u
	case streamscribe.TypeEnum:
		ed := &streamscribe.EnumDef{}
		if raw, ok := spec["enumType"].(map[string]any); ok {
			ed.Name = strField(raw, "name")
			ed.Underlying = strField(raw, "underlying")
			if vals, ok := raw["values"].(map[string]any); ok {
				ed.Values = map[string]any{}
				for k, v := range vals {
					if n, ok := v.(json.Number); ok {
						iv, _ := n.Int64()
						ed.Values[k] = iv
					}
				}
			}
		}
		t.Enum = ed
	case streamscribe.TypeArray:
		elemSpec, _ := spec["element"].(map[string]any)
		elem, err := c.typeOptions(elemSpec)
		if err != nil {
			return nil, err
		}
		t.Element = elem
	}
	if strField(spec, "converter") == "crc32" {
		t.ScribeConverter = streamscribe.CRC32Converter
	}
	return t, nil
}

func (c *corpus) buildModel(name string) (*streamscribe.ModelDef, error) {
	if m, ok := c.models[name]; ok {
		return m, nil
	}
	spec, ok := c.Models[name]
	if !ok {
		return nil, fmt.Errorf("unknown model %q", name)
	}
	def := streamscribe.ModelDef{Name: spec.Name}
	for _, f := range spec.Fields {
		to, err := c.typeOptions(f)
		if err != nil {
			return nil, err
		}
		fd := streamscribe.FieldDef{
			Name:        strField(f, "name"),
			Order:       intField(f, "order"),
			TypeOptions: *to,
			BitOffset:   intField(f, "bitOffset"),
			BitWidth:    intField(f, "bitWidth"),
			CountFrom:   strField(f, "countFrom"),
			When:        strField(f, "when"),
			PadAfter:    intField(f, "padAfter"),
		}
		if b, ok := f["optional"].(bool); ok {
			fd.Optional = b
		}
		def.Fields = append(def.Fields, fd)
	}
	defined, err := streamscribe.DefineModel(def)
	if err != nil {
		return nil, fmt.Errorf("define model %s: %w", name, err)
	}
	c.models[name] = &defined
	return &defined, nil
}

func (c *corpus) buildAll() error {
	for name := range c.Models {
		if _, err := c.buildModel(name); err != nil {
			return err
		}
	}
	for name := range c.Unions {
		if _, err := c.buildUnion(name); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Row conversion (type-directed; corpus tags per CONFORMANCE.md)
// ---------------------------------------------------------------------------

func tagged(v any) (string, any, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return "", nil, false
	}
	for k, val := range m {
		if strings.HasPrefix(k, "$") {
			return k, val, true
		}
	}
	return "", nil, false
}

func numInt64(v any) (int64, error) {
	switch n := v.(type) {
	case json.Number:
		return n.Int64()
	case string:
		return strconv.ParseInt(n, 10, 64)
	case float64:
		return int64(n), nil
	}
	return 0, fmt.Errorf("expected integer, got %T (%v)", v, v)
}

func numUint64(v any) (uint64, error) {
	switch n := v.(type) {
	case json.Number:
		return strconv.ParseUint(n.String(), 10, 64)
	case string:
		return strconv.ParseUint(n, 10, 64)
	case float64:
		return uint64(n), nil
	}
	return 0, fmt.Errorf("expected unsigned integer, got %T (%v)", v, v)
}

func numFloat64(v any) (float64, error) {
	switch n := v.(type) {
	case json.Number:
		return n.Float64()
	case float64:
		return n, nil
	case string:
		switch n {
		case "NaN":
			// Canonical quiet-NaN bit pattern (0x7FF8...); math.NaN()
			// carries a payload bit (0x...0001) the corpus does not use.
			return math.Float64frombits(0x7FF8000000000000), nil
		case "Infinity":
			return math.Inf(1), nil
		case "-Infinity":
			return math.Inf(-1), nil
		case "-0":
			return math.Copysign(0, -1), nil
		}
		return strconv.ParseFloat(n, 64)
	}
	return 0, fmt.Errorf("expected number, got %T (%v)", v, v)
}

func (c *corpus) convertModel(name string, v any) (map[string]any, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("model %s expects an object, got %T", name, v)
	}
	spec := c.Models[name]
	fieldByName := map[string]map[string]any{}
	for _, f := range spec.Fields {
		fieldByName[strField(f, "name")] = f
	}
	row := map[string]any{}
	for key, val := range obj {
		fspec, ok := fieldByName[key]
		if !ok {
			return nil, fmt.Errorf("model %s has no field %q", name, key)
		}
		converted, err := c.convertValue(fspec, val)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", name, key, err)
		}
		row[key] = converted
	}
	return row, nil
}

func (c *corpus) convertValue(spec map[string]any, v any) (any, error) {
	typ := strField(spec, "type")
	if tag, val, ok := tagged(v); ok {
		switch tag {
		case "$i64":
			switch typ {
			case "uint64":
				return numUint64(val)
			case "timespan":
				n, err := numInt64(val)
				if err != nil {
					return nil, err
				}
				return streamscribe.TimeSpan(n), nil
			default:
				return numInt64(val)
			}
		case "$bytes":
			s, _ := val.(string)
			return hex.DecodeString(s)
		case "$guid":
			s, _ := val.(string)
			return streamscribe.ParseGuid(s)
		case "$decimal":
			s, _ := val.(string)
			return streamscribe.ParseDecimal(s)
		case "$datetime":
			s, _ := val.(string)
			return time.Parse(time.RFC3339Nano, s)
		case "$dto":
			obj, _ := val.(map[string]any)
			ticks, err := numInt64(obj["ticks"])
			if err != nil {
				return nil, err
			}
			off, err := numInt64(obj["offsetMinutes"])
			if err != nil {
				return nil, err
			}
			return streamscribe.ScribeDateTimeOffset{Ticks: ticks, OffsetMinutes: int16(off)}, nil
		case "$float":
			return numFloat64(val)
		case "$union":
			return c.convertUnion(spec, val)
		}
		return nil, fmt.Errorf("unknown corpus tag %s", tag)
	}
	switch v := v.(type) {
	case bool:
		return v, nil
	case string:
		if typ == "char" {
			for _, r := range v {
				return r, nil
			}
			return rune(0), nil
		}
		return v, nil
	case json.Number:
		switch typ {
		case "float16", "float32", "float64":
			return v.Float64()
		case "uint64":
			return numUint64(v)
		case "uint16", "uint32", "byte":
			return numUint64(v)
		default:
			return numInt64(v)
		}
	case []any:
		elemSpec, _ := spec["element"].(map[string]any)
		out := make([]any, len(v))
		for i, item := range v {
			converted, err := c.convertValue(elemSpec, item)
			if err != nil {
				return nil, err
			}
			out[i] = converted
		}
		return out, nil
	case map[string]any:
		if typ == "model" {
			return c.convertModel(strField(spec, "model"), v)
		}
		if typ == "union" {
			return c.convertUnion(spec, v)
		}
		return nil, fmt.Errorf("unexpected object for type %q", typ)
	case nil:
		return nil, nil
	}
	return nil, fmt.Errorf("unsupported corpus value %T for type %q", v, typ)
}

func (c *corpus) convertUnion(spec map[string]any, v any) (streamscribe.UnionValue, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return streamscribe.UnionValue{}, fmt.Errorf("union value expects an object")
	}
	tagN, err := numInt64(obj["tag"])
	if err != nil {
		return streamscribe.UnionValue{}, err
	}
	unionName := strField(spec, "union")
	uspec, ok := c.Unions[unionName]
	if !ok {
		return streamscribe.UnionValue{}, fmt.Errorf("unknown union %q", unionName)
	}
	modelName, ok := uspec.Cases[strconv.FormatInt(tagN, 10)]
	if !ok {
		return streamscribe.UnionValue{}, fmt.Errorf("union %s has no case %d", unionName, tagN)
	}
	row, err := c.convertModel(modelName, obj["value"])
	if err != nil {
		return streamscribe.UnionValue{}, err
	}
	return streamscribe.UnionValue{Tag: uint32(tagN), Value: row}, nil
}

// ---------------------------------------------------------------------------
// Encode/decode a corpus case
// ---------------------------------------------------------------------------

func (c *corpus) encodeCase(cs corpusCase, row any) ([]byte, error) {
	if cs.Union != "" {
		uv, ok := row.(streamscribe.UnionValue)
		if !ok {
			return nil, fmt.Errorf("union case row is %T, want UnionValue", row)
		}
		return streamscribe.SerializeUnion(c.unions[cs.Union], uv, nil)
	}
	m, ok := row.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("model case row is %T, want map", row)
	}
	return streamscribe.SerializeModel(c.models[cs.Model], m, nil)
}

func (c *corpus) decodeCase(cs corpusCase, data []byte) (any, error) {
	if cs.Union != "" {
		return streamscribe.DeserializeUnion(c.unions[cs.Union], data, nil)
	}
	return streamscribe.DeserializeModel(c.models[cs.Model], data, nil)
}

func (c *corpus) rowForCase(cs corpusCase) (any, error) {
	raw, err := decodeRaw(cs.Row)
	if err != nil {
		return nil, err
	}
	if cs.Union != "" {
		// Root union rows arrive as {"$union": {tag, value}}.
		if tag, val, ok := tagged(raw); ok && tag == "$union" {
			return c.convertUnion(map[string]any{"union": cs.Union}, val)
		}
		return nil, fmt.Errorf("union case %s row is not a $union value", cs.Name)
	}
	return c.convertModel(cs.Model, raw)
}

// ---------------------------------------------------------------------------
// Modes
// ---------------------------------------------------------------------------

type encodeEntry struct {
	Name     string  `json:"name"`
	Hex      *string `json:"hex"`
	DecodeOK bool    `json:"decodeOk"`
	ShortOK  *bool   `json:"shortOk"`
	Error    *string `json:"error"`
}

type verifyEntry struct {
	Case   string  `json:"case"`
	Source string  `json:"source"`
	OK     bool    `json:"ok"`
	Rehex  *string `json:"rehex"`
	Error  *string `json:"error"`
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func runEncode(c *corpus, outPath string) error {
	entries := []encodeEntry{}
	for _, cs := range c.Cases {
		entry := encodeEntry{Name: cs.Name}
		row, err := c.rowForCase(cs)
		if err == nil {
			var encoded []byte
			encoded, err = c.encodeCase(cs, row)
			if err == nil {
				entry.Hex = strPtr(hex.EncodeToString(encoded))
			}
		}
		if err != nil {
			msg := "encode: " + err.Error()
			entry.Error = &msg
			entries = append(entries, entry)
			continue
		}
		if decoded, derr := c.decodeCase(cs, mustHex(cs.Hex)); derr == nil {
			if re, rerr := c.encodeCase(cs, decoded); rerr == nil {
				entry.DecodeOK = hex.EncodeToString(re) == cs.Hex
			}
		}
		if cs.ShortHex != "" {
			ok := false
			if decoded, derr := c.decodeCase(cs, mustHex(cs.ShortHex)); derr == nil {
				if re, rerr := c.encodeCase(cs, decoded); rerr == nil {
					// Short forms cannot re-encode to the full bytes
					// (trailing optionals decode to defaults), so the
					// canonical check is a prefix check.
					ok = strings.HasPrefix(hex.EncodeToString(re), cs.ShortHex)
				}
			}
			entry.ShortOK = boolPtr(ok)
		}
		entries = append(entries, entry)
	}
	return writeJSON(outPath, map[string]any{"port": portName, "cases": entries})
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}

func runVerify(c *corpus, exchangeDir, outPath string) error {
	byName := map[string]corpusCase{}
	for _, cs := range c.Cases {
		byName[cs.Name] = cs
	}
	entries := []verifyEntry{}
	dirEntries, err := os.ReadDir(exchangeDir)
	if err != nil {
		return err
	}
	sources := []string{}
	for _, e := range dirEntries {
		if e.IsDir() {
			sources = append(sources, e.Name())
		}
	}
	sort.Strings(sources)
	for _, source := range sources {
		files, err := filepath.Glob(filepath.Join(exchangeDir, source, "*.bin"))
		if err != nil {
			return err
		}
		sort.Strings(files)
		for _, file := range files {
			caseName := strings.TrimSuffix(filepath.Base(file), ".bin")
			entry := verifyEntry{Case: caseName, Source: source}
			cs, ok := byName[caseName]
			if !ok {
				msg := "unknown case for this corpus"
				entry.Error = &msg
				entries = append(entries, entry)
				continue
			}
			data, rerr := os.ReadFile(file)
			if rerr != nil {
				msg := rerr.Error()
				entry.Error = &msg
				entries = append(entries, entry)
				continue
			}
			decoded, derr := c.decodeCase(cs, data)
			if derr != nil {
				msg := derr.Error()
				entry.Error = &msg
				entries = append(entries, entry)
				continue
			}
			re, rerr := c.encodeCase(cs, decoded)
			if rerr != nil {
				msg := rerr.Error()
				entry.Error = &msg
				entries = append(entries, entry)
				continue
			}
			entry.Rehex = strPtr(hex.EncodeToString(re))
			entry.OK = bytes.Equal(re, data)
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Source+"/"+entries[i].Case < entries[j].Source+"/"+entries[j].Case
	})
	return writeJSON(outPath, map[string]any{"port": portName, "results": entries})
}

func main() {
	if len(os.Args) < 3 || (os.Args[1] != "encode" && os.Args[1] != "verify") {
		fmt.Fprintln(os.Stderr, "usage: cross-language encode <corpus.json> <out.json> | verify <corpus.json> <exchangeDir> <out.json>")
		os.Exit(2)
	}
	c, err := loadCorpus(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "load corpus:", err)
		os.Exit(1)
	}
	if err := c.buildAll(); err != nil {
		fmt.Fprintln(os.Stderr, "build schema:", err)
		os.Exit(1)
	}
	var runErr error
	if os.Args[1] == "encode" {
		runErr = runEncode(c, os.Args[3])
	} else {
		runErr = runVerify(c, os.Args[3], os.Args[4])
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "adapter:", runErr)
		os.Exit(1)
	}
}
