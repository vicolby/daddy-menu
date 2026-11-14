package wire

import (
	"io"

	"github.com/vicolby/daddy-menu/core/codecgen"
)

var state = codecgen.Prepare(Schema())

// ErrClosed is the transport failure sentinel; see codecgen.ErrClosed.
var ErrClosed = codecgen.ErrClosed

// ErrProtocol is an oversized frame, a malformed frame, or an unknown kind.
var ErrProtocol = codecgen.ErrProtocol

// UnknownKindError is a protocol error that carries the frame kind.
type UnknownKindError = codecgen.UnknownKindError

// Read reads one typed message from r with the error semantics of codecgen.Read.
// Callers never see frame lengths.
func Read(r io.Reader) (any, error) {
	return codecgen.Read(r, state)
}

// Write writes one typed message to w.
// msg must be a schema value, not a pointer.
// Any other value, including nil, returns ErrProtocol.
// See codecgen.Write for frame size limits and transport errors.
func Write(w io.Writer, msg any) error {
	return codecgen.Write(w, state, msg)
}
