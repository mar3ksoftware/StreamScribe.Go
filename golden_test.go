// Golden-vector tests: decode the frozen .NET wire vectors in
// testdata/golden/ (copied from the StreamScribe repo — the source of truth
// for the wire format) and re-encode them byte-identically. Transliterated
// from the TypeScript port's golden suite.
package streamscribe

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

// --- helpers -----------------------------------------------------------------

func goldenBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/golden/" + name)
	if err != nil {
		t.Fatalf("read golden vector %s: %v", name, err)
	}
	return b
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func mustErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func mustErrContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Fatalf("error %q does not contain %q", err.Error(), substr)
	}
}

func checkDeepEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deep equal mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func checkBytes(t *testing.T, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Fatalf("byte mismatch:\n got: %x\nwant: %x", got, want)
	}
}

func mustDefine(t *testing.T, def ModelDef) *ModelDef {
	t.Helper()
	m, err := DefineModel(def)
	if err != nil {
		t.Fatalf("DefineModel(%s): %v", def.Name, err)
	}
	return &m
}

func f1(name string, order int, typ string) FieldDef {
	return FieldDef{Name: name, Order: order, TypeOptions: TypeOptions{Type: typ}}
}

func mustSerialize(t *testing.T, model *ModelDef, row map[string]any) []byte {
	t.Helper()
	b, err := SerializeModel(model, row, nil)
	if err != nil {
		t.Fatalf("SerializeModel(%s): %v", model.Name, err)
	}
	return b
}

func mustDeserialize(t *testing.T, model *ModelDef, data []byte) map[string]any {
	t.Helper()
	row, err := DeserializeModel(model, data, nil)
	if err != nil {
		t.Fatalf("DeserializeModel(%s): %v", model.Name, err)
	}
	return row
}

// --- golden models -------------------------------------------------------------

func goldenPrimitivesModel(t *testing.T) *ModelDef {
	b := f1("B", 1, TypeUInt16)
	b.Endian = EndianBig
	c := f1("C", 2, TypeUInt32)
	c.Format = FormatVarUInt32
	d := f1("D", 3, TypeInt32)
	d.Format = FormatInt24
	return mustDefine(t, ModelDef{Name: "GoldenPrimitives", Fields: []FieldDef{
		f1("A", 0, TypeInt32), b, c, d,
		f1("E", 4, TypeString),
		f1("F", 5, TypeBool),
	}})
}

func goldenCollectionsModel(t *testing.T) *ModelDef {
	numbers := f1("Numbers", 0, TypeArray)
	numbers.Element = &TypeOptions{Type: TypeInt32}
	words := f1("Words", 1, TypeArray)
	words.LengthPrefix = PrefixU16
	words.Element = &TypeOptions{Type: TypeString}
	return mustDefine(t, ModelDef{Name: "GoldenCollections", Fields: []FieldDef{numbers, words}})
}

func goldenBitsModel(t *testing.T) *ModelDef {
	kind := f1("Kind", 0, TypeUInt32)
	kind.BitOffset = 0
	kind.BitWidth = 2
	flags := f1("Flags", 0, TypeUInt32)
	flags.BitOffset = 2
	flags.BitWidth = 3
	return mustDefine(t, ModelDef{Name: "GoldenBits", Fields: []FieldDef{kind, flags}})
}

func goldenFramingModel(t *testing.T) *ModelDef {
	payload := f1("Payload", 1, TypeBytes)
	payload.CountFrom = "Length"
	tag := f1("Tag", 2, TypeBytes)
	tag.FixedLength = 4
	check := f1("Check", 3, TypeUInt16)
	check.PadAfter = 2
	return mustDefine(t, ModelDef{Name: "GoldenFraming", Fields: []FieldDef{
		f1("Length", 0, TypeUInt32), payload, tag, check,
	}})
}

func goldenCrcModel(t *testing.T) *ModelDef {
	data := f1("Data", 1, TypeBytes)
	data.CountFrom = "Length"
	checksum := f1("Checksum", 2, TypeUInt32)
	checksum.ScribeConverter = CRC32Converter
	return mustDefine(t, ModelDef{Name: "GoldenCrc", Fields: []FieldDef{
		f1("Length", 0, TypeUInt32), data, checksum,
	}})
}

func goldenOptionalModel(t *testing.T) *ModelDef {
	level := f1("Level", 1, TypeInt32)
	level.Optional = true
	return mustDefine(t, ModelDef{Name: "GoldenOptional", Fields: []FieldDef{
		f1("Name", 0, TypeString), level,
	}})
}

func goldenWhenModel(t *testing.T) *ModelDef {
	yield := f1("Yield", 1, TypeInt32)
	yield.When = "Armed"
	return mustDefine(t, ModelDef{Name: "GoldenWhen", Fields: []FieldDef{
		f1("Armed", 0, TypeBool), yield,
	}})
}

// --- G1-G8 ---------------------------------------------------------------------

func TestG1Primitives(t *testing.T) {
	model := goldenPrimitivesModel(t)
	raw := goldenBytes(t, "G1_Primitives.bin")
	row := mustDeserialize(t, model, raw)
	checkDeepEqual(t, row["A"], int32(0x01020304))
	checkDeepEqual(t, row["B"], uint16(0x0506))
	checkDeepEqual(t, row["C"], uint32(300))
	checkDeepEqual(t, row["D"], int32(-1))
	checkDeepEqual(t, row["E"], "Hi")
	checkDeepEqual(t, row["F"], true)
	checkBytes(t, mustSerialize(t, model, row), raw)
}

func TestG2Collections(t *testing.T) {
	model := goldenCollectionsModel(t)
	raw := goldenBytes(t, "G2_Collections.bin")
	row := mustDeserialize(t, model, raw)
	checkDeepEqual(t, row["Numbers"], []any{int32(1), int32(2)})
	checkDeepEqual(t, row["Words"], []any{"a", "bc"})
	checkBytes(t, mustSerialize(t, model, row), raw)
}

func TestG3Bits(t *testing.T) {
	model := goldenBitsModel(t)
	raw := goldenBytes(t, "G3_Bits.bin")
	row := mustDeserialize(t, model, raw)
	checkDeepEqual(t, row["Kind"], uint32(3))
	checkDeepEqual(t, row["Flags"], uint32(5))
	checkBytes(t, mustSerialize(t, model, row), raw)
}

func TestG4Framing(t *testing.T) {
	model := goldenFramingModel(t)
	raw := goldenBytes(t, "G4_Framing.bin")
	row := mustDeserialize(t, model, raw)
	checkDeepEqual(t, row["Length"], uint32(3))
	checkBytes(t, row["Payload"].([]byte), []byte{0xaa, 0xbb, 0xcc})
	checkBytes(t, row["Tag"].([]byte), []byte{0x01, 0x02, 0x00, 0x00})
	checkDeepEqual(t, row["Check"], uint16(0x1234))
	checkBytes(t, mustSerialize(t, model, row), raw)
}

func TestG5Crc(t *testing.T) {
	model := goldenCrcModel(t)
	raw := goldenBytes(t, "G5_Crc.bin")
	row := mustDeserialize(t, model, raw)
	checkDeepEqual(t, row["Length"], uint32(3))
	checkBytes(t, row["Data"].([]byte), []byte{0x61, 0x62, 0x63})
	checkBytes(t, mustSerialize(t, model, row), raw)
	corrupted := append([]byte(nil), raw...)
	corrupted[5] ^= 0xff // inside the "abc" payload (after the 4-byte length)
	_, err := DeserializeModel(model, corrupted, nil)
	mustErrContains(t, err, "CRC32 mismatch")
}

func TestG6Optional(t *testing.T) {
	model := goldenOptionalModel(t)
	full := goldenBytes(t, "G6_OptionalFull.bin")
	row := mustDeserialize(t, model, full)
	checkDeepEqual(t, row["Name"], "Z")
	checkDeepEqual(t, row["Level"], int32(7))
	checkBytes(t, mustSerialize(t, model, row), full)

	short := mustDeserialize(t, model, goldenBytes(t, "G6_OptionalShort.bin"))
	checkDeepEqual(t, short["Name"], "Z")
	checkDeepEqual(t, short["Level"], int32(0))
}

func TestG8When(t *testing.T) {
	model := goldenWhenModel(t)
	armedRaw := goldenBytes(t, "G8_WhenTrue.bin")
	armed := mustDeserialize(t, model, armedRaw)
	checkDeepEqual(t, armed["Armed"], true)
	checkDeepEqual(t, armed["Yield"], int32(42))
	checkBytes(t, mustSerialize(t, model, armed), armedRaw)

	disarmedRaw := goldenBytes(t, "G8_WhenFalse.bin")
	disarmed := mustDeserialize(t, model, disarmedRaw)
	checkDeepEqual(t, disarmed["Armed"], false)
	checkDeepEqual(t, disarmed["Yield"], int32(0))
	checkBytes(t, mustSerialize(t, model, disarmed), disarmedRaw)
}

// --- wire helpers ---------------------------------------------------------------

func TestCRC32CheckValue(t *testing.T) {
	if got := CRC32([]byte("123456789")); got != 0xcbf43926 {
		t.Fatalf("crc32 = %#x, want 0xcbf43926", got)
	}
	if got := CRC32C([]byte("123456789")); got != 0xe3069283 {
		t.Fatalf("crc32c = %#x, want 0xe3069283", got)
	}
}

func TestVarintRoundTrip(t *testing.T) {
	w := NewWireWriter()
	w.WriteVarUInt32(300)
	w.WriteVarUInt32(0xffffffff)
	w.WriteVarInt32(-1)
	w.WriteVarInt32(123456)
	w.WriteSevenBitEncodedInt(-1)
	r := NewWireReader(w.ToBytes())
	v1, err := r.ReadVarUInt32()
	mustNoErr(t, err)
	if v1 != 300 {
		t.Fatalf("varuint32 = %d", v1)
	}
	v2, err := r.ReadVarUInt32()
	mustNoErr(t, err)
	if v2 != 0xffffffff {
		t.Fatalf("varuint32 = %#x", v2)
	}
	v3, err := r.ReadVarInt32()
	mustNoErr(t, err)
	if v3 != -1 {
		t.Fatalf("varint32 = %d", v3)
	}
	v4, err := r.ReadVarInt32()
	mustNoErr(t, err)
	if v4 != 123456 {
		t.Fatalf("varint32 = %d", v4)
	}
	v5, err := r.ReadSevenBitEncodedInt()
	mustNoErr(t, err)
	if v5 != -1 {
		t.Fatalf("sevenbit = %d", v5)
	}
	if !r.AtEnd() {
		t.Fatal("reader not at end")
	}
}

func TestSevenBitMinusOneIsFiveBytes(t *testing.T) {
	w := NewWireWriter()
	w.WriteSevenBitEncodedInt(-1)
	checkBytes(t, w.ToBytes(), []byte{0xff, 0xff, 0xff, 0xff, 0x0f})
}

