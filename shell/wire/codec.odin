// Code generated, do not edit.

package wire

import "core:encoding/endian"
import "core:io"

// BYTE_ORDER is the wire byte order.
@(private)
BYTE_ORDER :: endian.Byte_Order.Little

// MAX_FRAME_BYTES is the largest legal frame length.
// It counts the kind and the payload.
// A longer length is a protocol error and is not allocated.
MAX_FRAME_BYTES :: u32(16777216)
KIND_HELLO :: u16(1)
KIND_VISIBILITY :: u16(2)
PROTOCOL_MAJOR :: u16(1)
PROTOCOL_MINOR :: u16(0)
ROLE_SHELL :: u8(1)
ROLE_CORE :: u8(2)

Hello :: struct {
	protocol_major: u16,
	protocol_minor: u16,
	role: u8,
}
Visibility :: struct {
	visible: bool,
}

// Message is one typed frame payload.
Message :: union {
	Hello,
	Visibility,
}

// Error_Kind is the outcome of reading or writing one frame.
// .Closed means a short read or write: the connection closed.
// .Protocol means the frame is oversized or malformed.
// .Unknown_Kind is a protocol error that carries the kind.
Error_Kind :: enum {
	None,
	Closed,
	Protocol,
	Unknown_Kind,
}

// Error is the result of reading or writing one frame.
// On .Unknown_Kind, unknown_kind is the kind from the frame.
Error :: struct {
	kind: Error_Kind,
	unknown_kind: u16,
}

// read reads one typed message.
// Callers do not see frame lengths.
read :: proc(r: io.Reader) -> (msg: Message, err: Error) {
	hdr: [4]byte
	err.kind = read_exact(r, hdr[:])
	if err.kind != .None {
		return
	}
	frame_len, _ := endian.get_u32(hdr[:], BYTE_ORDER)
	if frame_len < 2 {
		err.kind = .Protocol
		return
	}
	if frame_len > MAX_FRAME_BYTES {
		err.kind = .Protocol
		return
	}
	body := make([]byte, int(frame_len))
	defer delete(body)
	err.kind = read_exact(r, body)
	if err.kind != .None {
		return
	}
	msg_kind, _ := endian.get_u16(body[:2], BYTE_ORDER)
	payload := body[2:]
	switch msg_kind {
	case KIND_HELLO:
		msg, err = decode_hello(payload)
	case KIND_VISIBILITY:
		msg, err = decode_visibility(payload)
	case:
		err.kind = .Unknown_Kind
		err.unknown_kind = msg_kind
	}
	return
}

// write writes one typed message.
// Callers do not see frame lengths.
write :: proc(w: io.Writer, msg: Message) -> (err: Error) {
	switch m in msg {
	case Hello:
		return write_hello(w, m)
	case Visibility:
		return write_visibility(w, m)
	case:
		err.kind = .Protocol
		return
	}
}

@(private)
decode_hello :: proc(payload: []byte) -> (msg: Message, err: Error) {
	if len(payload) != 5 {
		err.kind = .Protocol
		return
	}
	protocol_major, _ := endian.get_u16(payload[0:2], BYTE_ORDER)
	protocol_minor, _ := endian.get_u16(payload[2:4], BYTE_ORDER)
	role := payload[4]
	msg = Hello{
		protocol_major = protocol_major,
		protocol_minor = protocol_minor,
		role = role,
	}
	return
}

@(private)
write_hello :: proc(w: io.Writer, m: Hello) -> (err: Error) {
	payload: [5]byte
	endian.put_u16(payload[0:2], BYTE_ORDER, m.protocol_major)
	endian.put_u16(payload[2:4], BYTE_ORDER, m.protocol_minor)
	payload[4] = m.role
	return write_frame(w, KIND_HELLO, payload[:])
}

@(private)
decode_visibility :: proc(payload: []byte) -> (msg: Message, err: Error) {
	if len(payload) != 1 {
		err.kind = .Protocol
		return
	}
	if payload[0] > 1 {
		err.kind = .Protocol
		return
	}
	visible := payload[0] == 1
	msg = Visibility{
		visible = visible,
	}
	return
}

@(private)
write_visibility :: proc(w: io.Writer, m: Visibility) -> (err: Error) {
	payload: [1]byte
	payload[0] = 1 if m.visible else 0
	return write_frame(w, KIND_VISIBILITY, payload[:])
}

@(private)
write_frame :: proc(w: io.Writer, kind: u16, payload: []byte) -> (err: Error) {
	frame := make([]byte, 4 + len(payload) + 2)
	defer delete(frame)
	endian.put_u32(frame[0:4], BYTE_ORDER, u32(len(payload) + 2))
	endian.put_u16(frame[4:6], BYTE_ORDER, kind)
	copy(frame[6:], payload)
	err.kind = write_exact(w, frame)
	return
}

@(private)
read_exact :: proc(r: io.Reader, buf: []byte) -> Error_Kind {
	_, io_err := io.read_full(r, buf)
	if io_err == nil {
		return .None
	}
	return .Closed
}

@(private)
write_exact :: proc(w: io.Writer, buf: []byte) -> Error_Kind {
	_, io_err := io.write_full(w, buf)
	if io_err == nil {
		return .None
	}
	return .Closed
}
