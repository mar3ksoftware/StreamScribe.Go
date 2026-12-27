// Reflection backend: serialize Go structs through `scribe:"..."` struct
// tags — the Go analogue of .NET's [ScribeSerializable]/[ScribeField]
// attribute models handled by the reflection ScribeSerializer.
//
// Tag grammar (comma-separated; the first token may be a bare order number):
//
//	scribe:"3"                                  order 3, everything else inferred
//	scribe:"3,optional"                         trailing optional member
//	scribe:"2,format=varint"                    VarUInt32 integer encoding
//	scribe:"4,prefix=u16,endian=big"            framing + byte order
//	scribe:"1,encoding=utf16"                   string text encoding
//	scribe:"5,countfrom=Length"                 count from an earlier member
//	scribe:"6,when=HasAddress"                  conditional member
//	scribe:"7,when=Mode == Fast"                conditional member (enum literal)
//	scribe:"8,pad=4"                            reserved zero padding after
//	scribe:"9,fixed=16"                         fixed byte/element count
//	scribe:"0,bitoffset=2,bitwidth=3"           bit field
//	scribe:"10,converter=unix-seconds"          named converter (RegisterConverter)
//	scribe:"11,union=Shape"                     polymorphic union member
//	scribe:"12,kind=char"                       override the inferred kind
//	scribe:"-"                                  skip the field
//
// Type inference from the Go field type: bool, string, []byte (bytes),
// sized ints/uints (int8→sbyte, uint8→byte, ...; plain int→int64 kind,
// uint→uint64 kind, rune is int32 unless kind=char), float32/float64,
// Float16 (float16), ScribeDecimal, Guid, time.Time (datetime), TimeSpan
// (timespan; time.Duration also maps here), ScribeDateTimeOffset, named integer
// types (enum kind, underlying from the Go kind, stable name = the Go type
// string; implement EnumValues() map[string]any for named When literals),
// slices (array), structs (nested model). Pointer fields are optional
// members (nil = absent at write, absent at read); pointer fields should
// be trailing. Fields without a scribe tag are skipped.
//
// Wire bytes are identical to the schema API's and to .NET's.
package streamscribe

import (
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EnumValuesProvider may be implemented by named integer types to supply
// member names for When literals ("Mode == Fast") in the reflection backend.
type EnumValuesProvider interface {
	EnumValues() map[string]any
}

type reflectField struct {
	def      FieldDef
	goType   reflect.Type // declared field type (may be a pointer)
	elemType reflect.Type // dereferenced type for pointers
	path     []int        // struct field index path (len > 1 only for flattened embedded fields)
	isPtr    bool
}

type reflectModel struct {
	def    *ModelDef
	fields []reflectField // sorted by (order, bitoffset), mirroring the engine
	typ    reflect.Type
}

var reflectModelCache sync.Map // reflect.Type -> *reflectModel

var (
	typeGuid           = reflect.TypeOf(Guid{})
	typeDecimal        = reflect.TypeOf(ScribeDecimal{})
	typeTimeSpan       = reflect.TypeOf(TimeSpan(0))
	typeFloat16        = reflect.TypeOf(Float16(0))
	typeDateTimeOffset = reflect.TypeOf(ScribeDateTimeOffset{})
	typeTime           = reflect.TypeOf(time.Time{})
	typeDuration       = reflect.TypeOf(time.Duration(0))
	typeBytes          = reflect.TypeOf([]byte(nil))
)

// ModelDefFor derives the schema definition for a struct value (or pointer
// to struct) from its scribe tags. The result can be inspected
// (DumpLayout, LayoutHash, baselines...) or used with Serialize directly.
func ModelDefFor(v any) (*ModelDef, error) {
	t := reflect.TypeOf(v)
	if t == nil {
		return nil, formatErrorf("ModelDefFor expects a struct value, got null.")
	}
	for t.Kind() == reflect.Pointer {
		if t.Elem() == nil {
			return nil, formatErrorf("ModelDefFor expects a struct value, got %s.", t.String())
		}
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, formatErrorf("ModelDefFor expects a struct value, got %s.", t.String())
	}
	rm, err := reflectModelFor(t, map[reflect.Type]bool{})
	if err != nil {
		return nil, err
	}
	return rm.def, nil
}

func reflectModelFor(t reflect.Type, stack map[reflect.Type]bool) (*reflectModel, error) {
	if cached, ok := reflectModelCache.Load(t); ok {
		return cached.(*reflectModel), nil
	}
	if stack[t] {
		return nil, formatErrorf("Recursive model type '%s' is not supported by the reflection backend; use the schema API (DefineModel) for recursive types.", t.String())
	}
	stack[t] = true
	defer delete(stack, t)

	var rfields []reflectField
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.PkgPath != "" {
			continue // unexported
		}
		tag, present := sf.Tag.Lookup("scribe")
		if !present {
			continue
		}
		tag = strings.TrimSpace(tag)
		if tag == "-" {
			continue
		}
		opts, err := parseScribeTag(tag, sf.Name)
		if err != nil {
			return nil, err
		}
		if opts.flatten {
			if err := flattenField(t, sf, i, opts, stack, &rfields); err != nil {
				return nil, err
			}
			continue
		}
		rf, err := deriveField(t, sf, i, opts, stack)
		if err != nil {
			return nil, err
		}
		rfields = append(rfields, rf)
	}

	// Default order = declaration index among included fields when unset.
	for idx := range rfields {
		if !rfields[idx].def.hasExplicitOrder {
			rfields[idx].def.Order = idx
		}
	}
	sortReflectFields(rfields)

	def := &ModelDef{Name: t.String()}
	for _, rf := range rfields {
		def.Fields = append(def.Fields, rf.def.withoutExplicitFlag())
	}
	// Fail fast on model mistakes, like DefineModel.
	if _, err := DefineModel(*def); err != nil {
		return nil, err
	}
	rm := &reflectModel{def: def, fields: rfields, typ: t}
	reflectModelCache.Store(t, rm)
	return rm, nil
}

