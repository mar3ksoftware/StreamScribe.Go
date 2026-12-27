// Shared type definitions for the StreamScribe describe-once model schema.
// Runtime values and defaults (Endian on members, ScribeLengthPrefix resolution)
// follow the .NET attribute semantics (docs/WIRE-SPEC.md in the .NET repo).
package streamscribe

// Endian is the byte order for multi-byte members: little (the default) or big.
type Endian string

// Byte order constants.
const (
	EndianLittle Endian = "little"
	EndianBig    Endian = "big"
)

// IsLittleEndian reports whether the byte order is little-endian
// (the wire default). The empty string also counts as little-endian, matching
// the unresolved-member default.
func (e Endian) IsLittleEndian() bool { return e != EndianBig }

// ScribeLengthPrefix is the length framing for strings, blobs and collections
// (WIRE-SPEC section 5). The empty string means "not set on the member"
// (the model default, else VarUInt32, applies).
type ScribeLengthPrefix string

// Length prefix constants.
const (
	PrefixVarUInt32 ScribeLengthPrefix = "varUInt32"
	PrefixU8        ScribeLengthPrefix = "u8"
	PrefixU16       ScribeLengthPrefix = "u16"
	PrefixU32       ScribeLengthPrefix = "u32"
	PrefixNone      ScribeLengthPrefix = "none"
)

// ScribeTextEncoding is a text encoding for string members (WIRE-SPEC section 4).
// The empty string means UTF-8.
type ScribeTextEncoding string

// Text encoding constants.
const (
	EncUTF8   ScribeTextEncoding = "utf8"
	EncASCII  ScribeTextEncoding = "ascii"
	EncLatin1 ScribeTextEncoding = "latin1"
	EncUTF16  ScribeTextEncoding = "utf16"
)

// IntFormat is an integer encoding selectable per member (ScribeFormat).
// The empty string means the natural width (FormatDefault).
type IntFormat string

// Integer format constants.
const (
	FormatDefault   IntFormat = "default"
	FormatUInt24    IntFormat = "uint24"
	FormatInt24     IntFormat = "int24"
	FormatUInt48    IntFormat = "uint48"
	FormatInt48     IntFormat = "int48"
	FormatVarUInt32 IntFormat = "varUInt32"
	FormatVarInt32  IntFormat = "varInt32"
	FormatSevenBit  IntFormat = "sevenBit"
)

// Scalar wire type names (WIRE-SPEC section 2). TypeOptions.Type holds one of
// these, or one of the composite names below.
const (
	TypeBool           = "bool"
	TypeByte           = "byte"
	TypeSByte          = "sbyte"
	TypeInt16          = "int16"
	TypeUInt16         = "uint16"
	TypeChar           = "char"
	TypeInt32          = "int32"
	TypeUInt32         = "uint32"
	TypeInt64          = "int64"
	TypeUInt64         = "uint64"
	TypeFloat16        = "float16"
	TypeFloat32        = "float32"
	TypeFloat64        = "float64"
	TypeGuid           = "guid"
	TypeDateTime       = "datetime"
	TypeTimeSpan       = "timespan"
	TypeDateTimeOffset = "datetimeoffset"
	TypeDecimal        = "decimal"
)

// Composite (non-scalar) TypeOptions.Type values.
const (
	TypeString = "string"
	TypeBytes  = "bytes"
	TypeEnum   = "enum"
	TypeModel  = "model"
	TypeUnion  = "union"
	TypeArray  = "array"
	TypeCustom = "custom"
)

// Collection flavor values for layout hashing (TypeOptions.Collection).
const (
	CollectionArray = "array" // default; mirrors the .NET T[] plan kind
	CollectionList  = "list"  // mirrors the .NET List<T> plan kind; wire bytes are identical
)

// HostEndian is the byte order of the host machine (the *Native read/write
// methods use this). Go code normally only needs it through those methods.
var HostEndian Endian = detectHostEndian()

func detectHostEndian() Endian {
	var v uint16 = 1
	b := []byte{byte(v), byte(v >> 8)}
	if b[0] == 1 {
		return EndianLittle
	}
	return EndianBig
}

// HostEndianFunc returns HostEndian.
func HostEndianFunc() Endian { return HostEndian }

// EnumDef is the definition of an enum member: it is encoded as its
// underlying integral type.
type EnumDef struct {
	// Name is the stable (usually .NET full) type name used by layout
	// hashing and schema export. Empty uses the underlying scalar's name.
	Name string
	// Underlying is the scalar type name ("int32", "uint8", ...).
	Underlying string
	// Values optionally maps member names to values, used to resolve `When`
	// literals like "Mode == Fast". Values may be int, int32, int64, uint32
	// or uint64.
	Values map[string]any
}

// ScribeOptions carries the runtime safety caps (mirrors
// ScribeSerializerOptions). A zero field means "use the default"
// (1,000,000 / 64), so the zero value is valid everywhere.
type ScribeOptions struct {
	// MaxArrayLength caps items/bytes per prefixed read. Default 1,000,000.
	MaxArrayLength int
	// MaxDepth caps nested-model depth. Default 64.
	MaxDepth int
}

// DefaultOptions are the resolved defaults.
var DefaultOptions = ScribeOptions{MaxArrayLength: DefaultMaxArrayLength, MaxDepth: DefaultMaxDepth}