func TestInt48Edges(t *testing.T) {
	w := NewWireWriter()
	mustNoErr(t, w.WriteInt48(-(int64(1) << 47)))
	mustNoErr(t, w.WriteUInt48((uint64(1)<<48)-1))
	mustNoErr(t, w.WriteInt48(123456789, EndianBig))
	r := NewWireReader(w.ToBytes())
	v1, err := r.ReadInt48()
	mustNoErr(t, err)
	if v1 != -(int64(1) << 47) {
		t.Fatalf("int48 min = %d", v1)
	}
	v2, err := r.ReadUInt48()
	mustNoErr(t, err)
	if v2 != (uint64(1)<<48)-1 {
		t.Fatalf("uint48 max = %d", v2)
	}
	v3, err := r.ReadInt48(EndianBig)
	mustNoErr(t, err)
	if v3 != 123456789 {
		t.Fatalf("int48 be = %d", v3)
	}
	mustErrContains(t, NewWireWriter().WriteInt48(int64(1)<<47), "out of range")
}

func TestFloat16RoundTrip(t *testing.T) {
	values := []float64{0, 1.5, -2, 65504, 0.00006103515625, -0.000000059604644775390625}
	for _, v := range values {
		w := NewWireWriter()
		w.WriteFloat16(v)
		got, err := NewWireReader(w.ToBytes()).ReadFloat16()
		mustNoErr(t, err)
		if got != v {
			t.Fatalf("float16 %v round-trip = %v", v, got)
		}
	}
	w := NewWireWriter()
	w.WriteFloat16(math.Inf(1))
	got, err := NewWireReader(w.ToBytes()).ReadFloat16()
	mustNoErr(t, err)
	if !math.IsInf(got, 1) {
		t.Fatalf("float16 inf = %v", got)
	}
}

func TestGuidWireLayout(t *testing.T) {
	const guidText = "00112233-4455-6677-8899-aabbccddeeff"
	g, err := ParseGuid(guidText)
	mustNoErr(t, err)
	checkBytes(t, g.Bytes(), []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff})
	if g.String() != guidText {
		t.Fatalf("guid string = %s", g.String())
	}
}

func TestDecimalRoundTrip(t *testing.T) {
	for _, s := range []string{"0", "1.5", "-123.4500", "79228162514264337593543950335", "0.001"} {
		d, err := ParseDecimal(s)
		mustNoErr(t, err)
		if d.String() != s {
			t.Fatalf("decimal %s round-trip = %s", s, d.String())
		}
	}
	words, err := DecimalToBits("1.5")
	mustNoErr(t, err)
	checkDeepEqual(t, words, [4]int32{15, 0, 0, 1 << 16})
}

func TestLZ4Block(t *testing.T) {
	payload := []byte(strings.Repeat("the quick brown fox jumps over the lazy dog ", 4))
	block := EncodeLZ4Block(payload)
	back, err := DecodeLZ4Block(block, len(payload), DefaultMaxArrayLength)
	mustNoErr(t, err)
	checkBytes(t, back, payload)

	matchBlock := []byte{0x20, 0x61, 0x62, 0x02, 0x00, 0x00}
	decoded, err := DecodeLZ4Block(matchBlock, 6, DefaultMaxArrayLength)
	mustNoErr(t, err)
	if string(decoded) != "ababab" {
		t.Fatalf("match decode = %q", decoded)
	}

	_, err = DecodeLZ4Block([]byte{0x10, 0x61}, 5, DefaultMaxArrayLength)
	mustErrContains(t, err, "block produced 1 bytes")
}

func TestLZ4ConverterField(t *testing.T) {
	blob := f1("Blob", 0, TypeBytes)
	blob.ScribeConverter = LZ4Converter
	model := mustDefine(t, ModelDef{Name: "LZ4Packet", Fields: []FieldDef{blob}})
	row := map[string]any{"Blob": []byte("compressible compressible compressible")}
	back := mustDeserialize(t, model, mustSerialize(t, model, row))
	checkBytes(t, back["Blob"].([]byte), row["Blob"].([]byte))

	emptyBack := mustDeserialize(t, model, mustSerialize(t, model, map[string]any{"Blob": []byte{}}))
	if len(emptyBack["Blob"].([]byte)) != 0 {
		t.Fatalf("empty blob len = %d", len(emptyBack["Blob"].([]byte)))
	}
}

// --- framing --------------------------------------------------------------------

func TestMessageFraming(t *testing.T) {
	w := NewWireWriter()
	mustNoErr(t, WriteMessageFrame(w, []byte{1, 2, 3}, nil))
	mustNoErr(t, WriteMessageFrame(w, []byte("second"), nil))
	frames, err := ReadMessageFrames(w.ToBytes(), nil, nil)
	mustNoErr(t, err)
	if len(frames) != 2 {
		t.Fatalf("frames = %d", len(frames))
	}
	checkBytes(t, frames[0], []byte{1, 2, 3})
	if string(frames[1]) != "second" {
		t.Fatalf("frame[1] = %q", frames[1])
	}
	_, err = ReadMessageFrames([]byte{5, 0, 0, 0, 1}, nil, nil)
	var trunc *ScribeTruncatedInputError
	if !errors.As(err, &trunc) {
		t.Fatalf("truncated frame error = %T %v, want *ScribeTruncatedInputError", err, err)
	}
}

func TestFramingLengthPrefixOptions(t *testing.T) {
	// U8: one-byte header, sync round-trip + overflow.
	w8 := NewWireWriter()
	mustNoErr(t, WriteMessageFrame(w8, []byte{1, 2, 3}, &ScribeFramingOptions{LengthPrefix: FrameU8}))
	checkBytes(t, w8.ToBytes(), []byte{3, 1, 2, 3})
	frames, err := ReadMessageFrames(w8.ToBytes(), nil, &ScribeFramingOptions{LengthPrefix: FrameU8})
	mustNoErr(t, err)
	checkBytes(t, frames[0], []byte{1, 2, 3})
	mustErr(t, WriteMessageFrame(NewWireWriter(), make([]byte, 300), &ScribeFramingOptions{LengthPrefix: FrameU8}))

	// U16 big-endian: 300-byte payload survives (header 0x01 0x2C), 70,000 does not.
	w16 := NewWireWriter()
	payload300 := bytes.Repeat([]byte{7}, 300)
	be := &ScribeFramingOptions{LengthPrefix: FrameU16, Endian: EndianBig}
	mustNoErr(t, WriteMessageFrame(w16, payload300, be))
	b16 := w16.ToBytes()
	checkBytes(t, b16[:2], []byte{0x01, 0x2c})
	frames16, err := ReadMessageFrames(b16, nil, be)
	mustNoErr(t, err)
	checkBytes(t, frames16[0], payload300)
	mustErr(t, WriteMessageFrame(NewWireWriter(), make([]byte, 70_000), &ScribeFramingOptions{LengthPrefix: FrameU16}))

	// U16 little-endian model round-trip over a 1-byte-chunk reader.
	model := goldenPrimitivesModel(t)
	row := map[string]any{"A": int32(1), "B": uint16(2), "C": uint32(3), "D": int32(4), "E": "x", "F": true}
	le := &ScribeFramingOptions{LengthPrefix: FrameU16, Endian: EndianLittle}
	var buf bytes.Buffer
	mustNoErr(t, WriteModelFrame(&buf, model, row, nil, le))
	var got []map[string]any
	mustNoErr(t, ReadModels(&oneByteReader{b: buf.Bytes()}, model, nil, le, func(r map[string]any) error {
		got = append(got, r)
		return nil
	}))
	if len(got) != 1 {
		t.Fatalf("models = %d", len(got))
	}
	checkDeepEqual(t, got[0], row)

	// Truncated U16 header (single byte then EOF) throws.
	_, err = ReadFrame(bytes.NewReader([]byte{1}), nil, &ScribeFramingOptions{LengthPrefix: FrameU16})
	var trunc *ScribeTruncatedInputError
	if !errors.As(err, &trunc) {
		t.Fatalf("truncated header error = %T %v", err, err)
	}
}

// oneByteReader yields one byte per Read — the chunk-boundary torture case.
type oneByteReader struct {
	b   []byte
	pos int
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.b) {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = r.b[r.pos]
	r.pos++
	return 1, nil
}

func TestTaggedEnvelopes(t *testing.T) {
	raw, err := WriteTagged([]TaggedEntry{
		{Tag: 7, Payload: []byte{9}},
		{Tag: 1, Payload: []byte{1, 2}},
	}, nil)
	mustNoErr(t, err)
	all, err := ReadTagged(raw, nil)
	mustNoErr(t, err)
	checkBytes(t, all[1], []byte{1, 2})
	checkBytes(t, all[7], []byte{9})

	known, err := ReadTagged(raw, &TaggedOptions{KnownTags: []uint32{1}})
	mustNoErr(t, err)
	if len(known) != 1 {
		t.Fatalf("known size = %d", len(known))
	}
	if _, ok := known[7]; ok {
		t.Fatal("tag 7 should be skipped")
	}

	_, err = WriteTagged([]TaggedEntry{{Tag: 0, Payload: []byte{1}}}, nil)
	mustErrContains(t, err, "Tag zero is reserved")
	_, err = WriteTagged([]TaggedEntry{{Tag: 3, Payload: []byte{1}}}, &TaggedOptions{ReservedTags: []uint32{3}})
	mustErrContains(t, err, "reserved")

	w := NewWireWriter()
	w.WriteUInt32(0, EndianLittle)
	w.WriteUInt32(1, EndianLittle)
	w.WriteUInt8(0xaa)
	_, err = ReadTagged(w.ToBytes(), nil)
	mustErrContains(t, err, "positive")
}

func TestUnions(t *testing.T) {
	circle := mustDefine(t, ModelDef{Name: "Circle", Fields: []FieldDef{f1("Radius", 0, TypeFloat64)}})
	label := mustDefine(t, ModelDef{Name: "Label", Fields: []FieldDef{f1("Text", 0, TypeString)}})
	shape := &UnionDef{Name: "Shape", Cases: map[uint32]*ModelDef{1: circle, 2: label}}

	raw, err := SerializeUnion(shape, UnionValue{Tag: 2, Value: map[string]any{"Text": "hi"}}, nil)
	mustNoErr(t, err)
	back, err := DeserializeUnion(shape, raw, nil)
	mustNoErr(t, err)
	if back.Tag != 2 || back.Value["Text"] != "hi" {
		t.Fatalf("union back = %#v", back)
	}
	_, err = DeserializeUnion(shape, []byte{9}, nil)
	mustErrContains(t, err, "Unknown union tag 9")
}