// flattenField splices an embedded/named struct field tagged
// `scribe:"flatten"` into the owner model: the sub-struct's scribe
// fields become members of the outer model (their own tags and
// explicit orders preserved), and values are read/written through
// the outer field. Nil embedded pointers read as zero values and are
// allocated on write.
func flattenField(owner reflect.Type, sf reflect.StructField, index int, o scribeTagOptions, stack map[reflect.Type]bool, out *[]reflectField) error {
	if o.hasOrder || o.optional || o.format != "" || o.prefix != "" || o.endian != "" || o.encoding != "" ||
		o.hasWhen || o.hasCountFrom || o.hasPad || o.hasFixed || o.bitOffset != 0 || o.bitWidth != 0 ||
		o.converterName != "" || o.unionName != "" || o.collection != "" || o.kindOverride != "" {
		return formatErrorf("Field '%s' in model '%s': 'flatten' cannot be combined with other scribe options; put options on the inner struct's fields.", sf.Name, owner.String())
	}
	elem := sf.Type
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if elem.Kind() != reflect.Struct {
		return formatErrorf("Field '%s' in model '%s': 'flatten' needs a struct (or pointer to struct) field, got %s.", sf.Name, owner.String(), sf.Type.String())
	}
	sub, err := reflectModelFor(elem, stack)
	if err != nil {
		return err
	}
	if len(sub.fields) == 0 {
		return formatErrorf("Field '%s' in model '%s': flattened type '%s' has no scribe fields.", sf.Name, owner.String(), elem.String())
	}
	for _, sf2 := range sub.fields {
		nf := sf2
		nf.path = append([]int{index}, sf2.path...)
		*out = append(*out, nf)
	}
	return nil
}

// fieldByPath walks a struct field index path (through embedded
// fields). With create=true, nil intermediate pointers are allocated
// (write side); otherwise an invalid Value marks a nil embed (read
// side zero value).
func fieldByPath(rv reflect.Value, path []int, create bool) reflect.Value {
	cur := rv
	for _, idx := range path {
		for cur.Kind() == reflect.Pointer {
			if cur.IsNil() {
				if !create {
					return reflect.Value{}
				}
				cur.Set(reflect.New(cur.Type().Elem()))
			}
			cur = cur.Elem()
		}
		cur = cur.Field(idx)
	}
	return cur
}

func sortReflectFields(fields []reflectField) {
	// Stable insertion by (order, bitoffset) — field counts are small.
	for i := 1; i < len(fields); i++ {
		for j := i; j > 0; j-- {
			a, b := fields[j-1].def, fields[j].def
			if a.Order > b.Order || (a.Order == b.Order && a.BitOffset > b.BitOffset) {
				fields[j-1], fields[j] = fields[j], fields[j-1]
			} else {
				break
			}
		}
	}
}

type scribeTagOptions struct {
	order         int
	hasOrder      bool
	format        IntFormat
	prefix        ScribeLengthPrefix
	endian        Endian
	encoding      ScribeTextEncoding
	countFrom     string
	when          string
	optional      bool
	pad           int
	hasPad        bool
	fixed         int
	hasFixed      bool
	bitOffset     int
	bitWidth      int
	converterName string
	unionName     string
	collection    string
	kindOverride  string
	flatten       bool
	hasWhen       bool
	hasCountFrom  bool
}

func parseScribeTag(tag, fieldName string) (scribeTagOptions, error) {
	var o scribeTagOptions
	if strings.TrimSpace(tag) == "" {
		return o, nil
	}
	for _, token := range strings.Split(tag, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if n, err := strconv.Atoi(token); err == nil {
			o.order = n
			o.hasOrder = true
			continue
		}
		if token == "optional" {
			o.optional = true
			continue
		}
		if token == "flatten" {
			o.flatten = true
			continue
		}
		eq := strings.IndexByte(token, '=')
		if eq < 0 {
			return o, formatErrorf("Unknown scribe tag token '%s' on field '%s'.", token, fieldName)
		}
		key := strings.TrimSpace(token[:eq])
		val := strings.TrimSpace(token[eq+1:])
		switch strings.ToLower(key) {
		case "order":
			n, err := strconv.Atoi(val)
			if err != nil {
				return o, formatErrorf("Invalid scribe order '%s' on field '%s'.", val, fieldName)
			}
			o.order = n
			o.hasOrder = true
		case "format":
			o.format = normalizeFormatName(val)
		case "prefix", "lengthprefix":
			o.prefix = normalizePrefixName(val)
		case "endian":
			o.endian = normalizeEndianName(val)
		case "encoding", "textencoding":
			o.encoding = normalizeEncodingName(val)
		case "countfrom":
			o.countFrom = val
			o.hasCountFrom = true
		case "when":
			o.when = val
			o.hasWhen = true
		case "pad", "padafter":
			n, err := strconv.Atoi(val)
			if err != nil {
				return o, formatErrorf("Invalid scribe pad '%s' on field '%s'.", val, fieldName)
			}
			o.pad = n
			o.hasPad = true
		case "fixed", "fixedlength":
			n, err := strconv.Atoi(val)
			if err != nil {
				return o, formatErrorf("Invalid scribe fixed '%s' on field '%s'.", val, fieldName)
			}
			o.fixed = n
			o.hasFixed = true
		case "bitoffset":
			n, err := strconv.Atoi(val)
			if err != nil {
				return o, formatErrorf("Invalid scribe bitoffset '%s' on field '%s'.", val, fieldName)
			}
			o.bitOffset = n
		case "bitwidth":
			n, err := strconv.Atoi(val)
			if err != nil {
				return o, formatErrorf("Invalid scribe bitwidth '%s' on field '%s'.", val, fieldName)
			}
			o.bitWidth = n
		case "converter":
			o.converterName = val
		case "union":
			o.unionName = val
		case "collection":
			o.collection = val
		case "kind", "type":
			o.kindOverride = val
		default:
			return o, formatErrorf("Unknown scribe tag key '%s' on field '%s'.", key, fieldName)
		}
	}
	return o, nil
}

