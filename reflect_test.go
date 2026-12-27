// Reflection-backend tests: struct-tag models must produce exactly the
// schema API's bytes (and .NET's), in both directions.
package streamscribe

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// --- plain struct round-trip + schema byte parity ----------------------------

type ReflectPlayer struct {
	Name  string   `scribe:"0,prefix=u16"`
	Level int32    `scribe:"1,format=varint"`
	Gold  uint64   `scribe:"2"`
	Alive bool     `scribe:"3"`
	Pos   [2]int32 `scribe:"4"`
}

func TestReflectPlayerRoundTripAndSchemaParity(t *testing.T) {
	player := ReflectPlayer{
		Name: "Nova", Level: 42, Gold: 1234567890123, Alive: true,
		Pos: [2]int32{7, -8},
	}
	raw, err := Serialize(player)
	mustNoErr(t, err)

	back, err := Deserialize[ReflectPlayer](raw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, player)

	// UnmarshalInto form.
	var viaInto ReflectPlayer
	mustNoErr(t, UnmarshalInto(raw, &viaInto))
	checkDeepEqual(t, viaInto, player)

	// The equivalent schema model must produce identical bytes, and must
	// decode the reflection bytes.
	nameField := f1("Name", 0, TypeString)
	nameField.LengthPrefix = PrefixU16
	levelField := f1("Level", 1, TypeInt32)
	levelField.Format = FormatVarUInt32
	posField := f1("Pos", 4, TypeArray)
	posField.FixedLength = 2
	posField.Element = &TypeOptions{Type: TypeInt32}
	schema := mustDefine(t, ModelDef{Name: "ReflectPlayerSchema", Fields: []FieldDef{
		nameField, levelField, f1("Gold", 2, TypeUInt64), f1("Alive", 3, TypeBool), posField,
	}})
	row := map[string]any{
		"Name": "Nova", "Level": int32(42), "Gold": uint64(1234567890123),
		"Alive": true, "Pos": []any{int32(7), int32(-8)},
	}
	checkBytes(t, raw, mustSerialize(t, schema, row))
	checkDeepEqual(t, mustDeserialize(t, schema, raw), row)
}

// --- pointer fields are trailing optionals ------------------------------------

type ReflectProfile struct {
	Name string  `scribe:"0"`
	Nick *string `scribe:"1"`
}

func TestReflectPointerOptional(t *testing.T) {
	schema := mustDefine(t, ModelDef{Name: "ReflectProfileSchema", Fields: []FieldDef{
		f1("Name", 0, TypeString),
		func() FieldDef { f := f1("Nick", 1, TypeString); f.Optional = true; return f }(),
	}})

	// Nil pointer: no bytes for Nick — the payload is the Name-only prefix of
	// the schema form, i.e. exactly a "truncated optional" encoding.
	rawNil, err := Serialize(ReflectProfile{Name: "Nova"})
	mustNoErr(t, err)
	full := mustSerialize(t, schema, map[string]any{"Name": "Nova", "Nick": "nv"})
	if !bytes.HasPrefix(full, rawNil) || len(rawNil) >= len(full) {
		t.Fatalf("nil-pointer bytes should be the Name-only prefix of the full schema bytes: %x vs %x", rawNil, full)
	}
	backNil, err := Deserialize[ReflectProfile](rawNil)
	mustNoErr(t, err)
	if backNil.Name != "Nova" || backNil.Nick != nil {
		t.Fatalf("nil-pointer round-trip = %#v", backNil)
	}
	// Truncated schema bytes decode to a nil pointer through reflection.
	backTrunc, err := Deserialize[ReflectProfile](full[:len(rawNil)])
	mustNoErr(t, err)
	if backTrunc.Nick != nil {
		t.Fatalf("truncated schema decode: Nick = %v, want nil", *backTrunc.Nick)
	}
	// Schema decode of the nil-pointer payload defaults Nick to "".
	checkDeepEqual(t, mustDeserialize(t, schema, rawNil), map[string]any{"Name": "Nova", "Nick": ""})

	// Non-nil pointer: byte-identical to the schema form and round-trips.
	nick := "nv"
	raw, err := Serialize(ReflectProfile{Name: "Nova", Nick: &nick})
	mustNoErr(t, err)
	checkBytes(t, raw, full)
	back, err := Deserialize[ReflectProfile](raw)
	mustNoErr(t, err)
	if back.Nick == nil || *back.Nick != "nv" {
		t.Fatalf("non-nil round-trip = %#v", back)
	}
}