func TestWhenEnumLiteral(t *testing.T) {
	mode := f1("Mode", 0, TypeEnum)
	mode.Enum = &EnumDef{Underlying: TypeInt32, Values: map[string]any{"Off": int32(0), "On": int32(1)}}
	extra := f1("Extra", 1, TypeString)
	extra.When = "Mode == On"
	model := mustDefine(t, ModelDef{Name: "ModePacket", Fields: []FieldDef{mode, extra}})

	on := mustSerialize(t, model, map[string]any{"Mode": int32(1), "Extra": "yes"})
	checkDeepEqual(t, mustDeserialize(t, model, on), map[string]any{"Mode": int32(1), "Extra": "yes"})
	off := mustSerialize(t, model, map[string]any{"Mode": int32(0), "Extra": "yes"})
	checkDeepEqual(t, mustDeserialize(t, model, off), map[string]any{"Mode": int32(0), "Extra": ""})
}

func TestCountFromMismatch(t *testing.T) {
	model := goldenFramingModel(t)
	_, err := SerializeModel(model, map[string]any{
		"Length": uint32(9), "Payload": []byte{1}, "Tag": []byte{}, "Check": uint16(0),
	}, nil)
	mustErrContains(t, err, "CountFrom")
}

func TestTruncatedInput(t *testing.T) {
	model := goldenPrimitivesModel(t)
	raw := goldenBytes(t, "G1_Primitives.bin")
	_, err := DeserializeModel(model, raw[:len(raw)-1], nil)
	var trunc *ScribeTruncatedInputError
	if !errors.As(err, &trunc) {
		t.Fatalf("short input error = %T %v", err, err)
	}
	_, err = DeserializeModel(model, nil, nil)
	if !errors.As(err, &trunc) {
		t.Fatalf("empty input error = %T %v", err, err)
	}
}

// --- layout / schema----------------------------------------------------------------

const hashNS = "StreamScribe.Tests.Serialization."

func hashModel(name string, fields []FieldDef) *ModelDef {
	return &ModelDef{Name: hashNS + name, Fields: fields}
}

func TestLayoutHashGoldens(t *testing.T) {
	b := f1("B", 1, TypeUInt16)
	b.Endian = EndianBig
	c := f1("C", 2, TypeUInt32)
	c.Format = FormatVarUInt32
	d := f1("D", 3, TypeInt32)
	d.Format = FormatInt24
	primitives := hashModel("GoldenPrimitives", []FieldDef{
		f1("A", 0, TypeInt32), b, c, d, f1("E", 4, TypeString), f1("F", 5, TypeBool),
	})
	kind := f1("Kind", 0, TypeUInt32)
	kind.BitWidth = 2
	flags := f1("Flags", 0, TypeUInt32)
	flags.BitOffset = 2
	flags.BitWidth = 3
	bits := hashModel("GoldenBits", []FieldDef{kind, flags})
	data := f1("Data", 1, TypeBytes)
	data.CountFrom = "Length"
	checksum := f1("Checksum", 2, TypeUInt32)
	checksum.ScribeConverter = CRC32Converter
	crc := hashModel("GoldenCrc", []FieldDef{f1("Length", 0, TypeUInt32), data, checksum})
	yield := f1("Yield", 1, TypeInt32)
	yield.When = "Armed"
	when := hashModel("GoldenWhen", []FieldDef{f1("Armed", 0, TypeBool), yield})
	payload := f1("Payload", 1, TypeInt32)
	payload.When = "HasPayload"
	whenPacket := hashModel("WhenPacket", []FieldDef{
		f1("HasPayload", 0, TypeBool), payload, f1("Trailer", 2, TypeByte),
	})
	payloadB := f1("Payload", 1, TypeBytes)
	payloadB.CountFrom = "Length"
	tag := f1("Tag", 2, TypeBytes)
	tag.FixedLength = 4
	check := f1("Check", 3, TypeUInt16)
	check.PadAfter = 2
	framing := hashModel("GoldenFraming", []FieldDef{
		f1("Length", 0, TypeUInt32), payloadB, tag, check,
	})

	cases := []struct {
		model *ModelDef
		want  string
	}{
		{primitives, "125efb6934e78486"},
		{bits, "563edc108ec328cd"},
		{crc, "4d80503106e2898a"},
		{when, "6256d2ecf581bd43"},
		{whenPacket, "d94e10cfc6ccdcaa"},
		{framing, "ec201b9ca927f975"},
	}
	for _, tc := range cases {
		got, err := LayoutHash(tc.model)
		mustNoErr(t, err)
		if got != tc.want {
			t.Errorf("LayoutHash(%s) = %s, want %s", tc.model.Name, got, tc.want)
		}
	}
	fp, err := Fingerprint(bits)
	mustNoErr(t, err)
	lh, err := LayoutHash(bits)
	mustNoErr(t, err)
	if fp != lh {
		t.Fatalf("fingerprint %s != layoutHash %s", fp, lh)
	}
	if lh == func() string { h, _ := LayoutHash(primitives); return h }() {
		t.Fatal("distinct models share a hash")
	}
}

func TestDumpLayout(t *testing.T) {
	yield := f1("Yield", 1, TypeInt32)
	yield.When = "Armed"
	when := hashModel("GoldenWhen", []FieldDef{f1("Armed", 0, TypeBool), yield})
	dump, err := DumpLayout(when)
	mustNoErr(t, err)
	if !strings.Contains(dump, "when Armed") {
		t.Fatalf("dump missing when: %s", dump)
	}

	kind := f1("Kind", 0, TypeUInt32)
	kind.BitWidth = 2
	flags := f1("Flags", 0, TypeUInt32)
	flags.BitOffset = 2
	flags.BitWidth = 3
	bits := hashModel("GoldenBits", []FieldDef{kind, flags})
	dump, err = DumpLayout(bits)
	mustNoErr(t, err)
	if !strings.Contains(dump, "bits 2+3 of 8 (Little)") {
		t.Fatalf("dump missing bits: %s", dump)
	}

	payload := f1("Payload", 1, TypeBytes)
	payload.CountFrom = "Length"
	tag := f1("Tag", 2, TypeBytes)
	tag.FixedLength = 4
	framing := hashModel("GoldenFraming", []FieldDef{
		f1("Length", 0, TypeUInt32), payload, tag, f1("Check", 3, TypeUInt16),
	})
	dump, err = DumpLayout(framing)
	mustNoErr(t, err)
	if !strings.Contains(dump, "count from Length") || !strings.Contains(dump, "fixed 4") {
		t.Fatalf("dump missing framing details: %s", dump)
	}

	data := f1("Data", 1, TypeBytes)
	data.CountFrom = "Length"
	checksum := f1("Checksum", 2, TypeUInt32)
	checksum.ScribeConverter = CRC32Converter
	crc := hashModel("GoldenCrc", []FieldDef{f1("Length", 0, TypeUInt32), data, checksum})
	dump, err = DumpLayout(crc)
	mustNoErr(t, err)
	if !strings.Contains(dump, "converter StreamScribe.Serialization.ScribeCrc32Converter") {
		t.Fatalf("dump missing converter: %s", dump)
	}
}

func TestEnsureCompatible(t *testing.T) {
	kind := f1("Kind", 0, TypeUInt32)
	kind.BitWidth = 2
	flags := f1("Flags", 0, TypeUInt32)
	flags.BitOffset = 2
	flags.BitWidth = 3
	bits := hashModel("GoldenBits", []FieldDef{kind, flags})
	err := EnsureCompatible(bits, "0000000000000000")
	mustErrContains(t, err, "Protocol mismatch")
	var hs *ScribeHandshakeError
	if !errors.As(err, &hs) {
		t.Fatalf("error type = %T", err)
	}
	lh, _ := LayoutHash(bits)
	mustNoErr(t, EnsureCompatible(bits, lh))
}

func schemaFixtures(t *testing.T) (customer, order *ModelDef) {
	t.Helper()
	level := f1("Level", 1, TypeInt32)
	level.Optional = true
	customer = &ModelDef{Name: "SchemaCustomer", Fields: []FieldDef{
		f1("Name", 0, TypeString), level,
	}}
	cust := f1("Customer", 1, TypeModel)
	cust.Model = customer
	raw := f1("Raw", 2, TypeBytes)
	raw.CountFrom = "Id"
	note := f1("Note", 4, TypeString)
	note.When = "HasNote"
	order = mustDefine(t, ModelDef{Name: "SchemaOrder", Fields: []FieldDef{
		f1("Id", 0, TypeInt32), cust, raw, f1("HasNote", 3, TypeBool), note,
	}})
	return customer, order
}

func TestJSONSchemaExport(t *testing.T) {
	customer, order := schemaFixtures(t)
	schema, err := ToJSONSchema(order)
	mustNoErr(t, err)
	for _, want := range []string{
		`"$schema":"https://json-schema.org/draft/2020-12/schema"`,
		`"title":"SchemaOrder"`,
		`"Id":{"type":"integer"}`,
		`"Customer":{"$ref":"#/$defs/SchemaCustomer"}`,
		`"Raw":{"type":"string","contentEncoding":"base64"}`,
		`"required":["Id","Customer","Raw","HasNote"]`,
		`"$defs":{"SchemaCustomer":{"type":"object"`,
	} {
		if !strings.Contains(schema, want) {
			t.Fatalf("schema missing %s\nschema: %s", want, schema)
		}
	}
	cs, err := ToJSONSchema(customer)
	mustNoErr(t, err)
	if !strings.Contains(cs, `"required":["Name"]`) {
		t.Fatalf("customer schema: %s", cs)
	}
}

func TestTypeScriptExport(t *testing.T) {
	_, order := schemaFixtures(t)
	ts, err := ToTypeScript(order)
	mustNoErr(t, err)
	for _, want := range []string{
		"export interface SchemaOrder {",
		"Id: number;",
		"Customer: SchemaCustomer;",
		"Raw: Uint8Array;",
		"HasNote: boolean;",
		"Note?: string;",
		"export interface SchemaCustomer {",
		"Level?: number;",
	} {
		if !strings.Contains(ts, want) {
			t.Fatalf("typescript missing %q\n%s", want, ts)
		}
	}
}

// --- parity completion --------------------------------------------------------------

func TestLZ4EncoderCompresses(t *testing.T) {
	repetitive := bytes.Repeat([]byte{7}, 10000)
	encoded := EncodeLZ4Block(repetitive)
	if len(encoded) >= 100 {
		t.Fatalf("expected strong compression, got %d bytes", len(encoded))
	}
	back, err := DecodeLZ4Block(encoded, len(repetitive), DefaultMaxArrayLength)
	mustNoErr(t, err)
	checkBytes(t, back, repetitive)

	semi := make([]byte, 8192)
	for i := range semi {
		if i%97 < 90 {
			semi[i] = byte((i >> 3) & 0xff)
		} else {
			semi[i] = byte((i * 31) & 0xff)
		}
	}
	encSemi := EncodeLZ4Block(semi)
	if len(encSemi) >= len(semi) {
		t.Fatalf("semi-repetitive did not compress: %d -> %d", len(semi), len(encSemi))
	}
	back2, err := DecodeLZ4Block(encSemi, len(semi), DefaultMaxArrayLength)
	mustNoErr(t, err)
	checkBytes(t, back2, semi)

	empty, err := DecodeLZ4Block(EncodeLZ4Block(nil), 0, DefaultMaxArrayLength)
	mustNoErr(t, err)
	if len(empty) != 0 {
		t.Fatalf("empty decode len = %d", len(empty))
	}
}

