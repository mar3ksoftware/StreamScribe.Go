// Text encodings for string members (WIRE-SPEC section 4). Lengths are
// always byte counts of the encoded payload; UTF-16 uses the member
// endianness (as in .NET). Unmappable characters become '?' on encode,
// like the .NET fallback encoders.
//
// Go strings are UTF-8, so UTF-8 members are (almost) free. Decoding an
// invalid UTF-8 payload replaces bad bytes with U+FFFD, like .NET's default
// Encoding.UTF8 fallback.
package streamscribe

import (
	"unicode/utf16"
	"unicode/utf8"
)

// EncodeText encodes text to bytes in the given encoding (.NET-compatible
// fallbacks: '?' for unmappable). An empty encoding means UTF-8.
func EncodeText(text string, encoding ScribeTextEncoding, endian Endian) []byte {
	switch encoding {
	case EncASCII:
		out := make([]byte, 0, len(text))
		for i := 0; i < len(text); i++ {
			c := text[i]
			if c <= 0x7f {
				out = append(out, c)
			} else {
				out = append(out, '?')
			}
		}
		return out
	case EncLatin1:
		out := make([]byte, 0, len(text))
		for _, r := range text {
			if r <= 0xff {
				out = append(out, byte(r))
			} else {
				out = append(out, '?')
			}
		}
		return out
	case EncUTF16:
		le := endian != EndianBig
		units := utf16EncodeUnits(text)
		out := make([]byte, 0, len(units)*2)
		for _, u := range units {
			if le {
				out = append(out, byte(u), byte(u>>8))
			} else {
				out = append(out, byte(u>>8), byte(u))
			}
		}
		return out
	default: // utf8 and ""
		return []byte(text)
	}
}

// utf16EncodeUnits converts a (possibly invalid UTF-8) Go string runes to
// UTF-16 code units. A Go string can hold a lone surrogate encoded in
// three-byte (WTF-8) form; range yields it as a D800-DFFF rune, which is
// encoded as the single unit here (like .NET char arrays can hold).
func utf16EncodeUnits(text string) []uint16 {
	units := make([]uint16, 0, len(text))
	for _, r := range text {
		if r >= 0x10000 {
			hi, lo := utf16.EncodeRune(r)
			units = append(units, uint16(hi), uint16(lo))
		} else {
			units = append(units, uint16(r))
		}
	}
	return units
}

// DecodeText decodes bytes in the given encoding (invalid sequences are
// replaced, as in .NET). An empty encoding means UTF-8.
func DecodeText(bs []byte, encoding ScribeTextEncoding, endian Endian) string {
	switch encoding {
	case EncASCII:
		out := make([]byte, 0, len(bs))
		for _, b := range bs {
			if b <= 0x7f {
				out = append(out, b)
			} else {
				out = append(out, '?')
			}
		}
		return string(out)
	case EncLatin1:
		runes := make([]rune, len(bs))
		for i, b := range bs {
			runes[i] = rune(b)
		}
		return string(runes)
	case EncUTF16:
		le := endian != EndianBig
		units := make([]uint16, 0, len(bs)/2)
		for i := 0; i+1 < len(bs); i += 2 {
			var u uint16
			if le {
				u = uint16(bs[i]) | uint16(bs[i+1])<<8
			} else {
				u = uint16(bs[i])<<8 | uint16(bs[i+1])
			}
			units = append(units, u)
		}
		return string(utf16.Decode(units))
	default: // utf8 and ""
		return decodeUTF8Replacement(bs)
	}
}

func decodeUTF8Replacement(bs []byte) string {
	if utf8.Valid(bs) {
		return string(bs)
	}
	var out []rune
	for len(bs) > 0 {
		r, size := utf8.DecodeRune(bs)
		out = append(out, r)
		bs = bs[size:]
	}
	return string(out)
}

// DecodeFixedText decodes a fixed-size string payload the way the .NET
// backend does: the payload is cut at the first NUL byte (UTF-16: first zero
// code unit), so zero padding written by the encoder is not part of the
// string.
func DecodeFixedText(bs []byte, encoding ScribeTextEncoding, endian Endian) string {
	if encoding == EncUTF16 {
		end := len(bs) &^ 1
		for i := 0; i+1 < len(bs); i += 2 {
			if bs[i] == 0 && bs[i+1] == 0 {
				end = i
				break
			}
		}
		if end == 0 {
			return ""
		}
		return DecodeText(bs[:end], encoding, endian)
	}
	cut := -1
	for i, b := range bs {
		if b == 0 {
			cut = i
			break
		}
	}
	if cut <= 0 {
		return ""
	}
	return DecodeText(bs[:cut], encoding, endian)
}