// ResolveOptions applies defaults: MaxArrayLength 1,000,000 and MaxDepth 64
// (as in .NET). A nil argument, or a zero field, takes the default.
func ResolveOptions(options *ScribeOptions) ScribeOptions {
	out := DefaultOptions
	if options != nil {
		if options.MaxArrayLength != 0 {
			out.MaxArrayLength = options.MaxArrayLength
		}
		if options.MaxDepth != 0 {
			out.MaxDepth = options.MaxDepth
		}
	}
	return out
}

// ConverterContext is handed to custom converters.
type ConverterContext struct {
	Endian  Endian
	Options ScribeOptions
}

// ScribeConverter is a member-level converter: it owns the member's bytes
// completely (WIRE-SPEC section 11).
type ScribeConverter interface {
	// Name is the stable converter name used by layout hashing. Built-in
	// converters carry their .NET type names; return "" for anonymous ones.
	Name() string
	// Write encodes value (any Go value of the member's type) to the writer.
	Write(w *WireWriter, value any, ctx ConverterContext) error
	// Read decodes one member value from the reader.
	Read(r *WireReader, ctx ConverterContext) (any, error)
}

// TypeOptions holds the options shared by a field and by array elements.
type TypeOptions struct {
	// Type is a scalar type name ("int32", "string", ...) — see the TypeXxx
	// constants.
	Type string
	// Endian is the member byte order; "" inherits (model default, else little).
	Endian Endian
	// Format is an integer format for integral types; "" is the natural width.
	Format IntFormat
	// LengthPrefix is the framing for string/bytes/array; "" inherits.
	LengthPrefix ScribeLengthPrefix
	// TextEncoding is the encoding for string members; "" is UTF-8.
	TextEncoding ScribeTextEncoding
	// FixedLength is an exact byte/element count with no prefix
	// (string/bytes/arrays at field level). 0 means length-prefixed mode.
	FixedLength int
	// Model is the nested model definition (for Type "model").
	Model *ModelDef
	// Union is the union definition (for Type "union").
	Union *UnionDef
	// Enum is the enum definition (for Type "enum").
	Enum *EnumDef
	// Element is the element type (for Type "array").
	Element *TypeOptions
	// ScribeConverter is a custom converter (for Type "custom"; also usable on
	// scalar/string/bytes fields).
	ScribeConverter ScribeConverter
	// Collection is the layout-hash flavor: "array" (default) or "list".
	Collection string
}

// FieldDef is one model member. Members serialize in ascending Order.
type FieldDef struct {
	TypeOptions
	// Name is the member name (row key / struct field name).
	Name string
	// Order is the wire position.
	Order int
	// BitOffset is the bit-field offset within its storage unit (0 = LSB-side start).
	BitOffset int
	// BitWidth turns the member into a bit field when > 0; members sharing
	// one Order with BitWidth set form one unit.
	BitWidth int
	// CountFrom names an earlier integral member supplying the
	// byte/element count. "" means none.
	CountFrom string
	// When is a condition over an earlier member: `Member`,
	// `Member == literal` or `Member != literal`. "" means unconditional.
	When string
	// Optional marks a trailing member that may be absent at end of input.
	Optional bool
	// PadAfter is the number of zero bytes written (and skipped on read)
	// after this member.
	PadAfter int
	// ConverterName names a converter registered with RegisterConverter.
	ConverterName string

	// hasExplicitOrder is internal bookkeeping for the reflection backend
	// (tag-derived orders). It is stripped before a definition is exposed.
	hasExplicitOrder bool
}

// withoutExplicitFlag returns a copy with the internal derivation flag cleared.
func (f FieldDef) withoutExplicitFlag() FieldDef {
	f.hasExplicitOrder = false
	return f
}

// ModelDef is a serializable model definition (the [ScribeSerializable]
// class analogue).
type ModelDef struct {
	Name string
	// Fields are the members in any order; DefineModel sorts them by Order.
	Fields []FieldDef
	// DefaultEndian applies to members without an explicit Endian.
	DefaultEndian Endian
	// DefaultLengthPrefix applies to members without an explicit prefix.
	DefaultLengthPrefix ScribeLengthPrefix
}

// UnionDef is a polymorphic union root: VarUInt32 tag + case payload
// (WIRE-SPEC section 9).
type UnionDef struct {
	Name  string
	Cases map[uint32]*ModelDef
}

// UnionValue is the runtime value of a union member (schema API).
type UnionValue struct {
	Tag   uint32
	Value map[string]any
}

// codecContext is the runtime context threaded through (de)serialization.
type codecContext struct {
	options ScribeOptions
	depth   int
}

// ResolveEndian resolves a member's effective endianness (member, else model
// default, else little).
func ResolveEndian(t *TypeOptions, model *ModelDef) Endian {
	if t.Endian != "" {
		return t.Endian
	}
	if model != nil && model.DefaultEndian != "" {
		return model.DefaultEndian
	}
	return EndianLittle
}

// ResolvePrefix resolves a member's effective length prefix (member, else
// model default, else VarUInt32).
func ResolvePrefix(t *TypeOptions, model *ModelDef) ScribeLengthPrefix {
	if t.LengthPrefix != "" {
		return t.LengthPrefix
	}
	if model != nil && model.DefaultLengthPrefix != "" {
		return model.DefaultLengthPrefix
	}
	return PrefixVarUInt32
}
