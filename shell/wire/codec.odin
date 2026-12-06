// Code generated, do not edit.

package wire

import "core:encoding/endian"
import "core:io"
import "core:strings"
import "core:unicode/utf8"

// BYTE_ORDER is the wire byte order.
@(private)
BYTE_ORDER :: endian.Byte_Order.Little

// MAX_FRAME_BYTES is the largest legal frame length.
// It counts the kind and the payload.
// A longer length is a protocol error and is not allocated.
MAX_FRAME_BYTES :: u32(16777216)
KIND_HELLO :: u16(1)
KIND_VISIBILITY :: u16(2)
KIND_TURN_SUBMIT :: u16(3)
KIND_TURN_STATUS :: u16(4)
KIND_TURN_RESULT :: u16(5)
KIND_KEEP :: u16(6)
KIND_UNDO :: u16(7)
KIND_CHANGE_ACTION_RESULT :: u16(8)
KIND_WIDGET_TREE :: u16(9)
KIND_WIDGET_REMOVED :: u16(10)
KIND_WIDGET_LIST :: u16(11)
KIND_WIDGET_STOPPED :: u16(12)
KIND_INPUT :: u16(13)
KIND_TURN_STOP :: u16(14)
KIND_SESSION_CHANGES :: u16(15)
PROTOCOL_MAJOR :: u16(1)
PROTOCOL_MINOR :: u16(0)
ROLE_SHELL :: u8(1)
ROLE_CORE :: u8(2)
TURN_ACCEPTED :: u8(1)
TURN_WORKING :: u8(2)
TURN_REJECTED :: u8(3)
TURN_REFUSED :: u8(4)
OUTCOME_CHANGED :: u8(1)
OUTCOME_CHANGED_NOTHING :: u8(2)
OUTCOME_FAILED :: u8(3)
OUTCOME_STOPPED :: u8(4)
SURFACE_EXTENSION :: u8(1)
SURFACE_LAYOUT :: u8(2)
SURFACE_SDK :: u8(3)
SURFACE_INSTRUCTIONS :: u8(4)
SURFACE_RECIPES :: u8(5)
SURFACE_OTHER :: u8(6)
CHANGE_CREATED :: u8(1)
CHANGE_UPDATED :: u8(2)
CHANGE_REMOVED :: u8(3)
ACTION_KEEP :: u8(1)
ACTION_UNDO :: u8(2)
INPUT_PRESS :: u8(0)
INPUT_TEXT :: u8(1)
INPUT_CHOICE :: u8(2)

Change_Entry :: struct {
	surface: u8,
	name: string,
	title: string,
	kind: u8,
	before: string,
}
Widget_Entry :: struct {
	extension_id: string,
}
Hello :: struct {
	protocol_major: u16,
	protocol_minor: u16,
	role: u8,
}
Visibility :: struct {
	visible: bool,
}
Turn_Submit :: struct {
	text: string,
}
Turn_Status :: struct {
	state: u8,
	detail: string,
}
Turn_Result :: struct {
	outcome: u8,
	changes: []Change_Entry,
	can_keep: bool,
	can_undo: bool,
	detail: string,
}
Keep :: struct {
}
Undo :: struct {
}
Change_Action_Result :: struct {
	action: u8,
	ok: bool,
	open: bool,
	detail: string,
}
Widget_Tree :: struct {
	extension_id: string,
	tree: []byte,
}
Widget_Removed :: struct {
	extension_id: string,
}
Widget_List :: struct {
	widgets: []Widget_Entry,
}
Widget_Stopped :: struct {
	extension_id: string,
}
Input :: struct {
	extension_id: string,
	handler: u32,
	payload: []byte,
	action: u8,
	value: []byte,
}
Turn_Stop :: struct {
}
Session_Changes :: struct {
	changes: []Change_Entry,
}

// Message is one typed frame payload.
Message :: union {
	Hello,
	Visibility,
	Turn_Submit,
	Turn_Status,
	Turn_Result,
	Keep,
	Undo,
	Change_Action_Result,
	Widget_Tree,
	Widget_Removed,
	Widget_List,
	Widget_Stopped,
	Input,
	Turn_Stop,
	Session_Changes,
}

