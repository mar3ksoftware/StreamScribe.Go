// Error types and shared safety limits for the StreamScribe Go port.
// Mirrors ScribeSerializerOptions defaults and the .NET exception split
// (ScribeSerializationException / EndOfStreamException / FormatException).
package streamscribe

import "fmt"

// DefaultMaxArrayLength is the default cap for a single prefixed read
// (ScribeSerializerOptions.MaxArrayLength in .NET).
const DefaultMaxArrayLength = 1_000_000

// DefaultMaxDepth is the default maximum nested-model depth
// (ScribeSerializerOptions.MaxDepth in .NET).
const DefaultMaxDepth = 64

// ScribeError is the format/validation error of the library (the analogue of
// .NET's ScribeSerializationException and FormatException). Nearly every
// failure caused by a bad model definition or inconsistent input data is
// reported as a *ScribeError.
type ScribeError struct {
	Msg string
}

// Error returns the error message.
func (e *ScribeError) Error() string { return e.Msg }

// ScribeTruncatedInputError reports input that ended before a value was complete (the
// analogue of .NET's EndOfStreamException).
type ScribeTruncatedInputError struct {
	Msg string
}

// Error returns the error message.
func (e *ScribeTruncatedInputError) Error() string { return e.Msg }

// ContextNullError reports that a required stream context was not provided
// (ContextNullException in .NET; e.g. building an immutable stream with no
// context set on the builder).
type ContextNullError struct {
	Msg string
}

// Error returns the error message.
func (e *ContextNullError) Error() string { return e.Msg }

// PointerOverflowError reports a cursor move that would leave the stream
// bounds (PointerOverflowException in .NET).
type PointerOverflowError struct {
	Msg string
}

// Error returns the error message.
func (e *PointerOverflowError) Error() string { return e.Msg }

func formatErrorf(format string, args ...any) error {
	return &ScribeError{Msg: fmt.Sprintf(format, args...)}
}

func truncatedErrorf(format string, args ...any) error {
	return &ScribeTruncatedInputError{Msg: fmt.Sprintf(format, args...)}
}

// IsTruncated reports whether err is a *ScribeTruncatedInputError (input ended early).
func IsTruncated(err error) bool {
	_, ok := err.(*ScribeTruncatedInputError)
	return ok
}

// IsFormatError reports whether err is a *ScribeError.
func IsFormatError(err error) bool {
	_, ok := err.(*ScribeError)
	return ok
}