func normalizeFormatName(v string) IntFormat {
	switch strings.ToLower(v) {
	case "default":
		return FormatDefault
	case "uint24":
		return FormatUInt24
	case "int24":
		return FormatInt24
	case "uint48":
		return FormatUInt48
	case "int48":
		return FormatInt48
	case "varuint32", "varint", "varuint":
		return FormatVarUInt32
	case "varint32":
		return FormatVarInt32
	case "sevenbit":
		return FormatSevenBit
	default:
		return IntFormat(v)
	}
}

func normalizePrefixName(v string) ScribeLengthPrefix {
	switch strings.ToLower(v) {
	case "varuint32", "varint", "var":
		return PrefixVarUInt32
	case "u8":
		return PrefixU8
	case "u16":
		return PrefixU16
	case "u32":
		return PrefixU32
	case "none":
		return PrefixNone
	default:
		return ScribeLengthPrefix(v)
	}
}

func normalizeEndianName(v string) Endian {
	switch strings.ToLower(v) {
	case "big", "be":
		return EndianBig
	default:
		return EndianLittle
	}
}

func normalizeEncodingName(v string) ScribeTextEncoding {
	switch strings.ToLower(v) {
	case "utf8", "utf-8":
		return EncUTF8
	case "ascii":
		return EncASCII
	case "latin1", "latin-1":
		return EncLatin1
	case "utf16", "utf-16":
		return EncUTF16
	default:
		return ScribeTextEncoding(v)
	}
}

func deriveField(owner reflect.Type, sf reflect.StructField, index int, o scribeTagOptions, stack map[reflect.Type]bool) (reflectField, error) {
	goType := sf.Type
	isPtr := false
	elemType := goType
	if goType.Kind() == reflect.Pointer {
		isPtr = true
		elemType = goType.Elem()
	}
	to, err := typeOptionsFor(elemType, sf.Name, o, stack)
	if err != nil {
		return reflectField{}, err
	}
	// Tag overrides (applied after inference).
	if o.format != "" {
		to.Format = o.format
	}
	if o.prefix != "" {
		to.LengthPrefix = o.prefix
	}
	if o.endian != "" {
		to.Endian = o.endian
	}
	if o.encoding != "" {
		to.TextEncoding = o.encoding
	}
	if o.kindOverride != "" {
		to.Type = o.kindOverride
	}
	if o.collection != "" {
		to.Collection = o.collection
	}
	if o.hasFixed {
		to.FixedLength = o.fixed
	}
	fd := FieldDef{
		TypeOptions:   to,
		Name:          sf.Name,
		Order:         o.order,
		BitOffset:     o.bitOffset,
		BitWidth:      o.bitWidth,
		PadAfter:      o.pad,
		ConverterName: o.converterName,
	}
	fd.hasExplicitOrder = o.hasOrder
	if o.hasCountFrom {
		fd.CountFrom = o.countFrom
	}
	if o.hasWhen {
		fd.When = o.when
	}
	if o.optional || isPtr {
		fd.Optional = true
	}
	if isPtr && (fd.BitWidth > 0) {
		return reflectField{}, formatErrorf("Pointer bit field '%s' in model '%s' is not supported; bit fields cannot be optional.", sf.Name, owner.String())
	}
	return reflectField{def: fd, goType: goType, elemType: elemType, path: []int{index}, isPtr: isPtr}, nil
}

// hasExplicitOrder is tracked on FieldDef while deriving (stripped before
// the definition is exposed). It lives here as a package-level concern via
// the FieldDef field declared in types.go companion below.

