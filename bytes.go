// Hex/bytes helpers and the special-value codecs (decimal, Guid, float16,
// text encodings, time values) — WIRE-SPEC sections 2 and 4.
package streamscribe

import (
	"encoding/hex"
	"strings"
)

// HexToBytes decodes a hex string (with or without 0x prefix / separators)
// to bytes.
func HexToBytes(hexStr string) ([]byte, error) {
	clean := strings.Replace(hexStr, "0x", "", 1)
	clean = strings.ReplaceAll(clean, "0X", "")
	var b strings.Builder
	for _, c := range clean {
		switch c {
		case ' ', '\t', '\n', '\r', ':', '_', '-':
			// separator: skip
		default:
			b.WriteRune(c)
		}
	}
	s := b.String()
	if len(s)%2 != 0 {
		return nil, formatErrorf("Invalid hex string: %s", firstRunes(hexStr, 40))
	}
	out, err := hex.DecodeString(s)
	if err != nil {
		return nil, formatErrorf("Invalid hex string: %s", firstRunes(hexStr, 40))
	}
	return out, nil
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// HexString encodes bytes as lowercase hex.
func HexString(b []byte) string { return hex.EncodeToString(b) }

// BytesToHex is an alias for HexString (the TypeScript port's name).
func BytesToHex(b []byte) string { return hex.EncodeToString(b) }
