// Message framing and tagged envelopes (WIRE-SPEC section 14): by default
// 4-byte little-endian length-prefixed frames (configurable to 1- or 2-byte
// prefixes via ScribeFramingOptions) over io.Writer/io.Reader, and
// strictly-increasing tag + length + payload envelopes for independently
// versioned fields.
package streamscribe

import (
	"bufio"
	"io"
	"sort"
)

// ScribeFrameLengthPrefix is the width of a frame's payload-length prefix.
type ScribeFrameLengthPrefix string

// Frame length prefix widths.
const (
	FrameU8  ScribeFrameLengthPrefix = "u8"
	FrameU16 ScribeFrameLengthPrefix = "u16"
	FrameU32 ScribeFrameLengthPrefix = "u32"
)

// ScribeFrameCompression is the per-frame payload compression mode.
type ScribeFrameCompression string

// Frame compression modes.
const (
	// FrameCompressionNone writes payloads verbatim (the default).
	FrameCompressionNone ScribeFrameCompression = "none"
	// FrameCompressionLZ4 wraps each payload as VarUInt32 original length +
	// VarUInt32 compressed length + LZ4 block (the .NET Compression = Lz4
	// shape; the length prefix then covers the compressed bytes).
	FrameCompressionLZ4 ScribeFrameCompression = "lz4"
)

// ScribeFramingOptions selects the width and byte order of the payload-length
// prefix preceding each frame. The defaults (U32, little-endian) produce
// frames byte-identical to earlier releases; narrower widths embed frames
// in byte-oriented transports whose length fields are 1 or 2 bytes. Writers
// fail when a payload exceeds the prefix maximum. A nil *ScribeFramingOptions is
// the default.
type ScribeFramingOptions struct {
	// LengthPrefix is the prefix width: FrameU8 (max 255 bytes), FrameU16
	// (max 65,535) or FrameU32 (default).
	LengthPrefix ScribeFrameLengthPrefix
	// Endian is the byte order for U16/U32 prefixes (U8 has none).
	// "" means little-endian.
	Endian Endian
	// Compression is the per-frame payload compression: ""/FrameCompressionNone
	// (default) writes payloads verbatim; FrameCompressionLZ4 LZ4-wraps each
	// payload. Unknown values fail on write/read size paths that validate.
	Compression ScribeFrameCompression
}

// DefaultFramingOptions is the U32 little-endian default.
var DefaultFramingOptions = ScribeFramingOptions{LengthPrefix: FrameU32, Endian: EndianLittle}

type resolvedFraming struct {
	prefix      ScribeFrameLengthPrefix
	endian      Endian
	headerSize  int
	maxPayload  uint64
	compression ScribeFrameCompression
}

func resolveFraming(options *ScribeFramingOptions) resolvedFraming {
	prefix := FrameU32
	endian := EndianLittle
	compression := FrameCompressionNone
	if options != nil {
		if options.LengthPrefix != "" {
			prefix = options.LengthPrefix
		}
		if options.Endian != "" {
			endian = options.Endian
		}
		if options.Compression != "" {
			compression = options.Compression
		}
	}
	headerSize := 4
	maxPayload := uint64(0xffffffff)
	switch prefix {
	case FrameU8:
		headerSize = 1
		maxPayload = 0xff
	case FrameU16:
		headerSize = 2
		maxPayload = 0xffff
	}
	return resolvedFraming{prefix: prefix, endian: endian, headerSize: headerSize, maxPayload: maxPayload, compression: compression}
}

// framingCompressionError reports an unknown compression mode, if any.
func (f resolvedFraming) framingCompressionError() error {
	if f.compression != FrameCompressionNone && f.compression != FrameCompressionLZ4 {
		return formatErrorf("Unknown frame compression %q; expected %q or %q.", string(f.compression), string(FrameCompressionNone), string(FrameCompressionLZ4))
	}
	return nil
}