type ReflectBadOptional struct {
	Nick  *string `scribe:"0"`
	Level int32   `scribe:"1"`
}

func TestReflectPresentAfterAbsentOptional(t *testing.T) {
	_, err := Serialize(ReflectBadOptional{Level: 5})
	mustErrContains(t, err, "present after an absent optional")
}

// --- nested structs and slices of structs --------------------------------------

type ReflectPoint struct {
	X int32 `scribe:"0"`
	Y int32 `scribe:"1"`
}

type ReflectDrawing struct {
	Title  string         `scribe:"0"`
	Origin ReflectPoint   `scribe:"1"`
	Points []ReflectPoint `scribe:"2"`
}

func TestReflectNestedAndSliceOfStructs(t *testing.T) {
	drawing := ReflectDrawing{
		Title:  "map",
		Origin: ReflectPoint{X: 1, Y: 2},
		Points: []ReflectPoint{{X: 3, Y: 4}, {X: 5, Y: 6}},
	}
	raw, err := Serialize(drawing)
	mustNoErr(t, err)
	back, err := Deserialize[ReflectDrawing](raw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, drawing)

	point := mustDefine(t, ModelDef{Name: "ReflectPointSchema", Fields: []FieldDef{
		f1("X", 0, TypeInt32), f1("Y", 1, TypeInt32),
	}})
	origin := f1("Origin", 1, TypeModel)
	origin.Model = point
	points := f1("Points", 2, TypeArray)
	points.Element = &TypeOptions{Type: TypeModel, Model: point}
	schema := mustDefine(t, ModelDef{Name: "ReflectDrawingSchema", Fields: []FieldDef{
		f1("Title", 0, TypeString), origin, points,
	}})
	row := map[string]any{
		"Title":  "map",
		"Origin": map[string]any{"X": int32(1), "Y": int32(2)},
		"Points": []any{
			map[string]any{"X": int32(3), "Y": int32(4)},
			map[string]any{"X": int32(5), "Y": int32(6)},
		},
	}
	checkBytes(t, raw, mustSerialize(t, schema, row))
	checkDeepEqual(t, mustDeserialize(t, schema, raw), row)
}

// --- named enum types + when literals -------------------------------------------

type ReflectMode int32

const (
	ReflectModeOff ReflectMode = iota
	ReflectModeOn
)

// EnumValues supplies the names for `when=Mode == On` literals.
func (m ReflectMode) EnumValues() map[string]any {
	return map[string]any{"Off": int32(ReflectModeOff), "On": int32(ReflectModeOn)}
}

type ReflectModePacket struct {
	Mode  ReflectMode `scribe:"0"`
	Extra string      `scribe:"1,when=Mode == On"`
}

func TestReflectEnumWhen(t *testing.T) {
	onRaw, err := Serialize(ReflectModePacket{Mode: ReflectModeOn, Extra: "yes"})
	mustNoErr(t, err)
	back, err := Deserialize[ReflectModePacket](onRaw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, ReflectModePacket{Mode: ReflectModeOn, Extra: "yes"})

	// Off: Extra is absent on the wire and reads back as "".
	offRaw, err := Serialize(ReflectModePacket{Mode: ReflectModeOff, Extra: "yes"})
	mustNoErr(t, err)
	backOff, err := Deserialize[ReflectModePacket](offRaw)
	mustNoErr(t, err)
	checkDeepEqual(t, backOff, ReflectModePacket{Mode: ReflectModeOff, Extra: ""})
	if len(onRaw) <= len(offRaw) {
		t.Fatalf("On payload (%d bytes) should carry Extra, Off (%d) should not", len(onRaw), len(offRaw))
	}

	// Schema parity in both directions.
	modeField := f1("Mode", 0, TypeEnum)
	modeField.Enum = &EnumDef{Underlying: TypeInt32, Values: map[string]any{"Off": int32(0), "On": int32(1)}}
	extraField := f1("Extra", 1, TypeString)
	extraField.When = "Mode == On"
	schema := mustDefine(t, ModelDef{Name: "ReflectModeSchema", Fields: []FieldDef{modeField, extraField}})
	checkBytes(t, onRaw, mustSerialize(t, schema, map[string]any{"Mode": int32(1), "Extra": "yes"}))
	checkDeepEqual(t, mustDeserialize(t, schema, onRaw), map[string]any{"Mode": int32(1), "Extra": "yes"})
	checkBytes(t, offRaw, mustSerialize(t, schema, map[string]any{"Mode": int32(0), "Extra": "yes"}))
}

