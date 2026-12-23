package abi

import "encoding/binary"

// This file is the only statement of the on_event input encoding.
//
//	event = kind:u8 handler:u32 payload_len:u32 payload:[payload_len]u8 value:value?
//	value = value_len:u32 value:[value_len]u8
//
// All integers are little-endian. Handler and payload are those of the node the event is for, as the view declared
// them, and are zero and empty for an event that has no node. A kind this version does not know is refused, so a later
// minor can add kinds only to widgets that ask for them.
// An input or change event ends with the value the user entered or chose, and no other kind has one. The bytes are UTF-8
// from the shell's field or from the options the select declared; the widget decides what they mean.

// EventKind is the type of one event.
type EventKind uint8

// The v1 event kinds. Zero is never a kind.
const (
	// EventShown asks the view to refresh as it is shown. It carries no handler or payload.
	// The host delivers it after the first render at launch, when the popover opens, after the first render of a
	// newly added widget or a fresh view instance replacing an error card during a registry sync, and after a
	// successful build swap of the widget's view or server module. Delivery for pinned windows remains planned.
	EventShown EventKind = iota + 1
	// EventPress says the user pressed a node that declared a handler. Handler and Payload are the node's.
	EventPress
	// EventInput says the user edited a field. Handler and Payload are the field's, and Value is its whole text now.
	EventInput
	// EventChange says the user chose a select option. Handler and Payload are the select's, and Value is the option.
	EventChange
)

const eventHeaderSize = 9

// Event is one decoded on_event input.
type Event struct {
	Kind    EventKind
	Handler uint32
	// Payload is the node's payload. When decoded it aliases the input.
	Payload []byte
	// Value is the text of an input event or the option of a change event, and is nil for every other kind.
	// When decoded it aliases the input.
	Value []byte
}

// hasValue reports the kinds that end with a value.
func (k EventKind) hasValue() bool { return k == EventInput || k == EventChange }

// EncodeEvent returns e in the on_event input encoding. Value is written only for kinds that carry one.
func EncodeEvent(e Event) []byte {
	buf := make([]byte, 0, eventHeaderSize+len(e.Payload)+4+len(e.Value))
	buf = append(buf, byte(e.Kind))
	buf = binary.LittleEndian.AppendUint32(buf, e.Handler)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(e.Payload)))
	buf = append(buf, e.Payload...)
	if e.Kind.hasValue() {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(e.Value)))
		buf = append(buf, e.Value...)
	}
	return buf
}

// DecodeEvent bounds-checks data and returns its event, or false for input that is short, has trailing bytes, or has
// an unknown kind.
func DecodeEvent(data []byte) (Event, bool) {
	if len(data) < eventHeaderSize {
		return Event{}, false
	}
	e := Event{Kind: EventKind(data[0]), Handler: binary.LittleEndian.Uint32(data[1:5])}
	if e.Kind < EventShown || e.Kind > EventChange {
		return Event{}, false
	}
	n := binary.LittleEndian.Uint32(data[5:9])
	rest := data[eventHeaderSize:]
	if uint64(n) > uint64(len(rest)) {
		return Event{}, false
	}
	e.Payload, rest = rest[:n], rest[n:]
	if !e.Kind.hasValue() {
		return e, len(rest) == 0
	}
	if len(rest) < 4 {
		return Event{}, false
	}
	m := binary.LittleEndian.Uint32(rest)
	rest = rest[4:]
	if uint64(m) != uint64(len(rest)) {
		return Event{}, false
	}
	e.Value = rest
	return e, true
}