// CompressFramePayload wraps a frame payload for LZ4 compression framing:
// VarUInt32 original length + VarUInt32 compressed length + raw LZ4 block;
// an empty payload is two zero prefixes. The original length is capped at
// maxLength (a non-positive maxLength means DefaultMaxArrayLength),
// mirroring the .NET CompressFramePayload.
func CompressFramePayload(payload []byte, maxLength int) ([]byte, error) {
	if maxLength <= 0 {
		maxLength = DefaultMaxArrayLength
	}
	if len(payload) > maxLength {
		return nil, formatErrorf("Frame payload of %d byte(s) exceeds the maximum of %d (MaxArrayLength) and cannot be LZ4-compressed.", len(payload), maxLength)
	}
	w := NewWireWriter()
	if len(payload) == 0 {
		w.WriteVarUInt32(0)
		w.WriteVarUInt32(0)
		return w.ToBytes(), nil
	}
	compressed := EncodeLZ4Block(payload)
	w.WriteVarUInt32(uint32(len(payload)))
	w.WriteVarUInt32(uint32(len(compressed)))
	w.WriteBytes(compressed)
	return w.ToBytes(), nil
}

// DecompressFramePayload reverses CompressFramePayload: it reads the two
// VarUInt32 lengths (each capped at maxLength; non-positive means
// DefaultMaxArrayLength), decodes the block, and rejects trailing bytes
// after the compressed block.
func DecompressFramePayload(payload []byte, maxLength int) ([]byte, error) {
	if maxLength <= 0 {
		maxLength = DefaultMaxArrayLength
	}
	r := NewWireReaderWithOptions(payload, &ScribeOptions{MaxArrayLength: maxLength})
	originalLength, err := r.ReadVarUInt32()
	if err != nil {
		return nil, err
	}
	compressedLength, err := r.ReadVarUInt32()
	if err != nil {
		return nil, err
	}
	if uint64(originalLength) > uint64(maxLength) {
		return nil, formatErrorf("Compressed frame declares an original length of %d byte(s), which exceeds the maximum of %d (MaxArrayLength).", originalLength, maxLength)
	}
	if uint64(compressedLength) > uint64(maxLength) {
		return nil, formatErrorf("Compressed frame declares a compressed length of %d byte(s), which exceeds the maximum of %d (MaxArrayLength).", compressedLength, maxLength)
	}
	if originalLength == 0 && compressedLength == 0 {
		if !r.AtEnd() {
			return nil, formatErrorf("Compressed frame has trailing bytes after the LZ4 block.")
		}
		return []byte{}, nil
	}
	compressed, err := r.ReadBytesExact(int(compressedLength))
	if err != nil {
		return nil, err
	}
	if !r.AtEnd() {
		return nil, formatErrorf("Compressed frame has trailing bytes after the LZ4 block.")
	}
	return DecodeLZ4Block(compressed, int(originalLength), maxLength)
}

func checkFramePayloadLength(length int, framing resolvedFraming) error {
	if uint64(length) > framing.maxPayload {
		return formatErrorf("Frame payload is %d bytes, which exceeds the maximum of %d bytes for a %s length prefix. Use a wider lengthPrefix (ScribeFramingOptions).", length, framing.maxPayload, framing.prefix)
	}
	return nil
}

func writeFrameLengthTo(w *WireWriter, length int, framing resolvedFraming) {
	switch framing.prefix {
	case FrameU8:
		w.WriteUInt8(uint8(length))
	case FrameU16:
		w.WriteUInt16(uint16(length), framing.endian)
	default:
		w.WriteUInt32(uint32(length), framing.endian)
	}
}

// WriteMessageFrame writes one frame (payload-length prefix + payload) to a
// WireWriter. With FrameCompressionLZ4 the payload is LZ4-wrapped first.
func WriteMessageFrame(w *WireWriter, payload []byte, framing *ScribeFramingOptions) error {
	resolved := resolveFraming(framing)
	if err := resolved.framingCompressionError(); err != nil {
		return err
	}
	effective := payload
	if resolved.compression == FrameCompressionLZ4 {
		var err error
		effective, err = CompressFramePayload(payload, DefaultMaxArrayLength)
		if err != nil {
			return err
		}
	}
	if err := checkFramePayloadLength(len(effective), resolved); err != nil {
		return err
	}
	writeFrameLengthTo(w, len(effective), resolved)
	w.WriteBytes(effective)
	return nil
}

