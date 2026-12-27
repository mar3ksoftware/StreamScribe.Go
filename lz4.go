// LZ4 block codec for the ScribeLz4Converter wire form (WIRE-SPEC
// section 11): VarUInt32 original length + VarUInt32 compressed length +
// raw LZ4 block. An empty payload is two zero prefixes and no block bytes.
//
// The decoder implements the full LZ4 block format (literals + match copies)
// with bounds checks on every run, offset and output position, mirroring
// the .NET decoder (error texts included). The encoder is a hash-table
// match finder producing standard LZ4 blocks (any StreamScribe decoder
// reads them; output is not required to be byte-identical to the .NET
// encoder's, only decodable).
package streamscribe

import "fmt"

func lz4Malformed(detail string, args ...any) error {
	if len(args) > 0 {
		detail = fmt.Sprintf(detail, args...)
	}
	return formatErrorf("Malformed LZ4 block: %s.", detail)
}

// DecodeLZ4Block decodes one raw LZ4 block, requiring exactly expectedLength
// output bytes. expectedLength must not exceed maxOutputLength.
func DecodeLZ4Block(source []byte, expectedLength, maxOutputLength int) ([]byte, error) {
	if maxOutputLength <= 0 {
		maxOutputLength = DefaultMaxArrayLength
	}
	if expectedLength < 0 || expectedLength > maxOutputLength {
		return nil, formatErrorf("LZ4 original length %d exceeds the maximum of %d.", expectedLength, maxOutputLength)
	}
	out := make([]byte, expectedLength)
	sp := 0
	dp := 0

	readLength := func(first int) (int, error) {
		if first < 15 {
			return first, nil
		}
		sum := first
		for {
			if sp >= len(source) {
				return 0, lz4Malformed("truncated length extension")
			}
			b := int(source[sp])
			sp++
			sum += b
			if sum > expectedLength {
				return 0, lz4Malformed("length exceeds the expected output size")
			}
			if b < 255 {
				return sum, nil
			}
		}
	}

	for sp < len(source) {
		token := source[sp]
		sp++
		literalLength, err := readLength(int(token >> 4))
		if err != nil {
			return nil, err
		}
		if literalLength > len(source)-sp {
			return nil, lz4Malformed("literal run overruns the compressed input")
		}
		if literalLength > expectedLength-dp {
			return nil, lz4Malformed("literal run overruns the expected output")
		}
		copy(out[dp:dp+literalLength], source[sp:sp+literalLength])
		sp += literalLength
		dp += literalLength
		if sp >= len(source) {
			break // last sequence is literals-only
		}

		if len(source)-sp < 2 {
			return nil, lz4Malformed("truncated match offset")
		}
		offset := int(source[sp]) | int(source[sp+1])<<8
		sp += 2
		if offset == 0 || offset > dp {
			return nil, lz4Malformed("match offset %d at output position %d is out of range", offset, dp)
		}
		matchCode, err := readLength(int(token & 0x0f))
		if err != nil {
			return nil, err
		}
		matchLength := matchCode + 4
		if matchLength > expectedLength-dp {
			return nil, lz4Malformed("match overruns the expected output")
		}
		from := dp - offset
		for i := 0; i < matchLength; i++ {
			out[dp] = out[from]
			dp++
			from++
		}
	}

	if dp != expectedLength {
		return nil, lz4Malformed("block produced %d bytes, expected %d", dp, expectedLength)
	}
	return out, nil
}