// --- unions -----------------------------------------------------------------------

type ReflectCircle struct {
	Radius float64 `scribe:"0"`
}

type ReflectLabel struct {
	Text string `scribe:"0"`
}

type ReflectShapeHolder struct {
	Shape any `scribe:"0,union=ReflectShape"`
}

func TestReflectUnion(t *testing.T) {
	ClearUnions()
	defer ClearUnions()
	mustNoErr(t, RegisterUnion("ReflectShape", map[uint32]any{
		1: ReflectCircle{},
		2: &ReflectLabel{},
	}))

	// Value case.
	circleRaw, err := Serialize(ReflectShapeHolder{Shape: ReflectCircle{Radius: 2.5}})
	mustNoErr(t, err)
	backCircle, err := Deserialize[ReflectShapeHolder](circleRaw)
	mustNoErr(t, err)
	circle, ok := backCircle.Shape.(ReflectCircle)
	if !ok {
		t.Fatalf("circle case decoded as %T, want ReflectCircle", backCircle.Shape)
	}
	if circle.Radius != 2.5 {
		t.Fatalf("circle radius = %v", circle.Radius)
	}

	// Pointer case.
	labelRaw, err := Serialize(ReflectShapeHolder{Shape: &ReflectLabel{Text: "hi"}})
	mustNoErr(t, err)
	backLabel, err := Deserialize[ReflectShapeHolder](labelRaw)
	mustNoErr(t, err)
	label, ok := backLabel.Shape.(*ReflectLabel)
	if !ok {
		t.Fatalf("label case decoded as %T, want *ReflectLabel", backLabel.Shape)
	}
	if label.Text != "hi" {
		t.Fatalf("label text = %q", label.Text)
	}

	// Schema parity both ways, using the registered union definition.
	shapeDef, found := LookupUnionDef("ReflectShape")
	if !found {
		t.Fatal("ReflectShape union not found after registration")
	}
	shapeField := f1("Shape", 0, TypeUnion)
	shapeField.Union = shapeDef
	schema := mustDefine(t, ModelDef{Name: "ReflectShapeHolderSchema", Fields: []FieldDef{shapeField}})
	checkBytes(t, circleRaw, mustSerialize(t, schema, map[string]any{
		"Shape": UnionValue{Tag: 1, Value: map[string]any{"Radius": 2.5}},
	}))
	checkBytes(t, labelRaw, mustSerialize(t, schema, map[string]any{
		"Shape": UnionValue{Tag: 2, Value: map[string]any{"Text": "hi"}},
	}))
	checkDeepEqual(t, mustDeserialize(t, schema, circleRaw), map[string]any{
		"Shape": UnionValue{Tag: 1, Value: map[string]any{"Radius": 2.5}},
	})
	checkDeepEqual(t, mustDeserialize(t, schema, labelRaw), map[string]any{
		"Shape": UnionValue{Tag: 2, Value: map[string]any{"Text": "hi"}},
	})
}

// --- special value types -------------------------------------------------------------

type ReflectSpecials struct {
	ID      Guid                 `scribe:"0"`
	At      time.Time            `scribe:"1"`
	Amount  ScribeDecimal        `scribe:"2"`
	SpanLen TimeSpan             `scribe:"3"`
	Wait    time.Duration        `scribe:"4"`
	Starts  ScribeDateTimeOffset `scribe:"5"`
	Initial rune                 `scribe:"6,kind=char"`
	Ratio   Float16              `scribe:"7"`
}