func typeOptionsFor(t reflect.Type, fieldName string, o scribeTagOptions, stack map[reflect.Type]bool) (TypeOptions, error) {
	// Named special types first (exact type identity).
	switch t {
	case typeGuid:
		return TypeOptions{Type: TypeGuid}, nil
	case typeDecimal:
		return TypeOptions{Type: TypeDecimal}, nil
	case typeTimeSpan, typeDuration:
		return TypeOptions{Type: TypeTimeSpan}, nil
	case typeFloat16:
		return TypeOptions{Type: TypeFloat16}, nil
	case typeDateTimeOffset:
		return TypeOptions{Type: TypeDateTimeOffset}, nil
	case typeTime:
		return TypeOptions{Type: TypeDateTime}, nil
	case typeBytes:
		return TypeOptions{Type: TypeBytes}, nil
	}

	switch t.Kind() {
	case reflect.Bool:
		return TypeOptions{Type: TypeBool}, nil
	case reflect.String:
		return TypeOptions{Type: TypeString}, nil
	case reflect.Int:
		return namedOrScalar(t, TypeInt64, fieldName), nil
	case reflect.Int8:
		return namedOrScalar(t, TypeSByte, fieldName), nil
	case reflect.Int16:
		return namedOrScalar(t, TypeInt16, fieldName), nil
	case reflect.Int32:
		return namedOrScalar(t, TypeInt32, fieldName), nil
	case reflect.Int64:
		return namedOrScalar(t, TypeInt64, fieldName), nil
	case reflect.Uint:
		return namedOrScalar(t, TypeUInt64, fieldName), nil
	case reflect.Uint8:
		return namedOrScalar(t, TypeByte, fieldName), nil
	case reflect.Uint16:
		return namedOrScalar(t, TypeUInt16, fieldName), nil
	case reflect.Uint32:
		return namedOrScalar(t, TypeUInt32, fieldName), nil
	case reflect.Uint64:
		return namedOrScalar(t, TypeUInt64, fieldName), nil
	case reflect.Float32:
		return TypeOptions{Type: TypeFloat32}, nil
	case reflect.Float64:
		return TypeOptions{Type: TypeFloat64}, nil
	case reflect.Slice:
		if t.Elem() == reflect.TypeOf(byte(0)) {
			// A named []byte type still encodes as bytes.
			return TypeOptions{Type: TypeBytes}, nil
		}
		elem, err := typeOptionsFor(t.Elem(), fieldName, scribeTagOptions{}, stack)
		if err != nil {
			return TypeOptions{}, err
		}
		return TypeOptions{Type: TypeArray, Element: &elem}, nil
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return TypeOptions{Type: TypeBytes, FixedLength: t.Len()}, nil
		}
		elem, err := typeOptionsFor(t.Elem(), fieldName, scribeTagOptions{}, stack)
		if err != nil {
			return TypeOptions{}, err
		}
		return TypeOptions{Type: TypeArray, Element: &elem, FixedLength: t.Len()}, nil
	case reflect.Struct:
		rm, err := reflectModelFor(t, stack)
		if err != nil {
			return TypeOptions{}, err
		}
		return TypeOptions{Type: TypeModel, Model: rm.def}, nil
	case reflect.Interface:
		if o.unionName == "" {
			return TypeOptions{}, formatErrorf("Interface field '%s' needs a scribe union=<name> tag (see RegisterUnion).", fieldName)
		}
		entry, ok := lookupUnion(o.unionName)
		if !ok {
			return TypeOptions{}, formatErrorf("Field '%s' refers to unknown union '%s'. Register it with RegisterUnion first.", fieldName, o.unionName)
		}
		return TypeOptions{Type: TypeUnion, Union: entry.def}, nil
	default:
		return TypeOptions{}, formatErrorf("Unsupported field type '%s' for field '%s' in the reflection backend.", t.String(), fieldName)
	}
}

func namedOrScalar(t reflect.Type, scalar, fieldName string) TypeOptions {
	// A named integer type (other than the predeclared aliases, which have
	// no package path of their own... in Go reflect, builtin named types
	// report PkgPath "" for int etc., while user types carry a package path).
	if t.PkgPath() != "" && t.Name() != "" {
		enumDef := &EnumDef{Name: t.String(), Underlying: scalar}
		if vals := enumValuesOf(t); vals != nil {
			enumDef.Values = vals
		}
		return TypeOptions{Type: TypeEnum, Enum: enumDef}
	}
	return TypeOptions{Type: scalar}
}

func enumValuesOf(t reflect.Type) map[string]any {
	// Zero-value probe: build a zero value (and pointer) and ask.
	zeroPtr := reflect.New(t)
	if p, ok := zeroPtr.Interface().(EnumValuesProvider); ok {
		return p.EnumValues()
	}
	if p, ok := zeroPtr.Elem().Interface().(EnumValuesProvider); ok {
		return p.EnumValues()
	}
	return nil
}

// --- union registry ----------------------------------------------------------

type unionEntry struct {
	def      *UnionDef
	byTag    map[uint32]reflect.Type // as registered (value or pointer type)
	byType   map[reflect.Type]uint32 // dynamic type and elem type -> tag
	caseDefs map[uint32]*reflectModel
}

var unionRegistry = struct {
	sync.RWMutex
	byName map[string]*unionEntry
}{byName: make(map[string]*unionEntry)}

