// Godoc examples: short runnable demonstrations of the main entry points.
// Their // Output: blocks are verified by `go test`.
package streamscribe_test

import (
	"fmt"

	streamscribe "github.com/mar3ksoftware/streamscribe-go/v3"
)

type examplePlayer struct {
	Name  string `scribe:"0"`
	Level int32  `scribe:"1"`
}

func ExampleSerialize() {
	data, err := streamscribe.Serialize(examplePlayer{Name: "Nova", Level: 42})
	if err != nil {
		panic(err)
	}
	back, err := streamscribe.Deserialize[examplePlayer](data)
	if err != nil {
		panic(err)
	}
	fmt.Println(back.Name, back.Level)

	// Output:
	// Nova 42
}

func ExampleWireWriter() {
	w := streamscribe.NewWireWriter()
	w.WriteUInt8(0xff)
	w.WriteInt32(0x01020304, streamscribe.EndianBig)
	fmt.Printf("%x\n", w.ToBytes())

	// Output:
	// ff01020304
}

func ExampleDefineModel() {
	model, err := streamscribe.DefineModel(streamscribe.ModelDef{
		Name: "Game.Player",
		Fields: []streamscribe.FieldDef{
			{Name: "Level", Order: 0, TypeOptions: streamscribe.TypeOptions{Type: streamscribe.TypeInt32}},
		},
	})
	if err != nil {
		panic(err)
	}
	data, err := streamscribe.SerializeModel(&model, map[string]any{"Level": int32(42)}, nil)
	if err != nil {
		panic(err)
	}
	row, err := streamscribe.DeserializeModel(&model, data, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(row["Level"])

	// Output:
	// 42
}