func TestReflectSpecialValues(t *testing.T) {
	guid, err := ParseGuid("00112233-4455-6677-8899-aabbccddeeff")
	mustNoErr(t, err)
	amount, err := ParseDecimal("-123.4500")
	mustNoErr(t, err)
	at := time.UnixMilli(1700000000123).UTC()
	starts := DateTimeOffsetFromTime(time.Date(2026, time.December, 18, 12, 30, 0, 0, time.FixedZone("", 2*60*60)))
	want := ReflectSpecials{
		ID:      guid,
		At:      at,
		Amount:  amount,
		SpanLen: TimeSpan(36_000_000_000), // one hour, in ticks
		Wait:    1500 * time.Millisecond,
		Starts:  starts,
		Initial: 'é',
		Ratio:   Float16FromFloat64(1.5),
	}
	raw, err := Serialize(want)
	mustNoErr(t, err)
	back, err := Deserialize[ReflectSpecials](raw)
	mustNoErr(t, err)
	if back.ID != want.ID {
		t.Fatalf("guid = %v, want %v", back.ID, want.ID)
	}
	if !back.At.Equal(want.At) {
		t.Fatalf("datetime = %v, want %v", back.At, want.At)
	}
	if back.Amount != want.Amount {
		t.Fatalf("decimal = %v, want %v", back.Amount, want.Amount)
	}
	if back.SpanLen != want.SpanLen {
		t.Fatalf("timespan = %v, want %v", back.SpanLen, want.SpanLen)
	}
	if back.Wait != want.Wait {
		t.Fatalf("duration = %v, want %v", back.Wait, want.Wait)
	}
	if back.Starts != want.Starts {
		t.Fatalf("datetimeoffset = %v, want %v", back.Starts, want.Starts)
	}
	if back.Initial != want.Initial {
		t.Fatalf("char = %q, want %q", back.Initial, want.Initial)
	}
	if back.Ratio != want.Ratio {
		t.Fatalf("float16 bits = %#x, want %#x", uint16(back.Ratio), uint16(want.Ratio))
	}

	// Schema parity: the Duration field must encode as .NET ticks
	// (1500ms = 15,000,000 ticks), exactly like the schema TimeSpan member.
	schema := mustDefine(t, ModelDef{Name: "ReflectSpecialsSchema", Fields: []FieldDef{
		f1("ID", 0, TypeGuid), f1("At", 1, TypeDateTime), f1("Amount", 2, TypeDecimal),
		f1("SpanLen", 3, TypeTimeSpan), f1("Wait", 4, TypeTimeSpan),
		f1("Starts", 5, TypeDateTimeOffset), f1("Initial", 6, TypeChar), f1("Ratio", 7, TypeFloat16),
	}})
	row := map[string]any{
		"ID": guid, "At": at, "Amount": amount,
		"SpanLen": TimeSpan(36_000_000_000), "Wait": TimeSpanFromDuration(1500 * time.Millisecond),
		"Starts": starts, "Initial": 'é', "Ratio": Float16FromFloat64(1.5),
	}
	checkBytes(t, raw, mustSerialize(t, schema, row))
	schemaBack := mustDeserialize(t, schema, raw)
	if schemaBack["Wait"] != TimeSpanFromDuration(1500*time.Millisecond) {
		t.Fatalf("schema duration ticks = %v", schemaBack["Wait"])
	}
}

// --- skipped fields -------------------------------------------------------------------

type ReflectSkips struct {
	A       int32  `scribe:"0"`
	Note    string // no tag: skipped
	Ignored int32  `scribe:"-"`
}

func TestReflectSkippedFields(t *testing.T) {
	raw, err := Serialize(ReflectSkips{A: 9, Note: "x", Ignored: 3})
	mustNoErr(t, err)
	schema := mustDefine(t, ModelDef{Name: "ReflectSkipsSchema", Fields: []FieldDef{f1("A", 0, TypeInt32)}})
	checkBytes(t, raw, mustSerialize(t, schema, map[string]any{"A": int32(9)}))
	back, err := Deserialize[ReflectSkips](raw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, ReflectSkips{A: 9})
}

// --- ModelDefFor derivation -------------------------------------------------------------

func TestReflectModelDefDerivation(t *testing.T) {
	def, err := ModelDefFor(ReflectPlayer{})
	mustNoErr(t, err)
	if !strings.Contains(def.Name, "ReflectPlayer") {
		t.Fatalf("derived model name = %q", def.Name)
	}
	if len(def.Fields) != 5 {
		t.Fatalf("derived fields = %d, want 5", len(def.Fields))
	}
	names := []string{}
	for _, f := range def.Fields {
		names = append(names, f.Name)
	}
	checkDeepEqual(t, names, []string{"Name", "Level", "Gold", "Alive", "Pos"})

	dump, err := DumpLayout(def)
	mustNoErr(t, err)
	for _, want := range []string{"Name", "Level", "Gold", "Alive", "Pos"} {
		if !strings.Contains(dump, want) {
			t.Fatalf("dump missing %q:\n%s", want, dump)
		}
	}

	// The derived definition is directly usable with the schema API.
	row := map[string]any{
		"Name": "Nova", "Level": int32(42), "Gold": uint64(1234567890123),
		"Alive": true, "Pos": []any{int32(7), int32(-8)},
	}
	player := ReflectPlayer{Name: "Nova", Level: 42, Gold: 1234567890123, Alive: true, Pos: [2]int32{7, -8}}
	reflectRaw, err := Serialize(player)
	mustNoErr(t, err)
	checkBytes(t, reflectRaw, mustSerialize(t, def, row))
}