// RegisterUnion registers a polymorphic union for reflection-based fields
// tagged `union=<name>`. cases maps wire tags to example case values
// (structs or pointers to structs); the model of each case is derived from
// its scribe tags.
func RegisterUnion(name string, cases map[uint32]any) error {
	if strings.TrimSpace(name) == "" {
		return formatErrorf("Union name must not be null, empty or whitespace.")
	}
	entry := &unionEntry{
		def:      &UnionDef{Name: name, Cases: make(map[uint32]*ModelDef)},
		byTag:    make(map[uint32]reflect.Type),
		byType:   make(map[reflect.Type]uint32),
		caseDefs: make(map[uint32]*reflectModel),
	}
	for tag, example := range cases {
		if tag == 0 {
			return formatErrorf("Union '%s' case tag 0 is reserved.", name)
		}
		t := reflect.TypeOf(example)
		if t == nil {
			return formatErrorf("Union '%s' case %d has a null example.", name, tag)
		}
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return formatErrorf("Union '%s' case %d example must be a struct, got %s.", name, tag, reflect.TypeOf(example).String())
		}
		rm, err := reflectModelFor(t, map[reflect.Type]bool{})
		if err != nil {
			return err
		}
		if _, dup := entry.byType[reflect.TypeOf(example)]; dup {
			return formatErrorf("Union '%s' registers type %s twice.", name, reflect.TypeOf(example).String())
		}
		entry.def.Cases[tag] = rm.def
		entry.byTag[tag] = reflect.TypeOf(example)
		entry.byType[reflect.TypeOf(example)] = tag
		entry.byType[t] = tag
		entry.caseDefs[tag] = rm
	}
	unionRegistry.Lock()
	defer unionRegistry.Unlock()
	if _, exists := unionRegistry.byName[name]; exists {
		return formatErrorf("Union '%s' is already registered. Use a unique name.", name)
	}
	unionRegistry.byName[name] = entry
	return nil
}

func lookupUnion(name string) (*unionEntry, bool) {
	unionRegistry.RLock()
	defer unionRegistry.RUnlock()
	e, ok := unionRegistry.byName[name]
	return e, ok
}

// LookupUnionDef returns the schema definition of a registered union.
func LookupUnionDef(name string) (*UnionDef, bool) {
	e, ok := lookupUnion(name)
	if !ok {
		return nil, false
	}
	return e.def, true
}

// ClearUnions removes every registered union. Exists for test isolation
// (production code should register once at startup).
func ClearUnions() {
	unionRegistry.Lock()
	defer unionRegistry.Unlock()
	unionRegistry.byName = make(map[string]*unionEntry)
}

// --- struct <-> row conversion ------------------------------------------------

func (rm *reflectModel) toRow(rv reflect.Value) (map[string]any, map[string]bool, error) {
	row := make(map[string]any, len(rm.fields))
	present := make(map[string]bool, len(rm.fields))
	for _, rf := range rm.fields {
		fv := fieldByPath(rv, rf.path, false)
		if !fv.IsValid() {
			// Nil embedded pointer on the flatten path: zero value.
			fv = reflect.Zero(rf.elemType)
		} else if rf.isPtr {
			if fv.IsNil() {
				row[rf.def.Name] = nil
				continue
			}
			fv = fv.Elem()
		}
		v, err := convertToRowValue(fv, &rf.def, rf.elemType)
		if err != nil {
			return nil, nil, err
		}
		row[rf.def.Name] = v
		present[rf.def.Name] = true
	}
	return row, present, nil
}

func convertToRowValue(rv reflect.Value, fd *FieldDef, goType reflect.Type) (any, error) {
	rv = derefValue(rv)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil, nil
	}
	switch fd.Type {
	case TypeModel:
		rm, err := reflectModelFor(goType, map[reflect.Type]bool{})
		if err != nil {
			return nil, err
		}
		row, _, err := rm.toRow(rv)
		if err != nil {
			return nil, err
		}
		return row, nil
	case TypeUnion:
		entry, ok := lookupUnion(fd.Union.Name)
		if !ok {
			return nil, formatErrorf("Unknown union '%s'.", fd.Union.Name)
		}
		cv := rv
		for cv.Kind() == reflect.Interface {
			if cv.IsNil() {
				return nil, formatErrorf("Member '%s' expects a union value, got null.", fd.Name)
			}
			cv = cv.Elem()
		}
		tag, found := entry.byType[cv.Type()]
		if !found {
			et := cv.Type()
			for et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			tag, found = entry.byType[et]
			if !found {
				return nil, formatErrorf("Member '%s': runtime type %s is not a case of union '%s'.", fd.Name, cv.Type().String(), fd.Union.Name)
			}
			cv = derefValue(cv)
		} else if cv.Kind() == reflect.Pointer {
			cv = cv.Elem()
		}
		caseRM := entry.caseDefs[tag]
		row, _, err := caseRM.toRow(cv)
		if err != nil {
			return nil, err
		}
		return UnionValue{Tag: tag, Value: row}, nil
	case TypeArray:
		arr := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			v, err := convertToRowValue(rv.Index(i), asFieldDef(fd.Name, fd.Element), rv.Type().Elem())
			if err != nil {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil
	case TypeBytes:
		if rv.Kind() == reflect.Slice {
			if rv.IsNil() {
				return []byte{}, nil
			}
			out := make([]byte, rv.Len())
			reflect.Copy(reflect.ValueOf(out), rv)
			return out, nil
		}
		// [N]byte array.
		out := make([]byte, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = byte(rv.Index(i).Uint())
		}
		return out, nil
	default:
		return scalarRowValue(rv, fd), nil
	}
}

func derefValue(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return v
		}
		v = v.Elem()
	}
	return v
}

