package testdriver_test

import "core:encoding/hex"
import "core:strconv"
import "core:strings"
import "core:testing"
import "../../shell/popover"
import "../../shell/retained"
import "../../shell/session"
import "../../shell/testdriver"
import wire "../../shell/wire"
import "../treegen"

Rig :: struct {
	p: popover.Popover,
	d: testdriver.Driver,
	inbox: session.Inbox,
}

setup :: proc(r: ^Rig) {
	testdriver.init(&r.d, &r.p, &r.inbox)
	popover.init(&r.p, testdriver.window(&r.d), {data = r, send = proc(_: rawptr, _: wire.Message) -> bool {return true}})
}

teardown :: proc(r: ^Rig) {
	testdriver.destroy(&r.d)
	session.destroy(&r.inbox)
}

// say runs one command and paints the frame it asked for, as the driver's loop does.
say :: proc(r: ^Rig, command: string) -> testdriver.Reply {
	reply := testdriver.execute(&r.d, command, context.temp_allocator)
	testdriver.paint_wanted(&r.d)
	return reply
}

column :: proc(a: string) -> string {
	data := treegen.encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = a},
		{key = 3, kind = .Button, parent = 0, text = "Go", handler = 7},
	})
	defer delete(data)
	return string(hex.encode(data, context.temp_allocator))
}

// column_pair is two text leaves. Changing one leaf's text leaves the other outside that frame's damage.
column_pair :: proc(a, b: string) -> string {
	data := treegen.encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = a},
		{key = 3, kind = .Text, parent = 0, text = b},
	})
	defer delete(data)
	return string(hex.encode(data, context.temp_allocator))
}

@(test)
the_driver_still_opens_and_closes_the_popover :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	testing.expect_value(t, say(&r, "open-popover").head, "ok")
	testing.expect(t, popover.is_visible(&r.p))
	testing.expect_value(t, say(&r, "close-popover").head, "ok")
	testing.expect(t, !popover.is_visible(&r.p))
	testing.expect_value(t, say(&r, "dance").err, `unknown command "dance"`)
}

@(test)
a_tree_put_while_closed_is_stored_and_nothing_is_drawn :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", column("hi")}, context.temp_allocator)).head, "ok stored")
	summary := say(&r, "tree-summary")
	testing.expect_value(t, summary.head, "ok 1")
	testing.expect(t, strings.contains(summary.body[0], "nodes=3"))
	testing.expect(t, strings.contains(summary.body[0], "painted=false"))
	testing.expect_value(t, r.d.recording.frames, 0)
	testing.expect_value(t, r.d.store.counters.full_layouts, 0)
	testing.expect_value(t, say(&r, "draw-list").head, "ok 0")

	say(&r, "open-popover")
	testing.expect_value(t, r.d.recording.frames, 1)
	list := say(&r, "draw-list")
	testing.expect(t, len(list.body) > 0)
	testing.expect(t, strings.contains(strings.join(list.body, "\n", context.temp_allocator), `"hi"`))
}

@(test)
redraw_paints_a_node_an_incremental_frame_left_in_place :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	testing.expect_value(t, say(&r, "redraw").err, "the popover is not visible")

	say(&r, "open-popover")
	first := say(&r, strings.concatenate({"put-tree w ", column_pair("kept", "old")}, context.temp_allocator))
	testing.expect_value(t, first.head, "ok stored")
	second := say(&r, strings.concatenate({"put-tree w ", column_pair("kept", "new")}, context.temp_allocator))
	testing.expect_value(t, second.head, "ok stored")
	partial := strings.join(say(&r, "draw-list").body, "\n", context.temp_allocator)
	testing.expect(t, strings.contains(partial, `"new"`), partial)
	testing.expect(t, !strings.contains(partial, `"kept"`), partial)

	testing.expect_value(t, say(&r, "redraw").head, "ok")
	full := strings.join(say(&r, "draw-list").body, "\n", context.temp_allocator)
	testing.expect(t, strings.contains(full, `"kept"`), full)
	testing.expect(t, strings.contains(full, `"new"`), full)
}

@(test)
a_tree_put_while_open_is_drawn_and_the_same_tree_again_is_not :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	// Opening paints the composer, which is a frame of its own.
	say(&r, "open-popover")
	testing.expect_value(t, r.d.recording.frames, 1)
	tree := column("hi")
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", tree}, context.temp_allocator)).head, "ok stored")
	testing.expect_value(t, r.d.recording.frames, 2)
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", tree}, context.temp_allocator)).head, "ok unchanged")
	testing.expect_value(t, r.d.recording.frames, 2)
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", column("ho")}, context.temp_allocator)).head, "ok stored")
	testing.expect_value(t, r.d.recording.frames, 3)
	testing.expect_value(t, r.d.store.counters.subtree_layouts, 1)
}

@(test)
a_tree_that_does_not_decode_is_an_error_and_keeps_the_old_one :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	say(&r, strings.concatenate({"put-tree w ", column("hi")}, context.temp_allocator))
	testing.expect(t, strings.has_prefix(say(&r, "put-tree w 0102").err, "tree rejected"))
	testing.expect_value(t, say(&r, "put-tree w zz").err, "tree is not hex")
	testing.expect_value(t, say(&r, "put-tree w").err, "usage: put-tree <widget> <hex>")
	_, ok := retained.get(&r.d.store, "w")
	testing.expect(t, ok)
	bytes := say(&r, "tree-bytes w")
	testing.expect_value(t, bytes.body[0], column("hi"))
	testing.expect(t, say(&r, "tree-bytes nope").err != "")
}

