package wire_test

import "core:bytes"
import "core:encoding/endian"
import "core:mem"
import "core:testing"
import wire "../../shell/wire"

hello_golden :: #load("testdata/hello.bin")
truncated_golden :: #load("testdata/truncated.bin")
oversized_golden :: #load("testdata/oversized.bin")
unknown_kind_golden :: #load("testdata/unknown_kind.bin")
malformed_golden :: #load("testdata/malformed.bin")
bad_hello_golden :: #load("testdata/bad_hello.bin")
visibility_golden :: #load("testdata/visibility.bin")
bad_visibility_golden :: #load("testdata/bad_visibility.bin")

shell_hello :: proc() -> wire.Hello {
	return wire.Hello {
		protocol_major = wire.PROTOCOL_MAJOR,
		protocol_minor = wire.PROTOCOL_MINOR,
		role = wire.ROLE_SHELL,
	}
}

read_bytes :: proc(data: []byte) -> (msg: wire.Message, err: wire.Error) {
	r: bytes.Reader
	return wire.read(bytes.reader_init(&r, data))
}

write_bytes :: proc(msg: wire.Message) -> (data: []byte, err: wire.Error) {
	buf: bytes.Buffer
	defer bytes.buffer_destroy(&buf)
	err = wire.write(bytes.buffer_to_stream(&buf), msg)
	if err.kind != .None {
		return
	}
	src := bytes.buffer_to_bytes(&buf)
	data = make([]byte, len(src))
	copy(data, src)
	return
}

@(test)
schema_pins :: proc(t: ^testing.T) {
	testing.expect(t, wire.MAX_FRAME_BYTES == 16 * 1024 * 1024)
	testing.expect(t, wire.KIND_HELLO == 1)
	testing.expect(t, wire.KIND_VISIBILITY == 2)
	testing.expect(t, wire.ROLE_SHELL == 1)
	testing.expect(t, wire.ROLE_CORE == 2)
	testing.expect(t, wire.PROTOCOL_MAJOR == 1)
	testing.expect(t, wire.PROTOCOL_MINOR == 0)
}

@(test)
golden_hello :: proc(t: ^testing.T) {
	hello := shell_hello()
	msg: wire.Message = hello
	got, werr := write_bytes(msg)
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, hello_golden))

	decoded, err := read_bytes(hello_golden)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Hello)
	testing.expect(t, ok)
	testing.expect(t, value == hello)
}

@(test)
golden_visibility :: proc(t: ^testing.T) {
	msg: wire.Message = wire.Visibility {
		visible = true,
	}
	got, werr := write_bytes(msg)
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, visibility_golden))

	for visible in ([]bool{true, false}) {
		encoded, err := write_bytes(wire.Visibility{visible = visible})
		defer delete(encoded)
		testing.expect(t, err.kind == .None)
		decoded, rerr := read_bytes(encoded)
		testing.expect(t, rerr.kind == .None)
		value, ok := decoded.(wire.Visibility)
		testing.expect(t, ok)
		testing.expect(t, value.visible == visible)
	}
}

@(test)
visibility_rejects_a_non_boolean_byte :: proc(t: ^testing.T) {
	_, err := read_bytes(bad_visibility_golden)
	testing.expect(t, err.kind == .Protocol)
}

@(test)
round_trip :: proc(t: ^testing.T) {
	hello := wire.Hello {
		protocol_major = 9,
		protocol_minor = 8,
		role = wire.ROLE_CORE,
	}
	msg: wire.Message = hello
	got, werr := write_bytes(msg)
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	decoded, err := read_bytes(got)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Hello)
	testing.expect(t, ok)
	testing.expect(t, value == hello)
}

@(test)
truncated_frame :: proc(t: ^testing.T) {
	_, err := read_bytes(truncated_golden)
	testing.expect(t, err.kind == .Closed)
}