type identityBrotliCodec struct{}

func (identityBrotliCodec) Compress(data []byte) ([]byte, error) {
	return append([]byte(nil), data...), nil
}

func (identityBrotliCodec) Decompress(data []byte, maxOutputLength int) ([]byte, error) {
	if len(data) > maxOutputLength {
		return nil, formatErrorf("output exceeds %d bytes", maxOutputLength)
	}
	return append([]byte(nil), data...), nil
}

func TestBrotliConverter(t *testing.T) {
	// No codec configured: clear failure (Go stdlib has no Brotli).
	dataField := f1("Data", 0, TypeBytes)
	dataField.ScribeConverter = BrotliConverter
	model := mustDefine(t, ModelDef{Name: "BrotliPacket", Fields: []FieldDef{dataField}})
	row := map[string]any{"Data": []byte(strings.Repeat("compressible data ", 20))}
	_, err := SerializeModel(model, row, nil)
	mustErrContains(t, err, "codec unavailable")

	// With a codec: round-trip through a model.
	dataField2 := f1("Data", 0, TypeBytes)
	dataField2.ScribeConverter = MakeBrotliConverter(DefaultMaxArrayLength, identityBrotliCodec{})
	model2 := mustDefine(t, ModelDef{Name: "BrotliPacket", Fields: []FieldDef{dataField2}})
	back := mustDeserialize(t, model2, mustSerialize(t, model2, row))
	checkBytes(t, back["Data"].([]byte), row["Data"].([]byte))

	// Compressed length above the cap is rejected before decompression.
	small := MakeBrotliConverter(4, identityBrotliCodec{})
	w := NewWireWriter()
	w.WriteVarUInt32(100)
	_, err = small.Read(NewWireReader(w.ToBytes()), ConverterContext{Endian: EndianLittle, Options: DefaultOptions})
	mustErrContains(t, err, "exceeds the maximum")
}

type addOneConverter struct{}

func (addOneConverter) Name() string { return "" }

func (addOneConverter) Write(w *WireWriter, value any, ctx ConverterContext) error {
	n, err := toInt64Value(value, "converter value")
	if err != nil {
		return err
	}
	w.WriteUInt32(uint32(n+1), ctx.Endian)
	return nil
}

func (addOneConverter) Read(r *WireReader, ctx ConverterContext) (any, error) {
	v, err := r.ReadUInt32(ctx.Endian)
	if err != nil {
		return nil, err
	}
	return int32(v) - 1, nil
}

func TestNamedConverterRegistry(t *testing.T) {
	ClearNamedConverters()
	defer ClearNamedConverters()
	mustNoErr(t, RegisterConverter("test-suite/add-one", addOneConverter{}, TypeInt32))
	mustErr(t, RegisterConverter("test-suite/add-one", addOneConverter{}, TypeInt32))

	offset := f1("Offset", 1, TypeInt32)
	offset.ConverterName = "test-suite/add-one"
	model := mustDefine(t, ModelDef{Name: "InlinePacket", Fields: []FieldDef{
		f1("Id", 0, TypeInt32), offset,
	}})
	row := map[string]any{"Id": int32(1), "Offset": int32(5)}
	raw := mustSerialize(t, model, row)
	checkDeepEqual(t, mustDeserialize(t, model, raw), row)

	dump, err := DumpLayout(model)
	mustNoErr(t, err)
	if !strings.Contains(dump, "inline converter 'test-suite/add-one'") {
		t.Fatalf("dump missing inline converter: %s", dump)
	}
	text, err := Inspect(model, raw, nil)
	mustNoErr(t, err)
	if !strings.Contains(text, ".Offset : inline converter 'test-suite/add-one' = 5") {
		t.Fatalf("inspect missing converter line:\n%s", text)
	}

	x := f1("X", 0, TypeInt32)
	x.ConverterName = "test-suite/never-registered"
	unknown := mustDefine(t, ModelDef{Name: "UnknownConvPacket", Fields: []FieldDef{x}})
	_, err = SerializeModel(unknown, map[string]any{"X": int32(1)}, nil)
	mustErrContains(t, err, "unknown inline converter")
}

func TestListCollectionKindHash(t *testing.T) {
	elem := func() *TypeOptions { return &TypeOptions{Type: TypeInt32} }
	asArrayField := f1("Items", 0, TypeArray)
	asArrayField.Element = elem()
	asArray := &ModelDef{Name: "Bag", Fields: []FieldDef{asArrayField}}
	asListField := f1("Items", 0, TypeArray)
	asListField.Element = elem()
	asListField.Collection = CollectionList
	asList := &ModelDef{Name: "Bag", Fields: []FieldDef{asListField}}

	hArray, err := LayoutHash(asArray)
	mustNoErr(t, err)
	hList, err := LayoutHash(asList)
	mustNoErr(t, err)
	if hArray == hList {
		t.Fatal("list and array kinds must hash differently")
	}
	dArray, err := DumpLayout(asArray)
	mustNoErr(t, err)
	dList, err := DumpLayout(asList)
	mustNoErr(t, err)
	if dArray != dList {
		t.Fatalf("dumps differ:\n%s\nvs\n%s", dArray, dList)
	}
}

func baselineFixtures() (doc, shape *ModelDef, shapeU *UnionDef) {
	circle := &ModelDef{Name: "BaselineCircle", Fields: []FieldDef{f1("Radius", 0, TypeFloat64)}}
	square := &ModelDef{Name: "BaselineSquare", Fields: []FieldDef{f1("Side", 0, TypeFloat64)}}
	shapeU = &UnionDef{Name: "BaselineShape", Cases: map[uint32]*ModelDef{1: circle, 2: square}}
	shapeField := f1("Shape", 1, TypeUnion)
	shapeField.Union = shapeU
	note := f1("Note", 3, TypeString)
	note.Optional = true
	doc = &ModelDef{Name: "BaselineDoc", Fields: []FieldDef{
		f1("Title", 0, TypeString), shapeField, f1("Count", 2, TypeUInt32), note,
	}}
	_ = shape
	return doc, nil, shapeU
}

func TestBaselineDumpAndVerify(t *testing.T) {
	doc, _, shape := baselineFixtures()
	baseline, err := DumpBaseline(doc, shape)
	mustNoErr(t, err)
	want := strings.Join([]string{
		"# StreamScribe wire baseline v1. Lines: 'Type.Member: Order' and 'Type#tag: Case'.",
		"# Regenerate with ScribeDebug.DumpBaseline() only for intentional protocol changes and review the diff.",
		"BaselineCircle.Radius: 0",
		"BaselineDoc.Title: 0",
		"BaselineDoc.Shape: 1",
		"BaselineDoc.Count: 2",
		"BaselineDoc.Note: 3",
		"BaselineShape#1: BaselineCircle",
		"BaselineShape#2: BaselineSquare",
		"BaselineSquare.Side: 0",
	}, "\n")
	if baseline != want {
		t.Fatalf("baseline mismatch:\n got:\n%s\nwant:\n%s", baseline, want)
	}
	again, err := DumpBaseline(shape, doc)
	mustNoErr(t, err)
	if again != baseline {
		t.Fatal("baseline dump not stable under root reordering")
	}
	mustNoErr(t, VerifyBaseline(baseline, doc, shape))

	withoutTitle := *doc
	withoutTitle.Fields = nil
	for _, f := range doc.Fields {
		if f.Name != "Title" {
			withoutTitle.Fields = append(withoutTitle.Fields, f)
		}
	}
	mustErrContains(t, VerifyBaseline(baseline, &withoutTitle, shape), "was removed")
	mustErrContains(t, VerifyBaseline(strings.Replace(baseline, "BaselineDoc.Count: 2", "BaselineDoc.Count: 9", 1), doc, shape), "moved from order")
	mustErrContains(t, VerifyBaseline(strings.Replace(baseline, "BaselineDoc.Title: 0\n", "", 1), doc, shape), "new and required")

	v2 := *doc
	v2.Fields = append(append([]FieldDef(nil), doc.Fields...), func() FieldDef {
		extra := f1("Extra", 4, TypeString)
		extra.Optional = true
		return extra
	}())
	mustNoErr(t, VerifyBaseline(baseline, &v2, shape))

	mustErrContains(t, VerifyBaseline(strings.Replace(baseline, "BaselineShape#2: BaselineSquare", "BaselineShape#2: BaselineCircle", 1), doc, shape), "changed case set")
	mustErrContains(t, VerifyBaseline("this is not a baseline", doc), "Malformed baseline")
}

func TestBaselinesMatch(t *testing.T) {
	doc, _, shape := baselineFixtures()
	baseline, err := DumpBaseline(doc, shape)
	mustNoErr(t, err)
	ok, err := BaselinesMatch(baseline, baseline)
	mustNoErr(t, err)
	if !ok {
		t.Fatal("identical baselines should match")
	}
	lines := strings.Split(baseline, "\n")
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	ok, err = BaselinesMatch(baseline, strings.Join(lines, "\n"))
	mustNoErr(t, err)
	if !ok {
		t.Fatal("reordered baselines should match")
	}
	ok, err = BaselinesMatch(baseline, strings.Replace(baseline, "BaselineDoc.Count: 2", "BaselineDoc.Count: 3", 1))
	mustNoErr(t, err)
	if ok {
		t.Fatal("changed baselines must not match")
	}
	_, err = BaselinesMatch("nope", "also nope")
	mustErrContains(t, err, "Malformed baseline")
}

