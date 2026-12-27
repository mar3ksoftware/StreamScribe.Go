// Built-in member converters (WIRE-SPEC section 11) and the named inline
// converter registry (mirrors ScribeConverters.Register in .NET).
package streamscribe

import (
	"fmt"
	"strings"
	"sync"
)

// CRC32Converter is the built-in converter: IEEE CRC32 of all preceding
// bytes, stored as uint32. Attach it to a uint32 member placed after the
// data it protects; the member value is ignored on write.
var CRC32Converter ScribeConverter = crc32ConverterImpl{}

type crc32ConverterImpl struct{}

// Name returns the stable .NET converter name used by layout hashing.
func (crc32ConverterImpl) Name() string { return "StreamScribe.Serialization.ScribeCrc32Converter" }

// Write stores the CRC-32 of every preceding byte.
func (crc32ConverterImpl) Write(w *WireWriter, _ any, ctx ConverterContext) error {
	w.WriteUInt32(CRC32(w.BytesSoFar()), ctx.Endian)
	return nil
}

// Read verifies the stored CRC-32 against all preceding bytes.
func (crc32ConverterImpl) Read(r *WireReader, ctx ConverterContext) (any, error) {
	computed := CRC32(r.BytesSoFar()) // preceding bytes only: before reading the stored value
	position := r.Position()
	stored, err := r.ReadUInt32(ctx.Endian)
	if err != nil {
		return nil, err
	}
	if stored != computed {
		return nil, formatErrorf("CRC32 mismatch at position %d: stored 0x%08X, computed 0x%08X.", position, stored, computed)
	}
	return stored, nil
}

// ---------------------------------------------------------------------------
// Named inline converter registry (mirrors ScribeConverters.Register in
// .NET): process-wide name -> converter, referenced from fields with
// ConverterName. Names are case-sensitive; duplicates fail; registration
// must happen before the field is first used.

type namedConverterEntry struct {
	converter ScribeConverter
	// valueType optionally pins the schema type name the converter handles
	// (checked at resolve time, like the .NET generic Register). "" = any.
	valueType string
}

var namedConverters = struct {
	sync.RWMutex
	m map[string]namedConverterEntry
}{m: make(map[string]namedConverterEntry)}

// RegisterConverter registers a converter under a process-wide name for use
// via ConverterName on fields. valueType may be "" (any type) or a schema
// type name ("datetime", "int32", ...) the converter handles.
func RegisterConverter(name string, converter ScribeConverter, valueType string) error {
	if strings.TrimSpace(name) == "" {
		return formatErrorf("Inline converter name must not be null, empty or whitespace.")
	}
	if converter == nil {
		return formatErrorf("Inline converter '%s' must not be null.", name)
	}
	namedConverters.Lock()
	defer namedConverters.Unlock()
	if _, exists := namedConverters.m[name]; exists {
		return formatErrorf("Inline converter '%s' is already registered. ScribeConverter names are process-wide; use a unique name (e.g. with a type prefix).", name)
	}
	namedConverters.m[name] = namedConverterEntry{converter: converter, valueType: valueType}
	return nil
}

// ResolveNamedConverter resolves a registered named converter (used by the
// typed codec and inspect).
func ResolveNamedConverter(name, fieldType, label string) (ScribeConverter, error) {
	namedConverters.RLock()
	entry, ok := namedConverters.m[name]
	namedConverters.RUnlock()
	if !ok {
		return nil, formatErrorf("Member '%s' names unknown inline converter '%s'. Register it with RegisterConverter before serializing.", label, name)
	}
	if entry.valueType != "" && fieldType != "" && entry.valueType != fieldType {
		return nil, formatErrorf("Member '%s' has type '%s' but inline converter '%s' handles '%s'. They must match exactly.", label, fieldType, name, entry.valueType)
	}
	return entry.converter, nil
}

// LookupNamedConverter reports whether a converter is registered under name
// and returns it (no type check).
func LookupNamedConverter(name string) (ScribeConverter, bool) {
	namedConverters.RLock()
	defer namedConverters.RUnlock()
	entry, ok := namedConverters.m[name]
	return entry.converter, ok
}

// ClearNamedConverters removes every registered converter. The .NET registry
// deliberately has no unregister (deterministic teardown would break
// in-flight serialization); this exists for test isolation. Production code
// should not call it.
func ClearNamedConverters() {
	namedConverters.Lock()
	defer namedConverters.Unlock()
	namedConverters.m = make(map[string]namedConverterEntry)
}

func converterTypeName(v any) string { return fmt.Sprintf("%T", v) }