@(test)
oversized_length :: proc(t: ^testing.T) {
	_, err := read_bytes(oversized_golden)
	testing.expect(t, err.kind == .Protocol)

	max_plus_one := [4]byte{1, 0, 0, 1}
	testing.expect(t, bytes.equal(max_plus_one[:], oversized_golden))
	_, err = read_bytes(max_plus_one[:])
	testing.expect(t, err.kind == .Protocol)

	all_ones := [4]byte{0xff, 0xff, 0xff, 0xff}
	_, err = read_bytes(all_ones[:])
	testing.expect(t, err.kind == .Protocol)
}

@(test)
unknown_kind :: proc(t: ^testing.T) {
	_, err := read_bytes(unknown_kind_golden)
	testing.expect(t, err.kind == .Unknown_Kind)
	testing.expect(t, err.unknown_kind == 99)
}

@(test)
malformed_frame :: proc(t: ^testing.T) {
	_, err := read_bytes(malformed_golden)
	testing.expect(t, err.kind == .Protocol)

	short_length := [4]byte{1, 0, 0, 0}
	_, err = read_bytes(short_length[:])
	testing.expect(t, err.kind == .Protocol)
}

@(test)
bad_payload_size :: proc(t: ^testing.T) {
	_, err := read_bytes(bad_hello_golden)
	testing.expect(t, err.kind == .Protocol)
}

@(test)
zero_byte_close :: proc(t: ^testing.T) {
	_, err := read_bytes(nil)
	testing.expect(t, err.kind == .Closed)
}

@(test)
frame_boundary :: proc(t: ^testing.T) {
	max_length := [4]byte{0, 0, 0, 1}
	_, err := read_bytes(max_length[:])
	testing.expect(t, err.kind == .Closed)
}

@(test)
read_continues_after_consumed_frame :: proc(t: ^testing.T) {
	stream := make([]byte, len(malformed_golden) + len(hello_golden))
	defer delete(stream)
	copy(stream, malformed_golden)
	copy(stream[len(malformed_golden):], hello_golden)
	r: bytes.Reader
	s := bytes.reader_init(&r, stream)
	_, err := wire.read(s)
	testing.expect(t, err.kind == .Protocol)
	msg, err2 := wire.read(s)
	testing.expect(t, err2.kind == .None)
	value, ok := msg.(wire.Hello)
	testing.expect(t, ok && value == shell_hello())

	unknown := make([]byte, len(unknown_kind_golden) + len(hello_golden))
	defer delete(unknown)
	copy(unknown, unknown_kind_golden)
	copy(unknown[len(unknown_kind_golden):], hello_golden)
	s = bytes.reader_init(&r, unknown)
	_, err = wire.read(s)
	testing.expect(t, err.kind == .Unknown_Kind && err.unknown_kind == 99)
	msg, err2 = wire.read(s)
	testing.expect(t, err2.kind == .None)
	value, ok = msg.(wire.Hello)
	testing.expect(t, ok && value == shell_hello())
}

@(test)
back_to_back :: proc(t: ^testing.T) {
	core := wire.Hello {
		protocol_major = 4,
		protocol_minor = 5,
		role = wire.ROLE_CORE,
	}
	a, ea := write_bytes(shell_hello())
	b, eb := write_bytes(core)
	defer delete(a)
	defer delete(b)
	testing.expect(t, ea.kind == .None && eb.kind == .None)
	joined := make([]byte, len(a) + len(b))
	defer delete(joined)
	copy(joined, a)
	copy(joined[len(a):], b)
	r: bytes.Reader
	s := bytes.reader_init(&r, joined)
	first, err1 := wire.read(s)
	second, err2 := wire.read(s)
	_, err3 := wire.read(s)
	fa, a_ok := first.(wire.Hello)
	fb, b_ok := second.(wire.Hello)
	testing.expect(t, err1.kind == .None && a_ok && fa == shell_hello())
	testing.expect(t, err2.kind == .None && b_ok && fb == core)
	testing.expect(t, err3.kind == .Closed)

	partial := make([]byte, len(joined) + 3)
	defer delete(partial)
	copy(partial, joined)
	head: [3]byte
	copy(head[:], hello_golden)
	copy(partial[len(joined):], head[:])
	s = bytes.reader_init(&r, partial)
	_, err1 = wire.read(s)
	_, err2 = wire.read(s)
	_, err3 = wire.read(s)
	testing.expect(t, err1.kind == .None && err2.kind == .None)
	testing.expect(t, err3.kind == .Closed)
}