// destroy releases what read allocated for msg: its strings and lists.
destroy :: proc(msg: Message) {
	switch m in msg {
	case Hello:
	case Visibility:
	case Turn_Submit:
		destroy_turn_submit(m)
	case Turn_Status:
		destroy_turn_status(m)
	case Turn_Result:
		destroy_turn_result(m)
	case Keep:
	case Undo:
	case Change_Action_Result:
		destroy_change_action_result(m)
	case Widget_Tree:
		destroy_widget_tree(m)
	case Widget_Removed:
		destroy_widget_removed(m)
	case Widget_List:
		destroy_widget_list(m)
	case Widget_Stopped:
		destroy_widget_stopped(m)
	case Input:
		destroy_input(m)
	case Turn_Stop:
	case Session_Changes:
		destroy_session_changes(m)
	}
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
// The caller releases the message with destroy.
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
	case KIND_TURN_SUBMIT:
		msg, err = decode_turn_submit(payload)
	case KIND_TURN_STATUS:
		msg, err = decode_turn_status(payload)
	case KIND_TURN_RESULT:
		msg, err = decode_turn_result(payload)
	case KIND_KEEP:
		msg, err = decode_keep(payload)
	case KIND_UNDO:
		msg, err = decode_undo(payload)
	case KIND_CHANGE_ACTION_RESULT:
		msg, err = decode_change_action_result(payload)
	case KIND_WIDGET_TREE:
		msg, err = decode_widget_tree(payload)
	case KIND_WIDGET_REMOVED:
		msg, err = decode_widget_removed(payload)
	case KIND_WIDGET_LIST:
		msg, err = decode_widget_list(payload)
	case KIND_WIDGET_STOPPED:
		msg, err = decode_widget_stopped(payload)
	case KIND_INPUT:
		msg, err = decode_input(payload)
	case KIND_TURN_STOP:
		msg, err = decode_turn_stop(payload)
	case KIND_SESSION_CHANGES:
		msg, err = decode_session_changes(payload)
	case:
		err.kind = .Unknown_Kind
		err.unknown_kind = msg_kind
	}
	return
}

// write writes one typed message.
// Callers do not see frame lengths.
// A message whose frame would pass MAX_FRAME_BYTES is a protocol error.
write :: proc(w: io.Writer, msg: Message) -> (err: Error) {
	switch m in msg {
	case Hello:
		return write_hello(w, m)
	case Visibility:
		return write_visibility(w, m)
	case Turn_Submit:
		return write_turn_submit(w, m)
	case Turn_Status:
		return write_turn_status(w, m)
	case Turn_Result:
		return write_turn_result(w, m)
	case Keep:
		return write_keep(w, m)
	case Undo:
		return write_undo(w, m)
	case Change_Action_Result:
		return write_change_action_result(w, m)
	case Widget_Tree:
		return write_widget_tree(w, m)
	case Widget_Removed:
		return write_widget_removed(w, m)
	case Widget_List:
		return write_widget_list(w, m)
	case Widget_Stopped:
		return write_widget_stopped(w, m)
	case Input:
		return write_input(w, m)
	case Turn_Stop:
		return write_turn_stop(w, m)
	case Session_Changes:
		return write_session_changes(w, m)
	case:
		err.kind = .Protocol
		return
	}
}

@(private)
destroy_change_entry :: proc(r: Change_Entry) {
	delete(r.name)
	delete(r.title)
	delete(r.before)
}

@(private)
destroy_widget_entry :: proc(r: Widget_Entry) {
	delete(r.extension_id)
}

