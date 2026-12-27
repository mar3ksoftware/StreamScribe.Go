// Brotli member converter (WIRE-SPEC section 11), mirroring
// ScribeBrotliConverter in .NET: VarUInt32 compressed length + raw Brotli
// stream (no original-length prefix). Both lengths are capped at
// maxArrayLength (default 1,000,000).
//
// Go's standard library has no Brotli codec, so compression is delegated to
// a pluggable codec — pass one to MakeBrotliConverter, e.g. backed by
// github.com/andybalholm/brotli (see README for the three-line adapter).
// Compressed bytes need only be decodable by any Brotli decoder —
// .NET-produced streams decode here and vice versa. With no codec, the
// converter fails with a clear error instead of silently misbehaving.
package streamscribe

// BrotliCodec is a synchronous Brotli codec (e.g. backed by
// github.com/andybalholm/brotli).
type BrotliCodec interface {
	Compress(data []byte) ([]byte, error)
	// Decompress must fail when the output would exceed maxOutputLength bytes.
	Decompress(data []byte, maxOutputLength int) ([]byte, error)
}

type brotliConverterImpl struct {
	maxArrayLength int
	codec          BrotliCodec
}

// Name returns the stable .NET converter name used by layout hashing.
func (c brotliConverterImpl) Name() string { return "StreamScribe.Serialization.ScribeBrotliConverter" }

func (c brotliConverterImpl) maxLen() int {
	if c.maxArrayLength <= 0 {
		return DefaultMaxArrayLength
	}
	return c.maxArrayLength
}

func (c brotliConverterImpl) resolveCodec() (BrotliCodec, error) {
	if c.codec != nil {
		return c.codec, nil
	}
	return nil, formatErrorf(
		"Brotli codec unavailable: Go's standard library has no Brotli implementation. " +
			"Pass a codec to MakeBrotliConverter(maxArrayLength, codec), e.g. backed by github.com/andybalholm/brotli.")
}

// MakeBrotliConverter creates the ScribeBrotliConverter field converter for
// bytes members: VarUInt32 compressed length, then the raw Brotli stream.
// maxArrayLength <= 0 means the default 1,000,000. codec may be nil, in
// which case writes/reads fail with a clear "codec unavailable" error.
func MakeBrotliConverter(maxArrayLength int, codec BrotliCodec) ScribeConverter {
	return brotliConverterImpl{maxArrayLength: maxArrayLength, codec: codec}
}

// BrotliConverter is the default Brotli converter instance (1,000,000 caps).
// It has no codec: configure one with MakeBrotliConverter.
var BrotliConverter ScribeConverter = brotliConverterImpl{maxArrayLength: DefaultMaxArrayLength}

// Write encodes the payload as compressed length + raw Brotli stream.
func (c brotliConverterImpl) Write(w *WireWriter, value any, _ ConverterContext) error {
	payload, err := toBytesValue(value)
	if err != nil {
		return err
	}
	codec, err := c.resolveCodec()
	if err != nil {
		return err
	}
	compressed, err := codec.Compress(payload)
	if err != nil {
		return formatErrorf("Brotli compression failed: %v", err)
	}
	w.WriteVarUInt32(uint32(len(compressed)))
	if len(compressed) > 0 {
		w.WriteBytes(compressed)
	}
	return nil
}

// Read decodes and cap-checks one Brotli-framed payload.
func (c brotliConverterImpl) Read(r *WireReader, _ ConverterContext) (any, error) {
	max := c.maxLen()
	lengthU, err := r.ReadVarUInt32()
	if err != nil {
		return nil, err
	}
	if uint64(lengthU) > uint64(max) {
		return nil, formatErrorf("Compressed payload declares %d bytes, which exceeds the maximum of %d.", lengthU, max)
	}
	compressed, err := r.ReadBytesExact(int(lengthU))
	if err != nil {
		return nil, err
	}
	codec, err := c.resolveCodec()
	if err != nil {
		return nil, err
	}
	out, err := codec.Decompress(compressed, max+1)
	if err != nil {
		return nil, formatErrorf("Brotli decompression failed: %v", err)
	}
	if len(out) > max {
		return nil, formatErrorf("Decompressed payload exceeds the maximum of %d bytes.", max)
	}
	return out, nil
}
