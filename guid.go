// Guids in .NET Guid.ToByteArray order (WIRE-SPEC section 2).
package streamscribe

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// Guid is a 128-bit identifier stored in .NET Guid byte order (the first
// three groups little-endian) — exactly the wire bytes.
type Guid [16]byte

// ParseGuid parses a canonical Guid string ("xxxxxxxx-xxxx-...") into the
// 16 .NET wire bytes.
func ParseGuid(s string) (Guid, error) {
	if !isGUIDString(s) {
		return Guid{}, formatErrorf("Invalid Guid string: %s", s)
	}
	raw := strings.ReplaceAll(s, "-", "")
	hexBytes, err := hexDecodeLower(raw)
	if err != nil {
		return Guid{}, formatErrorf("Invalid Guid string: %s", s)
	}
	var out Guid
	put := func(hexIndex, byteIndex int) {
		out[byteIndex] = hexBytes[hexIndex/2]
	}
	// .NET stores the first three groups little-endian, the rest as-is.
	put(0, 3)
	put(2, 2)
	put(4, 1)
	put(6, 0)
	put(8, 5)
	put(10, 4)
	put(12, 7)
	put(14, 6)
	for i := 0; i < 8; i++ {
		put(16+i*2, 8+i)
	}
	return out, nil
}

func hexDecodeLower(s string) ([]byte, error) {
	return hex.DecodeString(strings.ToLower(s))
}

func isGUIDString(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isHexDigit(c) {
				return false
			}
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// String formats the Guid as a canonical lowercase string.
func (g Guid) String() string {
	h := hex.EncodeToString(g[:])
	le := func(s string) string {
		var b strings.Builder
		for i := len(s) - 2; i >= 0; i -= 2 {
			b.WriteString(s[i : i+2])
		}
		return b.String()
	}
	return le(h[0:8]) + "-" + le(h[8:12]) + "-" + le(h[12:16]) + "-" + h[16:20] + "-" + h[20:32]
}

// Bytes returns the 16 .NET wire bytes.
func (g Guid) Bytes() []byte {
	out := make([]byte, 16)
	copy(out, g[:])
	return out
}

// GuidFromBytes builds a Guid from its 16 .NET wire bytes.
func GuidFromBytes(b []byte) (Guid, error) {
	if len(b) != 16 {
		return Guid{}, formatErrorf("Guid needs 16 bytes, got %d.", len(b))
	}
	var g Guid
	copy(g[:], b)
	return g, nil
}

// GuidToBytes parses a canonical Guid string into its 16 .NET wire bytes
// (the TypeScript port's helper shape).
func GuidToBytes(s string) ([]byte, error) {
	g, err := ParseGuid(s)
	if err != nil {
		return nil, err
	}
	return g.Bytes(), nil
}

// GuidFromBytesString formats 16 .NET wire bytes as a canonical Guid string.
func GuidFromBytesString(b []byte) (string, error) {
	g, err := GuidFromBytes(b)
	if err != nil {
		return "", err
	}
	return g.String(), nil
}

// NewGuid returns a random (version 4) Guid.
func NewGuid() Guid {
	var g Guid
	if _, err := rand.Read(g[:]); err != nil {
		panic(err)
	}
	// Set version/variant bits like Guid.NewGuid (RFC 4122), operating on the
	// string-form bytes: byte 7 of the .NET layout holds the top of group 3.
	g[7] = (g[7] & 0x0f) | 0x40
	g[8] = (g[8] & 0x3f) | 0x80
	return g
}
