// MemoryPartitioner: split a byte buffer into fixed-size chunks — the Go
// analogue of .NET's MemoryChunk / MemoryPartitioner. Sync chunks are views
// over the source (like .NET's ReadOnlyMemory slices and Go slices):
// mutating the source afterwards is visible through the chunks. The
// streaming variant copies each chunk, exactly like its .NET twin, because
// its source is a stream.
package streamscribe

import (
	"io"
)

// MemoryChunk is one chunk of a partitioned buffer: the bytes plus their
// starting offset.
type MemoryChunk struct {
	Data     []byte
	Position int
}

func checkChunkSize(chunkSize int) error {
	if chunkSize <= 0 {
		return formatErrorf("Chunk size must be > 0.")
	}
	return nil
}

// GenerateChunks splits data into chunks of chunkSize bytes (the last may be
// shorter). Chunks are views over the source (no copy).
func GenerateChunks(chunkSize int, data []byte) ([]MemoryChunk, error) {
	if err := checkChunkSize(chunkSize); err != nil {
		return nil, err
	}
	if data == nil {
		return nil, formatErrorf("data must not be null.")
	}
	var chunks []MemoryChunk
	for position := 0; position < len(data); position += chunkSize {
		end := position + chunkSize
		if end > len(data) {
			end = len(data)
		}
		chunks = append(chunks, MemoryChunk{Data: data[position:end], Position: position})
	}
	return chunks, nil
}

// GenerateChunksAsync collects GenerateChunks into an array (the .NET
// `GenerateChunksAsync` convenience form). The error return exists for API
// parity (validation runs before any chunk is produced).
func GenerateChunksAsync(chunkSize int, data []byte) ([]MemoryChunk, error) {
	return GenerateChunks(chunkSize, data)
}

// GenerateChunksFromReader is the streaming chunker (the
// `GenerateChunksAsyncEnumerable` analogue): it reads from r and invokes fn
// for each full chunk (copied) plus a final partial chunk, in order. An
// empty reader produces no calls.
func GenerateChunksFromReader(chunkSize int, r io.Reader, fn func(MemoryChunk) error) error {
	if err := checkChunkSize(chunkSize); err != nil {
		return err
	}
	if r == nil {
		return formatErrorf("data must not be null.")
	}
	buf := make([]byte, chunkSize)
	offset := 0
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			if ferr := fn(MemoryChunk{Data: chunk, Position: offset}); ferr != nil {
				return ferr
			}
			offset += n
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
