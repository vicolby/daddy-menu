package abi

import "encoding/binary"

// This file is the only statement of the invoke encodings: the on_message input a view receives, and the action input
// and result a server module exchanges with the host. All integers are little-endian.
//
//	message = id:u32 status:u8 payload_len:u32 payload:[payload_len]u8
//	action  = name_len:u32 name:[name_len]u8 input:[rest]u8
//	result  = status:u8 payload:[rest]u8
//
// A message answers the invoke that returned its id. Its payload is the action's output for MessageOK and a UTF-8 error
// text for MessageError. A result is a server action's own answer, which the host turns into a message.

// MessageStatus says whether an invoke was answered with an output or with an error.
type MessageStatus uint8

// The message statuses. Zero is never a status.
const (
	MessageOK MessageStatus = iota + 1
	MessageError
)

const messageHeaderSize = 9

// Message is one decoded on_message input.
type Message struct {
	// ID is the value the invoke call returned.
	ID     uint32
	Status MessageStatus
	// Payload is the action's output, or the error text. When decoded it aliases the input.
	Payload []byte
}

// EncodeMessage returns m in the on_message input encoding.
func EncodeMessage(m Message) []byte {
	buf := make([]byte, 0, messageHeaderSize+len(m.Payload))
	buf = binary.LittleEndian.AppendUint32(buf, m.ID)
	buf = append(buf, byte(m.Status))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(m.Payload)))
	return append(buf, m.Payload...)
}

// DecodeMessage bounds-checks data and returns its message, or false for input that is short, has trailing bytes, or has
// an unknown status.
func DecodeMessage(data []byte) (Message, bool) {
	if len(data) < messageHeaderSize {
		return Message{}, false
	}
	m := Message{ID: binary.LittleEndian.Uint32(data[0:4]), Status: MessageStatus(data[4])}
	n := binary.LittleEndian.Uint32(data[5:9])
	if m.Status != MessageOK && m.Status != MessageError || uint64(n) != uint64(len(data)-messageHeaderSize) {
		return Message{}, false
	}
	m.Payload = data[messageHeaderSize:]
	return m, true
}

// EncodeAction returns the input of a server module's action export: the action name and its input.
func EncodeAction(name string, input []byte) []byte {
	buf := make([]byte, 0, 4+len(name)+len(input))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(name)))
	buf = append(buf, name...)
	return append(buf, input...)
}

// DecodeAction bounds-checks data and returns the action name and its input, or false for input that is short or whose
// name overruns it. The input aliases data.
func DecodeAction(data []byte) (name string, input []byte, ok bool) {
	if len(data) < 4 {
		return "", nil, false
	}
	n := binary.LittleEndian.Uint32(data[0:4])
	if uint64(n) > uint64(len(data)-4) {
		return "", nil, false
	}
	return string(data[4 : 4+n]), data[4+n:], true
}

// EncodeResult returns the output of a server module's action export.
func EncodeResult(status MessageStatus, payload []byte) []byte {
	return append([]byte{byte(status)}, payload...)
}

// DecodeResult returns a server action's status and payload, or false for an empty output or an unknown status.
// The payload aliases data.
func DecodeResult(data []byte) (MessageStatus, []byte, bool) {
	if len(data) < 1 {
		return 0, nil, false
	}
	status := MessageStatus(data[0])
	if status != MessageOK && status != MessageError {
		return 0, nil, false
	}
	return status, data[1:], true
}
