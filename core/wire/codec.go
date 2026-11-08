package wire

import (
	"encoding/binary"
	"io"

	"github.com/vicolby/daddy-menu/core/codecgen"
)

var state *codecgen.Prepared

func init() {
	s, err := Schema()
	if err != nil {
		panic(err)
	}
	p, err := codecgen.Prepare(s)
	if err != nil {
		panic(err)
	}
	state = p
}

// ErrClosed is a short read or write. The connection closed mid-frame.
var ErrClosed = codecgen.ErrClosed

// ErrProtocol is an oversized frame, a malformed frame, or an unknown kind.
var ErrProtocol = codecgen.ErrProtocol

// ProtocolReason distinguishes oversized and malformed frames.
type ProtocolReason = codecgen.ProtocolReason

const (
	ProtocolOversized = codecgen.ProtocolOversized
	ProtocolMalformed = codecgen.ProtocolMalformed
)

// ProtocolError is an oversized or malformed frame.
type ProtocolError = codecgen.ProtocolError

// UnknownKindError is a protocol error that carries the frame kind.
type UnknownKindError = codecgen.UnknownKindError

// Read reads one typed message from r.
// A clean close before the next frame returns io.EOF.
// A short read returns ErrClosed.
// An oversized or malformed frame returns *ProtocolError, which matches ErrProtocol.
// An unknown kind returns *UnknownKindError carrying the kind, which also matches ErrProtocol.
// Callers never see frame lengths.
func Read(r io.Reader) (any, error) {
	return codecgen.Read(r, state)
}

// Write writes one typed message to w.
// msg must be a schema value, not a pointer.
func Write(w io.Writer, msg any) error {
	return codecgen.Write(w, state, msg)
}

// Order is the schema byte order.
func Order() binary.ByteOrder {
	return state.Order()
}