@(test)
nil_message :: proc(t: ^testing.T) {
	msg: wire.Message
	_, err := write_bytes(msg)
	testing.expect(t, err.kind == .Protocol)
}

// spec_turn_submit is composer text "hi": length 8, kind 3, text length 2, then the bytes.
spec_turn_submit := []byte{8, 0, 0, 0, 3, 0, 2, 0, 0, 0, 'h', 'i'}

// spec_turn_result is a changed outcome with one created extension "a" titled "A", both actions available, and no detail.
spec_turn_result := []byte{29, 0, 0, 0, 5, 0, 1, 1, 0, 0, 0, 1, 1, 0, 0, 0, 'a', 1, 0, 0, 0, 'A', 1, 0, 0, 0, 0, 1, 1, 0, 0, 0, 0}

@(test)
golden_turn_submit :: proc(t: ^testing.T) {
	got, werr := write_bytes(wire.Turn_Submit{text = "hi"})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec_turn_submit))

	decoded, err := read_bytes(spec_turn_submit)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Turn_Submit)
	testing.expect(t, ok)
	testing.expect(t, value.text == "hi")
}

@(test)
golden_turn_result :: proc(t: ^testing.T) {
	changes := []wire.Change_Entry{{surface = wire.SURFACE_EXTENSION, name = "a", title = "A", kind = wire.CHANGE_CREATED}}
	got, werr := write_bytes(wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec_turn_result))

	decoded, err := read_bytes(spec_turn_result)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Turn_Result)
	testing.expect(t, ok)
	testing.expect(t, value.outcome == wire.OUTCOME_CHANGED)
	testing.expect(t, len(value.changes) == 1)
	testing.expect(t, value.changes[0].name == "a")
	testing.expect(t, value.changes[0].title == "A")
	testing.expect(t, value.can_keep && value.can_undo)
	testing.expect(t, value.detail == "")
}

@(test)
keep_and_undo_carry_no_payload :: proc(t: ^testing.T) {
	keep, kerr := write_bytes(wire.Keep{})
	defer delete(keep)
	testing.expect(t, kerr.kind == .None)
	testing.expect(t, bytes.equal(keep, []byte{2, 0, 0, 0, 6, 0}))
	decoded, err := read_bytes(keep)
	testing.expect(t, err.kind == .None)
	_, ok := decoded.(wire.Keep)
	testing.expect(t, ok)

	_, perr := read_bytes([]byte{3, 0, 0, 0, 7, 0, 0})
	testing.expect(t, perr.kind == .Protocol)
}

@(test)
malformed_variable_length_payloads :: proc(t: ^testing.T) {
	cases := [][]byte {
		{6, 0, 0, 0, 3, 0, 3, 0, 0, 0, 'h', 'i'}, // string longer than the frame
		{5, 0, 0, 0, 3, 0, 1, 0, 0, 0, 0xff}, // string that is not utf-8
		{7, 0, 0, 0, 3, 0, 0, 0, 0, 0, 'x'}, // trailing bytes
		{12, 0, 0, 0, 5, 0, 1, 0xff, 0xff, 0xff, 0x7f, 1, 1, 0, 0, 0}, // list count past the frame
		{13, 0, 0, 0, 5, 0, 1, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0}, // non-boolean can keep
	}
	for c in cases {
		msg, err := read_bytes(c)
		testing.expect(t, err.kind == .Protocol)
		wire.destroy(msg)
	}
}