@(private)
decode_hello :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Hello
	off := 0
	ok: bool
	m.protocol_major, ok = read_u16(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.protocol_minor, ok = read_u16(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.role, ok = read_u8(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_hello :: proc(w: io.Writer, m: Hello) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u16(&payload, m.protocol_major)
	append_u16(&payload, m.protocol_minor)
	append_u8(&payload, m.role)
	return write_frame(w, KIND_HELLO, payload[:])
}

@(private)
decode_visibility :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Visibility
	off := 0
	ok: bool
	m.visible, ok = read_bool(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_visibility :: proc(w: io.Writer, m: Visibility) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_bool(&payload, m.visible)
	return write_frame(w, KIND_VISIBILITY, payload[:])
}

@(private)
destroy_turn_submit :: proc(m: Turn_Submit) {
	delete(m.text)
}

@(private)
decode_turn_submit :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Turn_Submit
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_turn_submit(m)
	}
	m.text, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_turn_submit :: proc(w: io.Writer, m: Turn_Submit) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_string(&payload, m.text)
	return write_frame(w, KIND_TURN_SUBMIT, payload[:])
}

@(private)
destroy_turn_status :: proc(m: Turn_Status) {
	delete(m.detail)
}

@(private)
decode_turn_status :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Turn_Status
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_turn_status(m)
	}
	m.state, ok = read_u8(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.detail, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_turn_status :: proc(w: io.Writer, m: Turn_Status) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u8(&payload, m.state)
	append_string(&payload, m.detail)
	return write_frame(w, KIND_TURN_STATUS, payload[:])
}

@(private)
destroy_turn_result :: proc(m: Turn_Result) {
	for rec in m.changes {
		destroy_change_entry(rec)
	}
	delete(m.changes)
	delete(m.detail)
}

@(private)
decode_turn_result :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Turn_Result
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_turn_result(m)
	}
	m.outcome, ok = read_u8(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	count_changes: int
	count_changes, ok = read_count(payload, &off)
	if !ok || count_changes > (len(payload) - off) / 14 {
		err.kind = .Protocol
		return
	}
	m.changes = make([]Change_Entry, count_changes)
	for i_changes in 0 ..< count_changes {
		m.changes[i_changes].surface, ok = read_u8(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].name, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].title, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].kind, ok = read_u8(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].before, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
	}
	m.can_keep, ok = read_bool(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.can_undo, ok = read_bool(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.detail, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_turn_result :: proc(w: io.Writer, m: Turn_Result) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u8(&payload, m.outcome)
	append_u32(&payload, u32(len(m.changes)))
	for rec in m.changes {
		append_u8(&payload, rec.surface)
		append_string(&payload, rec.name)
		append_string(&payload, rec.title)
		append_u8(&payload, rec.kind)
		append_string(&payload, rec.before)
	}
	append_bool(&payload, m.can_keep)
	append_bool(&payload, m.can_undo)
	append_string(&payload, m.detail)
	return write_frame(w, KIND_TURN_RESULT, payload[:])
}

@(private)
decode_keep :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Keep
	off := 0
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_keep :: proc(w: io.Writer, m: Keep) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	return write_frame(w, KIND_KEEP, payload[:])
}

@(private)
decode_undo :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Undo
	off := 0
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_undo :: proc(w: io.Writer, m: Undo) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	return write_frame(w, KIND_UNDO, payload[:])
}

@(private)
destroy_change_action_result :: proc(m: Change_Action_Result) {
	delete(m.detail)
}

@(private)
decode_change_action_result :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Change_Action_Result
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_change_action_result(m)
	}
	m.action, ok = read_u8(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.ok, ok = read_bool(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.open, ok = read_bool(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.detail, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_change_action_result :: proc(w: io.Writer, m: Change_Action_Result) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u8(&payload, m.action)
	append_bool(&payload, m.ok)
	append_bool(&payload, m.open)
	append_string(&payload, m.detail)
	return write_frame(w, KIND_CHANGE_ACTION_RESULT, payload[:])
}

@(private)
destroy_widget_tree :: proc(m: Widget_Tree) {
	delete(m.extension_id)
	delete(m.tree)
}

@(private)
decode_widget_tree :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Widget_Tree
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_widget_tree(m)
	}
	m.extension_id, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.tree, ok = read_bytes(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_widget_tree :: proc(w: io.Writer, m: Widget_Tree) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_string(&payload, m.extension_id)
	append_bytes(&payload, m.tree)
	return write_frame(w, KIND_WIDGET_TREE, payload[:])
}

@(private)
destroy_widget_removed :: proc(m: Widget_Removed) {
	delete(m.extension_id)
}

@(private)
decode_widget_removed :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Widget_Removed
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_widget_removed(m)
	}
	m.extension_id, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_widget_removed :: proc(w: io.Writer, m: Widget_Removed) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_string(&payload, m.extension_id)
	return write_frame(w, KIND_WIDGET_REMOVED, payload[:])
}

