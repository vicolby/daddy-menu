package retained_test

import "core:slice"
import "core:testing"
import abi "../../shell/abi"
import "../../shell/kit"
import "../../shell/retained"

// card is a card titled title with one line of text and a button: nodes 1, 2 and 3.
titled_card :: proc(title, line: string) -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = title},
		{key = 2, kind = .Text, parent = 0, text = line},
		{key = 3, kind = .Button, parent = 0, text = "Go", handler = 7},
	})
}

drawn_texts :: proc(f: ^Fixture) -> [dynamic]string {
	return glyph_texts(f.rec.last.list)
}

NEW :: retained.Mark{"clock", kit.NOT_KEPT_NEW}

// WIDE is wide enough for a mark's label at 10 a code point, which the 200 of the other tests is not.
WIDE :: f32(400)

// wide_setup is setup with a store wide enough to show a whole mark.
wide_setup :: proc(f: ^Fixture) {
	setup(f)
	retained.set_width(&f.store, WIDE)
}

@(test)
a_marked_widget_shows_its_mark_and_the_mark_clears_with_no_trace :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	put(t, &f, "weather", titled_card("Weather", "sunny"))
	testing.expect(t, paint(&f))
	before := drawn_texts(&f)
	defer delete(before)
	testing.expect(t, !slice.contains(before[:], kit.NOT_KEPT_NEW))

	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	testing.expect(t, retained.has_pending(&f.store))
	testing.expect(t, paint(&f))
	marked := drawn_texts(&f)
	defer delete(marked)
	testing.expect(t, slice.contains(marked[:], kit.NOT_KEPT_NEW))
	testing.expect(t, slice.contains(marked[:], "Clock"))
	testing.expect(t, slice.contains(marked[:], "12:00"))
	// Only the marked widget has one: the other card still has its own text alone.
	count := 0
	for text in marked {
		if text == kit.NOT_KEPT_NEW {
			count += 1
		}
	}
	testing.expect_value(t, count, 1)

	// The same marks change nothing, and no marks take the badge away.
	testing.expect(t, !retained.set_marks(&f.store, {NEW}))
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect(t, retained.set_marks(&f.store, {}))
	testing.expect(t, paint(&f))
	after := drawn_texts(&f)
	defer delete(after)
	testing.expect(t, !slice.contains(after[:], kit.NOT_KEPT_NEW))
	testing.expect(t, !retained.set_marks(&f.store, {}))
}

@(test)
a_widget_marked_before_its_tree_arrives_and_every_tree_after_it_carries_the_mark :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	testing.expect(t, paint(&f))
	first := drawn_texts(&f)
	defer delete(first)
	testing.expect(t, slice.contains(first[:], kit.NOT_KEPT_NEW))

	// A later render of the widget is marked too, and an identical one is still unchanged.
	put(t, &f, "clock", titled_card("Clock", "12:01"))
	// A frame paints only what changed, so ask for a whole one to see the badge.
	retained.repaint(&f.store)
	testing.expect(t, paint(&f))
	second := drawn_texts(&f)
	defer delete(second)
	testing.expect(t, slice.contains(second[:], kit.NOT_KEPT_NEW))
	testing.expect(t, slice.contains(second[:], "12:01"))
	put(t, &f, "clock", titled_card("Clock", "12:01"), .Unchanged)
}

@(test)
the_mark_names_whether_the_widget_is_new_or_edited :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	testing.expect(t, retained.set_marks(&f.store, {{"clock", kit.NOT_KEPT_EDITED}}))
	testing.expect(t, paint(&f))
	texts := drawn_texts(&f)
	defer delete(texts)
	testing.expect(t, slice.contains(texts[:], kit.NOT_KEPT_EDITED))
	testing.expect(t, !slice.contains(texts[:], kit.NOT_KEPT_NEW))
	testing.expect(t, kit.NOT_KEPT_NEW != kit.NOT_KEPT_EDITED)
}

