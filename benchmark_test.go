// Benchmarks for the hot paths. Run with: go test -bench . -benchmem
package streamscribe_test

import (
	"testing"

	streamscribe "github.com/mar3ksoftware/streamscribe-go/v3"
)

func BenchmarkSerializePlayer(b *testing.B) {
	player := examplePlayer{Name: "Nova", Level: 42}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := streamscribe.Serialize(player); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDeserializePlayer(b *testing.B) {
	data, err := streamscribe.Serialize(examplePlayer{Name: "Nova", Level: 42})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := streamscribe.Deserialize[examplePlayer](data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWireWriter(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		w := streamscribe.NewWireWriter()
		w.WriteUInt8(0xff)
		w.WriteInt32(0x01020304, streamscribe.EndianBig)
		w.WriteStringU32("hello")
		_ = w.ToBytes()
	}
}

func BenchmarkSerializeModel(b *testing.B) {
	model, err := streamscribe.DefineModel(streamscribe.ModelDef{
		Name: "Game.Player",
		Fields: []streamscribe.FieldDef{
			{Name: "Name", Order: 0, TypeOptions: streamscribe.TypeOptions{Type: streamscribe.TypeString}},
			{Name: "Level", Order: 1, TypeOptions: streamscribe.TypeOptions{Type: streamscribe.TypeInt32}},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	row := map[string]any{"Name": "Nova", "Level": int32(42)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := streamscribe.SerializeModel(&model, row, nil); err != nil {
			b.Fatal(err)
		}
	}
}