@(test)
list_count_is_bounded_before_allocation :: proc(t: ^testing.T) {
	remaining :: 64 * 1024
	data := make([]byte, 4 + 2 + 1 + 4 + remaining)
	defer delete(data)
	endian.put_u32(data[:4], .Little, u32(len(data) - 4))
	endian.put_u16(data[4:6], .Little, wire.KIND_TURN_RESULT)
	data[6] = wire.OUTCOME_CHANGED
	for count in ([]u32{remaining / 6 + 1, remaining, 0xffffffff}) {
		endian.put_u32(data[7:11], .Little, count)
		tracking: mem.Tracking_Allocator
		mem.tracking_allocator_init(&tracking, context.allocator)
		defer mem.tracking_allocator_destroy(&tracking)
		backing := context.allocator
		context.allocator = mem.tracking_allocator(&tracking)
		msg, err := read_bytes(data)
		wire.destroy(msg)
		context.allocator = backing
		testing.expect(t, err.kind == .Protocol)
		testing.expect(t, tracking.total_memory_allocated <= i64(4 * len(data)))
		testing.expect(t, tracking.current_memory_allocated == 0)
	}
}

@(test)
minimum_size_list_records_round_trip :: proc(t: ^testing.T) {
	for count in ([]int{0, 1, 2}) {
		changes := make([]wire.Change_Entry, count)
		defer delete(changes)
		encoded, werr := write_bytes(wire.Turn_Result{changes = changes})
		defer delete(encoded)
		testing.expect(t, werr.kind == .None)
		decoded, err := read_bytes(encoded)
		defer wire.destroy(decoded)
		testing.expect(t, err.kind == .None)
		value, ok := decoded.(wire.Turn_Result)
		testing.expect(t, ok)
		testing.expect(t, len(value.changes) == count)
		for change in value.changes {
			testing.expect(t, change.surface == 0 && change.kind == 0 && change.name == "")
		}
	}
}

// spec_widget_tree is the tree bytes 1, 2, 3 for extension "a": length 14, kind 9, id length 1 and "a", tree length 3 and the bytes.
spec_widget_tree := []byte{14, 0, 0, 0, 9, 0, 1, 0, 0, 0, 'a', 3, 0, 0, 0, 1, 2, 3}

// spec_widget_list is the extensions "a" and "bc": length 17, kind 11, two ids each with its length and bytes.
spec_widget_list := []byte{17, 0, 0, 0, 11, 0, 2, 0, 0, 0, 1, 0, 0, 0, 'a', 2, 0, 0, 0, 'b', 'c'}

@(test)
golden_widget_tree :: proc(t: ^testing.T) {
	got, werr := write_bytes(wire.Widget_Tree{extension_id = "a", tree = []byte{1, 2, 3}})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec_widget_tree))

	decoded, err := read_bytes(spec_widget_tree)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Widget_Tree)
	testing.expect(t, ok)
	testing.expect(t, value.extension_id == "a")
	testing.expect(t, bytes.equal(value.tree, []byte{1, 2, 3}))
}

@(test)
golden_widget_list :: proc(t: ^testing.T) {
	widgets := []wire.Widget_Entry{{extension_id = "a"}, {extension_id = "bc"}}
	got, werr := write_bytes(wire.Widget_List{widgets = widgets})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec_widget_list))

	decoded, err := read_bytes(spec_widget_list)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Widget_List)
	testing.expect(t, ok)
	testing.expect(t, len(value.widgets) == 2)
	testing.expect(t, value.widgets[0].extension_id == "a")
	testing.expect(t, value.widgets[1].extension_id == "bc")
}

@(test)
golden_widget_removed :: proc(t: ^testing.T) {
	spec := []byte{7, 0, 0, 0, 10, 0, 1, 0, 0, 0, 'a'}
	got, werr := write_bytes(wire.Widget_Removed{extension_id = "a"})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec))

	decoded, err := read_bytes(spec)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Widget_Removed)
	testing.expect(t, ok)
	testing.expect(t, value.extension_id == "a")
}

@(test)
golden_widget_stopped :: proc(t: ^testing.T) {
	spec := []byte{7, 0, 0, 0, 12, 0, 1, 0, 0, 0, 'a'}
	got, werr := write_bytes(wire.Widget_Stopped{extension_id = "a"})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec))

	decoded, err := read_bytes(spec)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Widget_Stopped)
	testing.expect(t, ok)
	testing.expect(t, value.extension_id == "a")
}

