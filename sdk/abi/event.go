package abi

import "encoding/binary"

// This file is the only statement of the on_event input encoding.
//
//	event = kind:u8 handler:u32 payload_len:u32 payload:[payload_len]u8
//
// All integers are little-endian. Handler and payload are those of the node the user pressed, as the view declared
// them, and are zero and empty for an event that has no node. A kind this version does not know is refused, so a later
// minor can add kinds only to widgets that ask for them.

// EventKind is the type of one event.
type EventKind uint8

// The v1 event kinds. Zero is never a kind.
const (
	// EventShown says the widget is about to be seen: at launch after the first render, when the popover opens, and
	// after a new widget's first render. It carries no handler or payload.
	EventShown EventKind = iota + 1
	// EventPress says the user pressed a node that declared a handler. Handler and Payload are the node's.
	EventPress
)

const eventHeaderSize = 9

// Event is one decoded on_event input.
type Event struct {
	Kind    EventKind
	Handler uint32
	// Payload is the node's payload. When decoded it aliases the input.
	Payload []byte
}

// EncodeEvent returns e in the on_event input encoding.
func EncodeEvent(e Event) []byte {
	buf := make([]byte, 0, eventHeaderSize+len(e.Payload))
	buf = append(buf, byte(e.Kind))
	buf = binary.LittleEndian.AppendUint32(buf, e.Handler)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(e.Payload)))
	return append(buf, e.Payload...)
}

// DecodeEvent bounds-checks data and returns its event, or false for input that is short, has trailing bytes, or has
// an unknown kind.
func DecodeEvent(data []byte) (Event, bool) {
	if len(data) < eventHeaderSize {
		return Event{}, false
	}
	e := Event{Kind: EventKind(data[0]), Handler: binary.LittleEndian.Uint32(data[1:5])}
	n := binary.LittleEndian.Uint32(data[5:9])
	if e.Kind != EventShown && e.Kind != EventPress || uint64(n) != uint64(len(data)-eventHeaderSize) {
		return Event{}, false
	}
	e.Payload = data[eventHeaderSize:]
	return e, true
}