// ReadMessageFrames reads all frames from a byte slice until a clean end of
// input. Frame lengths are capped at MaxArrayLength (default 1,000,000);
// truncated headers/payloads fail.
func ReadMessageFrames(data []byte, options *ScribeOptions, framing *ScribeFramingOptions) ([][]byte, error) {
	resolved := resolveFraming(framing)
	if err := resolved.framingCompressionError(); err != nil {
		return nil, err
	}
	maxLength := ResolveOptions(options).MaxArrayLength
	r := NewWireReaderWithOptions(data, options)
	var frames [][]byte
	for !r.AtEnd() {
		length, err := readFrameLengthFrom(r, resolved)
		if err != nil {
			return nil, err
		}
		if _, err := r.CheckLength(length); err != nil {
			return nil, err
		}
		raw, err := r.ReadBytesExact(length)
		if err != nil {
			return nil, err
		}
		payload := raw
		if resolved.compression == FrameCompressionLZ4 {
			payload, err = DecompressFramePayload(raw, maxLength)
			if err != nil {
				return nil, err
			}
		}
		frames = append(frames, payload)
	}
	return frames, nil
}

func readFrameLengthFrom(r *WireReader, framing resolvedFraming) (int, error) {
	switch framing.prefix {
	case FrameU8:
		v, err := r.ReadUInt8()
		return int(v), err
	case FrameU16:
		v, err := r.ReadUInt16(framing.endian)
		return int(v), err
	default:
		v, err := r.ReadUInt32(framing.endian)
		if err != nil {
			return 0, err
		}
		// Lengths are capped by CheckLength at the call site; keep the
		// value lossless until then (a >2^31 length trips the cap).
		return int(v), nil
	}
}

func decodeFrameLength(header []byte, framing resolvedFraming) uint64 {
	switch framing.prefix {
	case FrameU8:
		return uint64(header[0])
	case FrameU16:
		if framing.endian == EndianBig {
			return uint64(header[0])<<8 | uint64(header[1])
		}
		return uint64(header[0]) | uint64(header[1])<<8
	default:
		if framing.endian == EndianBig {
			return uint64(header[0])<<24 | uint64(header[1])<<16 | uint64(header[2])<<8 | uint64(header[3])
		}
		return uint64(header[0]) | uint64(header[1])<<8 | uint64(header[2])<<16 | uint64(header[3])<<24
	}
}

// ScribeFrameInfo is one frame found by ScanFrames: where a length-prefixed frame
// starts in the scanned buffer, what its header declares, and whether the
// buffer actually contains the whole frame. Diagnostic counterpart of
// ReadAllFrames: scanning never fails on malformed input, applies no length
// cap, and stops after the first truncated frame (always the last entry).
// An empty buffer yields an empty result.
type ScribeFrameInfo struct {
	// Index is the zero-based position of this frame in the scan.
	Index int
	// Offset is the byte offset where this frame's length prefix starts.
	Offset int
	// HeaderLength is the header size (1, 2, or 4 bytes per the framing
	// options); for a truncated header it is the number of header bytes
	// present.
	HeaderLength int
	// DeclaredLength is the payload length declared in the frame header.
	// Zero when the header itself is truncated.
	DeclaredLength uint32
	// IsTruncated reports whether the buffer ends inside this frame
	// (truncated header or payload). A truncated entry is always the last
	// one in a scan.
	IsTruncated bool
}

// PayloadOffset returns the byte offset where this frame's payload starts.
func (f ScribeFrameInfo) PayloadOffset() int { return f.Offset + f.HeaderLength }

// TotalLength returns the total frame length in bytes (header plus declared
// payload). For truncated frames this is what the header promised, not what
// the buffer contains.
func (f ScribeFrameInfo) TotalLength() int64 { return int64(f.HeaderLength) + int64(f.DeclaredLength) }

