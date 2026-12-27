# Changelog

All notable changes to the Go port are documented here. The wire format is
frozen and shared with the .NET implementation (see the
[WIRE-SPEC](https://github.com/mar3ksoftware/StreamScribe/blob/master/docs/WIRE-SPEC.md)
in the .NET repo); this port never changes it independently. Golden vectors in
`testdata/golden/` (copied from the .NET repo) guard byte compatibility.

## 3.3.1

- **Breaking (naming alignment, see `CONVENTIONS.md`):** public types renamed to the canonical cross-language names: `Converter` → `ScribeConverter`, `FrameInfo` → `ScribeFrameInfo`, `FramingOptions` → `ScribeFramingOptions`, `IdlDocument` → `ScribeIdlDocument`, `InspectEntry` → `ScribeInspectEntry`, `TaggedFieldInfo` → `ScribeTaggedFieldInfo`, `DateTimeOffset` → `ScribeDateTimeOffset`, `Decimal` → `ScribeDecimal`, `HandshakeError` → `ScribeHandshakeError`, `TruncatedError` → `ScribeTruncatedInputError`. The 3.3.0 names no longer exist; update references.
- **Breaking (naming alignment):** also renamed the based-string types `LengthPrefix` → `ScribeLengthPrefix`, `TextEncoding` → `ScribeTextEncoding`, `FrameLengthPrefix` → `ScribeFrameLengthPrefix`, `FrameCompression` → `ScribeFrameCompression` (struct field names unchanged).

- Reflection backend: `scribe:"flatten"` splices an embedded or named
  struct field's members into the outer model (the Go composition idiom),
  preserving inner tags/orders; nil pointer embeds read as zeroes and are
  allocated on decode. The derived `ModelDef` is the merged schema —
  bytes identical to spelling the fields out. Additive only; existing
  tags and wire bytes unchanged.

## 3.3.0

- Frame compression: `FramingOptions.Compression = FrameCompressionLZ4` wraps
  each frame payload (VarUInt32 original length + VarUInt32 compressed
  length + LZ4 block) before the length prefix, in the sync and stream
  framing helpers; `CompressFramePayload`/`DecompressFramePayload` are
  exported. Default remains none; wire bytes with the default are unchanged.
- JSON projection: `SerializeJSON`/`DeserializeJSON` (+ `...Union` variants and
  the reflection helpers `SerializeJSONValue`/`UnmarshalJSONInto`) for
  model/union roots: member names as properties, `when` members omitted when
  false, `optional` members omitted at the type default, unions as
  `{"tag": CaseName, "value": {...}}`, enums numeric, bytes base64,
  guid/datetime/timespan/datetimeoffset/char strings; non-finite floats and
  converter members throw `ScribeFormatError`.
- Schema IDL: `ParseIDL` parses the `.scribe` text grammar into an
  `IdlDocument{Models, Enums, Unions}` that feeds `Plan` serialization and
  every schema exporter.
- Tagged unknown-field preservation: `ReadAllFields`/`WriteAllFields`
  read every field in wire order and rewrite them in the given order after
  validation, so unknown fields survive a decode/modify/rewrite round-trip.

## 3.2.0

- Scanners and structured inspect (parity with .NET 3.2.0):
  `ScanFrames(data, framing)` reports each frame's index/offset/header
  length/payload offset/declared length/truncated state (`FrameInfo`,
  `PayloadOffset()`/`TotalLength()` methods) without decoding payloads and
  never fails on malformed input; `ScanTaggedFields(data)` does the same
  for one tagged envelope (`TaggedFieldInfo`: tag, spans,
  truncated/out-of-order flags); `InspectEntries(plan, data, options)`
  returns the structured rows behind `Inspect` (`InspectEntry`:
  `Offset`/`EndOffset`/`Path`/`Description`/`Preview`/`IsMarker`, with
  empty `Preview` when an entry carries no value) for renderers that need
  data instead of the text dump. The text dump is unchanged.
- Annotated model generators complete the matrix (parity with .NET 3.2.0):
  `ToTypeScriptModel` and `ToPythonModel` join `ToGoModel`, mirroring
  `ScribeSchema.ToTypeScriptModel`/`ToPythonModel`. (The golden tests
  already exercised `ToTypeScriptModel`; its implementation now exists.)

## 3.1.0

Initial Go port of StreamScribe, at full feature parity with the .NET
implementation's wire format and surface:

- Reflection models via `scribe:"..."` struct tags: `Serialize`,
  `SerializeWithOptions`, `Deserialize[T]`, `DeserializeWithOptions[T]`,
  `UnmarshalInto`/`UnmarshalIntoWithOptions`, `ModelDefFor`. Tag grammar
  covers order, endian, integer formats, length prefixes, text encodings,
  fixed lengths, `countfrom`, `when` (including enum literals via an
  `EnumValues()` provider), trailing optionals (pointer fields), padding,
  bit fields, named converters, unions, and `kind` overrides.
- Schema models as data: `DefineModel`, `SerializeModel`/`DeserializeModel`,
  `WriteObject`/`WriteObjectToStream`, `ReadObject`/`ReadObjectFromStream`,
  `SerializedSize`, `SerializeUnion`/`DeserializeUnion` — byte-identical to
  the reflection backend and to .NET.
- Direct stream layer: `WireWriter` / `WireReader` / `MutableStream` /
  `ImmutableStream` / `StreamBuilder` with every .NET primitive codec
  (24/48-bit integers, varints, seven-bit, float16, GUID, decimal,
  datetime/timespan/datetimeoffset, U8/U16/U32 strings), endian pairs and
  `*Native` forms, cursor movement, try-reads, and CRC-32/CRC-32C.
- Bit helpers (`PackUInt32`/`PackUInt64` family, signed variants),
  width-specific bitwise helpers (`ClearBit32`…, `HasFlag64`…), `MemoryChunk`
  chunking (`GenerateChunks`, `GenerateChunksAsync`,
  `GenerateChunksFromReader`), and `InteractivePointer`.
- Converters: `CRC32Converter`, pure-Go LZ4 block codec + `LZ4Converter`
  (decoders byte-exact with .NET; encoder output is valid LZ4 but not
  byte-identical), pluggable `BrotliCodec` via `MakeBrotliConverter`
  (stdlib has no Brotli; the default converter errors clearly without a
  codec), and a named-converter registry (`RegisterConverter`).
- Framing over `io.Reader`/`io.Writer` with configurable length prefix
  (`FramingOptions`: U8/U16/U32 × endian, default U32LE byte-identical to
  the frozen format), tagged envelopes, and layout tooling: `LayoutHash` /
  `Fingerprint` / `EnsureCompatible` handshake (reproduces all six .NET
  golden hashes), `DumpLayout`, `DumpBaseline` / `VerifyBaseline` /
  `BaselinesMatch`, `Inspect`, and schema export (`ToJSONSchema`,
  `ToTypeScript`).
- Typed errors: `*ScribeError`, `*TruncatedError`, `*PointerOverflowError`,
  `*ContextNullError`, `*HandshakeError`, with `IsTruncated` /
  `IsFormatError` helpers and .NET-matching messages.

Platform-shaped differences from .NET (documented in the README parity
section): no Roslyn source generator/analyzer (reflection + `DefineModel`
validation instead), no CLI binary (library functions instead), Brotli
requires an external codec, plain Go `int`/`uint` map to the int64/uint64
wire kinds, `time.Time` encodes as Unix milliseconds, and reflection
pointer fields are trailing optionals.