func scalarRowValue(rv reflect.Value, fd *FieldDef) any {
	t := UnderlyingOf(&fd.TypeOptions)
	if fd.Type == TypeGuid || t == TypeGuid {
		if g, ok := rv.Interface().(Guid); ok {
			return g
		}
	}
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.String:
		return rv.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v := rv.Int()
		if rv.Type() == typeDuration {
			// time.Duration is nanoseconds; the wire form is .NET ticks
			// (100ns), so convert instead of writing the raw count.
			return TimeSpanFromDuration(time.Duration(v))
		}
		switch t {
		case TypeSByte:
			return int8(v)
		case TypeInt16:
			return int16(v)
		case TypeInt32:
			return int32(v)
		case TypeChar:
			return rune(v)
		default:
			return v
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v := rv.Uint()
		switch t {
		case TypeByte:
			return uint8(v)
		case TypeUInt16:
			return uint16(v)
		case TypeUInt32:
			return uint32(v)
		case TypeFloat16:
			return Float16(uint16(v))
		default:
			return v
		}
	case reflect.Float32:
		return float32(rv.Float())
	case reflect.Float64:
		return rv.Float()
	case reflect.Struct:
		// Special named structs reach here by kind: time.Time, ScribeDecimal,
		// ScribeDateTimeOffset values are carried as-is.
		return rv.Interface()
	case reflect.Array:
		// Guid handled above; other arrays were routed to TypeBytes.
		return rv.Interface()
	default:
		return rv.Interface()
	}
}

// assignRow writes row values into a struct value (settable). present marks
// members that were present on the wire (pointer fields absent on the wire
// stay nil).
func (rm *reflectModel) assignRow(dst reflect.Value, row map[string]any, present map[string]bool) error {
	for _, rf := range rm.fields {
		fv := fieldByPath(dst, rf.path, true)
		if rf.isPtr {
			if !present[rf.def.Name] {
				continue // leave nil
			}
			ptr := reflect.New(rf.elemType)
			if err := assignValue(ptr.Elem(), row[rf.def.Name], &rf.def, rf.elemType); err != nil {
				return err
			}
			fv.Set(ptr)
			continue
		}
		v, ok := row[rf.def.Name]
		if !ok {
			continue
		}
		if err := assignValue(fv, v, &rf.def, rf.elemType); err != nil {
			return err
		}
	}
	return nil
}

// asFieldDef views element type options as a field definition for the
// recursive row converters, which are written against *FieldDef. The
// member name is carried through so error messages stay specific.
func asFieldDef(name string, t *TypeOptions) *FieldDef {
	fd := &FieldDef{Name: name}
	if t != nil {
		fd.TypeOptions = *t
	}
	return fd
}

