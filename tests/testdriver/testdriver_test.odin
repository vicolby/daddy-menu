package testdriver_test

import "core:encoding/hex"
import "core:strconv"
import "core:strings"
import "core:testing"
import "../../shell/popover"
import "../../shell/retained"
import "../../shell/testdriver"
import wire "../../shell/wire"
import "../treegen"

Rig :: struct {
	p: popover.Popover,
	d: testdriver.Driver,
}

setup :: proc(r: ^Rig) {
	testdriver.init(&r.d, &r.p)
	popover.init(&r.p, testdriver.window(&r.d), {data = r, send = proc(_: rawptr, _: wire.Message) {}})
}

teardown :: proc(r: ^Rig) {
	testdriver.destroy(&r.d)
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
a_tree_put_while_open_is_drawn_and_the_same_tree_again_is_not :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)

	say(&r, "open-popover")
	tree := column("hi")
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", tree}, context.temp_allocator)).head, "ok stored")
	testing.expect_value(t, r.d.recording.frames, 1)
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", tree}, context.temp_allocator)).head, "ok unchanged")
	testing.expect_value(t, r.d.recording.frames, 1)
	testing.expect_value(t, say(&r, strings.concatenate({"put-tree w ", column("ho")}, context.temp_allocator)).head, "ok stored")
	testing.expect_value(t, r.d.recording.frames, 2)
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
	testing.expect_value(t, got.head, "ok 13")
	joined := strings.join(got.body, "\n", context.temp_allocator)
	testing.expect(t, strings.contains(joined, "puts 1\n"))
	testing.expect(t, strings.contains(joined, "full_layouts 1\n"))
	testing.expect(t, strings.contains(joined, "painted_frames 1\n"))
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