@(private)
destroy_widget_list :: proc(m: Widget_List) {
	for rec in m.widgets {
		destroy_widget_entry(rec)
	}
	delete(m.widgets)
}

@(private)
decode_widget_list :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Widget_List
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_widget_list(m)
	}
	count_widgets: int
	count_widgets, ok = read_count(payload, &off)
	if !ok || count_widgets > (len(payload) - off) / 4 {
		err.kind = .Protocol
		return
	}
	m.widgets = make([]Widget_Entry, count_widgets)
	for i_widgets in 0 ..< count_widgets {
		m.widgets[i_widgets].extension_id, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_widget_list :: proc(w: io.Writer, m: Widget_List) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u32(&payload, u32(len(m.widgets)))
	for rec in m.widgets {
		append_string(&payload, rec.extension_id)
	}
	return write_frame(w, KIND_WIDGET_LIST, payload[:])
}

@(private)
destroy_widget_stopped :: proc(m: Widget_Stopped) {
	delete(m.extension_id)
}

@(private)
decode_widget_stopped :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Widget_Stopped
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_widget_stopped(m)
	}
	m.extension_id, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_widget_stopped :: proc(w: io.Writer, m: Widget_Stopped) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_string(&payload, m.extension_id)
	return write_frame(w, KIND_WIDGET_STOPPED, payload[:])
}

@(private)
destroy_input :: proc(m: Input) {
	delete(m.extension_id)
	delete(m.payload)
	delete(m.value)
}