func TestInspect(t *testing.T) {
	model := goldenPrimitivesModel(t)
	raw := mustSerialize(t, model, map[string]any{
		"A": int32(0x01020304), "B": uint16(0x0506), "C": uint32(300),
		"D": int32(-1), "E": "Hi", "F": true,
	})
	dump, err := Inspect(model, raw, nil)
	mustNoErr(t, err)
	for _, want := range []string{
		".A : Int32 (Little) = 16909060",
		".B : UInt16 (Big) = 1286",
		`.E : string (Utf8, prefix VarUInt32) = "Hi"`,
		".F : Boolean (Little) = True",
		"0000..0004",
	} {
		if !strings.Contains(dump, want) {
			t.Fatalf("inspect missing %q\n%s", want, dump)
		}
	}
	short, err := Inspect(model, raw[:5], nil)
	mustNoErr(t, err)
	if !strings.Contains(short, "<truncated:") {
		t.Fatalf("inspect missing truncated marker:\n%s", short)
	}
	extended := append(append([]byte(nil), raw...), 9, 9, 9)
	trail, err := Inspect(model, extended, nil)
	mustNoErr(t, err)
	if !strings.Contains(trail, "trailing 3 byte(s) ignored") {
		t.Fatalf("inspect missing trailing note:\n%s", trail)
	}

	yield := f1("Yield", 1, TypeInt32)
	yield.When = "Armed"
	level := f1("Level", 2, TypeInt32)
	level.Optional = true
	whenModel := mustDefine(t, ModelDef{Name: "InspectWhen", Fields: []FieldDef{
		f1("Armed", 0, TypeBool), yield, level,
	}})
	absent, err := Inspect(whenModel, mustSerialize(t, whenModel, map[string]any{
		"Armed": false, "Yield": int32(42), "Level": int32(7),
	}), nil)
	mustNoErr(t, err)
	if !strings.Contains(absent, ".Yield : <absent: When 'Armed' was not true>") {
		t.Fatalf("inspect missing when-absent marker:\n%s", absent)
	}
	armedRaw := mustSerialize(t, whenModel, map[string]any{
		"Armed": true, "Yield": int32(42), "Level": int32(7),
	})
	endAbsent, err := Inspect(whenModel, armedRaw[:5], nil)
	mustNoErr(t, err)
	if !strings.Contains(endAbsent, ".Level : <absent: end of input>") {
		t.Fatalf("inspect missing end-absent marker:\n%s", endAbsent)
	}

	bits := goldenBitsModel(t)
	bitsDump, err := Inspect(bits, mustSerialize(t, bits, map[string]any{
		"Kind": uint32(3), "Flags": uint32(5),
	}), nil)
	mustNoErr(t, err)
	if !strings.Contains(bitsDump, "bits 2+3 of 8 (Little) = 5") {
		t.Fatalf("inspect missing bits line:\n%s", bitsDump)
	}
}

func TestScanFrames(t *testing.T) {
	var buf bytes.Buffer
	mustNoErr(t, WriteFrame(&buf, []byte{1, 2, 3}, nil))
	mustNoErr(t, WriteFrame(&buf, []byte{4}, nil))
	frames := ScanFrames(buf.Bytes(), nil)
	if len(frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(frames))
	}
	first := frames[0]
	if first.Index != 0 || first.Offset != 0 || first.HeaderLength != 4 || first.PayloadOffset() != 4 ||
		first.DeclaredLength != 3 || first.TotalLength() != 7 || first.IsTruncated {
		t.Fatalf("first frame = %+v", first)
	}
	if frames[1].Offset != 7 || frames[1].DeclaredLength != 1 || frames[1].IsTruncated {
		t.Fatalf("second frame = %+v", frames[1])
	}

	cut := ScanFrames(buf.Bytes()[:6], nil)
	if len(cut) != 1 || !cut[0].IsTruncated || cut[0].DeclaredLength != 3 {
		t.Fatalf("cut payload = %+v", cut)
	}

	var one bytes.Buffer
	mustNoErr(t, WriteFrame(&one, []byte{9}, nil))
	cutHeader := ScanFrames(one.Bytes()[:3], nil)
	if len(cutHeader) != 1 || !cutHeader[0].IsTruncated || cutHeader[0].HeaderLength != 3 || cutHeader[0].DeclaredLength != 0 {
		t.Fatalf("cut header = %+v", cutHeader)
	}
	if got := ScanFrames(nil, nil); len(got) != 0 {
		t.Fatalf("empty scan = %d frames", len(got))
	}

	be := ScanFrames([]byte{0x00, 0x03, 9, 8, 7}, &ScribeFramingOptions{LengthPrefix: FrameU16, Endian: EndianBig})
	if len(be) != 1 || be[0].HeaderLength != 2 || be[0].DeclaredLength != 3 || be[0].IsTruncated {
		t.Fatalf("u16be = %+v", be)
	}
}

func TestScanTaggedFields(t *testing.T) {
	data, err := WriteTagged([]TaggedEntry{
		{Tag: 1, Payload: []byte{0xaa}},
		{Tag: 3, Payload: []byte{0xbb, 0xcc}},
	}, nil)
	mustNoErr(t, err)
	fields := ScanTaggedFields(data)
	if len(fields) != 2 {
		t.Fatalf("fields = %d, want 2", len(fields))
	}
	first := fields[0]
	if first.Index != 0 || first.Tag != 1 || first.Offset != 0 || first.HeaderLength != 8 ||
		first.PayloadOffset() != 8 || first.DeclaredLength != 1 || first.IsTruncated || first.IsOutOfOrder {
		t.Fatalf("first field = %+v", first)
	}
	if fields[1].Tag != 3 || fields[1].Offset != 9 || fields[1].DeclaredLength != 2 {
		t.Fatalf("second field = %+v", fields[1])
	}

	w := NewWireWriter()
	w.WriteUInt32(3, EndianLittle)
	w.WriteUInt32(1, EndianLittle)
	w.WriteBytes([]byte{7})
	w.WriteUInt32(2, EndianLittle)
	w.WriteUInt32(1, EndianLittle)
	w.WriteBytes([]byte{8})
	oo := ScanTaggedFields(w.ToBytes())
	if len(oo) != 2 || oo[1].Tag != 2 || !oo[1].IsOutOfOrder {
		t.Fatalf("out of order = %+v", oo)
	}

	cut := ScanTaggedFields(data[:18])
	if len(cut) != 2 || !cut[1].IsTruncated || cut[1].DeclaredLength != 2 {
		t.Fatalf("cut = %+v", cut)
	}
	if got := ScanTaggedFields(nil); len(got) != 0 {
		t.Fatalf("empty scan = %d fields", len(got))
	}
}

func TestInspectEntries(t *testing.T) {
	model := goldenPrimitivesModel(t)
	raw := mustSerialize(t, model, map[string]any{
		"A": int32(42), "B": uint16(5), "C": uint32(300),
		"D": int32(-1), "E": "Hi", "F": true,
	})
	dump, err := Inspect(model, raw, nil)
	mustNoErr(t, err)
	entries, err := InspectEntries(model, raw, nil)
	mustNoErr(t, err)
	if want := strings.Count(dump, "\n") + 1; len(entries) != want {
		t.Fatalf("entries = %d, dump lines = %d", len(entries), want)
	}
	var a *ScribeInspectEntry
	for i := range entries {
		if strings.HasSuffix(entries[i].Path, ".A") {
			a = &entries[i]
		}
	}
	if a == nil {
		t.Fatalf("no .A entry in %+v", entries)
	}
	if a.Offset != 0 || a.EndOffset != 4 || a.Preview != "42" || a.IsMarker || !strings.Contains(a.Description, "Int32") {
		t.Fatalf("A entry = %+v", *a)
	}

	truncated, err := InspectEntries(model, raw[:5], nil)
	mustNoErr(t, err)
	last := truncated[len(truncated)-1]
	if !last.IsMarker || !strings.HasPrefix(last.Description, "truncated:") || last.Offset != -1 {
		t.Fatalf("truncated last = %+v", last)
	}

	yield := f1("Yield", 1, TypeInt32)
	yield.When = "Armed"
	level := f1("Level", 2, TypeInt32)
	level.Optional = true
	whenModel := mustDefine(t, ModelDef{Name: "EntriesWhen", Fields: []FieldDef{
		f1("Armed", 0, TypeBool), yield, level,
	}})
	armedRaw := mustSerialize(t, whenModel, map[string]any{
		"Armed": true, "Yield": int32(42), "Level": int32(7),
	})
	absent, err := InspectEntries(whenModel, armedRaw[:5], nil)
	mustNoErr(t, err)
	var lvl *ScribeInspectEntry
	for i := range absent {
		if strings.HasSuffix(absent[i].Path, ".Level") {
			lvl = &absent[i]
		}
	}
	if lvl == nil || !lvl.IsMarker || !strings.HasPrefix(lvl.Description, "absent:") || lvl.EndOffset != -1 {
		t.Fatalf("absent Level = %+v (all: %+v)", lvl, absent)
	}
}

func TestAsyncFraming(t *testing.T) {
	model := goldenPrimitivesModel(t)
	row1 := map[string]any{"A": int32(1), "B": uint16(2), "C": uint32(3), "D": int32(4), "E": "x", "F": true}
	row2 := map[string]any{"A": int32(5), "B": uint16(6), "C": uint32(7), "D": int32(8), "E": "yy", "F": false}
	var buf bytes.Buffer
	mustNoErr(t, WriteModelFrame(&buf, model, row1, nil, nil))
	mustNoErr(t, WriteModelFrame(&buf, model, row2, nil, nil))

	var got []map[string]any
	mustNoErr(t, ReadModels(&oneByteReader{b: buf.Bytes()}, model, nil, nil, func(r map[string]any) error {
		got = append(got, r)
		return nil
	}))
	if len(got) != 2 {
		t.Fatalf("models = %d", len(got))
	}
	checkDeepEqual(t, got[0], row1)
	checkDeepEqual(t, got[1], row2)

	first, err := ReadFrame(bytes.NewReader(buf.Bytes()), nil, nil)
	mustNoErr(t, err)
	if len(first) == 0 {
		t.Fatal("first frame empty")
	}

	truncated := buf.Bytes()[:len(buf.Bytes())-2]
	err = ReadModels(&oneByteReader{b: truncated}, model, nil, nil, func(r map[string]any) error { return nil })
	var trunc *ScribeTruncatedInputError
	if !errors.As(err, &trunc) {
		t.Fatalf("truncated stream error = %T %v", err, err)
	}
}

// --- direct stream layer -------------------------------------------------------------