// ScanFrames scans concatenated length-prefixed frames without decoding
// payloads (see ScribeFrameInfo). A nil framing is the U32 little-endian default.
// With FrameCompressionLZ4 the declared lengths and payload slices are the
// compressed on-wire bytes.
func ScanFrames(data []byte, framing *ScribeFramingOptions) []ScribeFrameInfo {
	resolved := resolveFraming(framing)
	out := []ScribeFrameInfo{}
	offset := 0
	for offset < len(data) {
		remaining := len(data) - offset
		if remaining < resolved.headerSize {
			out = append(out, ScribeFrameInfo{Index: len(out), Offset: offset, HeaderLength: remaining, DeclaredLength: 0, IsTruncated: true})
			break
		}
		declared := decodeFrameLength(data[offset:offset+resolved.headerSize], resolved)
		if declared > uint64(remaining-resolved.headerSize) {
			out = append(out, ScribeFrameInfo{Index: len(out), Offset: offset, HeaderLength: resolved.headerSize, DeclaredLength: uint32(declared), IsTruncated: true})
			break
		}
		out = append(out, ScribeFrameInfo{Index: len(out), Offset: offset, HeaderLength: resolved.headerSize, DeclaredLength: uint32(declared), IsTruncated: false})
		offset += resolved.headerSize + int(declared)
	}
	return out
}

// frameReader pulls frames from an io.Reader with clean-EOF detection at
// frame boundaries.
type frameReader struct {
	r *bufio.Reader
}

func newFrameReader(r io.Reader) *frameReader {
	if br, ok := r.(*bufio.Reader); ok {
		return &frameReader{r: br}
	}
	return &frameReader{r: bufio.NewReader(r)}
}

// readFrame reads one frame, or returns io.EOF on a clean end of input at a
// frame boundary. Truncated headers/payloads yield *ScribeTruncatedInputError.
func (fr *frameReader) readFrame(maxLength int, framing resolvedFraming) ([]byte, error) {
	header := make([]byte, framing.headerSize)
	n, err := io.ReadFull(fr.r, header)
	if err == io.EOF && n == 0 {
		return nil, io.EOF
	}
	if err == io.ErrUnexpectedEOF {
		return nil, truncatedErrorf("Truncated input: frame header ends after %d byte(s).", n)
	}
	if err != nil {
		return nil, err
	}
	unsigned := decodeFrameLength(header, framing)
	if unsigned > uint64(maxLength) {
		return nil, formatErrorf("Length %d exceeds the maximum of %d (MaxArrayLength).", unsigned, maxLength)
	}
	payload := make([]byte, unsigned)
	if _, err := io.ReadFull(fr.r, payload); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, truncatedErrorf("Truncated input: frame payload ends early.")
		}
		return nil, err
	}
	if framing.compression == FrameCompressionLZ4 {
		return DecompressFramePayload(payload, maxLength)
	}
	return payload, nil
}

// WriteFrame writes one length-prefixed frame (payload bytes) to w
// (ScribeFraming.WriteMessageAsync's Go form).
func WriteFrame(w io.Writer, payload []byte, framing *ScribeFramingOptions) error {
	resolved := resolveFraming(framing)
	if err := resolved.framingCompressionError(); err != nil {
		return err
	}
	effective := payload
	if resolved.compression == FrameCompressionLZ4 {
		var err error
		effective, err = CompressFramePayload(payload, DefaultMaxArrayLength)
		if err != nil {
			return err
		}
	}
	if err := checkFramePayloadLength(len(effective), resolved); err != nil {
		return err
	}
	buf := NewWireWriter()
	writeFrameLengthTo(buf, len(effective), resolved)
	buf.WriteBytes(effective)
	_, err := w.Write(buf.ToBytes())
	return err
}

// WriteModelFrame serializes a row and writes it as one length-prefixed
// frame (ScribeFraming.WriteMessageAsync).
func WriteModelFrame(w io.Writer, model *ModelDef, row map[string]any, options *ScribeOptions, framing *ScribeFramingOptions) error {
	payload, err := SerializeModel(model, row, options)
	if err != nil {
		return err
	}
	return WriteFrame(w, payload, framing)
}

// ReadFrame reads exactly one frame from r. A clean end of input before any
// header byte yields io.EOF.
func ReadFrame(r io.Reader, options *ScribeOptions, framing *ScribeFramingOptions) ([]byte, error) {
	resolved := resolveFraming(framing)
	if err := resolved.framingCompressionError(); err != nil {
		return nil, err
	}
	fr := newFrameReader(r)
	return fr.readFrame(ResolveOptions(options).MaxArrayLength, resolved)
}

