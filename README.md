# StreamScribe for Go

[![CI](https://github.com/mar3ksoftware/StreamScribe.Go/actions/workflows/test.yml/badge.svg)](https://github.com/mar3ksoftware/StreamScribe.Go/actions/workflows/test.yml)
[![Go](https://img.shields.io/badge/go-1.21%2B-00ADD8?logo=go)](https://go.dev)
[![Go Reference](https://pkg.go.dev/badge/github.com/mar3ksoftware/streamscribe-go/v3.svg)](https://pkg.go.dev/github.com/mar3ksoftware/streamscribe-go/v3)
[![License: GPL-3.0](https://img.shields.io/badge/License-GPL--3.0-blue.svg)](LICENSE.txt)

**Schema-driven binary serialization for Go — byte-compatible with the .NET implementation.**

Describe a struct once with `scribe:"..."` tags (or define a schema as data), then serialize
to compact `[]byte`s and back. The wire format is shared with
[StreamScribe](https://github.com/mar3ksoftware/StreamScribe) (.NET),
[StreamScribe.TypeScript](https://github.com/mar3ksoftware/StreamScribe.TypeScript) and
[StreamScribe.Python](https://github.com/mar3ksoftware/StreamScribe.Python): a Go service and a
.NET service speaking the same model exchange identical bytes in both directions. The format
contract is the [WIRE-SPEC](https://github.com/mar3ksoftware/StreamScribe/blob/master/docs/WIRE-SPEC.md)
in the .NET repo, locked by frozen golden vectors (`testdata/golden/`) that this port decodes
and re-encodes byte-identically (G1–G8, plus the six .NET golden layout hashes). Zero required
dependencies; Go 1.21 or newer.

```sh
go get github.com/mar3ksoftware/streamscribe-go/v3
```

The `/v3` suffix matches the family versioning (the .NET package is 3.x on NuGet, the
TypeScript package 3.x on npm, the Python package 3.x on PyPI). Until the first release tag
is published, consume it from a clone with a `replace` directive:

```go
replace github.com/mar3ksoftware/streamscribe-go/v3 => ./streamscribe-go
```

## Contents

- [Quick start](#quick-start)
- [Defining models with your structs](#defining-models-with-your-structs)
  - [Tagging fields](#tagging-fields)
  - [Type mapping](#type-mapping)
  - [Enums and `when`](#enums-and-when)
  - [Unions](#unions)
  - [Construction, defaults and absent members](#construction-defaults-and-absent-members)
  - [Evolving a protocol safely](#evolving-a-protocol-safely)
  - [Entry points](#entry-points)
- [Advanced: schema models as data](#advanced-schema-models-as-data)
- [Member encoding details](#member-encoding-details)
  - [Supported member types](#supported-member-types)
  - [Tag grammar and member options](#tag-grammar-and-member-options)
  - [Integer formats](#integer-formats)
  - [Length framing, fixed size and padding](#length-framing-fixed-size-and-padding)
  - [Bit fields](#bit-fields)
  - [Counts from another field](#counts-from-another-field)
  - [Conditional members with `when`](#conditional-members-with-when)
  - [Protocol versioning with `optional` and pointers](#protocol-versioning-with-optional-and-pointers)
  - [Polymorphism with unions](#polymorphism-with-unions)
  - [Protocol handshake with layouts](#protocol-handshake-with-layouts)
  - [String encodings](#string-encodings)
  - [Custom converters](#custom-converters)
  - [Serializing into existing streams](#serializing-into-existing-streams)
  - [Framing a message stream](#framing-a-message-stream)
  - [Tagged envelopes (opt-in)](#tagged-envelopes-opt-in)
  - [Safety limits](#safety-limits)
  - [Diagnostics: baselines and inspection](#diagnostics-baselines-and-inspection)
  - [Exporting schemas](#exporting-schemas)
  - [Error handling](#error-handling)
- [Direct stream operations (no models)](#direct-stream-operations-no-models)
  - [Two-object style: `WireWriter` / `WireReader`](#two-object-style-wirewriter--wirereader)
  - [One-object style: `MutableStream` / `ImmutableStream` / `StreamBuilder`](#one-object-style-mutablestream--immutablestream--streambuilder)
  - [Endianness, cursors, checksums](#endianness-cursors-checksums)
  - [Bit helpers, chunks, pointer](#bit-helpers-chunks-pointer)
  - [Name mapping from .NET](#name-mapping-from-net)
- [Parity with the .NET implementation](#parity-with-the-net-implementation)
- [API summary](#api-summary)
- [3.3.0 additions](#330-additions)
- [Build and test](#build-and-test)
- [Project layout](#project-layout)
- [Part of the StreamScribe family](#part-of-the-streamscribe-family)
- [License](#license)

## Quick start

Reflection models — the Go analogue of .NET's `[ScribeSerializable]` classes. Tag a struct,
then serialize values directly:

```go
package main

import (
	"fmt"

	streamscribe "github.com/mar3ksoftware/streamscribe-go/v3"
)

type Player struct {
	Health int32   `scribe:"0"`
	Name   string  `scribe:"1"`
	Scores []int32 `scribe:"2"`
}

func main() {
	data, err := streamscribe.Serialize(Player{Health: 87, Name: "Nova", Scores: []int32{1, 2, 3}})
	if err != nil {
		panic(err)
	}
	back, err := streamscribe.Deserialize[Player](data)
	if err != nil {
		panic(err)
	}
	fmt.Println(back.Health, back.Name, back.Scores) // 87 Nova [1 2 3]
}
```

In .NET the same model is a `[ScribeSerializable]` class — the bytes are interchangeable.
The tag order is the wire contract: fields serialize in ascending order (the integer before
the comma), whatever order the struct declares them in.

## Defining models with your structs

### Tagging fields

Every serialized field carries a `scribe:"..."` tag whose first element is the wire order,
followed by comma-separated `key=value` options:

```go
type ReflectPlayer struct {
	Name  string   `scribe:"0,prefix=u16"`     // u16 length prefix instead of the default varUInt32
	Level int32    `scribe:"1,format=varint"`  // varint encoding instead of fixed width
	Gold  uint64   `scribe:"2"`                // plain fixed-width member
	Alive bool     `scribe:"3"`
	Pos   [2]int32 `scribe:"4"`                // fixed array: exact element count, no prefix
}
```

The full tag grammar — every key (`endian`, `format`, `prefix`, `when`, `countFrom`-style
options, `flatten`, converters, `kind=...` overrides) and its validation rules — is in
[Tag grammar and member options](#tag-grammar-and-member-options) below. The patterns you
will reach for most:

```go
type ModePacket struct {
	Mode  Mode   `scribe:"0"`
	Extra string `scribe:"1,when=Mode == On"` // present only when Mode is On
}

type Profile struct {
	Name string  `scribe:"0"`
	Nick *string `scribe:"1"` // pointer = trailing optional: nil writes nothing
}
```

Rules that matter in practice:

- **Order is required and unique** (shared only inside bit-field groups). Untagged exported
  fields are ignored; tag a field with `-` to exclude it explicitly.
- **Field names are the wire names.** Renaming a struct field renames the wire member —
  layout hashes and baselines will (correctly) complain.
- **Pointer fields are trailing optionals.** A nil pointer writes no bytes and reads back as
  nil; a present value after an absent optional is an error
  (`present after an absent optional`). Only trailing pointers may be nil — a nil
  middle field fails serialization instead of silently corrupting the stream.
- **Embedded structs splice with `flatten`** (`scribe:"flatten"`): the embedded struct's
  tagged fields become members of the outer model at their own orders — see
  [Tag grammar and member options](#tag-grammar-and-member-options).

### Type mapping

Go types map to wire types by kind. The full matrix (framing, encodings, limits) is in
[Supported member types](#supported-member-types); the everyday mapping:

| Go type | Wire type | Notes |
|---|---|---|
| `bool` | `bool` | |
| `int8`…`int64`, `uint8`…`uint64` | matching fixed-width ints | Named int types encode as their underlying kind (enums included, below) |
| `float32`, `float64`, `Float16` | `float32` / `float64` / `float16` | |
| `string` | `string` | Length-prefixed UTF-8 by default |
| `[]byte` | `bytes` | Raw, length-prefixed |
| `[]T`, `[N]T` | `array` of `T` | Fixed arrays write the exact element count with no prefix |
| nested struct (tagged fields) | `model` | Inline, in field order; slices of structs work the same way |
| `Guid`, `ScribeDecimal`, `TimeSpan`, `ScribeDateTimeOffset` | `guid` / `decimal` / `timespan` / `datetimeoffset` | Port value types (`ParseGuid`, `ParseDecimal`, …) |
| `time.Time` | `datetime` | UTC milliseconds |
| `time.Duration` | `timespan` | Ticks |
| `rune` | `char` (with `kind=char`) | One UTF-16 code unit |
| `*T` | trailing-optional `T` | Nil = absent (see above) |
| `any` with `union=Name` | `union` | Registered cases, below |

Nested structs and slices of structs need no registration — the reflection layer walks the
tag tree:

```go
type Point struct {
	X int32 `scribe:"0"`
	Y int32 `scribe:"1"`
}

type Drawing struct {
	Title  string  `scribe:"0"`
	Origin Point   `scribe:"1"`
	Points []Point `scribe:"2"`
}
```

### Enums and `when`

A named integer type is an enum member. If you use it in `when` literals, supply the names
by implementing the provider interface — the names are string literals in conditions
(`when=Mode == On`), and the map values are the wire values:

```go
type Mode int32

const (
	ModeOff Mode = iota
	ModeOn
)

func (m Mode) EnumValues() map[string]any {
	return map[string]any{"Off": int32(ModeOff), "On": int32(ModeOn)}
}

type ModePacket struct {
	Mode  Mode   `scribe:"0"`
	Extra string `scribe:"1,when=Mode == On"`
}
```

When the condition is false, `Extra` writes no bytes and reads back as the zero value
(`""`) — presence is not distinguishable from the default, in every port. See
[Conditional members with `when`](#conditional-members-with-when).

### Unions

Polymorphic fields are `any` fields tagged with a registered union name. Registration maps
discriminator tags to zero-value case structs (value or pointer form decides the decoded
Go type):

```go
type Circle struct {
	Radius float64 `scribe:"0"`
}

type Label struct {
	Text string `scribe:"0"`
}

type ShapeHolder struct {
	Shape any `scribe:"0,union=Shape"`
}

streamscribe.RegisterUnion("Shape", map[uint32]any{
	1: Circle{},
	2: &Label{},
})

back, _ := streamscribe.Deserialize[ShapeHolder](data)
circle := back.Shape.(Circle) // type-assert to the case you expect
```

`LookupUnionDef(name)` returns the derived `UnionDef` for schema tooling;
`ClearUnions()` resets the registry (tests). Full rules are in
[Polymorphism with unions](#polymorphism-with-unions).

### Construction, defaults and absent members

`Deserialize[T]` starts from the zero value of `T` and assigns present members — no
constructors run beyond Go zero values, so give your structs meaningful zero states.
`UnmarshalInto(data, &v)` fills an existing value instead (absent members keep whatever
`v` already holds). Absent members arise from:

- **`when`-gated fields** whose condition is false → zero value on read.
- **Trailing nil pointers** (or truncated input at a trailing pointer) → nil on read. This
  is also exactly how older payloads missing newer trailing fields decode — the protocol
  versioning mechanism. Keep new fields trailing (pointer or `optional`, see
  [Protocol versioning with `optional` and pointers](#protocol-versioning-with-optional-and-pointers)).

### Evolving a protocol safely

- **Append, never renumber.** Tag integers are the wire contract; renaming a field or
  changing its type/framing is breaking (field names feed layout hashing).
- **New fields go last** as trailing optionals/pointers or behind a `when` gate.
- **Lock the format in tests** with a baseline — see
  [Diagnostics: baselines and inspection](#diagnostics-baselines-and-inspection).

### Entry points

| Call | Returns | Notes |
|---|---|---|
| `Serialize(v)` / `SerializeWithOptions(v, opts)` | `[]byte, error` | Struct value (or pointer) → wire bytes |
| `Deserialize[T](data)` / `DeserializeWithOptions[T](data, opts)` | `T, error` | Zero value + present members |
| `UnmarshalInto(data, out)` / `...WithOptions` | `error` | Fill an existing struct; absent members keep current values |
| `ModelDefFor(v)` | `(*ModelDef, error)` | The derived, validated schema for layout/schema tooling |
| `RegisterUnion(name, cases)` / `LookupUnionDef(name)` / `ClearUnions()` | `error` / `(*UnionDef, bool)` / — | Union registry (above) |

Reflection plans are cached per struct type after first use, and every reflection model
produces byte-identical output to the equivalent schema model — the test suite asserts
parity in both directions for each case above.

## Advanced: schema models as data

The schema-as-data API (`DefineModel`, `SerializeModel`, `DeserializeModel`) encodes the
same wire format from `ModelDef`/`FieldDef` values and `map[string]any` rows — no struct
tags involved. It is the right tool when schemas are dynamic or generated (IDL documents,
persisted definitions, protocol bridges, tests that feed rows from JSON), and it is the
surface the cross-language conformance corpus exercises:

```go
schema, err := streamscribe.DefineModel(streamscribe.ModelDef{
	Name: "Player",
	Fields: []streamscribe.FieldDef{
		{Name: "Id", Order: 0, Type: streamscribe.TypeInt32},
		{Name: "Name", Order: 1, Type: streamscribe.TypeString},
	},
})
// rows are map[string]any{"Id": int32(42), "Name": "Nova"}
data, err := streamscribe.SerializeModel(schema, row)
back, err := streamscribe.DeserializeModel(schema, data)
```

`DefineModel` validates (duplicate orders outside bit groups, bit widths,
`when`/`countFrom` sources, converter shapes) and returns an error instead of producing a
broken plan. For hand-written domain types, struct tags are the better default: the schema
is derived from the struct you already have, and
[ModelDefFor](#entry-points) bridges back to the schema world when tooling needs it.

## Member encoding details

### Supported member types

| Wire type (`TypeXxx`) | Go value (schema rows) | Reflection (struct field) | Notes |
|---|---|---|---|
| `TypeBool`, `TypeByte`, `TypeSByte`, `TypeInt16`, `TypeUInt16`, `TypeInt32`, `TypeUInt32` | `bool`, `uint8`, `int8`, `int16`, `uint16`, `int32`, `uint32` | same-named Go types | fixed width, member `Endian` |
| `TypeChar` | `rune` | `rune` (tag `kind=char`; a plain `rune` field is int32 unless overridden) | low 16 bits written |
| `TypeInt64`, `TypeUInt64` | `int64`, `uint64` | `int64`/`uint`, `uint64` (plain `int` maps to the int64 kind, `uint` to uint64) | |
| `TypeFloat16`, `TypeFloat32`, `TypeFloat64` | `Float16`, `float32`, `float64` | `Float16`, `float32`, `float64` | `Float16` is a bits wrapper type |
| `TypeGuid` | `Guid` ([16]byte, .NET order) | `Guid` | `ParseGuid`/`String`/`NewGuid` helpers |
| `TypeDateTime` | `time.Time` | `time.Time` | Unix milliseconds on the wire; sub-ms truncates |
| `TypeTimeSpan` | `TimeSpan` (ticks) | `TimeSpan` or `time.Duration` (converted ns→ticks) | ticks are 100ns units, distinct from `Duration` |
| `TypeDateTimeOffset` | `ScribeDateTimeOffset` | `ScribeDateTimeOffset` | UTC ticks + offset minutes; `DateTimeOffsetFromTime` helper |
| `TypeDecimal` | `ScribeDecimal` | `ScribeDecimal` | 96-bit mantissa + scale; `ParseDecimal`/`String()` exact |
| `TypeString` | `string` | `string` | byte-length prefixed (or fixed/countFrom) |
| `TypeBytes` | `[]byte` | `[]byte`, `[N]byte` (fixed) | byte-length prefixed (or fixed/countFrom) |
| `TypeEnum` | underlying sized integer | named integer type (enum kind) | needs `EnumDef{Underlying, Name?, Values?}`; reflection reads `EnumValues()` if implemented |
| `TypeModel` | `map[string]any` | nested struct (or pointer to struct) | needs `Model` |
| `TypeUnion` | `UnionValue{Tag, Value}` | `any` field with `union=name` tag (see [Unions](#polymorphism-with-unions)) | needs `Union` |
| `TypeArray` | `[]any` | slice or fixed array | needs `Element` |
| `TypeCustom` | converter-defined | named converter via tag | needs `ScribeConverter` or `ConverterName` |

Reflection inference additionally maps: sized ints to their same-named kinds
(`int8`→sbyte, `uint8`→byte, …), named integer types to enums (name = Go type string),
slices to arrays, structs to nested models, pointers to trailing optionals, and
`Float16`/`ScribeDecimal`/`Guid`/`TimeSpan`/`ScribeDateTimeOffset`/`time.Time` fields by exact type.

### Tag grammar and member options

Reflection tags mirror the schema fields one-to-one (comma-separated; first token may
be a bare order):

```go
Health int32    `scribe:"0"`
Name   string   `scribe:"1,prefix=u16,endian=big,encoding=utf16"`
Scores []int32  `scribe:"2"`
Gold   uint64   `scribe:"3,format=uint48"`
Tag    [4]byte  `scribe:"4"`                      // fixed via [N]byte inference
Nick   *string  `scribe:"5"`                      // pointer = trailing optional
Addr   Address  `scribe:"6"`
Shape  any      `scribe:"7,union=Shape"`
```

| Tag token | Schema field | Meaning |
|---|---|---|
| `3` (bare number) or `order=3` | `Order` | Wire position; ascending order defines the layout |
| `endian=big` | `TypeOptions.Endian` | `'big'`/`'be'` or little; also selects U16/U32 prefix order and UTF-16 byte order |
| `format=varint` | `TypeOptions.Format` | 24/48-bit packing or varints (see below); `varint` = VarUInt32 |
| `prefix=u16` | `TypeOptions.LengthPrefix` | How the length/count is framed (see below) |
| `encoding=utf16` | `TypeOptions.TextEncoding` | `'utf8'`, `'ascii'`, `'latin1'`, `'utf16'` |
| `fixed=16` | `TypeOptions.FixedLength` / field `FixedLength` | Exact byte/element count; no prefix written |
| `countfrom=Length` | `FieldDef.CountFrom` | Count from an earlier integral member |
| `when=HasAddress` | `FieldDef.When` | Present only when the condition holds (see below) |
| `optional` | `FieldDef.Optional` | Trailing member may be absent (see [versioning](#protocol-versioning-with-optional-and-pointers)) |
| `pad=4` | `FieldDef.PadAfter` | Zero bytes after the member |
| `bitoffset=2,bitwidth=3` | `FieldDef.BitOffset/BitWidth` | Packs the member into a shared bit unit |
| `converter=name` | `FieldDef.ConverterName` | Named converter from `RegisterConverter` |
| `union=Shape` | `TypeOptions.Union` | Polymorphic union (interface fields) |
| `kind=char` | `TypeOptions.Type` | Override the inferred kind |
| `collection=list` | `TypeOptions.Collection` | `'list'` fingerprint-matches a .NET `List<T>` twin (wire identical) |
| `-` | — | Skip the field |

Schema-side, all options live on `FieldDef`/`TypeOptions` (the `[ScribeField]` analogue);
model-level defaults are `ModelDef.DefaultEndian` / `DefaultLengthPrefix`.

### Integer formats

`format` on integral (and enum) members — the `ScribeFormat` analogue. Formats are only
valid on integral types; anything else is a model error:

| `FormatXxx` / tag value | Encoding |
|---|---|
| `FormatDefault` (`default`) | the type's fixed width |
| `FormatUInt24` / `FormatInt24` (`uint24`/`int24`) | 3 bytes, member endian |
| `FormatUInt48` / `FormatInt48` (`uint48`/`int48`) | 6 bytes, member endian |
| `FormatVarUInt32` (`varint`) | unsigned LEB128 |
| `FormatVarInt32` (`varint32`) | zigzag + LEB128 |
| `FormatSevenBit` (`sevenbit`) | 7-bit encoded int, `BinaryWriter`-compatible |

```go
Port  uint32 `scribe:"0,format=uint24,endian=big"`
Delta int32  `scribe:"1,format=varint32"`
```

### Length framing, fixed size and padding

For `string`, `bytes` and collections, exactly one framing mode applies:

- **Length prefix** (default): `PrefixVarUInt32 | PrefixU8 | PrefixU16 | PrefixU32 | PrefixNone`.
  Lengths are byte counts for strings/blobs and element counts for collections.
  `PrefixNone` only makes sense with `countFrom`/`fixedLength` (or a trailing member
  read to end).
- **Fixed size**: `FixedLength: n` — no prefix; strings/blobs are zero-padded (or, for
  fixed text, cut at the first NUL on read) to exactly `n` bytes; collections must have
  exactly `n` elements.
- **`countFrom`**: the count comes from an earlier integral member (see below).

`PadAfter: n` writes `n` zero bytes after the member and skips them on read — the
reserved-field pattern for protocol evolution.

### Bit fields

Members sharing an `order` with `bitWidth` set pack into one 1/2/4/8-byte unit at their
offsets (chosen by the highest bit used), in the group's endianness:

```go
type Header struct {
	Kind  uint32 `scribe:"0,bitoffset=0,bitwidth=2"`
	Flags uint32 `scribe:"0,bitoffset=2,bitwidth=3"`
	Armed bool   `scribe:"0,bitoffset=5,bitwidth=1"` // bool bits are exactly 1
}
raw, _ := streamscribe.Serialize(Header{Kind: 3, Flags: 5, Armed: true}) // one byte: 0x37
```

Bit groups validate widths, signed ranges and endianness consistency at definition
time (reflection derives the model eagerly on first use, like `DefineModel`); values
that don't fit their field error on write. This is the declarative form of the
[BitPack helpers](#bit-helpers-chunks-pointer) — wire bytes are identical.

### Counts from another field

```go
type Frame struct {
	Length  uint32 `scribe:"0"`
	Payload []byte `scribe:"1,countfrom=Length"`
}
```

On write, `Length` must equal the actual payload length (`CountFrom` mismatch errors)
and counts are cap-checked against `MaxArrayLength` on read.

### Conditional members with `when`

```go
type Mode uint8

const (
	ModeIdle Mode = iota
	ModeFast
)

func (m Mode) EnumValues() map[string]any {
	return map[string]any{"Idle": 0, "Fast": 1}
}

type Packet struct {
	HasPayload bool   `scribe:"0"`
	Payload    int32  `scribe:"1,when=HasPayload"`
	Mode       Mode   `scribe:"2"`
	Turbo      uint16 `scribe:"3,when=Mode == Fast"`
	Count      int32  `scribe:"4"`
	Tail       int32  `scribe:"5,when=Count != 0"`
}
```

Grammar: bare member (truthy: bool true, enum/integral non-zero), or
`Member == literal` / `Member != literal` where the literal is a decimal/hex integer or
an enum name. The source must be an earlier member. Absent conditional members read
back as the type default (no error) — everywhere, including nested models. In the
schema API the source enum needs `EnumDef.Values`; in reflection, implement
`EnumValues() map[string]any` on the named type (values may be `int`, `int32`, `int64`,
`uint32` or `uint64`).

### Protocol versioning with `optional` and pointers

Trailing members marked `optional` may be absent at end of input; everything after the
first absent optional also fills defaults. This is the protocol-evolution mechanism:
ship v2 fields as trailing optionals and v1 readers keep working.

In reflection models, **pointer fields are the optional members**: a nil pointer emits
no bytes, an absent-at-end pointer stays nil on read, and a present member after an
absent one is an error (optionals must be trailing). In the schema API, `Optional: true`
members are *written* whenever the row carries them (a missing row key writes the type
default) and *read* as defaults when the input ends first — exactly like .NET, where
the value always exists in the object.

```go
type Profile struct {
	Name string  `scribe:"0"`
	Nick *string `scribe:"1"` // trailing optional; nil = absent on the wire
}
```

```go
// Schema equivalent:
Nick := streamscribe.FieldDef{Name: "Nick", Order: 1, Optional: true,
	TypeOptions: streamscribe.TypeOptions{Type: streamscribe.TypeString}}
```

### Polymorphism with unions

```go
type Circle struct {
	Radius float64 `scribe:"0"`
}

type Label struct {
	Text string `scribe:"0"`
}

type ShapeHolder struct {
	Shape any `scribe:"0,union=Shape"`
}

func init() {
	_ = streamscribe.RegisterUnion("Shape", map[uint32]any{
		1: Circle{},
		2: &Label{},
	})
}

data, err := streamscribe.Serialize(ShapeHolder{Shape: &Label{Text: "hi"}})
back, err := streamscribe.Deserialize[ShapeHolder](data)
label := back.Shape.(*Label) // *Label, because case 2 was registered as a pointer
```

Schema-side equivalent: `SerializeUnion(unionDef, UnionValue{Tag: 2, Value: row}, nil)` /
`DeserializeUnion`, or a `TypeUnion` member whose row value is a `UnionValue`. A union is
a `VarUInt32` tag + the case model payload. Unknown tags and unrepresentable runtime
values error — version skew is loud, never silent. Unions cannot nest inside unions.
`RegisterUnion` errors on duplicate names/tags and tag 0; `ClearUnions()` exists for
test isolation.

### Protocol handshake with layouts

```go
playerDef, _ := streamscribe.ModelDefFor(Player{})
dump, _ := streamscribe.DumpLayout(&playerDef)
// Player (3 members)
//   [0] Health : System.Int32, Little
//   [1] Name : System.String, Little, prefix VarUInt32
//   [2] Scores : System.Int32[], Little, prefix VarUInt32

fp, err := streamscribe.LayoutHash(&playerDef)        // 16 hex chars, FNV-1a over the resolved layout
err = streamscribe.EnsureCompatible(&playerDef, peerFingerprint) // *ScribeHandshakeError on mismatch
fp2, err := streamscribe.Fingerprint(&playerDef)      // string form for wire headers
```

The hash covers everything that affects wire bytes — order, kinds, CLR type names,
endianness, formats, framing, bit packing, `countFrom`/`when` targets, optionality,
padding, text encoding, converters (named converters hash as `named:<name>`) — but
**not** member names, so renames are free. For hashes to match a .NET peer, models and
enums need their .NET full names (`Name: "MyApp.Messages.PlayerState"`) and
`Collection: CollectionList` on fields that are `List<T>` in .NET. The six .NET golden
hashes are reproduced exactly (verified in the test suite).

### String encodings

`TextEncoding: EncUTF8 | EncASCII | EncLatin1 | EncUTF16` (default UTF-8; tag
`encoding=utf16`). Lengths are always encoded **byte** counts. Unmappable characters
become `?` on encode (like the .NET fallback encoders); invalid sequences are replaced
on decode (byte-wise, U+FFFD per bad byte). UTF-16 uses the member endianness.
Fixed-size strings are cut at the first NUL (UTF-16: first zero code unit), so zero
padding written by the encoder is not part of the string.

### Custom converters

A converter owns its member's bytes completely (WIRE-SPEC §11) — it receives the raw
`*WireWriter`/`*WireReader` via the `ScribeConverter` interface, which is where the
direct-operations layer shines:

```go
type UnixSecondsConverter struct{}

func (UnixSecondsConverter) Name() string { return "unix-seconds" }

func (UnixSecondsConverter) Write(w *streamscribe.WireWriter, value any, ctx streamscribe.ConverterContext) error {
	t := value.(time.Time)
	w.WriteInt64(t.Unix(), ctx.Endian)
	return nil
}

func (UnixSecondsConverter) Read(r *streamscribe.WireReader, ctx streamscribe.ConverterContext) (any, error) {
	sec, err := r.ReadInt64(ctx.Endian)
	if err != nil {
		return nil, err
	}
	return time.Unix(sec, 0).UTC(), nil
}
```

Register it by name and reference it from a tag (the `ScribeConverters.Register`
analogue, including full field-option parity: the layout hash covers `named:<name>`):

```go
_ = streamscribe.RegisterConverter("unix-seconds", UnixSecondsConverter{}, streamscribe.TypeDateTime)

type Event struct {
	At time.Time `scribe:"0,converter=unix-seconds"`
}
```

(Attributes in .NET cannot hold lambdas, so .NET resolves named converters from a
runtime registry too — same trade-off, same semantics.) Schema-side, set
`FieldDef.ConverterName`, or attach a `ScribeConverter` instance directly on `TypeOptions`.

Built-ins:

- `CRC32Converter` — the member holds the IEEE CRC-32 of every preceding byte; mismatch
  on read errors (`CRC32 mismatch at position …: stored 0x…, computed 0x….`).
- `LZ4Converter` / `MakeLZ4Converter(maxArrayLength)` — LZ4 block, framed as
  `VarUInt32 originalLength + VarUInt32 compressedLength + block` (empty = two zero
  prefixes), with the same caps and error messages as .NET. The encoder here uses a
  hash-table match finder; its bytes are valid LZ4 that every StreamScribe decoder
  reads, but are not byte-identical to the .NET encoder's choices.
- `MakeBrotliConverter(maxArrayLength, codec)` / `BrotliConverter` — Brotli stream,
  framed as `VarUInt32 compressedLength + bytes`, caps/errors mirroring
  `ScribeBrotliConverter`. **Go's standard library has no Brotli codec**, so a codec is
  required; the default `BrotliConverter` has a nil codec and fails with a clear
  "codec unavailable" error. Three-line adapter over
  [`github.com/andybalholm/brotli`](https://github.com/andybalholm/brotli):

  ```go
  type brotliCodec struct{}

  func (brotliCodec) Compress(data []byte) ([]byte, error) {
  	var buf bytes.Buffer
  	w := brotli.NewWriter(&buf)
  	if _, err := w.Write(data); err != nil {
  		return nil, err
  	}
  	if err := w.Close(); err != nil {
  		return nil, err
  	}
  	return buf.Bytes(), nil
  }

  func (brotliCodec) Decompress(data []byte, maxOutputLength int) ([]byte, error) {
  	out, err := io.ReadAll(io.LimitReader(brotli.NewReader(bytes.NewReader(data)), int64(maxOutputLength)+1))
  	if err != nil {
  		return nil, err
  	}
  	if len(out) > maxOutputLength {
  		return nil, fmt.Errorf("brotli output exceeds %d bytes", maxOutputLength)
  	}
  	return out, nil
  }

  converter := streamscribe.MakeBrotliConverter(1_000_000, brotliCodec{})
  ```

  Brotli encoders are not byte-identical across implementations; decoders are
  interoperable both ways (.NET-produced streams decode here and vice versa).

### Serializing into existing streams

```go
stream := streamscribe.NewMutableStream(nil)
_ = stream.WriteUInt8(0xee)                                       // your own header byte…
err := streamscribe.WriteObjectToStream(stream, &playerDef, row, nil) // …then the model, same stream
size, err := streamscribe.SerializedSize(&playerDef, row, nil)    // exact wire size in bytes
_ = stream.MoveTo(1)
back, err := streamscribe.ReadObjectFromStream(stream, &playerDef, nil) // read from the cursor
```

`Serialize`/`SerializeModel` allocate; `WriteObject`/`WriteObjectToStream` and
`ReadObject`/`ReadObjectFromStream` work on an existing `*WireWriter`/`*WireReader`/
`*MutableStream` at its current cursor (the `ScribeStreamExtensions.WriteObject/ReadObject`
analogue). Note `SerializedSize` serializes into a scratch buffer to measure — it
allocates the payload once (unlike .NET's counting pass).

### Framing a message stream

Length-prefixed transport framing (WIRE-SPEC §14) over `io.Writer`/`io.Reader`:
`UInt32LE length + payload` by default, cap-checked on read (`MaxArrayLength`); a clean
EOF ends a stream, a truncated frame errors. The length prefix is configurable for
byte-oriented transports whose frames carry 1- or 2-byte lengths: pass a
`ScribeFramingOptions{LengthPrefix: FrameU8 | FrameU16 | FrameU32, Endian: …}` — writers error
when a payload exceeds the selected prefix's maximum, and the default remains
byte-identical. This is the pipe you put on a socket between the
[direct operations](#direct-stream-operations-no-models):

```go
var buf bytes.Buffer
err := streamscribe.WriteModelFrame(&buf, &playerDef, row, nil, nil) // model + frame in one call
err = streamscribe.WriteFrame(&buf, payload, nil)                     // raw payload frames
frames, err := streamscribe.ReadAllFrames(bytes.NewReader(buf.Bytes()), nil, nil)
err = streamscribe.ReadModels(conn, &playerDef, nil, nil, func(row map[string]any) error {
	return handle(row)
})
first, err := streamscribe.ReadFrame(r, nil, nil)              // (*ScribeTruncatedInputError) on partial frames
one, err := streamscribe.ReadModelFrame(r, &playerDef, nil, nil)
```

Sync `[]byte` helpers (`WriteMessageFrame` onto a `*WireWriter`, `ReadMessageFrames`)
cover the no-IO case. There is no context-cancellation surface: pass a connection with
its own deadlines (`net.Conn` SetReadDeadline) instead of .NET's `CancellationToken`.

### Tagged envelopes (opt-in)

Independently versioned fields: `UInt32LE tag + UInt32LE length + payload` entries,
strictly increasing tags, tag 0 reserved. Known tags are returned; unknown tags are
skipped (forward compatibility); reserved/retired tags can be refused on read and are
rejected on write:

```go
data, err := streamscribe.WriteTagged([]streamscribe.TaggedEntry{
	{Tag: 1, Payload: payloadA},
	{Tag: 2, Payload: payloadB},
}, nil)
fields, err := streamscribe.ReadTagged(data, &streamscribe.TaggedOptions{
	KnownTags:     []uint32{1},
	ReservedTags:  []uint32{3},
})
payload := fields[1]
```

`ReadTaggedWithOptions(data, taggedOpts, limits)` additionally takes `*ScribeOptions`.

### Safety limits

```go
opts := &streamscribe.ScribeOptions{MaxArrayLength: 100, MaxDepth: 8}
data, err := streamscribe.SerializeWithOptions(player, opts)
back, err := streamscribe.DeserializeWithOptions[Player](data, opts)
```

Defaults match .NET's `ScribeSerializerOptions`: `MaxArrayLength` 1,000,000 (per
prefixed read — strings, blobs, collections, frame lengths) and `MaxDepth` 64 (nested
models). A zero field (or nil options) takes the default, so the zero value is valid
everywhere. Corrupt input cannot force huge allocations past these caps.

### Diagnostics: baselines and inspection

```go
baseline, err := streamscribe.DumpBaseline(&playerDef)             // checked-in text snapshot of the layout
err = streamscribe.VerifyBaseline(baseline, &playerDef)            // errors listing evolution problems
same, err := streamscribe.BaselinesMatch(fileText, baseline)
text, err := streamscribe.Inspect(&playerDef, data, nil)           // annotated dump, never fails on bad data
entries, err := streamscribe.InspectEntries(&playerDef, data, nil) // structured rows behind the dump (spans, previews, markers)
frames := streamscribe.ScanFrames(captureBytes, nil)               // where each frame starts; flags a truncated tail, never fails
fields := streamscribe.ScanTaggedFields(messageBytes)              // same for one tagged envelope (tags, spans, out-of-order)
```

Baselines use the identical text format and evolution policy as .NET's
`ScribeDebug.DumpBaseline/VerifyBaseline`: removals, renumbering, union-case changes
and new **required** members fail; added optional members and new types pass — wire
`Player` v2 as trailing optionals and old baselines keep verifying.
`Inspect` mirrors `ScribeDebug.Inspect`: byte spans, decoded values, bit-field and
endian annotations, `<absent: …>` markers for skipped/absent members, and
`<truncated: …>` instead of erroring (capped at 20,000 lines).
`InspectEntries` returns the same walk as data (`Offset`/`EndOffset`/`Path`/
`Description`/`Preview`/`IsMarker`, markers at `-1`) for custom renderers such
as hex viewers. `ScanFrames`/`ScanTaggedFields` are the diagnostic scanners
behind capture tooling: they report offsets, header sizes, and declared
lengths, flag a truncated (or, for tagged, out-of-order) final entry, and
never fail on malformed input.

### Exporting schemas

```go
jsonSchema, err := streamscribe.ToJSONSchema(&playerDef) // JSON Schema draft 2020-12 (JSON projection, $defs for nested)
tsTypes, err := streamscribe.ToTypeScript(&playerDef)    // `export interface Player { ... }`
```

Same output contract as .NET's `ScribeSchema` (verified against its test assertions):
enums are numeric, `bigint`-kind fields are integers, `bytes` is base64/`Uint8Array`,
optionals leave `required`, unions are `oneOf` with `$ref` case definitions. Note the
schema describes the *JSON projection* of values, not the bytes themselves.
Enum literal lists in schemas need `EnumDef.Values` (for reflection models, the
`EnumValues()` provider supplies them).

### Error handling

All library errors are concrete types; match them with `errors.As` (or the
`IsTruncated`/`IsFormatError` helpers):

| Situation | Error |
|---|---|
| Invalid model (bad orders, unsupported types/options, bad bit groups, …) | `*ScribeError` |
| Truncated input | `*ScribeTruncatedInputError` (with offset/length info) |
| Count/prefix exceeding `MaxArrayLength`, depth exceeded | `*ScribeError` |
| `CountFrom` mismatch on write, CRC mismatch on read | `*ScribeError` |
| Cursor move outside stream bounds | `*PointerOverflowError` |
| `BuildImmutableStream()` without a context | `*ContextNullError` |
| Handshake fingerprint mismatch | `*ScribeHandshakeError` (with `LocalFingerprint`/`RemoteFingerprint`) |
| Absent `when`/`optional` member | by design — reads back as the type default, no error |

```go
if streamscribe.IsTruncated(err) {
	// peer sent a partial message
}
var hs *streamscribe.ScribeHandshakeError
if errors.As(err, &hs) {
	log.Printf("peer layout %s != ours %s", hs.RemoteFingerprint, hs.LocalFingerprint)
}
```

## Direct stream operations (no models)

Everything a model does is built on a low-level stream layer, and that layer is public:
you can read and write raw protocol bytes directly, with no model definition at all —
the equivalent of .NET's `IWriteContext` / `IReadContext` / `IMutableStream` /
`IImmutableStream` / `StreamBuilder` surface. There are two styles.

### Two-object style: `WireWriter` / `WireReader`

`WireWriter` accumulates bytes; `WireReader` reads them back sequentially with bounds
checking. This is the style converters use, and the fastest way to hand-roll a protocol:

```go
writer := streamscribe.NewWireWriter()
writer.WriteUInt8(0xff)
writer.WriteInt32(0x01020304, streamscribe.EndianBig) // explicit endian parameter
if err := writer.WriteStringU32("hello"); err != nil {
	return err
}
writer.WriteVarUInt32(300) // LEB128
data := writer.ToBytes()

reader := streamscribe.NewWireReader(data)
reader.ReadUInt8()                       // 0xff (returns discarded as a statement)
reader.ReadInt32(streamscribe.EndianBig) // 0x01020304
reader.ReadStringU32()                   // "hello"
reader.ReadVarUInt32()                   // 300
reader.AtEnd()                           // true
```

Method groups (both classes; every multi-byte method takes an optional
`Endian = EndianLittle | EndianBig` parameter — see [Endianness](#endianness-cursors-checksums)):

| Group | Writer | Reader |
|---|---|---|
| Raw bytes | `WriteBytes`, `WriteSpan`, `WriteFixedBytes(bytes, n)`, `WritePadding(count, fill?)`, `FillWith(value)` | `ReadBytes(n)`, `ReadBytesExact(n)`, `ReadBytesMemory(n)` (zero-copy view), `ReadFixedBytes(n)`, `TryReadBytes(n)`, `ReadInto(dest)`, `ReadExactly(dest)` |
| Integers | `WriteUInt8`, `WriteInt8`, `WriteInt16/UInt16`, `WriteInt32/UInt32`, `WriteInt64/UInt64`, `WriteCharCodeUnit`, `WriteChar` | `ReadUInt8`, `ReadInt8`, `ReadInt16/UInt16`, `ReadInt32/UInt32`, `ReadInt64/UInt64`, `ReadCharCodeUnit`, `ReadChar` |
| Wide & varints | `WriteUInt24/Int24`, `WriteUInt48/Int48`, `WriteVarUInt32`, `WriteVarInt32`, `WriteSevenBitEncodedInt`, `WriteLengthPrefix(count, prefix, endian?)` | `ReadUInt24/Int24`, `ReadUInt48/Int48`, `ReadVarUInt32`, `ReadVarInt32`, `ReadSevenBitEncodedInt`, `ReadLengthPrefix(prefix, endian?)` (cap-checked) |
| Floats | `WriteSingle`, `WriteDouble`, `WriteFloat16` / `WriteHalfValue` / `WriteHalf` | `ReadSingle`, `ReadDouble`, `ReadFloat16` / `ReadHalfValue` / `ReadHalf` |
| Strings | `WriteStringU8`, `WriteStringU16(s, endian?)`, `WriteStringU32(s, endian?)` | `ReadStringU8`, `ReadStringU16(endian?)`, `ReadStringU32(endian?)` |
| Special values | `WriteBoolean`, `WriteGuid`, `WriteDecimal`, `WriteDateTime` / `WriteDateTimeUtc`, `WriteTimeSpan`, `WriteDateTimeOffset` | `ReadBoolean`, `ReadGuid`, `ReadDecimal`, `ReadDateTime` / `ReadDateTimeUtc`, `ReadTimeSpan`, `ReadDateTimeOffset` |
| State | `Len()`, `Length()`, `ToBytes()`, `BytesSoFar()`, `CRC32()`, `CRC32C()` | `Len()`, `Length()`, `Position()`, `SetPosition(i)`, `Remaining()`, `AtEnd()`, `ToBytes()`, `BytesSoFar()`, `ByteAt(i)`, `CRC32()`, `CRC32C()` |

Reader specifics worth knowing:

- Short reads return a `*ScribeTruncatedInputError` with offset/length information — never a silent
  garbage value, never a panic from a slice expression.
- `TryReadUInt8()` / `TryReadBytes(n)` report `ok=false` instead of erroring at end of
  input, and `TryReadBytes` is atomic: on failure the cursor does not move.
- `BytesSoFar()` returns the bytes consumed/written before the cursor — what the CRC
  converter checksums.
- `ToBytes()` on a reader returns *all* bytes regardless of cursor position;
  `ByteAt(index)` reads any absolute index.
- Length prefixes read through `ReadLengthPrefix` enforce the `MaxArrayLength` cap
  (default 1,000,000, set via the reader constructor or `ScribeOptions`).

`WireWriter` methods that cannot fail are error-free; the validating ones
(`WriteUInt24` ranges, `WriteStringU8/U16` caps, `WriteLengthPrefix`, `WritePadding`,
`WriteFixedBytes`, …) return an `error`. `MutableStream` methods uniformly return `error`.

### One-object style: `MutableStream` / `ImmutableStream` / `StreamBuilder`

For protocol work where you patch, seek and re-read the same buffer, use the unified
streams — the direct analogue of .NET's `IMutableStream`/`IImmutableStream`:

```go
stream := streamscribe.NewMutableStream(nil)
_ = stream.WriteUInt32LittleEndian(0x11223344)
_ = stream.WriteStringU8("Ok") // methods return error (nil here)
stream.Len()                   // 7
stream.Position()              // 7

_ = stream.MoveTo(0)
v, _ := stream.ReadUInt32LittleEndian() // 0x11223344 — same cursor serves reads
_ = v

// Writes overwrite at the cursor inside existing content (append only at the end):
_ = stream.MoveTo(0)
_ = stream.WriteUInt16LittleEndian(0x5566)
stream.ToBytes() // 66 55 22 11 02 4F 6B  (length unchanged)
```

- `MutableStream` exposes the **entire** `WireReader` + `WireWriter` surface (every
  method listed above, including endian pairs and `*Native` variants) plus stream
  operations: `MoveTo/MoveBy/Skip/SkipBytes`, `AlignRead`, `FillWith`, `ByteAt`,
  `ToBytes()`, `BytesSoFar()`, `Len()/Length()/Position()/Remaining()/AtEnd()`,
  `Slice(offset, count)`, `Clone()`, `Equals(other)`, `CRC32()/CRC32C()`.
- `FillWith(value)` overwrites every stored byte and parks the cursor at the end
  (on an empty stream it is a no-op) — reserve-and-stamp pattern:
  `NewMutableStream(make([]byte, 64))` followed by `FillWith(0)`.
- `Slice(offset, count)` returns an `ImmutableStream` over a copy of that range.
- `Clone()` is a deep copy with the cursor reset to 0; `Equals()` compares all bytes
  regardless of either cursor.
- `ImmutableStream` wraps a `*WireReader` over a private copy of its bytes, adding
  `Slice()`, `Clone()` and `Equals()`.

Creating streams — constructors, or the builder with its consume-once context (same
semantics as .NET):

```go
mutable := streamscribe.CreateMutableStream(nil)              // empty
immutable := streamscribe.CreateImmutableStream([]byte{4, 5})

builder, err := streamscribe.GetStreamBuilder().WithContext([]byte{9, 9}) // (*StreamBuilder, error)
if err != nil {
	return err
}
built := builder.BuildMutableStream()                          // takes the context...
built.Len()                                                    // 2
builder.BuildMutableStream().Len()                             // ...second build starts empty

streamscribe.CreateStreamBuilder().BuildImmutableStream()      // (*ContextNullError)
```

`NewMutableStream(initial)`, `NewImmutableStream(bytes)`, `NewStreamBuilder()` /
`GetStreamBuilder()` and the `Create*` factories are all provided. Passing initial bytes
always copies them.

### Endianness, cursors, checksums

Byte order is an explicit `EndianLittle | EndianBig` parameter everywhere (the .NET `Endian`
enum) — prefer it, it is required for mixed-endian protocols:

```go
writer.WriteInt32(value, streamscribe.EndianBig) // == WriteInt32BigEndian(value)
reader.ReadInt32(streamscribe.EndianLittle)      // == ReadInt32LittleEndian()
writer.WriteUInt24(rgb, streamscribe.EndianBig)  // 24-bit fields
writer.WriteStringU16(text, streamscribe.EndianBig) // endian selects the prefix order
```

Every method also exists in the suffixed pair form (`WriteInt16BigEndian`,
`ReadUInt64LittleEndian`, `WriteDoubleBigEndian`, … — 16 pairs per side) and in a
host-order `*Native` form (`WriteInt32Native`, `ReadDoubleNative`, …) using the package
`HostEndian` variable.

```go
reader.MoveTo(0)      // absolute, 0..length
reader.MoveBy(-2)     // relative
reader.Skip(4)        // forward only, error past the end
reader.SkipBytes(4)   // alias
reader.AlignRead(8)   // advance to next 8-boundary, returns bytes skipped
reader.SetPosition(12)
```

Moves that would leave `0..length` return a `*PointerOverflowError`
(`Value of 12 has to be contained within the range of 0..64.`) and leave the cursor
untouched — the same message shape as .NET's `InteractivePointer`. `MutableStream`
shares one cursor for reads and writes, so `MoveTo` affects both directions;
`WireReader`/`WireWriter` cursors are one-directional by construction.

Length-prefixed strings — UTF-8 strings with a numeric length prefix (the .NET
`WriteStringU8/U16/U32` extensions). The prefix is a **byte** count:

```go
writer.WriteStringU8("hi")                 // 02 68 69            (1-byte length)
writer.WriteStringU16("hé", streamscribe.EndianBig) // 00 03 68 C3 A9 (2-byte, big-endian)
writer.WriteStringU32("x")                 // 01 00 00 00 78      (4-byte, little-endian)
```

Caps mirror .NET: U8 rejects payloads over 255 bytes, U16 over 65535. (`ReadStringU32`
rejects lengths above `2^31 - 1` as malformed.)

Checksums:

```go
streamscribe.CRC32([]byte("123456789"))  // 0xCBF43926 (IEEE)
streamscribe.CRC32C([]byte("123456789")) // 0xE3069283 (Castagnoli)
```

The same checksums are available as methods on readers, writers and streams
(`reader.CRC32()`, `stream.CRC32C()`, …) — always computed over **all** bytes in the
stream, regardless of cursor position, exactly like the .NET `CRC32()`/`CRC32C()`
stream extensions. For CRC-of-preceding-bytes member checksums in models, use
`CRC32Converter` (see [Converters](#custom-converters)).

### Bit helpers, chunks, pointer

For hand-packed protocol fields, two complementary helper sets mirroring .NET `BitPack`
and the bitwise extensions:

```go
packed, _ := streamscribe.PackUInt32(
	streamscribe.Pack32Field{Value: 0b101, Width: 3},
	streamscribe.Pack32Field{Value: 0b11, Width: 2},
) // 0b11101, LSB-first
streamscribe.UnpackUInt32(packed, 3, 2)     // [5 3]
streamscribe.GetBits(packed, 3, 2)          // 3
streamscribe.SetBits(0, 4, 3, 0b101)        // 0b1010000
streamscribe.GetSignedBits(0b101, 0, 3)     // -3 (sign-extended)
streamscribe.MaskUInt32(3)                  // 0b111
//                    …and 64-bit twins: PackUInt64, UnpackUInt64,
//                    GetBits64, SetBits64, GetSignedBits64, SetSignedBits64, MaskUInt64.

streamscribe.ClearBit32(0xff, 1)            // 0xfd
streamscribe.IsBitSet32(32, 5)              // true
streamscribe.ExtractValue32(0b110110, 2, 3) // 0b101
streamscribe.HasFlag32(0b110, 0b100)        // true
streamscribe.ClearFlag32(0b111, 0b010)      // 0b101 — returns the new value (Go has no ref)
```

Chunking buffers (the .NET `MemoryPartitioner`/`MemoryChunk` analogue):

```go
data := make([]byte, 10)
chunks, err := streamscribe.GenerateChunks(4, data) // [{[0 1 2 3] 0 {[4 5 6 7] 4 {[8 9] 8}}]
for _, chunk := range chunks {
	send(chunk.Data, chunk.Position)
}

// Streaming from any io.Reader:
err = streamscribe.GenerateChunksFromReader(4096, r, func(c streamscribe.MemoryChunk) error {
	return send(c.Data, c.Position)
})
```

`GenerateChunks` returns zero-copy views over the source; the reader form copies each
full chunk, because its source is a byte stream. `GenerateChunksAsync` collects the sync
form into a slice. A non-positive chunk size is an error.

The interactive pointer — the bounded cursor behind the streams, exported directly for
protocol walkers:

```go
p := streamscribe.NewInteractivePointer(0, 100)
p.Advance(); p.SetOffset(41); p.SetPosition(0); p.Regress() // errors are *PointerOverflowError
p.Current(); p.Start(); p.Stop()
p.SetBoundaries(0, 50) // error if current would fall outside
```

Moves outside `[start, stop]` fail with `*PointerOverflowError` with the same messages
as .NET, and leave the cursor untouched.

### Name mapping from .NET

Names follow Go idiom where Go differs; the mapping is:

| .NET | Go |
|---|---|
| `IWriteContext` (write half) | `WireWriter`, and the write methods of `MutableStream` |
| `IReadContext` (read half) | `WireReader`, and the read methods of `MutableStream` |
| `IMutableStream` | `MutableStream` |
| `IImmutableStream` | `ImmutableStream` (wraps `*WireReader`) |
| `StreamBuilder.CreateMutable()/CreateImmutable()`, `GetInstance().WithContext(…).Build…Stream()` | `CreateMutableStream()/CreateImmutableStream()`, `GetStreamBuilder().WithContext(…).BuildMutableStream()/BuildImmutableStream()` |
| `Endian.Little/Big` | `EndianLittle` / `EndianBig` |
| `WriteInt32(v, Endian.Big)` / `WriteInt32BigEndian(v)` | `WriteInt32(v, EndianBig)` / `WriteInt32BigEndian(v)` |
| `ScribeExtensions` (context extension methods) | methods on `WireWriter`/`WireReader`/`MutableStream` (`WriteStringU8`, `ReadInto`, `AlignRead`, `CRC32()`, …) |
| `ScribeStreamExtensions.WriteObject/ReadObject` | `WriteObject`/`WriteObjectToStream` / `ReadObject`/`ReadObjectFromStream` |
| `BitPack` | `PackUInt32`/`UnpackUInt32`/… + `GetBits`/`SetBits`/`GetSignedBits`/`SetSignedBits`/`MaskUInt32` (+ `64` twins) |
| `*BitwiseExtensions` (`ClearBit`, `HasFlag`, …) | `ClearBit32/64`, `SetBit32/64`, `IsBitSet32/64`, `ExtractValue32/64`, `InsertValue32/64`, `HasFlag32/64`, `SetFlag32/64`, `ClearFlag32/64`, `HasNoFlag32/64` |
| `MemoryChunk` / `MemoryPartitioner` | `MemoryChunk` (`{Data, Position}`) / `GenerateChunks`, `GenerateChunksAsync`, `GenerateChunksFromReader` |
| `IInteractivePointer` | `InteractivePointer` |
| `ContextNullException` / `PointerOverflowException` | `*ContextNullError` / `*PointerOverflowError` |
| `[ScribeSerializable]` + `[ScribeField]` attributes | `scribe:"..."` struct tags (reflection) or `ModelDef`/`FieldDef` data (schema API) |
| `ScribeSerializer.Serialize/Deserialize<T>` | `Serialize(v)` / `Deserialize[T](data)` (reflection), `SerializeModel`/`DeserializeModel` (schema) |

## Parity with the .NET implementation

**Full parity for the wire format and everything built on it.** Every golden vector
(G1–G8, 9 files) decodes and re-encodes byte-identically; all six .NET golden layout
hashes reproduce exactly; baselines use the identical text format and evolution policy;
`Inspect` mirrors the .NET annotated dump; schema exports follow the same contract as
`ScribeSchema`. For the low-level layer, every .NET public type has a Go counterpart
(see the [name mapping](#name-mapping-from-net)):

| .NET area | Go status |
|---|---|
| `ScribeSerializer` + models (reflection backend) | `Serialize`/`Deserialize[T]` (reflection) + `DefineModel`/`SerializeModel`/`DeserializeModel`/`SerializedSize` (schema) — full parity, byte-identical both ways |
| Stream contexts (`IWriteContext`, `IReadContext`, `IMutableStream`, `IImmutableStream`, `StreamBuilder`) | `WireWriter`, `WireReader`, `MutableStream`, `ImmutableStream`, `StreamBuilder` — full parity incl. overwrite-at-cursor, `FillWith`, consume-once builder |
| `ScribeExtensions` (endian-unified, native, 24/48-bit, varints, U8/U16/U32 strings, Half/Guid/DateTime, skip/padding/align, CRC32/CRC32C, `ReadInto`/`ReadExactly`, `Slice`) | methods on the above classes — full parity |
| `BitPack`, `*BitwiseExtensions`, `MemoryPartitioner`/`MemoryChunk`, `IInteractivePointer` | `PackUInt32`…, `ClearBit32`…, `GenerateChunks`…, `InteractivePointer` — full parity |
| Converters (CRC32, LZ4, Brotli, named registry) | `CRC32Converter`, `LZ4Converter`, `MakeBrotliConverter` (pluggable codec), `RegisterConverter` — full parity (see codec note below) |
| Framing, tagged envelopes, handshake (`ScribeProtocol`) | `io.Reader`/`io.Writer` framing incl. configurable length prefix, `WriteTagged`/`ReadTagged`, `LayoutHash`/`Fingerprint`/`EnsureCompatible` — full parity |
| Diagnostics (`ScribeDebug`: layout, hash, baseline, inspect), `ScribeSchema` | `DumpLayout`, `LayoutHash`, `DumpBaseline`/`VerifyBaseline`/`BaselinesMatch`, `Inspect`/`InspectEntries`, `ScanFrames`/`ScanTaggedFields`, `ToJSONSchema`/`ToTypeScript`/`ToPython`/`ToGo`/`ToRust`/`ToDart`/`ToKotlin` — full parity |
| Source generator + analyzer + code fixes (compile-time layer, SS1001–SS1016) | **Not ported, by platform shape** — Go has no Roslyn; models are validated when derived by reflection (first use) or at `DefineModel` time. There is no compile-time enforcement to mirror. |
| `streamscribe` CLI tool | **Not ported as a binary** — its operations (inspect/schema/baseline/handshake) are library functions above; wrap them in your own command/CI step. |
| `IBufferWriter<byte>` / span-pinning fast paths (`SerializeToSpan`, `TrySerializeToSpan`, `Deserialize<T>(ReadOnlySpan)`) | **Adapted** — Go has no caller-owned spans to pin into; `Serialize` returns a fresh `[]byte`, `Deserialize` accepts any `[]byte` (including sub-slices), and `ReadBytesMemory` gives zero-copy views. `GetSerializedSize` maps to `SerializedSize` (allocates; see above). |
| Async framing (`Stream`/`PipeReader`, cancellation tokens) | **Adapted** — synchronous `io.Reader`/`io.Writer` with length-prefix framing; use connection deadlines for timeouts/cancellation. |
| Legacy reversed string encodings (`WriteStringBigEndian/LittleEndian`, `[Obsolete]` in .NET) | **Not ported** — obsolete upstream; use `WriteStringU8/U16/U32`. |

Remaining by-platform-shape notes:

- **Brotli** needs an explicit codec: Go's standard library has none. Pass one to
  `MakeBrotliConverter(maxArrayLength, codec)` (adapter over
  `github.com/andybalholm/brotli` shown above). Compressed bytes must be valid Brotli —
  encoders are not byte-identical across implementations, decoders are interoperable
  both ways. The bundled default converter errors clearly when used without a codec.
- **LZ4** compression uses a hash-table match finder; compressed bytes are valid LZ4
  blocks that every StreamScribe decoder reads, but are not byte-identical to the .NET
  encoder's output. (Decoders are byte-exact both ways.)
- **Go type mappings differ where Go has no exact analogue**: plain `int` encodes as the
  int64 kind and `uint` as uint64; `time.Time` encodes as Unix milliseconds (sub-ms
  precision truncates, like the TypeScript `Date`); `TimeSpan` is its own ticks type
  (distinct from `time.Duration`, which converts ns→ticks truncating the sub-100ns
  remainder); reflection pointer fields are trailing optionals; reflection-derived
  model/enum names are Go type strings, so layout-hash parity with a .NET peer requires
  the schema API with .NET full names.
- Truncated/malformed marker text in `Inspect` quotes this port's error messages (the
  .NET dump quotes its own runtime's); float previews use this port's float formatting
  and may differ in edge cases from .NET's.

## API summary

- **Direct streams**: `WireWriter`, `WireReader`, `MutableStream`, `ImmutableStream`,
  `StreamBuilder`, `NewWireWriter`, `NewWireReader`, `NewMutableStream`,
  `NewImmutableStream`, `NewStreamBuilder`, `GetStreamBuilder`, `CreateMutableStream`,
  `CreateImmutableStream`, `CreateStreamBuilder`
- **Bit helpers**: `PackUInt32`, `PackUInt64`, `UnpackUInt32`, `UnpackUInt64`, `GetBits`,
  `GetBits64`, `SetBits`, `SetBits64`, `GetSignedBits`, `GetSignedBits64`, `SetSignedBits`,
  `SetSignedBits64`, `MaskUInt32`, `MaskUInt64`, `Pack32Field`, `Pack64Field`;
  `ClearBit32/64`, `SetBit32/64`, `IsBitSet32/64`, `ExtractValue32/64`, `InsertValue32/64`,
  `HasFlag32/64`, `SetFlag32/64`, `ClearFlag32/64`, `HasNoFlag32/64`
- **Chunks & pointer**: `GenerateChunks`, `GenerateChunksAsync`, `GenerateChunksFromReader`,
  `MemoryChunk`, `NewInteractivePointer` / `InteractivePointer`
- **Models (reflection)**: `Serialize`, `SerializeWithOptions`, `Deserialize[T]`,
  `DeserializeWithOptions[T]`, `UnmarshalInto`, `UnmarshalIntoWithOptions`, `ModelDefFor`,
  `RegisterUnion`, `LookupUnionDef`, `ClearUnions`, `EnumValuesProvider`
- **Models (schema)**: `DefineModel`, `SerializeModel`, `DeserializeModel`, `WriteObject`,
  `WriteObjectToStream`, `ReadObject`, `ReadObjectFromStream`, `SerializedSize`,
  `SerializeUnion`, `DeserializeUnion`
- **Diagnostics**: `DumpLayout`, `DumpUnionLayout`, `LayoutHash`, `UnionLayoutHash`,
  `Fingerprint`, `UnionFingerprint`, `EnsureCompatible`, `EnsureUnionCompatible`,
  `CanonicalWhen`, `DumpBaseline`, `VerifyBaseline`, `BaselinesMatch`, `Inspect`
- **Schema export**: `ToJSONSchema`, `ToTypeScript`, `ToPython`, `ToGo`, `ToRust`, `ToDart`, `ToKotlin`, `ToCSharp`, `ToProto`, `ToTypeScriptModel`, `ToPythonModel`, `ToGoModel` (annotated model definitions)
- **Low-level codecs**: `CRC32`, `CRC32C`/`CRC32Castagnoli`, `CRC32Range`, `EncodeLZ4Block`,
  `DecodeLZ4Block`, `Float16FromBits`/`Float16ToBits`/`Float16FromFloat64`, `ParseDecimal`,
  `DecimalFromWords`/`DecimalToBits`, `ParseGuid`, `GuidFromBytes`/`GuidToBytes`, `HexToBytes`,
  `BytesToHex`, `EncodeText`/`DecodeText`/`DecodeFixedText`, `HostEndian`
- **Framing**: `WriteFrame`, `WriteModelFrame`, `ReadFrame`, `ReadModelFrame`, `ReadFrames`,
  `ReadAllFrames`, `ReadModels`, `WriteMessageFrame`, `ReadMessageFrames`, `WriteTagged`,
  `ReadTagged`, `ReadTaggedWithOptions`; types `ScribeFramingOptions`, `ScribeFrameLengthPrefix`,
  `TaggedEntry`, `TaggedOptions`
- **Converters**: `CRC32Converter`, `LZ4Converter`/`LZ4Converter`, `MakeLZ4Converter`,
  `BrotliConverter`, `MakeBrotliConverter`, `BrotliCodec` interface, `RegisterConverter`,
  `ResolveNamedConverter`, `LookupNamedConverter`, `ClearNamedConverters`, `ScribeConverter` interface
- **Errors**: `ScribeError`, `ScribeTruncatedInputError`, `PointerOverflowError`, `ContextNullError`,
  `ScribeHandshakeError`, `IsTruncated`, `IsFormatError`
- **Types**: `ModelDef`, `FieldDef`, `TypeOptions`, `UnionDef`, `UnionValue`, `EnumDef`,
  `Endian`, `ScribeLengthPrefix`, `ScribeTextEncoding`, `IntFormat`, `ScribeOptions`, `ConverterContext`,
  `ScribeDecimal`, `Guid`, `Float16`, `TimeSpan`, `ScribeDateTimeOffset`

## 3.3.0 additions

- **Frame compression**: `ScribeFramingOptions.Compression = FrameCompressionLZ4`
  wraps each frame payload (VarUInt32 original length + VarUInt32 compressed
  length + LZ4 block) in the sync and stream framing helpers;
  `CompressFramePayload`/`DecompressFramePayload` are exported. Default
  remains none.
- **JSON projection**: `SerializeJSON`/`DeserializeJSON` (+ `...Union` variants
  and reflection helpers `SerializeJSONValue`/`UnmarshalJSONInto`) for
  model/union roots (member names, `when` omitted when false, `optional`
  omitted at default, unions as `{tag, value}`, base64 bytes, ISO string
  times/guids; converter members and non-finite floats error).
- **Schema IDL**: `ParseIDL(text)` parses the `.scribe` grammar into an
  `ScribeIdlDocument` for `Plan` serialization and every exporter.
- **Tagged preservation**: `ReadAllFields`/`WriteAllFields` round-trip
  unknown fields in wire order.

## Build and test

```sh
gofmt -w .
go vet ./...
go test ./...
```

or the same via the Makefile (`make check` = fmt + vet + test; also
`make race`, `make bench`, `make lint` for golangci-lint with the committed
`.golangci.yml`). Typical editor settings are committed in `.editorconfig`;
see `CONTRIBUTING.md` for the project standards (gofmt-clean, doc comment on
every exported identifier, golden-vector coverage for wire changes).

Requires Go 1.21 or newer; zero required dependencies (the test suite uses only the
standard library, with a fake Brotli codec for the converter caps/framing checks).

The test suite (`golden_test.go`, `reflect_test.go`) decodes the nine frozen vectors in
`testdata/golden/` (copied from the .NET repo — the source of truth for the format) and
re-encodes them byte-identically, then covers layout hashing (including the six .NET
golden hashes), schema export, baselines, inspection, framing over 1-byte-chunk readers,
converters, the direct stream operations documented above, and the reflection backend
(struct tags, pointer optionals, nested/slice-of-struct models, enum `when`, unions both
directions, special value types) cross-checked byte-for-byte against the schema API.
If a vector ever changes, the protocol changed — ports never change it independently.

## Project layout

This is the standard single-package module layout from
[Organizing a Go module](https://go.dev/doc/modules/layout): one package
(`streamscribe`) in the module root, split across files by topic, imported as
`github.com/mar3ksoftware/streamscribe-go/v3`. There is no `cmd/` directory
(library only — no CLI binary) and no `internal/` packages (there are no
supporting sub-packages to hide from other modules). Tests sit beside the code
they cover, with the golden vectors in `testdata/`.

```
<root package streamscribe>
  types.go        Endian, ScribeLengthPrefix, ScribeTextEncoding, IntFormat, ModelDef/FieldDef/TypeOptions, options
  errors.go       ScribeError, ScribeTruncatedInputError, ContextNullError, PointerOverflowError, caps
  writer.go       WireWriter (append-only byte accumulation, all primitive codecs)
  reader.go       WireReader (sequential bounded reads, cursor movement, try-reads)
  stream.go       MutableStream / ImmutableStream / StreamBuilder (+ factories)
  primitives.go   scalar member codecs (formats, defaults, value coercion)
  text.go         string encodings (UTF-8/ASCII/Latin-1/UTF-16)
  bitfields.go    model bit-group packing (wire section 6)
  bitpack.go      BitPack helpers (pack/unpack/get/set bits, LSB-first)
  bitwise.go      clear/set/extract/flag helpers (32- and 64-bit)
  chunks.go       MemoryChunk + GenerateChunks (+ reader streaming)
  pointer.go      InteractivePointer (bounded cursor)
  typed.go        typed-value codec (strings/bytes/collections/nested dispatch)
  when.go         `when` condition evaluation
  model.go        DefineModel + schema serialize/deserialize walk (+ union entry points)
  reflect.go      struct-tag backend: Serialize/Deserialize[T], ModelDefFor, union registry
  converters.go   CRC32Converter, named registry (+ lz4/brotli in their modules)
  crc32.go        IEEE CRC-32 and CRC-32C (Castagnoli)
  lz4.go          LZ4 block codec + converter
  brotli.go       Brotli converter (pluggable codec)
  framing.go      message framing (io.Reader/Writer) and tagged envelopes
  layout.go       dumpLayout, layoutHash, fingerprint/handshake
  schema.go       JSON Schema + TypeScript schema export
  schema_langs.go Python/Go/Rust/Dart/Kotlin/C#/proto schema export
  debug.go        baselines + inspect (annotated dump)
  decimal.go, float16.go, guid.go, times.go, bytes.go   leaf codecs
golden_test.go, reflect_test.go, example_test.go, benchmark_test.go
testdata/golden/*.bin   frozen .NET wire vectors
```

## Part of the StreamScribe family

This is the Go port of [StreamScribe](https://github.com/mar3ksoftware/StreamScribe) (.NET),
developed at [mar3ksoftware/StreamScribe.Go](https://github.com/mar3ksoftware/StreamScribe.Go).
This module (`github.com/mar3ksoftware/streamscribe-go/v3`) is documented on
[pkg.go.dev](https://pkg.go.dev/github.com/mar3ksoftware/streamscribe-go/v3).
Each language port lives in its own repository and publishes independently;
the wire format is shared, defined by the WIRE-SPEC and golden vectors in the .NET repo,
and ports never change it independently.

- **.NET** — [StreamScribe](https://github.com/mar3ksoftware/StreamScribe) on
  [NuGet](https://www.nuget.org/packages/StreamScribe) (tool:
  [StreamScribe.Tool](https://www.nuget.org/packages/StreamScribe.Tool))
- **TypeScript** — [StreamScribe.TypeScript](https://github.com/mar3ksoftware/StreamScribe.TypeScript)
  on [npm](https://www.npmjs.com/package/@mar3ksoftware/streamscribe)
- **Python** — [StreamScribe.Python](https://github.com/mar3ksoftware/StreamScribe.Python)
  on [PyPI](https://pypi.org/project/streamscribe/)
- **Go** — [StreamScribe.Go](https://github.com/mar3ksoftware/StreamScribe.Go) on
  [pkg.go.dev](https://pkg.go.dev/github.com/mar3ksoftware/streamscribe-go/v3)
- **Dart** — [StreamScribe.Dart](https://github.com/mar3ksoftware/StreamScribe.Dart) on
  [pub.dev](https://pub.dev/packages/streamscribe) (generator:
  [streamscribe_generator](https://pub.dev/packages/streamscribe_generator))
- **Rust** — [StreamScribe.Rust](https://github.com/mar3ksoftware/StreamScribe.Rust) on
  [crates.io](https://crates.io/crates/streamscribe) (derive macro:
  [streamscribe-derive](https://crates.io/crates/streamscribe-derive), API docs:
  [docs.rs](https://docs.rs/streamscribe))
- **Java** — [StreamScribe.Java](https://github.com/mar3ksoftware/StreamScribe.Java) on
  [Maven Central](https://central.sonatype.com/artifact/io.github.mar3ksoftware/streamscribe)

All ports additionally ship the same 30-case cross-language conformance corpus
(`testdata/conformance/corpus.json`; see `CONFORMANCE.md` / `CONVENTIONS.md` in each repo) and verify byte-identical
output against it.

## License

GPL-3.0-only — see `LICENSE.txt`. (Same license as the .NET implementation; if that matters for
your project, open an issue to discuss.)