@(test)
a_click_reaches_the_node_with_its_handler :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	say(&r, strings.concatenate({"put-tree w ", column("hi")}, context.temp_allocator))
	testing.expect_value(t, say(&r, "click w 3").err, "the popover is not visible")
	say(&r, "open-popover")
	testing.expect_value(t, say(&r, "click w 3").head, "ok")
	testing.expect_value(t, say(&r, "click w 2").err, `node 2 of widget "w" does not take input`)
	testing.expect(t, strings.has_prefix(say(&r, "click w 99").err, "no painted node"))
	testing.expect_value(t, say(&r, "type hello world").head, "ok")
	events := say(&r, "events")
	testing.expect_value(t, events.head, "ok 2")
	testing.expect_value(t, events.body[0], "click widget=w key=3 handler=7 payload=")
	testing.expect_value(t, events.body[1], `type text="hello world"`)
}

@(test)
counters_report_the_store_and_the_painter :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	say(&r, "open-popover")
	say(&r, strings.concatenate({"put-tree w ", column("hi")}, context.temp_allocator))
	got := say(&r, "counters")
	testing.expect_value(t, got.head, "ok 14")
	joined := strings.join(got.body, "\n", context.temp_allocator)
	testing.expect(t, strings.contains(joined, "puts 1\n"))
	testing.expect(t, strings.contains(joined, "full_layouts 1\n"))
	testing.expect(t, strings.contains(joined, "painted_frames 2\n"))
	testing.expect(t, strings.contains(joined, "glyphs_rasterized "))
}

@(test)
reopening_the_popover_rasterizes_no_glyph_again :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	say(&r, strings.concatenate({"put-tree w ", column("hi there")}, context.temp_allocator))
	say(&r, "open-popover")
	first := counter(&r, "glyphs_rasterized")
	testing.expect(t, first > 0, "the first open rasterized no glyph")
	for _ in 0 ..< 3 {
		say(&r, "close-popover")
		say(&r, "open-popover")
	}
	testing.expect_value(t, counter(&r, "painted_frames"), 4)
	testing.expect_value(t, counter(&r, "glyphs_rasterized"), first)
	testing.expect(t, counter(&r, "glyph_hits") > 0)
	testing.expect(t, counter(&r, "atlas_bytes") > 0)
}

// counter is the value of one line of the counters reply.
counter :: proc(r: ^Rig, name: string) -> int {
	got := say(r, "counters")
	prefix := strings.concatenate({name, " "}, context.temp_allocator)
	for line in got.body {
		if strings.has_prefix(line, prefix) {
			value, _ := strconv.parse_int(line[len(prefix):])
			return value
		}
	}
	return -1
}

// deliver_list and deliver_tree are what the supervisor does: a widget message the codec allocated arrives from the core.
deliver_list :: proc(r: ^Rig, ids: ..string) {
	widgets := make([]wire.Widget_Entry, len(ids))
	for id, i in ids {
		widgets[i] = {strings.clone(id)}
	}
	session.push(&r.inbox, wire.Widget_List{widgets = widgets})
}

deliver_tree :: proc(r: ^Rig, id: string, tree: []byte) {
	session.push(&r.inbox, wire.Widget_Tree{extension_id = strings.clone(id), tree = transmute([]byte)strings.clone(string(tree))})
}

@(test)
core_messages_reach_the_store_before_the_next_command_runs :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	tree := treegen.encode({{key = 1, kind = .Card, parent = -1, text = "Starter"}})
	defer delete(tree)
	deliver_list(&r, "starter")
	deliver_tree(&r, "starter", tree)

	say(&r, "open-popover")
	summary := say(&r, "tree-summary")
	testing.expect_value(t, summary.head, "ok 1")
	testing.expect(t, strings.contains(summary.body[0], "widget=starter "))
	testing.expect(t, strings.contains(summary.body[0], "host=nil"))
	testing.expect(t, strings.contains(say(&r, "draw-list").body[len(say(&r, "draw-list").body) - 1], "Starter"))
	testing.expect(t, strings.contains(strings.join(say(&r, "counters").body, "\n", context.temp_allocator), "core_messages 2"))
}

@(test)
a_listed_widget_without_a_tree_is_loading_until_its_tree_arrives :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	deliver_list(&r, "a")
	say(&r, "open-popover")
	testing.expect(t, strings.contains(say(&r, "tree-summary").body[0], "host=Loading"))
	testing.expect(t, strings.contains(strings.join(say(&r, "draw-list").body, "\n", context.temp_allocator), "Loading"))

	tree := treegen.encode({{key = 1, kind = .Card, parent = -1, text = "Real"}})
	defer delete(tree)
	deliver_tree(&r, "a", tree)
	testing.expect(t, strings.contains(say(&r, "tree-summary").body[0], "host=nil"))
}

@(test)
host_states_and_removal_are_driven_by_commands :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	tree := treegen.encode({{key = 1, kind = .Card, parent = -1, text = "Real"}})
	defer delete(tree)
	deliver_list(&r, "a")
	deliver_tree(&r, "a", tree)
	say(&r, "open-popover")

	testing.expect_value(t, say(&r, "host-state a stopped").head, "ok")
	testing.expect(t, strings.contains(say(&r, "tree-summary").body[0], "host=Stopped_Responding"))
	testing.expect(t, strings.contains(strings.join(say(&r, "draw-list").body, "\n", context.temp_allocator), "Stopped responding"))
	testing.expect_value(t, say(&r, "host-state a nonsense").err, "usage: host-state <widget> <loading|stopped>")
	testing.expect_value(t, say(&r, "host-state missing stopped").err, `no widget "missing"`)

	testing.expect_value(t, say(&r, "remove a").head, "ok")
	testing.expect_value(t, say(&r, "tree-summary").head, "ok 0")
	testing.expect_value(t, say(&r, "remove a").err, `no widget "a"`)
}