func assignValue(dst reflect.Value, v any, fd *FieldDef, goType reflect.Type) error {
	if dst.Kind() == reflect.Pointer {
		if v == nil {
			return nil
		}
		ptr := reflect.New(dst.Type().Elem())
		if err := assignValue(ptr.Elem(), v, fd, dst.Type().Elem()); err != nil {
			return err
		}
		dst.Set(ptr)
		return nil
	}
	if fd != nil {
		switch fd.Type {
		case TypeModel:
			row, ok := v.(map[string]any)
			if !ok {
				return formatErrorf("Cannot assign %s to model field of type %s.", valueTypeName(v), goType.String())
			}
			rm, err := reflectModelFor(goType, map[reflect.Type]bool{})
			if err != nil {
				return err
			}
			allPresent := make(map[string]bool, len(row))
			for k := range row {
				allPresent[k] = true
			}
			return rm.assignRow(dst, row, allPresent)
		case TypeUnion:
			uv, ok := v.(UnionValue)
			if !ok {
				return formatErrorf("Cannot assign %s to union field of type %s.", valueTypeName(v), goType.String())
			}
			entry, found := lookupUnion(fd.Union.Name)
			if !found {
				return formatErrorf("Unknown union '%s'.", fd.Union.Name)
			}
			caseType, ok := entry.byTag[uv.Tag]
			if !ok {
				return formatErrorf("Unknown union tag %d for union '%s'.", uv.Tag, fd.Union.Name)
			}
			isPtrCase := caseType.Kind() == reflect.Pointer
			elemT := caseType
			for elemT.Kind() == reflect.Pointer {
				elemT = elemT.Elem()
			}
			var concrete reflect.Value
			if isPtrCase {
				concrete = reflect.New(elemT)
			} else {
				concrete = reflect.New(elemT).Elem()
			}
			caseRM := entry.caseDefs[uv.Tag]
			allPresent := make(map[string]bool, len(uv.Value))
			for k := range uv.Value {
				allPresent[k] = true
			}
			if err := caseRM.assignRow(elemValue(concrete), uv.Value, allPresent); err != nil {
				return err
			}
			// concrete is a pointer when isPtrCase, else an addressable value.
			if isPtrCase {
				dst.Set(concrete)
			} else {
				dst.Set(concrete)
			}
			return nil
		case TypeArray:
			arr, ok := v.([]any)
			if !ok {
				return formatErrorf("Cannot assign %s to array field of type %s.", valueTypeName(v), goType.String())
			}
			if dst.Kind() == reflect.Slice {
				slice := reflect.MakeSlice(dst.Type(), len(arr), len(arr))
				for i, item := range arr {
					if err := assignValue(slice.Index(i), item, asFieldDef(fd.Name, fd.Element), dst.Type().Elem()); err != nil {
						return err
					}
				}
				dst.Set(slice)
				return nil
			}
			// Fixed-size array kind.
			for i, item := range arr {
				if err := assignValue(dst.Index(i), item, asFieldDef(fd.Name, fd.Element), dst.Type().Elem()); err != nil {
					return err
				}
			}
			return nil
		case TypeBytes:
			bs, ok := v.([]byte)
			if !ok {
				return formatErrorf("Cannot assign %s to bytes field of type %s.", valueTypeName(v), goType.String())
			}
			if dst.Kind() == reflect.Slice {
				out := make([]byte, len(bs))
				copy(out, bs)
				dst.Set(reflect.ValueOf(out).Convert(dst.Type()))
				return nil
			}
			for i := 0; i < dst.Len() && i < len(bs); i++ {
				dst.Index(i).SetUint(uint64(bs[i]))
			}
			return nil
		}
	}

	// Scalar assignments by destination kind.
	switch dst.Kind() {
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return formatErrorf("Cannot assign %s to bool field of type %s.", valueTypeName(v), goType.String())
		}
		dst.SetBool(b)
		return nil
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			// char decoded as rune lands here only when the target is a
			// string field tagged kind=char — not a supported shape.
			return formatErrorf("Cannot assign %s to string field of type %s.", valueTypeName(v), goType.String())
		}
		dst.SetString(s)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		// TimeSpan/Float16-named kinds also land here (SetInt works on named
		// integer kinds). Guid is an array kind, handled below.
		if ts, ok := v.(TimeSpan); ok {
			if dst.Type() == typeDuration {
				dst.SetInt(int64(ts.Duration()))
				return nil
			}
			dst.SetInt(int64(ts))
			return nil
		}
		iv, err := toInt64Value(v, "value")
		if err != nil {
			// uint64 values above MaxInt64 for int64-kind destinations.
			uv, uerr := toUint64Value(v, "value")
			if uerr != nil {
				return err
			}
			if dst.OverflowInt(int64(uv)) && uv > uint64(mathMaxInt64) {
				return formatErrorf("Value %d overflows %s.", uv, goType.String())
			}
			dst.SetInt(int64(uv))
			return nil
		}
		if dst.OverflowInt(iv) {
			return formatErrorf("Value %d overflows %s.", iv, goType.String())
		}
		dst.SetInt(iv)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if f16, ok := v.(Float16); ok {
			dst.SetUint(uint64(uint16(f16)))
			return nil
		}
		uv, err := toUint64Value(v, "value")
		if err != nil {
			iv, ierr := toInt64Value(v, "value")
			if ierr != nil {
				return err
			}
			if iv < 0 {
				return formatErrorf("Value %d overflows %s.", iv, goType.String())
			}
			uv = uint64(iv)
		}
		if dst.OverflowUint(uv) {
			return formatErrorf("Value %d overflows %s.", uv, goType.String())
		}
		dst.SetUint(uv)
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := toFloat64Value(v, "value")
		if err != nil {
			return err
		}
		if dst.Kind() == reflect.Float32 && dst.OverflowFloat(f) {
			return formatErrorf("Value %v overflows %s.", f, goType.String())
		}
		dst.SetFloat(f)
		return nil
	case reflect.Struct:
		// time.Time / ScribeDecimal / ScribeDateTimeOffset carried as-is.
		src := reflect.ValueOf(v)
		if src.IsValid() && src.Type().ConvertibleTo(dst.Type()) {
			dst.Set(src.Convert(dst.Type()))
			return nil
		}
		return formatErrorf("Cannot assign %s to field of type %s.", valueTypeName(v), goType.String())
	case reflect.Array:
		src := reflect.ValueOf(v)
		if src.IsValid() && src.Type().ConvertibleTo(dst.Type()) {
			dst.Set(src.Convert(dst.Type()))
			return nil
		}
		return formatErrorf("Cannot assign %s to field of type %s.", valueTypeName(v), goType.String())
	case reflect.Interface:
		src := reflect.ValueOf(v)
		if src.IsValid() && src.Type().AssignableTo(dst.Type()) {
			dst.Set(src)
			return nil
		}
	default:
		src := reflect.ValueOf(v)
		if src.IsValid() && src.Type().ConvertibleTo(dst.Type()) {
			dst.Set(src.Convert(dst.Type()))
			return nil
		}
	}
	return formatErrorf("Cannot assign %s to field of type %s.", valueTypeName(v), goType.String())
}

func elemValue(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}

const mathMaxInt64 = int64(^uint64(0) >> 1)

// --- serialize/deserialize walks (presence-aware) ------------------------------

func (rm *reflectModel) encode(w *WireWriter, rv reflect.Value, options ScribeOptions) error {
	row, present, err := rm.toRow(rv)
	if err != nil {
		return err
	}
	ctx := codecContext{options: options, depth: 0}
	absentStarted := false
	for _, group := range groupFields(sortFields(rm.def.Fields)) {
		if len(group) > 1 || group[0].BitWidth > 0 {
			if absentStarted {
				return formatErrorf("Model '%s': a bit group follows an absent optional member.", rm.def.Name)
			}
			if err := writeBitGroup(w, group, row, rm.def); err != nil {
				return err
			}
			continue
		}
		field := group[0]
		if field.When != "" {
			cond, err := GetWhen(&field, rm.def)
			if err != nil {
				return err
			}
			if !EvaluateWhen(cond, row) {
				continue
			}
		}
		if !present[field.Name] {
			// Absent pointer-optional member: emit no bytes. Everything
			// after it (that is present) must also be optional/absent —
			// enforced by the absentStarted check on present fields.
			absentStarted = true
			continue
		}
		if absentStarted {
			return formatErrorf("Member '%s' in model '%s' is present after an absent optional member; optional pointer fields must be trailing.", field.Name, rm.def.Name)
		}
		env := typedEnv{endian: ResolveEndian(&field.TypeOptions, rm.def), prefix: ResolvePrefix(&field.TypeOptions, rm.def)}
		if err := writeTyped(w, &field.TypeOptions, row[field.Name], env, ctx, row, &field); err != nil {
			return err
		}
		if field.PadAfter > 0 {
			if err := w.WritePadding(field.PadAfter); err != nil {
				return err
			}
		}
	}
	return nil
}