@(test)
the_store_still_holds_the_cores_tree_and_every_node_keeps_its_key_and_handler :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	plain, _ := retained.summary(&f.store, "clock")
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	marked, _ := retained.summary(&f.store, "clock")
	testing.expect_value(t, marked.nodes, plain.nodes + 2)
	testing.expect(t, marked.root_hash != plain.root_hash)

	got, _ := retained.get(&f.store, "clock")
	want := titled_card("Clock", "12:00")
	defer delete(want)
	testing.expect_value(t, string(got), string(want))

	testing.expect(t, paint(&f))
	hit, found := retained.find(&f.store, "clock", 3)
	testing.expect(t, found)
	testing.expect(t, hit.rect.w > 0 && hit.rect.h > 0)
	// Clearing the mark brings back the very same tree the core sent.
	testing.expect(t, retained.set_marks(&f.store, {}))
	back, _ := retained.summary(&f.store, "clock")
	testing.expect_value(t, back.root_hash, plain.root_hash)
	testing.expect_value(t, back.nodes, plain.nodes)
}

@(test)
a_widget_still_loading_or_stopped_is_marked_like_any_other :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	retained.set_list(&f.store, {"clock"})
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	testing.expect(t, paint(&f))
	loading := drawn_texts(&f)
	defer delete(loading)
	testing.expect(t, slice.contains(loading[:], kit.NOT_KEPT_NEW))
	testing.expect(t, slice.contains(loading[:], "Loading…"))

	put(t, &f, "clock", titled_card("Clock", "12:00"))
	testing.expect(t, retained.set_host_state(&f.store, "clock", .Stopped_Responding))
	retained.repaint(&f.store)
	testing.expect(t, paint(&f))
	stopped := drawn_texts(&f)
	defer delete(stopped)
	testing.expect(t, slice.contains(stopped[:], kit.NOT_KEPT_NEW))
	testing.expect(t, slice.contains(stopped[:], kit.STOPPED_RESPONDING))
	sum, _ := retained.summary(&f.store, "clock")
	testing.expect_value(t, sum.host, kit.Host_State.Stopped_Responding)
}

@(test)
a_widget_removed_while_marked_leaves_nothing_behind_and_a_new_one_of_the_name_is_marked_only_if_asked :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	testing.expect(t, retained.remove(&f.store, "clock"))
	testing.expect(t, retained.set_marks(&f.store, {}))
	put(t, &f, "clock", titled_card("Clock", "12:00"))
	testing.expect(t, paint(&f))
	texts := drawn_texts(&f)
	defer delete(texts)
	testing.expect(t, !slice.contains(texts[:], kit.NOT_KEPT_NEW))
}

@(test)
a_mark_goes_on_the_root_of_a_tree_that_is_not_a_card :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", column("one", "two"))
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	testing.expect(t, paint(&f))
	texts := drawn_texts(&f)
	defer delete(texts)
	testing.expect_value(t, texts[0], kit.NOT_KEPT_NEW)
	testing.expect_value(t, texts[1], "one")
	tree, _ := retained.get(&f.store, "clock")
	decoded, err := abi.decode(tree)
	defer abi.destroy(decoded)
	testing.expect_value(t, err.kind, abi.Decode_Error_Kind.None)
}

@(test)
a_table_rooted_widget_shows_its_change_mark :: proc(t: ^testing.T) {
	f: Fixture
	wide_setup(&f)
	defer teardown(&f)
	put(t, &f, "clock", encode({
		{key = 2, kind = .Table, parent = -1},
		{key = 3, kind = .Table_Row, parent = 0},
		{key = 4, kind = .Text, parent = 1, text = "Team"},
	}))
	plain, _ := retained.summary(&f.store, "clock")
	testing.expect(t, retained.set_marks(&f.store, {NEW}))
	marked, _ := retained.summary(&f.store, "clock")
	// The mark is a column, a row, and a badge beside the table. A row inserted under the table does not decode.
	testing.expect_value(t, marked.nodes, plain.nodes + 3)
	testing.expect(t, marked.root_hash != plain.root_hash)
	testing.expect(t, paint(&f))
	texts := drawn_texts(&f)
	defer delete(texts)
	testing.expect(t, slice.contains(texts[:], kit.NOT_KEPT_NEW))
	testing.expect(t, slice.contains(texts[:], "Team"))
	badge := rect_of(t, &f, "clock", kit.MARK_KEY + 1)
	table := rect_of(t, &f, "clock", 2)
	testing.expect(t, badge.y + badge.h <= table.y)
	cell := rect_of(t, &f, "clock", 4)
	testing.expect(t, cell.w > 0 && cell.h > 0)
	testing.expect(t, cell.y >= table.y)
}