// ReadModelFrame reads one frame and deserializes it as a model
// (ScribeFraming.ReadMessageAsync). A clean EOF before a frame yields io.EOF.
func ReadModelFrame(r io.Reader, model *ModelDef, options *ScribeOptions, framing *ScribeFramingOptions) (map[string]any, error) {
	payload, err := ReadFrame(r, options, framing)
	if err != nil {
		return nil, err
	}
	return DeserializeModel(model, payload, options)
}

// ReadFrames invokes fn for each frame from r until a clean end of input
// (ScribeFraming.ReadMessagesAsync over payloads).
func ReadFrames(r io.Reader, options *ScribeOptions, framing *ScribeFramingOptions, fn func([]byte) error) error {
	fr := newFrameReader(r)
	maxLength := ResolveOptions(options).MaxArrayLength
	resolved := resolveFraming(framing)
	if err := resolved.framingCompressionError(); err != nil {
		return err
	}
	for {
		frame, err := fr.readFrame(maxLength, resolved)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(frame); err != nil {
			return err
		}
	}
}

// ReadAllFrames reads all frames from r until a clean end of input.
func ReadAllFrames(r io.Reader, options *ScribeOptions, framing *ScribeFramingOptions) ([][]byte, error) {
	var frames [][]byte
	err := ReadFrames(r, options, framing, func(payload []byte) error {
		frames = append(frames, payload)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return frames, nil
}

// ReadModels invokes fn for each deserialized model frame from r until a
// clean end of input (ScribeFraming.ReadMessagesAsync).
func ReadModels(r io.Reader, model *ModelDef, options *ScribeOptions, framing *ScribeFramingOptions, fn func(map[string]any) error) error {
	return ReadFrames(r, options, framing, func(payload []byte) error {
		row, err := DeserializeModel(model, payload, options)
		if err != nil {
			return err
		}
		return fn(row)
	})
}

// ---------------------------------------------------------------------------
// Tagged envelopes (WIRE-SPEC section 14).

// TaggedEntry is one tag + payload pair of a tagged envelope.
type TaggedEntry struct {
	Tag     uint32
	Payload []byte
}

// TaggedOptions selects known/reserved tags and the whole-message cap.
type TaggedOptions struct {
	// KnownTags are the tags returned by ReadTagged; unknown tags are
	// validated and skipped. Nil means "return all tags".
	KnownTags []uint32
	// ReservedTags are retired tags: writers refuse them, readers skip
	// them like unknown entries.
	ReservedTags []uint32
	// MaxMessageLength caps the whole message in bytes (0 = no cap beyond
	// the reader's own behaviour; .NET caps at MaxArrayLength when options
	// are supplied — use ReadTaggedWithOptions for that form).
	MaxMessageLength int
}

func tagSet(tags []uint32) map[uint32]bool {
	if tags == nil {
		return nil
	}
	m := make(map[uint32]bool, len(tags))
	for _, t := range tags {
		m[t] = true
	}
	return m
}

// WriteTagged writes a tagged envelope: entries of UInt32LE tag + UInt32LE
// length + payload, sorted by strictly increasing tag. Tag 0 is reserved.
// Reserved tags are refused before any bytes are produced.
func WriteTagged(entries []TaggedEntry, options *TaggedOptions) ([]byte, error) {
	reserved := tagSet(nil)
	maxLen := 0
	if options != nil {
		reserved = tagSet(options.ReservedTags)
		maxLen = options.MaxMessageLength
	}
	sorted := make([]TaggedEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Tag < sorted[j].Tag })

	if len(sorted) > 0 && sorted[0].Tag == 0 {
		return nil, formatErrorf("Tag zero is reserved.")
	}
	for _, e := range sorted {
		if reserved[e.Tag] {
			return nil, formatErrorf("Tag %d is reserved and must not be written.", e.Tag)
		}
	}
	w := NewWireWriter()
	var prev uint32
	for _, e := range sorted {
		if e.Tag <= prev {
			return nil, formatErrorf("Tagged fields must use positive, strictly increasing tags.")
		}
		prev = e.Tag
		w.WriteUInt32(e.Tag, EndianLittle)
		w.WriteUInt32(uint32(len(e.Payload)), EndianLittle)
		w.WriteBytes(e.Payload)
	}
	out := w.ToBytes()
	if maxLen > 0 && len(out) > maxLen {
		return nil, formatErrorf("Tagged message exceeds MaxArrayLength.")
	}
	return out, nil
}

// ReadTaggedWithOptions reads a tagged envelope, returning payloads for the
// known tags (all tags when KnownTags is nil) and skipping unknown/reserved
// entries after validating them. When options is non-nil the whole message
// is capped at its MaxArrayLength (the .NET behaviour).
func ReadTaggedWithOptions(data []byte, options *TaggedOptions, limits *ScribeOptions) (map[uint32][]byte, error) {
	maxLen := 0
	var known, reserved map[uint32]bool
	if options != nil {
		known = tagSet(options.KnownTags)
		reserved = tagSet(options.ReservedTags)
		maxLen = options.MaxMessageLength
	}
	if maxLen == 0 && limits != nil {
		maxLen = ResolveOptions(limits).MaxArrayLength
	}
	if maxLen > 0 && len(data) > maxLen {
		return nil, formatErrorf("Tagged message exceeds MaxArrayLength.")
	}
	if known != nil && reserved != nil {
		for tag := range known {
			if reserved[tag] {
				return nil, formatErrorf("A tag cannot be both known and reserved.")
			}
		}
	}
	r := NewWireReader(data)
	out := make(map[uint32][]byte)
	var prev uint32
	for !r.AtEnd() {
		if r.Remaining() < 8 {
			return nil, truncatedErrorf("Truncated tagged field header.")
		}
		tag, err := r.ReadUInt32(EndianLittle)
		if err != nil {
			return nil, err
		}
		length, err := r.ReadUInt32(EndianLittle)
		if err != nil {
			return nil, err
		}
		if tag <= prev {
			return nil, formatErrorf("Tagged fields must use positive, strictly increasing tags.")
		}
		if uint64(length) > uint64(r.Remaining()) {
			return nil, truncatedErrorf("Truncated tagged field payload.")
		}
		payload, err := r.ReadBytesExact(int(length))
		if err != nil {
			return nil, err
		}
		prev = tag
		if reserved != nil && reserved[tag] {
			continue
		}
		if known == nil || known[tag] {
			out[tag] = payload
		}
	}
	return out, nil
}

// ReadTagged reads a tagged envelope (see ReadTaggedWithOptions without
// limits).
func ReadTagged(data []byte, options *TaggedOptions) (map[uint32][]byte, error) {
	return ReadTaggedWithOptions(data, options, nil)
}

// ReadAllFields reads every field of a tagged message in wire order,
// including tags this caller does not understand, with payloads copied
// out — the building block for preserving unknown fields across a
// decode/rewrite round-trip. Validation mirrors ReadTaggedWithOptions:
// strictly increasing positive tags, truncation fails, and the whole
// message is capped at MaxArrayLength when limits is non-nil.
func ReadAllFields(data []byte, limits *ScribeOptions) ([]TaggedEntry, error) {
	if limits != nil {
		maxLen := ResolveOptions(limits).MaxArrayLength
		if len(data) > maxLen {
			return nil, formatErrorf("Tagged message exceeds MaxArrayLength.")
		}
	}
	r := NewWireReader(data)
	out := []TaggedEntry{}
	var prev uint32
	for !r.AtEnd() {
		if r.Remaining() < 8 {
			return nil, truncatedErrorf("Truncated tagged field header.")
		}
		tag, err := r.ReadUInt32(EndianLittle)
		if err != nil {
			return nil, err
		}
		length, err := r.ReadUInt32(EndianLittle)
		if err != nil {
			return nil, err
		}
		if tag <= prev {
			return nil, formatErrorf("Tagged fields must use positive, strictly increasing tags.")
		}
		if uint64(length) > uint64(r.Remaining()) {
			return nil, truncatedErrorf("Truncated tagged field payload.")
		}
		payload, err := r.ReadBytesExact(int(length))
		if err != nil {
			return nil, err
		}
		prev = tag
		out = append(out, TaggedEntry{Tag: tag, Payload: payload})
	}
	return out, nil
}

// WriteAllFields writes tagged fields in the given order: unlike
// WriteTagged (which sorts entries), the slice is emitted exactly as
// provided after validating strictly increasing positive tags, so unknown
// fields survive a decode/modify/rewrite round-trip in their original
// positions. Tag zero and reserved tags are refused.
func WriteAllFields(entries []TaggedEntry, reservedTags []uint32) ([]byte, error) {
	reserved := tagSet(reservedTags)
	w := NewWireWriter()
	var prev uint32
	for _, e := range entries {
		if e.Tag == 0 {
			return nil, formatErrorf("Tag zero is reserved.")
		}
		if reserved != nil && reserved[e.Tag] {
			return nil, formatErrorf("Tag %d is reserved and must not be written.", e.Tag)
		}
		if e.Tag <= prev {
			return nil, formatErrorf("Tagged fields must use positive, strictly increasing tags.")
		}
		prev = e.Tag
		w.WriteUInt32(e.Tag, EndianLittle)
		w.WriteUInt32(uint32(len(e.Payload)), EndianLittle)
		w.WriteBytes(e.Payload)
	}
	return w.ToBytes(), nil
}

// ScribeTaggedFieldInfo is one field found by ScanTaggedFields: where a tagged
// field starts in the message, its tag, what its header declares, and
// whether the message actually contains the whole field. Diagnostic
// counterpart of ReadTagged: scanning never fails on malformed input and
// stops after the first truncated or out-of-order field (always the last
// entry). An empty message yields an empty result.
type ScribeTaggedFieldInfo struct {
	// Index is the zero-based position of this field in the scan.
	Index int
	// Tag is the field tag read from the header, or 0 when the header is
	// truncated (no complete tag could be read; 0 is never a valid tag).
	Tag uint32
	// Offset is the byte offset where this field's header starts.
	Offset int
	// HeaderLength is the header size (8 bytes for a complete header;
	// fewer when the message ends inside the header).
	HeaderLength int
	// DeclaredLength is the payload length declared in the field header.
	// Zero when the header itself is truncated.
	DeclaredLength uint32
	// IsTruncated reports whether the message ends inside this field
	// (truncated header or payload). A truncated entry is always the last
	// one in a scan.
	IsTruncated bool
	// IsOutOfOrder reports whether the tag violates the strictly
	// increasing, positive order (tag zero, or not greater than the
	// previous field's tag). Such an entry is always the last one in a
	// scan.
	IsOutOfOrder bool
}

// PayloadOffset returns the byte offset where this field's payload starts.
func (f ScribeTaggedFieldInfo) PayloadOffset() int { return f.Offset + f.HeaderLength }

// ScanTaggedFields scans one tagged message and reports where each field
// starts, without decoding payloads (see ScribeTaggedFieldInfo).
func ScanTaggedFields(data []byte) []ScribeTaggedFieldInfo {
	out := []ScribeTaggedFieldInfo{}
	offset := 0
	var prev uint32
	for offset < len(data) {
		remaining := len(data) - offset
		if remaining < 8 {
			out = append(out, ScribeTaggedFieldInfo{Index: len(out), Tag: 0, Offset: offset, HeaderLength: remaining, DeclaredLength: 0, IsTruncated: true, IsOutOfOrder: false})
			break
		}
		tag := uint32(data[offset]) | uint32(data[offset+1])<<8 | uint32(data[offset+2])<<16 | uint32(data[offset+3])<<24
		length := uint32(data[offset+4]) | uint32(data[offset+5])<<8 | uint32(data[offset+6])<<16 | uint32(data[offset+7])<<24
		if tag <= prev {
			out = append(out, ScribeTaggedFieldInfo{Index: len(out), Tag: tag, Offset: offset, HeaderLength: 8, DeclaredLength: length, IsTruncated: false, IsOutOfOrder: true})
			break
		}
		if uint64(length) > uint64(remaining-8) {
			out = append(out, ScribeTaggedFieldInfo{Index: len(out), Tag: tag, Offset: offset, HeaderLength: 8, DeclaredLength: length, IsTruncated: true, IsOutOfOrder: false})
			break
		}
		out = append(out, ScribeTaggedFieldInfo{Index: len(out), Tag: tag, Offset: offset, HeaderLength: 8, DeclaredLength: length, IsTruncated: false, IsOutOfOrder: false})
		offset += 8 + int(length)
		prev = tag
	}
	return out
}