func (rm *reflectModel) decode(r *WireReader, options ScribeOptions) (map[string]any, map[string]bool, error) {
	ctx := codecContext{options: options, depth: 0}
	row := make(map[string]any)
	present := make(map[string]bool)
	groups := groupFields(sortFields(rm.def.Fields))
outer:
	for gi, group := range groups {
		if len(group) > 1 || group[0].BitWidth > 0 {
			if err := readBitGroup(r, group, rm.def, row); err != nil {
				return nil, nil, err
			}
			for _, f := range group {
				present[f.Name] = true
			}
			continue
		}
		field := group[0]
		if field.When != "" {
			cond, err := GetWhen(&field, rm.def)
			if err != nil {
				return nil, nil, err
			}
			if !EvaluateWhen(cond, row) {
				row[field.Name] = DefaultValueFor(&field.TypeOptions)
				continue
			}
		}
		if field.Optional && r.AtEnd() {
			for gj := gi; gj < len(groups); gj++ {
				for _, rest := range groups[gj] {
					row[rest.Name] = DefaultValueFor(&rest.TypeOptions)
				}
			}
			break outer
		}
		env := typedEnv{endian: ResolveEndian(&field.TypeOptions, rm.def), prefix: ResolvePrefix(&field.TypeOptions, rm.def)}
		v, err := readTyped(r, &field.TypeOptions, env, ctx, row, &field)
		if err != nil {
			return nil, nil, err
		}
		row[field.Name] = v
		present[field.Name] = true
		if field.PadAfter > 0 {
			if err := r.Skip(field.PadAfter); err != nil {
				return nil, nil, err
			}
		}
	}
	return row, present, nil
}

func structValueOf(v any) (reflect.Value, *reflectModel, error) {
	if v == nil {
		return reflect.Value{}, nil, formatErrorf("Expected a struct value, got null.")
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, nil, formatErrorf("Expected a non-null struct value, got null %s.", rv.Type().String())
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return reflect.Value{}, nil, formatErrorf("Expected a struct value, got %s.", rv.Type().String())
	}
	rm, err := reflectModelFor(rv.Type(), map[reflect.Type]bool{})
	if err != nil {
		return reflect.Value{}, nil, err
	}
	return rv, rm, nil
}

// Serialize encodes a struct value (with scribe tags) to wire bytes.
func Serialize(v any) ([]byte, error) { return SerializeWithOptions(v, nil) }

// SerializeWithOptions encodes a struct value with explicit options.
func SerializeWithOptions(v any, options *ScribeOptions) ([]byte, error) {
	rv, rm, err := structValueOf(v)
	if err != nil {
		return nil, err
	}
	w := NewWireWriter()
	if err := rm.encode(w, rv, ResolveOptions(options)); err != nil {
		return nil, err
	}
	return w.ToBytes(), nil
}

// Deserialize decodes wire bytes into a new T (struct type with scribe tags).
func Deserialize[T any](data []byte) (T, error) { return DeserializeWithOptions[T](data, nil) }

// DeserializeWithOptions decodes wire bytes into a new T with explicit options.
func DeserializeWithOptions[T any](data []byte, options *ScribeOptions) (T, error) {
	var zero T
	zeroType := reflect.TypeOf(zero)
	if zeroType == nil {
		var probe *T
		zeroType = reflect.TypeOf(probe).Elem()
	}
	out := reflect.New(zeroType)
	if err := decodeInto(data, out.Elem(), options); err != nil {
		return zero, err
	}
	return out.Elem().Interface().(T), nil
}

// UnmarshalInto decodes wire bytes into out, which must be a non-nil pointer
// to a struct with scribe tags.
func UnmarshalInto(data []byte, out any) error { return UnmarshalIntoWithOptions(data, out, nil) }

// UnmarshalIntoWithOptions decodes wire bytes into out with explicit options.
func UnmarshalIntoWithOptions(data []byte, out any, options *ScribeOptions) error {
	if out == nil {
		return formatErrorf("UnmarshalInto expects a non-nil pointer to a struct.")
	}
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return formatErrorf("UnmarshalInto expects a non-nil pointer to a struct, got %s.", rv.Type().String())
	}
	return decodeInto(data, rv.Elem(), options)
}

func decodeInto(data []byte, dst reflect.Value, options *ScribeOptions) error {
	dv := dst
	for dv.Kind() == reflect.Pointer {
		if dv.IsNil() {
			dv.Set(reflect.New(dv.Type().Elem()))
		}
		dv = dv.Elem()
	}
	if dv.Kind() != reflect.Struct {
		return formatErrorf("Deserialize expects a struct type, got %s.", dv.Type().String())
	}
	rm, err := reflectModelFor(dv.Type(), map[reflect.Type]bool{})
	if err != nil {
		return err
	}
	opts := ResolveOptions(options)
	r := NewWireReaderWithMax(data, opts.MaxArrayLength)
	row, present, err := rm.decode(r, opts)
	if err != nil {
		return err
	}
	return rm.assignRow(dv, row, present)
}
