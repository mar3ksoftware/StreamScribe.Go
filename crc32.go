// IEEE CRC-32 (WIRE-SPEC section 11, ScribeCrc32Converter) and CRC-32C
// (Castagnoli), backed by the standard library.
package streamscribe

import "hash/crc32"

var (
	crc32Table  = crc32.MakeTable(crc32.IEEE)
	crc32cTable = crc32.MakeTable(crc32.Castagnoli)
)

// CRC32 computes the IEEE CRC-32 of the given bytes.
func CRC32(data []byte) uint32 { return crc32.Checksum(data, crc32Table) }

// CRC32C computes CRC-32C (Castagnoli) of the given bytes — the `CRC32C()`
// stream extension in .NET.
func CRC32C(data []byte) uint32 { return crc32.Checksum(data, crc32cTable) }

// CRC32Castagnoli is an alias for CRC32C.
func CRC32Castagnoli(data []byte) uint32 { return CRC32C(data) }

// CRC32Range computes the IEEE CRC-32 of data[start:start+length] (the .NET
// ScribeExtensions.CRC32Range helper).
func CRC32Range(data []byte, start, length int) (uint32, error) {
	if start < 0 || length < 0 || start+length > len(data) {
		return 0, formatErrorf("CRC32 range [%d,%d) is outside length %d.", start, start+length, len(data))
	}
	return crc32.Checksum(data[start:start+length], crc32Table), nil
}