func TestDirectWireOperations(t *testing.T) {
	writer := NewWireWriter()
	writer.WriteInt32BigEndian(0x01020304)
	writer.WriteUInt16LittleEndian(0x0506)
	writer.WriteInt8(-5)
	mustNoErr(t, writer.WriteStringU8("hi"))
	mustNoErr(t, writer.WriteStringU16("hé", EndianBig))
	mustNoErr(t, writer.WriteStringU32("x", EndianLittle))
	writer.WriteHalf(1.5)
	raw := writer.ToBytes()

	reader := NewWireReader(raw)
	v32, err := reader.ReadInt32BigEndian()
	mustNoErr(t, err)
	if v32 != 0x01020304 {
		t.Fatalf("int32be = %#x", v32)
	}
	v16, err := reader.ReadUInt16LittleEndian()
	mustNoErr(t, err)
	if v16 != 0x0506 {
		t.Fatalf("uint16le = %#x", v16)
	}
	v8, err := reader.ReadInt8()
	mustNoErr(t, err)
	if v8 != -5 {
		t.Fatalf("int8 = %d", v8)
	}
	s1, err := reader.ReadStringU8()
	mustNoErr(t, err)
	if s1 != "hi" {
		t.Fatalf("s1 = %q", s1)
	}
	s2, err := reader.ReadStringU16(EndianBig)
	mustNoErr(t, err)
	if s2 != "hé" {
		t.Fatalf("s2 = %q", s2)
	}
	s3, err := reader.ReadStringU32(EndianLittle)
	mustNoErr(t, err)
	if s3 != "x" {
		t.Fatalf("s3 = %q", s3)
	}
	half, err := reader.ReadHalf()
	mustNoErr(t, err)
	if half != 1.5 {
		t.Fatalf("half = %v", half)
	}
	if !reader.AtEnd() {
		t.Fatal("not at end")
	}
	if _, ok := reader.TryReadUInt8(); ok {
		t.Fatal("tryReadUInt8 at end should report false")
	}

	// Endian pairs produce exactly the endian-parameter bytes.
	a := NewWireWriter()
	a.WriteInt64BigEndian(9)
	a.WriteDoubleLittleEndian(2.5)
	b := NewWireWriter()
	b.WriteInt64(9, EndianBig)
	b.WriteDouble(2.5, EndianLittle)
	checkBytes(t, a.ToBytes(), b.ToBytes())

	// String caps mirror the .NET extensions.
	mustErrContains(t, NewWireWriter().WriteStringU8(strings.Repeat("x", 256)), "exceeds U8 max")

	// Cursor movement, alignment and try-reads.
	r2 := NewWireReader([]byte{1, 2, 3, 4, 5})
	skipped, err := r2.AlignRead(4)
	mustNoErr(t, err)
	if skipped != 0 {
		t.Fatalf("align skipped = %d", skipped)
	}
	mustNoErr(t, r2.MoveBy(1))
	skipped, err = r2.AlignRead(4)
	mustNoErr(t, err)
	if skipped != 3 {
		t.Fatalf("align skipped = %d", skipped)
	}
	if _, ok, err := r2.TryReadBytes(2); err != nil || ok {
		t.Fatalf("tryReadBytes = ok %v err %v", ok, err)
	}
	if r2.Position() != 4 {
		t.Fatalf("position = %d", r2.Position())
	}
	mustNoErr(t, r2.MoveTo(0))
	two, ok, err := r2.TryReadBytes(2)
	mustNoErr(t, err)
	if !ok {
		t.Fatal("tryReadBytes should succeed")
	}
	checkBytes(t, two, []byte{1, 2})
	var ptrErr *PointerOverflowError
	if err := r2.MoveTo(6); !errors.As(err, &ptrErr) {
		t.Fatalf("moveTo(6) err = %T %v", err, err)
	}
	mustNoErr(t, r2.MoveTo(0))
	if err := r2.MoveBy(-3); !errors.As(err, &ptrErr) {
		t.Fatalf("moveBy(-3) err = %T %v", err, err)
	}

	dest := make([]byte, 4)
	r3 := NewWireReader([]byte{9, 8})
	if n := r3.ReadInto(dest); n != 2 {
		t.Fatalf("readInto = %d", n)
	}
	checkBytes(t, dest[:2], []byte{9, 8})
	mustErrContains(t, r3.ReadExactly(make([]byte, 2)), "Cannot read 2 bytes at position 2 (got 0)")

	// Checksums over the whole stream; CRC-32C check value for "123456789".
	text := []byte("123456789")
	if CRC32(text) != 0xcbf43926 {
		t.Fatal("crc32 check")
	}
	if CRC32C(text) != 0xe3069283 {
		t.Fatal("crc32c check")
	}
	r4 := NewWireReader(text)
	mustNoErr(t, r4.Skip(3))
	if r4.CRC32() != 0xcbf43926 || r4.CRC32C() != 0xe3069283 {
		t.Fatal("reader crc mismatch")
	}
	b0, err := r4.ByteAt(0)
	mustNoErr(t, err)
	if b0 != 0x31 {
		t.Fatalf("byteAt(0) = %#x", b0)
	}
	checkBytes(t, NewWireReader(text).ToBytes(), text)
}

func TestMutableStreamLayer(t *testing.T) {
	stream := NewMutableStream(nil)
	mustNoErr(t, stream.WriteUInt32LittleEndian(0x11223344))
	mustNoErr(t, stream.WriteStringU8("Ok"))
	if stream.Len() != 7 {
		t.Fatalf("length = %d", stream.Len())
	}
	if stream.Position() != 7 {
		t.Fatalf("position = %d", stream.Position())
	}

	// Writes overwrite at the cursor inside existing content, .NET-style.
	mustNoErr(t, stream.MoveTo(0))
	v, err := stream.ReadUInt32LittleEndian()
	mustNoErr(t, err)
	if v != 0x11223344 {
		t.Fatalf("readback = %#x", v)
	}
	mustNoErr(t, stream.MoveTo(0))
	mustNoErr(t, stream.WriteUInt16LittleEndian(0x5566))
	checkBytes(t, stream.ToBytes()[:2], []byte{0x66, 0x55})
	if stream.Len() != 7 {
		t.Fatalf("length after overwrite = %d", stream.Len())
	}

	// FillWith overwrites all existing bytes and parks the cursor at the end.
	mustNoErr(t, stream.FillWith(0xee))
	checkBytes(t, stream.ToBytes(), bytes.Repeat([]byte{0xee}, 7))
	if stream.Position() != 7 {
		t.Fatalf("position after fill = %d", stream.Position())
	}

	// Clone is independent; slice yields a read-only stream.
	cp := stream.Clone()
	mustNoErr(t, cp.MoveTo(0))
	mustNoErr(t, cp.WriteUInt8(1))
	b0, err := stream.ByteAt(0)
	mustNoErr(t, err)
	if b0 != 0xee {
		t.Fatalf("clone leaked into original: %#x", b0)
	}
	slice, err := stream.Slice(2, 2)
	mustNoErr(t, err)
	if slice.Len() != 2 {
		t.Fatalf("slice length = %d", slice.Len())
	}
	sv, err := slice.ReadUInt8()
	mustNoErr(t, err)
	if sv != 0xee {
		t.Fatalf("slice byte = %#x", sv)
	}
	if stream.Equals(cp) {
		t.Fatal("stream should differ from mutated clone")
	}
	if !stream.Equals(stream.ToBytes()) {
		t.Fatal("stream should equal its own bytes")
	}

	// Builder: factories and consume-once build semantics.
	immutable := CreateImmutable([]byte{7, 8})
	iv, err := immutable.ReadUInt8()
	mustNoErr(t, err)
	if iv != 7 {
		t.Fatalf("immutable first byte = %d", iv)
	}
	builder, err := NewStreamBuilder().WithContext([]byte{1, 2, 3})
	mustNoErr(t, err)
	mutable := builder.BuildMutableStream()
	if mutable.Len() != 3 {
		t.Fatalf("built mutable length = %d", mutable.Len())
	}
	if builder.BuildMutableStream().Len() != 0 {
		t.Fatal("context should be consumed")
	}
	_, err = builder.BuildImmutableStream()
	var nullErr *ContextNullError
	if !errors.As(err, &nullErr) {
		t.Fatalf("buildImmutableStream err = %T %v", err, err)
	}
	if CreateStreamBuilder().BuildMutableStream().Len() != 0 {
		t.Fatal("fresh builder mutable should be empty")
	}
	one, err := CreateImmutableStream([]byte{4}).ReadUInt8()
	mustNoErr(t, err)
	if one != 4 {
		t.Fatalf("createImmutableStream byte = %d", one)
	}
}

func TestWriteReadObjectOnStreams(t *testing.T) {
	model := goldenPrimitivesModel(t)
	row := map[string]any{"A": int32(1), "B": uint16(2), "C": uint32(3), "D": int32(4), "E": "x", "F": true}
	stream := NewMutableStream(nil)
	mustNoErr(t, stream.WriteUInt8(0xee)) // model payload starts at offset 1
	mustNoErr(t, WriteObjectToStream(stream, model, row, nil))
	size, err := SerializedSize(model, row, nil)
	mustNoErr(t, err)
	ser := mustSerialize(t, model, row)
	if size != len(ser) {
		t.Fatalf("serializedSize = %d, len = %d", size, len(ser))
	}
	if stream.Len() != 1+size {
		t.Fatalf("stream length = %d, want %d", stream.Len(), 1+size)
	}
	mustNoErr(t, stream.MoveTo(1))
	back, err := ReadObjectFromStream(stream, model, nil)
	mustNoErr(t, err)
	checkDeepEqual(t, back, row)

	writer := NewWireWriter()
	mustNoErr(t, WriteObject(writer, model, row, nil))
	checkBytes(t, writer.ToBytes(), ser)
}

func TestBitPack(t *testing.T) {
	packed, err := PackUInt32(Pack32Field{Value: 0b101, Width: 3}, Pack32Field{Value: 0b11, Width: 2})
	mustNoErr(t, err)
	if packed != 0b11101 {
		t.Fatalf("packed = %#b", packed)
	}
	unpacked, err := UnpackUInt32(packed, 3, 2)
	mustNoErr(t, err)
	checkDeepEqual(t, unpacked, []uint32{0b101, 0b11})
	bits, err := GetBits(packed, 3, 2)
	mustNoErr(t, err)
	if bits != 0b11 {
		t.Fatalf("getBits = %#b", bits)
	}
	set, err := SetBits(0, 4, 3, 0b101)
	mustNoErr(t, err)
	if set != 0b1010000 {
		t.Fatalf("setBits = %#b", set)
	}
	m3, err := MaskUInt32(3)
	mustNoErr(t, err)
	if m3 != 0b111 {
		t.Fatalf("mask3 = %#b", m3)
	}
	m32, err := MaskUInt32(32)
	mustNoErr(t, err)
	if m32 != 0xffffffff {
		t.Fatalf("mask32 = %#x", m32)
	}
	m64, err := MaskUInt64(64)
	mustNoErr(t, err)
	if m64 != ^uint64(0) {
		t.Fatalf("mask64 = %#x", m64)
	}

	// 0b101 in 3 bits is the signed value -3.
	sg, err := GetSignedBits(0b101, 0, 3)
	mustNoErr(t, err)
	if sg != -3 {
		t.Fatalf("signed = %d", sg)
	}
	ss, err := SetSignedBits(0, 0, 3, -3)
	mustNoErr(t, err)
	if ss != 0b101 {
		t.Fatalf("setSigned = %#b", ss)
	}
	sg64, err := GetSignedBits64(0b101, 0, 3)
	mustNoErr(t, err)
	if sg64 != -3 {
		t.Fatalf("signed64 = %d", sg64)
	}

	packed64, err := PackUInt64(Pack64Field{Value: 5, Width: 3}, Pack64Field{Value: 7, Width: 3})
	mustNoErr(t, err)
	if packed64 != 61 {
		t.Fatalf("packed64 = %d", packed64)
	}
	unpacked64, err := UnpackUInt64(packed64, 3, 3)
	mustNoErr(t, err)
	checkDeepEqual(t, unpacked64, []uint64{5, 7})
	round, err := SetBits64(0, 10, 4, 9)
	mustNoErr(t, err)
	got64, err := GetBits64(round, 10, 4)
	mustNoErr(t, err)
	if got64 != 9 {
		t.Fatalf("bits64 = %d", got64)
	}

	_, err = GetBits(0, 31, 2)
	mustErrContains(t, err, "offset + count")
	_, err = SetBits(0, 0, 3, 8)
	mustErrContains(t, err, "does not fit")
	_, err = PackUInt32(Pack32Field{Value: 1, Width: 33})
	mustErrContains(t, err, "exceeds the 32-bit unit")
}