// EncodeLZ4Block encodes bytes as an LZ4 block with real match compression
// (hash-table match finder, spec-conformant end conditions: matches never
// extend into the last 5 bytes and never start in the last 12 bytes).
func EncodeLZ4Block(source []byte) []byte {
	out := make([]byte, 0, len(source)+16)
	emitLastLiterals := func(from int) {
		literalLength := len(source) - from
		if literalLength == 0 {
			return
		}
		if literalLength < 0x0f {
			out = append(out, byte(literalLength<<4))
		} else {
			out = append(out, 0xf0)
			rest := literalLength - 0x0f
			for rest >= 0xff {
				out = append(out, 0xff)
				rest -= 0xff
			}
			out = append(out, byte(rest))
		}
		out = append(out, source[from:]...)
	}

	n := len(source)
	if n < 13 {
		emitLastLiterals(0)
		return out
	}

	const hashLog = 12
	table := make([]int32, 1<<hashLog)
	for i := range table {
		table[i] = -1
	}
	read32 := func(at int) uint32 {
		return uint32(source[at]) | uint32(source[at+1])<<8 | uint32(source[at+2])<<16 | uint32(source[at+3])<<24
	}
	hash32 := func(v uint32) uint32 { return (v * 2654435761) >> (32 - hashLog) }

	matchLimit := n - 5   // matches may not extend into the last 5 bytes
	searchLimit := n - 12 // matches may not start in the last 12 bytes
	anchor := 0
	ip := 0
	for ip < searchLimit {
		seq := read32(ip)
		slot := hash32(seq)
		ref := table[slot]
		table[slot] = int32(ip)
		if ref < 0 || ip-int(ref) >= 65536 || read32(int(ref)) != seq {
			ip++
			continue
		}
		// Extend the match (byte-wise; overlaps are handled naturally).
		matchLength := 4
		for ip+matchLength < matchLimit && source[int(ref)+matchLength] == source[ip+matchLength] {
			matchLength++
		}
		literalLength := ip - anchor
		matchCode := matchLength - 4
		tokenLit := literalLength
		if tokenLit > 0x0f {
			tokenLit = 0x0f
		}
		tokenMatch := matchCode
		if tokenMatch > 0x0f {
			tokenMatch = 0x0f
		}
		out = append(out, byte(tokenLit<<4|tokenMatch))
		if literalLength >= 0x0f {
			rest := literalLength - 0x0f
			for rest >= 0xff {
				out = append(out, 0xff)
				rest -= 0xff
			}
			out = append(out, byte(rest))
		}
		out = append(out, source[anchor:ip]...)
		offset := ip - int(ref)
		out = append(out, byte(offset), byte(offset>>8))
		if matchCode >= 0x0f {
			rest := matchCode - 0x0f
			for rest >= 0xff {
				out = append(out, 0xff)
				rest -= 0xff
			}
			out = append(out, byte(rest))
		}
		ip += matchLength
		anchor = ip
		// Seed the table inside the match tail so following repeats chain well.
		if ip-2 >= 0 && ip-2 < searchLimit {
			table[hash32(read32(ip-2))] = int32(ip - 2)
		}
	}
	emitLastLiterals(anchor)
	return out
}

type lz4ConverterImpl struct{ maxArrayLength int }

// Name returns the stable .NET converter name used by layout hashing.
func (c lz4ConverterImpl) Name() string { return "StreamScribe.Serialization.ScribeLz4Converter" }

func (c lz4ConverterImpl) maxLen() int {
	if c.maxArrayLength <= 0 {
		return DefaultMaxArrayLength
	}
	return c.maxArrayLength
}

// MakeLZ4Converter creates the ScribeLz4Converter field converter for bytes
// members: VarUInt32 original length, VarUInt32 compressed length, then the
// raw block. Lengths are capped at maxArrayLength (<= 0 means the default
// 1,000,000).
func MakeLZ4Converter(maxArrayLength int) ScribeConverter {
	return lz4ConverterImpl{maxArrayLength: maxArrayLength}
}

// LZ4Converter is the default LZ4 converter instance (1,000,000-length caps,
// like the .NET default).
var LZ4Converter ScribeConverter = lz4ConverterImpl{maxArrayLength: DefaultMaxArrayLength}

// Write encodes the payload as original length + compressed length + LZ4 block.
func (c lz4ConverterImpl) Write(w *WireWriter, value any, _ ConverterContext) error {
	payload, err := toBytesValue(value)
	if err != nil {
		return err
	}
	max := c.maxLen()
	if len(payload) > max {
		return formatErrorf("LZ4 original length %d exceeds the maximum of %d.", len(payload), max)
	}
	if len(payload) == 0 {
		w.WriteVarUInt32(0)
		w.WriteVarUInt32(0)
		return nil
	}
	compressed := EncodeLZ4Block(payload)
	w.WriteVarUInt32(uint32(len(payload)))
	w.WriteVarUInt32(uint32(len(compressed)))
	w.WriteBytes(compressed)
	return nil
}

// Read decodes and cap-checks one LZ4-framed payload.
func (c lz4ConverterImpl) Read(r *WireReader, _ ConverterContext) (any, error) {
	max := c.maxLen()
	originalU, err := r.ReadVarUInt32()
	if err != nil {
		return nil, err
	}
	if uint64(originalU) > uint64(max) {
		return nil, formatErrorf("LZ4 payload declares %d original bytes, which exceeds the maximum of %d.", originalU, max)
	}
	compressedU, err := r.ReadVarUInt32()
	if err != nil {
		return nil, err
	}
	if uint64(compressedU) > uint64(max) {
		return nil, formatErrorf("LZ4 payload declares %d compressed bytes, which exceeds the maximum of %d.", compressedU, max)
	}
	originalLength := int(originalU)
	compressedLength := int(compressedU)
	if compressedLength == 0 {
		if originalLength != 0 {
			return nil, formatErrorf("LZ4 payload declares %d original bytes but carries no compressed data.", originalLength)
		}
		return []byte{}, nil
	}
	compressed, err := r.ReadBytesExact(compressedLength)
	if err != nil {
		return nil, err
	}
	return DecodeLZ4Block(compressed, originalLength, max)
}

func toBytesValue(value any) ([]byte, error) {
	switch n := value.(type) {
	case nil:
		return []byte{}, nil
	case []byte:
		return n, nil
	default:
		return nil, formatErrorf("LZ4 converter expects a []byte value, got %s.", converterTypeName(value))
	}
}