@(private)
decode_input :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Input
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_input(m)
	}
	m.extension_id, ok = read_string(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.handler, ok = read_u32(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.payload, ok = read_bytes(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.action, ok = read_u8(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	m.value, ok = read_bytes(payload, &off)
	if !ok {
		err.kind = .Protocol
		return
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_input :: proc(w: io.Writer, m: Input) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_string(&payload, m.extension_id)
	append_u32(&payload, m.handler)
	append_bytes(&payload, m.payload)
	append_u8(&payload, m.action)
	append_bytes(&payload, m.value)
	return write_frame(w, KIND_INPUT, payload[:])
}

@(private)
decode_turn_stop :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Turn_Stop
	off := 0
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_turn_stop :: proc(w: io.Writer, m: Turn_Stop) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	return write_frame(w, KIND_TURN_STOP, payload[:])
}

@(private)
destroy_session_changes :: proc(m: Session_Changes) {
	for rec in m.changes {
		destroy_change_entry(rec)
	}
	delete(m.changes)
}

@(private)
decode_session_changes :: proc(payload: []byte) -> (msg: Message, err: Error) {
	m: Session_Changes
	off := 0
	ok: bool
	defer if err.kind != .None {
		destroy_session_changes(m)
	}
	count_changes: int
	count_changes, ok = read_count(payload, &off)
	if !ok || count_changes > (len(payload) - off) / 14 {
		err.kind = .Protocol
		return
	}
	m.changes = make([]Change_Entry, count_changes)
	for i_changes in 0 ..< count_changes {
		m.changes[i_changes].surface, ok = read_u8(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].name, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].title, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].kind, ok = read_u8(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
		m.changes[i_changes].before, ok = read_string(payload, &off)
		if !ok {
			err.kind = .Protocol
			return
		}
	}
	if off != len(payload) {
		err.kind = .Protocol
		return
	}
	msg = m
	return
}

@(private)
write_session_changes :: proc(w: io.Writer, m: Session_Changes) -> (err: Error) {
	payload: [dynamic]byte
	defer delete(payload)
	append_u32(&payload, u32(len(m.changes)))
	for rec in m.changes {
		append_u8(&payload, rec.surface)
		append_string(&payload, rec.name)
		append_string(&payload, rec.title)
		append_u8(&payload, rec.kind)
		append_string(&payload, rec.before)
	}
	return write_frame(w, KIND_SESSION_CHANGES, payload[:])
}

@(private)
read_u8 :: proc(payload: []byte, off: ^int) -> (v: u8, ok: bool) {
	if off^ + 1 > len(payload) {
		return
	}
	v = payload[off^]
	off^ += 1
	ok = true
	return
}

@(private)
read_u16 :: proc(payload: []byte, off: ^int) -> (v: u16, ok: bool) {
	if off^ + 2 > len(payload) {
		return
	}
	v, _ = endian.get_u16(payload[off^:off^ + 2], BYTE_ORDER)
	off^ += 2
	ok = true
	return
}

@(private)
read_u32 :: proc(payload: []byte, off: ^int) -> (v: u32, ok: bool) {
	if off^ + 4 > len(payload) {
		return
	}
	v, _ = endian.get_u32(payload[off^:off^ + 4], BYTE_ORDER)
	off^ += 4
	ok = true
	return
}

@(private)
read_bool :: proc(payload: []byte, off: ^int) -> (v: bool, ok: bool) {
	b: u8
	b, ok = read_u8(payload, off)
	if !ok || b > 1 {
		ok = false
		return
	}
	v = b == 1
	return
}

// read_count reads a u32 count that every element of is at least one byte, so a count past the bytes left is malformed.
@(private)
read_count :: proc(payload: []byte, off: ^int) -> (n: int, ok: bool) {
	if off^ + 4 > len(payload) {
		return
	}
	v, _ := endian.get_u32(payload[off^:off^ + 4], BYTE_ORDER)
	off^ += 4
	if u64(v) > u64(len(payload) - off^) {
		return
	}
	n = int(v)
	ok = true
	return
}

@(private)
read_string :: proc(payload: []byte, off: ^int) -> (v: string, ok: bool) {
	n: int
	n, ok = read_count(payload, off)
	if !ok {
		return
	}
	raw := payload[off^:off^ + n]
	if !utf8.valid_string(string(raw)) {
		ok = false
		return
	}
	off^ += n
	v = strings.clone_from_bytes(raw)
	return
}

@(private)
read_bytes :: proc(payload: []byte, off: ^int) -> (v: []byte, ok: bool) {
	n: int
	n, ok = read_count(payload, off)
	if !ok {
		return
	}
	v = make([]byte, n)
	copy(v, payload[off^:off^ + n])
	off^ += n
	return
}

@(private)
append_u8 :: proc(buf: ^[dynamic]byte, v: u8) {
	append(buf, v)
}

@(private)
append_u16 :: proc(buf: ^[dynamic]byte, v: u16) {
	tmp: [2]byte
	endian.put_u16(tmp[:], BYTE_ORDER, v)
	append(buf, ..tmp[:])
}

@(private)
append_u32 :: proc(buf: ^[dynamic]byte, v: u32) {
	tmp: [4]byte
	endian.put_u32(tmp[:], BYTE_ORDER, v)
	append(buf, ..tmp[:])
}

@(private)
append_bool :: proc(buf: ^[dynamic]byte, v: bool) {
	append(buf, 1 if v else 0)
}

@(private)
append_string :: proc(buf: ^[dynamic]byte, v: string) {
	append_u32(buf, u32(len(v)))
	append(buf, ..transmute([]byte)v)
}

@(private)
append_bytes :: proc(buf: ^[dynamic]byte, v: []byte) {
	append_u32(buf, u32(len(v)))
	append(buf, ..v)
}

@(private)
write_frame :: proc(w: io.Writer, kind: u16, payload: []byte) -> (err: Error) {
	if u64(len(payload)) + 2 > u64(MAX_FRAME_BYTES) {
		err.kind = .Protocol
		return
	}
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