func TestBitwiseHelpers(t *testing.T) {
	v, err := ClearBit32(0xff, 1)
	mustNoErr(t, err)
	if v != 0xfd {
		t.Fatalf("clearBit = %#x", v)
	}
	v, err = SetBit32(0, 5)
	mustNoErr(t, err)
	if v != 32 {
		t.Fatalf("setBit = %d", v)
	}
	on, err := IsBitSet32(32, 5)
	mustNoErr(t, err)
	if !on {
		t.Fatal("isBitSet(32,5)")
	}
	off, err := IsBitSet32(32, 4)
	mustNoErr(t, err)
	if off {
		t.Fatal("isBitSet(32,4)")
	}
	v, err = ExtractValue32(0b110110, 2, 3)
	mustNoErr(t, err)
	if v != 0b101 {
		t.Fatalf("extract = %#b", v)
	}
	v, err = InsertValue32(0, 4, 0b11)
	mustNoErr(t, err)
	if v != 0b110000 {
		t.Fatalf("insert = %#b", v)
	}
	if !HasFlag32(0b110, 0b100) {
		t.Fatal("hasFlag")
	}
	if SetFlag32(0b100, 0b001) != 0b101 {
		t.Fatal("setFlag")
	}
	if ClearFlag32(0b111, 0b010) != 0b101 {
		t.Fatal("clearFlag")
	}
	v64, err := SetBit64(0, 40)
	mustNoErr(t, err)
	if v64 != uint64(1)<<40 {
		t.Fatalf("setBit64 = %d", v64)
	}
	e64, err := ExtractValue64(0xff<<8, 8, 8)
	mustNoErr(t, err)
	if e64 != 0xff {
		t.Fatalf("extract64 = %#x", e64)
	}
	_, err = ClearBit32(0, 32)
	mustErrContains(t, err, "out of range")
	_, err = IsBitSet64(0, 64)
	mustErrContains(t, err, "out of range")
}

func TestGenerateChunks(t *testing.T) {
	data := make([]byte, 10)
	for i := range data {
		data[i] = byte(i)
	}
	chunks, err := GenerateChunks(4, data)
	mustNoErr(t, err)
	positions := []int{}
	lengths := []int{}
	for _, c := range chunks {
		positions = append(positions, c.Position)
		lengths = append(lengths, len(c.Data))
	}
	checkDeepEqual(t, positions, []int{0, 4, 8})
	checkDeepEqual(t, lengths, []int{4, 4, 2})
	checkBytes(t, chunks[1].Data, []byte{4, 5, 6, 7})
	_, err = GenerateChunks(0, data)
	mustErrContains(t, err, "Chunk size must be > 0")

	var streamed []MemoryChunk
	mustNoErr(t, GenerateChunksFromReader(3, bytes.NewReader(data), func(c MemoryChunk) error {
		streamed = append(streamed, c)
		return nil
	}))
	sPositions := []int{}
	var flat []byte
	for _, c := range streamed {
		sPositions = append(sPositions, c.Position)
		flat = append(flat, c.Data...)
	}
	checkDeepEqual(t, sPositions, []int{0, 3, 6, 9})
	checkBytes(t, flat, data)

	collected, err := GenerateChunksAsync(5, data)
	mustNoErr(t, err)
	cLengths := []int{}
	for _, c := range collected {
		cLengths = append(cLengths, len(c.Data))
	}
	checkDeepEqual(t, cLengths, []int{5, 5})
}

func TestInteractivePointer(t *testing.T) {
	pointer := NewInteractivePointer(0, 3)
	if pointer.Current() != 0 {
		t.Fatalf("current = %d", pointer.Current())
	}
	mustNoErr(t, pointer.Advance())
	mustNoErr(t, pointer.SetOffset(2))
	if pointer.Current() != 3 {
		t.Fatalf("current = %d", pointer.Current())
	}
	err := pointer.Advance()
	var ptrErr *PointerOverflowError
	if !errors.As(err, &ptrErr) {
		t.Fatalf("advance past stop err = %T %v", err, err)
	}
	mustErrContains(t, err, "has to be contained within the range of 0..3")
	mustNoErr(t, pointer.Regress())
	mustNoErr(t, pointer.SetPosition(0))
	if pointer.Current() != 0 {
		t.Fatalf("current = %d", pointer.Current())
	}
	mustErrContains(t, pointer.SetBoundaries(2, 5), "will cause the value of 0 to overflow")
	mustNoErr(t, pointer.SetStartBoundary(0))
	mustNoErr(t, pointer.SetStopBoundary(2))
	if pointer.Stop() != 2 {
		t.Fatalf("stop = %d", pointer.Stop())
	}
	if err := pointer.SetOffset(3); !errors.As(err, &ptrErr) {
		t.Fatalf("setOffset err = %T %v", err, err)
	}
}

func schemaLangsModels() (*ModelDef, *ModelDef) {
	customer := &ModelDef{Name: "SchemaCustomer", Fields: []FieldDef{
		f1("Name", 0, TypeString),
		f1("Level", 1, TypeInt32),
	}}
	customer.Fields[1].Optional = true
	note := f1("Note", 4, TypeString)
	note.When = "HasNote"
	custField := f1("Customer", 1, TypeModel)
	custField.Model = customer
	order := &ModelDef{Name: "SchemaOrder", Fields: []FieldDef{
		f1("Id", 0, TypeInt32),
		custField,
		f1("Raw", 2, TypeBytes),
		f1("HasNote", 3, TypeBool),
		note,
	}}
	return order, customer
}

func TestSchemaLangsMirrorDotNet(t *testing.T) {
	order, _ := schemaLangsModels()
	py, err := ToPython(order)
	mustNoErr(t, err)
	if !strings.Contains(py, "Note: Optional[str]") || !strings.Contains(py, "Raw: bytes") {
		t.Fatalf("python schema mismatch:\n%s", py)
	}
	goSrc, err := ToGo(order)
	mustNoErr(t, err)
	if !strings.Contains(goSrc, "type SchemaOrder struct {") || !strings.Contains(goSrc, "*string") {
		t.Fatalf("go schema mismatch:\n%s", goSrc)
	}
	rust, err := ToRust(order)
	mustNoErr(t, err)
	if !strings.Contains(rust, "pub Note: Option<String>,") {
		t.Fatalf("rust schema mismatch:\n%s", rust)
	}
	dart, err := ToDart(order)
	mustNoErr(t, err)
	if !strings.Contains(dart, "final String? Note;") || !strings.Contains(dart, "factory SchemaOrder.fromJson") {
		t.Fatalf("dart schema mismatch:\n%s", dart)
	}
	kotlin, err := ToKotlin(order)
	mustNoErr(t, err)
	if !strings.Contains(kotlin, "data class SchemaOrder(") || !strings.Contains(kotlin, "String? = null") {
		t.Fatalf("kotlin schema mismatch:\n%s", kotlin)
	}
}

func TestSchemaCSharpProtoMirrorDotNet(t *testing.T) {
	order, customer := schemaLangsModels()
	order.Fields[2].CountFrom = "Id"
	cs, err := ToCSharp(order)
	mustNoErr(t, err)
	for _, want := range []string{
		"public sealed partial class SchemaOrder",
		"[ScribeField(0)] public int Id { get; set; }",
		"[ScribeField(2, CountFrom = nameof(Id))] public byte[] Raw { get; set; } = [];",
		"[ScribeField(1, Optional = true)] public int Level { get; set; }",
		"[ScribeField(4, When = nameof(HasNote))] public string Note { get; set; } = \"\";",
	} {
		if !strings.Contains(cs, want) {
			t.Fatalf("csharp schema missing %q:\n%s", want, cs)
		}
	}
	_ = customer
	styled := &ModelDef{Name: "Styled", Fields: []FieldDef{
		{Name: "Amount", Order: 0, TypeOptions: TypeOptions{Type: TypeInt32, Format: FormatVarUInt32}},
		{Name: "Label", Order: 1, TypeOptions: TypeOptions{Type: TypeString, LengthPrefix: PrefixU16, TextEncoding: EncLatin1}},
	}}
	styledCs, err := ToCSharp(styled)
	mustNoErr(t, err)
	for _, want := range []string{
		"[ScribeField(0, Format = ScribeFormat.VarUInt32)] public int Amount { get; set; }",
		"[ScribeField(1, LengthPrefix = ScribeLengthPrefix.U16, TextEncoding = ScribeTextEncoding.Latin1)] public string Label { get; set; } = \"\";",
	} {
		if !strings.Contains(styledCs, want) {
			t.Fatalf("csharp styled schema missing %q:\n%s", want, styledCs)
		}
	}
	proto, err := ToProto(order)
	mustNoErr(t, err)
	for _, want := range []string{
		`syntax = "proto3";`,
		"message SchemaOrder {",
		"int32 Id = 1;",
		"optional int32 Level = 2;",
		"string Note = 5; // present when HasNote",
	} {
		if !strings.Contains(proto, want) {
			t.Fatalf("proto schema missing %q:\n%s", want, proto)
		}
	}
	tsm, err := ToTypeScriptModel(order)
	mustNoErr(t, err)
	for _, want := range []string{
		"export const SchemaCustomer = defineModel({",
		"{ name: 'Id', order: 0, type: 'int32' }",
		"{ name: 'Customer', order: 1, type: 'model', model: SchemaCustomer }",
		"{ name: 'Raw', order: 2, type: 'bytes', countFrom: 'Id' }",
		"{ name: 'Note', order: 4, type: 'string', when: 'HasNote' }",
		"{ name: 'Level', order: 1, type: 'int32', optional: true }",
	} {
		if !strings.Contains(tsm, want) {
			t.Fatalf("typescript-model schema missing %q:\n%s", want, tsm)
		}
	}
	gom, err := ToGoModel(order)
	mustNoErr(t, err)
	for _, want := range []string{
		"type SchemaOrder struct {",
		"Id int32 `scribe:\"0\"`",
		"Customer SchemaCustomer `scribe:\"1\"`",
		"Raw []byte `scribe:\"2,countfrom=Id\"`",
		"*string `scribe:\"4,when=HasNote\"`",
		"*int32 `scribe:\"1,optional\"`",
	} {
		if !strings.Contains(gom, want) {
			t.Fatalf("go-model schema missing %q:\n%s", want, gom)
		}
	}
	pym, err := ToPythonModel(order)
	mustNoErr(t, err)
	for _, want := range []string{
		"from streamscribe import scribe_field, scribe_model",
		"class SchemaOrder:",
		"Id: int = scribe_field(order = 0)",
		"Customer: SchemaCustomer = scribe_field(order = 1)",
		"Raw: bytes = scribe_field(order = 2, count_from = \"Id\")",
		"Note: Optional[str] = scribe_field(order = 4, when = \"HasNote\")",
		"Level: Optional[int] = scribe_field(order = 1, optional = True)",
	} {
		if !strings.Contains(pym, want) {
			t.Fatalf("python-model schema missing %q:\n%s", want, pym)
		}
	}
}