@(test)
golden_input :: proc(t: ^testing.T) {
	spec := []byte{22, 0, 0, 0, 13, 0, 1, 0, 0, 0, 'a', 4, 3, 2, 1, 2, 0, 0, 0, 9, 8, 0, 0, 0, 0, 0}
	got, werr := write_bytes(wire.Input{extension_id = "a", handler = 0x01020304, payload = []byte{9, 8}})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec))

	decoded, err := read_bytes(spec)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Input)
	testing.expect(t, ok)
	testing.expect(t, value.extension_id == "a")
	testing.expect(t, value.handler == 0x01020304)
	testing.expect(t, bytes.equal(value.payload, []byte{9, 8}))
	testing.expect(t, value.action == wire.INPUT_PRESS)
	testing.expect(t, len(value.value) == 0)
}

@(test)
golden_text_input :: proc(t: ^testing.T) {
	spec := []byte{23, 0, 0, 0, 13, 0, 1, 0, 0, 0, 'a', 1, 0, 0, 0, 1, 0, 0, 0, 7, 1, 2, 0, 0, 0, 'h', 'i'}
	got, werr := write_bytes(wire.Input{extension_id = "a", handler = 1, payload = []byte{7}, action = wire.INPUT_TEXT, value = []byte{'h', 'i'}})
	defer delete(got)
	testing.expect(t, werr.kind == .None)
	testing.expect(t, bytes.equal(got, spec))

	decoded, err := read_bytes(spec)
	defer wire.destroy(decoded)
	testing.expect(t, err.kind == .None)
	value, ok := decoded.(wire.Input)
	testing.expect(t, ok)
	testing.expect(t, value.action == wire.INPUT_TEXT)
	testing.expect(t, bytes.equal(value.value, []byte{'h', 'i'}))
}

@(test)
malformed_widget_payloads :: proc(t: ^testing.T) {
	cases := [][]byte {
		{14, 0, 0, 0, 9, 0, 1, 0, 0, 0, 'a', 4, 0, 0, 0, 1, 2, 3}, // tree longer than the frame
		{7, 0, 0, 0, 9, 0, 1, 0, 0, 0, 'a'}, // tree with no length
		{11, 0, 0, 0, 9, 0, 1, 0, 0, 0, 0xff, 0, 0, 0, 0}, // id that is not utf-8
		{12, 0, 0, 0, 9, 0, 1, 0, 0, 0, 'a', 0, 0, 0, 0, 9}, // trailing bytes
		{6, 0, 0, 0, 11, 0, 0xff, 0xff, 0xff, 0x7f}, // list count past the frame
		{9, 0, 0, 0, 13, 0, 1, 0, 0, 0, 'a', 4, 3}, // input handler cut short
	}
	for c in cases {
		msg, err := read_bytes(c)
		testing.expect(t, err.kind == .Protocol)
		wire.destroy(msg)
	}
}

@(test)
session_changes_wire_contract :: proc(t: ^testing.T) {
	want := []byte{21, 0, 0, 0, 15, 0, 1, 0, 0, 0, 1, 1, 0, 0, 0, 'a', 0, 0, 0, 0, 1, 0, 0, 0, 0}
	got, err := write_bytes(wire.Session_Changes{changes = {{surface = wire.SURFACE_EXTENSION, name = "a", kind = wire.CHANGE_CREATED}}})
	defer delete(got)
	testing.expect_value(t, err.kind, wire.Error_Kind.None)
	testing.expect(t, bytes.equal(got, want))
	msg, rerr := read_bytes(want)
	defer wire.destroy(msg)
	testing.expect_value(t, rerr.kind, wire.Error_Kind.None)
	value, ok := msg.(wire.Session_Changes)
	if testing.expect(t, ok && len(value.changes) == 1) {
		testing.expect_value(t, value.changes[0].name, "a")
		testing.expect_value(t, value.changes[0].kind, wire.CHANGE_CREATED)
	}
}