@(test)
leaf_roots_show_both_marks_without_losing_the_original_node :: proc(t: ^testing.T) {
	for kind in ([?]abi.Node_Kind{.Text, .Status, .Badge, .Button, .Progress}) {
		for label in ([?]string{kit.NOT_KEPT_NEW, kit.NOT_KEPT_EDITED}) {
			f: Fixture
			wide_setup(&f)
			defer teardown(&f)
			put(t, &f, "clock", encode({{key = 42, kind = kind, parent = -1, text = "hello", handler = 7, payload = {9}, value = 0.5}}))
			testing.expect(t, retained.set_marks(&f.store, {{"clock", label}}))
			testing.expect(t, paint(&f))
			texts := drawn_texts(&f)
			defer delete(texts)
			testing.expect(t, slice.contains(texts[:], label))
			hit, found := retained.find(&f.store, "clock", 42)
			testing.expect(t, found && hit.rect.w > 0 && hit.rect.h > 0)
			if kind != .Progress {
				testing.expect(t, slice.contains(texts[:], "hello"))
			}
			if kind == .Button {
				testing.expect(t, hit.handler == u32(7))
				testing.expect_value(t, len(hit.payload), 1)
				testing.expect_value(t, hit.payload[0], u8(9))
			}
			testing.expect(t, retained.set_marks(&f.store, {}))
			testing.expect(t, paint(&f))
			after := drawn_texts(&f)
			defer delete(after)
			testing.expect(t, !slice.contains(after[:], label))
		}
	}
}

@(test)
image_roots_show_marks_before_and_after_their_tree_arrives :: proc(t: ^testing.T) {
	source := encode({{
		key = 42, kind = .Image, parent = -1, text = "Acme logo", image = LOGO,
		width = 48, height = 24, fit = u32(abi.Image_Fit.Contain), mask = u32(abi.Image_Mask.None),
	}})
	defer delete(source)
	for label in ([?]string{kit.NOT_KEPT_NEW, kit.NOT_KEPT_EDITED}) {
		for mark_first in ([?]bool{false, true}) {
			f: Fixture
			wide_setup(&f)
			defer teardown(&f)
			mark := retained.Mark{"clock", label}
			if mark_first {
				testing.expect(t, retained.set_marks(&f.store, {mark}))
			}
			put(t, &f, "clock", slice.clone(source))
			if !mark_first {
				testing.expect(t, paint(&f))
			}
			testing.expect_value(t, retained.set_marks(&f.store, {mark}), !mark_first)
			testing.expect(t, paint(&f))
			texts := drawn_texts(&f)
			testing.expect_value(t, len(texts), 1)
			testing.expect(t, slice.contains(texts[:], label))
			delete(texts)
			image, found := image_op(t, &f)
			testing.expect(t, found)
			testing.expect_value(t, image.rect.w, f32(48))
			testing.expect_value(t, image.rect.h, f32(24))
			testing.expect_value(t, image.width, 24)
			testing.expect_value(t, image.height, 12)
			badge := rect_of(t, &f, "clock", kit.MARK_KEY + 1)
			testing.expect(t, badge.w > 0 && badge.h > 0)
			testing.expect(t, image.rect.y >= badge.y + badge.h)
			got, _ := retained.get(&f.store, "clock")
			testing.expect_value(t, string(got), string(source))
			testing.expect(t, retained.set_marks(&f.store, {}))
			testing.expect(t, paint(&f))
			texts = drawn_texts(&f)
			testing.expect_value(t, len(texts), 0)
			delete(texts)
			image, found = image_op(t, &f)
			testing.expect(t, found)
			testing.expect_value(t, image.rect.y, f32(0))
			testing.expect_value(t, image.rect.w, f32(48))
			testing.expect_value(t, image.rect.h, f32(24))
		}
	}
}