func TestRobustnessTruncationsAndCorruptions(t *testing.T) {
	cases := []struct {
		file  string
		model func(*testing.T) *ModelDef
	}{
		{"G1_Primitives.bin", goldenPrimitivesModel},
		{"G2_Collections.bin", goldenCollectionsModel},
		{"G3_Bits.bin", goldenBitsModel},
		{"G4_Framing.bin", goldenFramingModel},
	}
	for _, tc := range cases {
		model := tc.model(t)
		data := goldenBytes(t, tc.file)
		// An error is fine; a panic fails the test run.
		for length := 0; length < len(data); length++ {
			_, _ = DeserializeModel(model, data[:length], nil)
		}
		for i := range data {
			mutated := append([]byte(nil), data...)
			mutated[i] ^= 0xFF
			_, _ = DeserializeModel(model, mutated, nil)
		}
	}
}

// --- fix153: frame LZ4 compression, JSON projection, IDL, tagged preservation ---

func TestLZ4CompressedFrames(t *testing.T) {
	framing := &ScribeFramingOptions{Compression: FrameCompressionLZ4}
	payload := []byte("compressible compressible payload payload")
	writer := NewWireWriter()
	mustNoErr(t, WriteMessageFrame(writer, payload, framing))
	mustNoErr(t, WriteMessageFrame(writer, nil, framing))
	frames, err := ReadMessageFrames(writer.ToBytes(), nil, framing)
	mustNoErr(t, err)
	if len(frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(frames))
	}
	checkBytes(t, frames[0], payload)
	checkBytes(t, frames[1], []byte{})
	empty, err := CompressFramePayload(nil, 0)
	mustNoErr(t, err)
	checkBytes(t, empty, []byte{0, 0})
	back, err := DecompressFramePayload([]byte{0, 0}, 0)
	mustNoErr(t, err)
	checkBytes(t, back, []byte{})
	if _, err := DecompressFramePayload([]byte{0, 0, 9}, 0); err == nil {
		t.Fatal("expected trailing-bytes error")
	}
	compressed, err := CompressFramePayload(payload, 0)
	mustNoErr(t, err)
	if _, err := DecompressFramePayload(compressed, 4); err == nil {
		t.Fatal("expected cap error")
	}
	// Stream (io.Reader/Writer) path through WriteFrame/ReadAllFrames.
	var buf bytes.Buffer
	mustNoErr(t, WriteFrame(&buf, payload, framing))
	readBack, err := ReadAllFrames(&buf, nil, framing)
	mustNoErr(t, err)
	if len(readBack) != 1 {
		t.Fatalf("stream frames = %d, want 1", len(readBack))
	}
	checkBytes(t, readBack[0], payload)
}

func TestJSONProjection(t *testing.T) {
	inner := mustDefine(t, ModelDef{Name: "JsonInner", Fields: []FieldDef{
		f1("Note", 0, TypeString),
		f1("Score", 1, TypeFloat64),
	}})
	ping := mustDefine(t, ModelDef{Name: "JsonPing", Fields: []FieldDef{f1("Seq", 0, TypeInt32)}})
	reading := mustDefine(t, ModelDef{Name: "JsonReading", Fields: []FieldDef{f1("Value", 0, TypeInt32)}})
	signal := &UnionDef{Name: "JsonSignal", Cases: map[uint32]*ModelDef{1: ping, 2: reading}}
	kind := f1("Kind", 1, TypeEnum)
	kind.Enum = &EnumDef{Name: "JsonColor", Underlying: TypeByte, Values: map[string]any{"Red": 1, "Blue": 2}}
	signalField := f1("Signal", 4, TypeUnion)
	signalField.Union = signal
	innerField := f1("Inner", 3, TypeModel)
	innerField.Model = inner
	tag := f1("Tag", 5, TypeString)
	tag.Optional = true
	outer := mustDefine(t, ModelDef{Name: "JsonOuter", Fields: []FieldDef{
		f1("Id", 0, TypeInt32), kind, f1("Blob", 2, TypeBytes), innerField, signalField, tag,
	}})
	row := map[string]any{
		"Id":     int32(42),
		"Kind":   uint8(2),
		"Blob":   []byte{1, 2, 250},
		"Inner":  map[string]any{"Note": "hi", "Score": 1.5},
		"Signal": UnionValue{Tag: 2, Value: map[string]any{"Value": int32(-7)}},
		"Tag":    "",
	}
	text, err := SerializeJSON(outer, row)
	mustNoErr(t, err)
	if !strings.Contains(text, `"Blob":"AQL6"`) {
		t.Fatalf("json missing base64 blob: %s", text)
	}
	if !strings.Contains(text, `"tag":"JsonReading"`) {
		t.Fatalf("json missing union tag: %s", text)
	}
	if strings.Contains(text, `"Tag"`) {
		t.Fatalf("json should omit optional Tag at default: %s", text)
	}
	back, err := DeserializeJSON(outer, []byte(text))
	mustNoErr(t, err)
	checkDeepEqual(t, back["Id"], int32(42))
	checkDeepEqual(t, back["Kind"], uint8(2))
	checkBytes(t, back["Blob"].([]byte), []byte{1, 2, 250})
	checkDeepEqual(t, back["Inner"], map[string]any{"Note": "hi", "Score": 1.5})
	checkDeepEqual(t, back["Signal"], UnionValue{Tag: 2, Value: map[string]any{"Value": int32(-7)}})
	checkDeepEqual(t, back["Tag"], "")
	// Root union round-trip.
	unionText, err := SerializeJSONUnion(signal, UnionValue{Tag: 1, Value: map[string]any{"Seq": int32(9)}})
	mustNoErr(t, err)
	unionBack, err := DeserializeJSONUnion(signal, []byte(unionText))
	mustNoErr(t, err)
	checkDeepEqual(t, unionBack, UnionValue{Tag: 1, Value: map[string]any{"Seq": int32(9)}})
	// Non-finite floats cannot be represented.
	bad := map[string]any{
		"Id": int32(1), "Kind": uint8(1), "Blob": []byte{},
		"Inner":  map[string]any{"Note": "x", "Score": math.Inf(1)},
		"Signal": UnionValue{Tag: 1, Value: map[string]any{"Seq": int32(1)}},
	}
	if _, err := SerializeJSON(outer, bad); err == nil {
		t.Fatal("expected non-finite error")
	}
}

func TestIDLParseAndRoundTrip(t *testing.T) {
	doc, err := ParseIDL(`
		enum Color : byte { Red = 1, Blue = 2 }
		model Inner { 0: string note; 1: float score }
		model Ping { 0: int32 seq }
		union Signal { 1: Ping }
		model Outer {
		  0: int32 id
		  1: Color kind
		  2: bytes blob
		  3: Inner inner
		  4: Signal signal
		  5: list<int32> values
		  6: bool armed
		  7: uint32 flags (bitOffset=0, bitWidth=3)
		  7: uint32 mode (bitOffset=3, bitWidth=5)
		  8: int32 extra (when="armed == true")
		  9: string tail (optional)
		}
	`)
	mustNoErr(t, err)
	if len(doc.Models) != 3 || len(doc.Enums) != 1 || len(doc.Unions) != 1 {
		t.Fatalf("doc = %d models, %d enums, %d unions", len(doc.Models), len(doc.Enums), len(doc.Unions))
	}
	var outer *ModelDef
	for _, m := range doc.Models {
		if m.Name == "Outer" {
			outer = m
		}
	}
	if outer == nil {
		t.Fatal("Outer model not found")
	}
	defined := mustDefine(t, *outer)
	row := map[string]any{
		"id": int32(3), "kind": uint8(2), "blob": []byte{9, 8},
		"inner":  map[string]any{"note": "n", "score": float32(2.5)},
		"signal": UnionValue{Tag: 1, Value: map[string]any{"seq": int32(5)}},
		"values": []any{int32(1), int32(2), int32(3)},
		"armed":  true, "flags": uint32(5), "mode": uint32(17), "extra": int32(33), "tail": "",
	}
	round := mustDeserialize(t, defined, mustSerialize(t, defined, row))
	checkDeepEqual(t, round, row)
	csharp, err := ToCSharp(defined)
	mustNoErr(t, err)
	if !strings.Contains(csharp, "[ScribeField(0)]") {
		t.Fatalf("csharp schema missing ScribeField(0):\n%s", csharp)
	}
	schema, err := ToJSONSchema(defined)
	mustNoErr(t, err)
	if !strings.Contains(schema, `"Outer"`) {
		t.Fatalf("json schema missing Outer: %s", schema)
	}
	if _, err := ParseIDL("model Bad { 0: nosuchtype x }"); err == nil {
		t.Fatal("expected unknown-type error")
	}
	if _, err := ParseIDL("model Bad { 0: int32 x (bogus=1) }"); err == nil {
		t.Fatal("expected unknown-option error")
	}
	if _, err := ParseIDL("model Bad { 0: int32 x; 0: int32 y }"); err == nil {
		t.Fatal("expected duplicate-order error")
	}
}

func TestTaggedPreservation(t *testing.T) {
	data, err := WriteTagged([]TaggedEntry{
		{Tag: 2, Payload: []byte{20}},
		{Tag: 1, Payload: []byte{10, 11}},
		{Tag: 9, Payload: []byte{90}},
	}, nil)
	mustNoErr(t, err)
	fields, err := ReadAllFields(data, nil)
	mustNoErr(t, err)
	if len(fields) != 3 || fields[0].Tag != 1 || fields[1].Tag != 2 || fields[2].Tag != 9 {
		t.Fatalf("fields = %+v", fields)
	}
	checkBytes(t, fields[0].Payload, []byte{10, 11})
	rewritten, err := WriteAllFields([]TaggedEntry{
		{Tag: 1, Payload: []byte{10, 11}},
		{Tag: 2, Payload: []byte{21}},
		{Tag: 9, Payload: []byte{90}},
	}, nil)
	mustNoErr(t, err)
	all, err := ReadTagged(rewritten, nil)
	mustNoErr(t, err)
	checkBytes(t, all[2], []byte{21})
	if _, err := WriteAllFields([]TaggedEntry{{Tag: 2, Payload: nil}, {Tag: 1, Payload: nil}}, nil); err == nil {
		t.Fatal("expected ordering error")
	}
	if _, err := WriteAllFields([]TaggedEntry{{Tag: 0, Payload: nil}}, nil); err == nil {
		t.Fatal("expected tag-zero error")
	}
}