// --- flatten: embedded fields spliced into the outer model ------------------

type FlattenHeader struct {
	Version uint32 `scribe:"0"`
	Flags   uint16 `scribe:"1,format=varint"`
}

type FlattenPacket struct {
	FlattenHeader `scribe:"flatten"`
	Name          string `scribe:"2"`
	Body          []byte `scribe:"3"`
}

type FlattenPacketPtr struct {
	*FlattenHeader `scribe:"flatten"`
	Name           string `scribe:"2"`
	Body           []byte `scribe:"3"`
}

func TestFlattenRoundTripAndSchemaParity(t *testing.T) {
	// Value-embedded form.
	vpkt := FlattenPacket{FlattenHeader: FlattenHeader{Version: 1, Flags: 2}, Name: "v", Body: []byte{9}}
	vraw, err := Serialize(vpkt)
	mustNoErr(t, err)
	vback, err := Deserialize[FlattenPacket](vraw)
	mustNoErr(t, err)
	checkDeepEqual(t, vback, vpkt)

	// Pointer-embedded form.
	pkt := FlattenPacketPtr{
		FlattenHeader: &FlattenHeader{Version: 3, Flags: 9},
		Name:          "hi",
		Body:          []byte{1, 2},
	}
	raw, err := Serialize(pkt)
	mustNoErr(t, err)
	back, err := Deserialize[FlattenPacketPtr](raw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, pkt)

	// Schema parity: flattened fields are plain members of the outer model.
	schema := mustDefine(t, ModelDef{Name: "FlattenSchema", Fields: []FieldDef{
		f1("Version", 0, TypeUInt32),
		f1("Flags", 1, TypeUInt16),
		f1("Name", 2, TypeString),
		f1("Body", 3, TypeBytes),
	}})
	schema.Fields[1].Format = FormatVarUInt32
	row := map[string]any{
		"Version": uint32(3), "Flags": uint16(9), "Name": "hi", "Body": []byte{1, 2},
	}
	checkBytes(t, raw, mustSerialize(t, schema, row))

	// Nil embedded pointer: reads as zeroes, allocates on write.
	rawNil, err := Serialize(FlattenPacketPtr{Name: "x"})
	mustNoErr(t, err)
	backNil, err := Deserialize[FlattenPacketPtr](rawNil)
	mustNoErr(t, err)
	if backNil.FlattenHeader == nil {
		t.Fatal("expected embedded pointer to be allocated on decode")
	}
	if backNil.Version != 0 || backNil.Flags != 0 || backNil.Name != "x" {
		t.Fatalf("unexpected nil-embed round-trip: %+v", backNil)
	}
}

type FlattenInner struct {
	Seq uint32 `scribe:"0"`
}

type FlattenMid struct {
	FlattenInner `scribe:"flatten"`
	Tag          string `scribe:"1"`
}

type FlattenOuter struct {
	FlattenMid `scribe:"flatten"`
	Val        int32 `scribe:"2"`
}

func TestFlattenNested(t *testing.T) {
	pkt := FlattenOuter{FlattenMid: FlattenMid{FlattenInner: FlattenInner{Seq: 7}, Tag: "t"}, Val: -1}
	raw, err := Serialize(pkt)
	mustNoErr(t, err)
	back, err := Deserialize[FlattenOuter](raw)
	mustNoErr(t, err)
	checkDeepEqual(t, back, pkt)
}

func TestFlattenErrors(t *testing.T) {
	type Bad struct {
		FlattenHeader `scribe:"flatten,order=9"`
	}
	if _, err := ModelDefFor(Bad{}); err == nil {
		t.Fatal("expected flatten+order combination to be rejected")
	}
	type Bad2 struct {
		Name string `scribe:"flatten"`
	}
	if _, err := ModelDefFor(Bad2{}); err == nil {
		t.Fatal("expected flatten on non-struct field to be rejected")
	}
}
