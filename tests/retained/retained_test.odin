package retained_test

import "core:bytes"
import "core:slice"
import "core:strings"
import "core:testing"
import abi "../../shell/abi"
import "../../shell/draw"
import "../../shell/images"
import "../../shell/kit"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/session"
import "../../shell/tokens"
import "../../shell/wire"
import "../treegen"

// ERROR_CARD_FRAME is the widget_tree the core sends when a build fails.
ERROR_CARD_FRAME :: #load("../metal/testdata/kit-host-error.frame")

// Every code point is 10 wide and every line 10 tall.
WIDTH :: f32(200)

// Widgets are laid out in a column inset from both window edges.
INSET :: tokens.POPOVER_INSET
COLUMN :: WIDTH - 2 * INSET

fixed := layout.Fixed_Measurer {
	advance = 10,
	metrics = {ascent = 8, descent = 2},
}

Spec :: treegen.Spec

encode :: treegen.encode

// column is a column of two texts and a button: nodes 1 and 2 are texts a and b, node 3 is the button.
column :: proc(a, b: string) -> []byte {
	return encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = a},
		{key = 3, kind = .Text, parent = 0, text = b},
		{key = 4, kind = .Button, parent = 0, text = "Go", handler = 7},
	})
}

Fixture :: struct {
	store: retained.Store,
	rec:   draw.Recording_Painter,
	// pictures decodes the images of the widgets the store holds.
	pictures: images.Cache,
}

setup :: proc(f: ^Fixture, visible := true) {
	retained.init(&f.store, layout.fixed_measurer(&fixed), WIDTH)
	images.init(&f.pictures, images.imageio_decoder())
	retained.set_images(&f.store, &f.pictures)
	retained.set_visible(&f.store, visible)
}

teardown :: proc(f: ^Fixture) {
	retained.destroy(&f.store)
	images.destroy(&f.pictures)
	draw.destroy_recording(&f.rec)
}

// paint paints a frame into the recording painter and reports whether there was one.
paint :: proc(f: ^Fixture) -> bool {
	return retained.paint(&f.store, draw.recording_painter(&f.rec))
}

put :: proc(t: ^testing.T, f: ^Fixture, widget: string, data: []byte, want := retained.Put_Result.Stored, loc := #caller_location) {
	defer delete(data)
	result, _ := retained.put(&f.store, widget, data)
	testing.expect_value(t, result, want, loc)
}

rect_of :: proc(t: ^testing.T, f: ^Fixture, widget: string, key: u64, loc := #caller_location) -> layout.Rect {
	hit, ok := retained.find(&f.store, widget, key)
	testing.expect(t, ok, "node not found", loc = loc)
	return hit.rect
}

glyph_texts :: proc(list: draw.Draw_List) -> (out: [dynamic]string) {
	for op in list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			append(&out, run.text)
		}
	}
	return
}

@(test)
the_store_retains_the_last_tree_per_widget :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f, false)
	defer teardown(&f)

	first, second := column("one", "two"), column("one", "three")
	defer delete(first)
	defer delete(second)
	_, ok := retained.get(&f.store, "a")
	testing.expect(t, !ok)
	retained.put(&f.store, "a", first)
	retained.put(&f.store, "b", second)
	retained.put(&f.store, "a", second)
	got, found := retained.get(&f.store, "a")
	testing.expect(t, found)
	testing.expect_value(t, string(got), string(second))
	got, found = retained.get(&f.store, "b")
	testing.expect_value(t, string(got), string(second))

	sum, _ := retained.summary(&f.store, "a")
	testing.expect_value(t, sum.nodes, 4)
	testing.expect(t, sum.pending && !sum.painted)
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 2)
	testing.expect_value(t, ids[0], "a")
	testing.expect_value(t, ids[1], "b")
}

@(test)
an_identical_tree_changes_nothing_and_paints_nothing :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	put(t, &f, "a", column("one", "two"), .Unchanged)
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect(t, !paint(&f))
	testing.expect_value(t, f.rec.frames, 1)
	testing.expect_value(t, f.store.counters.unchanged, 1)
	testing.expect_value(t, len(retained.dirty_region(&f.store)), 0)
}

@(test)
a_tree_that_does_not_decode_is_rejected_and_the_old_one_stays :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	result, err := retained.put(&f.store, "a", []byte{1, 2, 3})
	testing.expect_value(t, result, retained.Put_Result.Rejected)
	testing.expect_value(t, err.kind, abi.Decode_Error_Kind.Truncated)
	testing.expect_value(t, f.store.counters.rejected, 1)
	got, _ := retained.get(&f.store, "a")
	want := column("one", "two")
	defer delete(want)
	testing.expect_value(t, string(got), string(want))
	result, _ = retained.put(&f.store, "new", []byte{})
	testing.expect_value(t, result, retained.Put_Result.Rejected)
	_, found := retained.get(&f.store, "new")
	testing.expect(t, !found)
}

@(test)
trees_received_while_hidden_produce_no_draw_list_until_visible :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f, false)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	put(t, &f, "a", column("one", "three"))
	put(t, &f, "b", column("x", "y"))
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect(t, !paint(&f))
	testing.expect_value(t, len(retained.dirty_region(&f.store)), 0)
	testing.expect_value(t, f.rec.frames, 0)
	// Nothing was laid out or drawn, only stored.
	testing.expect_value(t, f.store.counters.nodes_laid_out, 0)
	testing.expect_value(t, f.store.counters.frames, 0)

	retained.set_visible(&f.store, true)
	testing.expect(t, retained.has_pending(&f.store))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.rec.frames, 1)
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 6)
	// The first frame lays out only what was last received.
	testing.expect_value(t, f.store.counters.nodes_laid_out, 8)
}

@(test)
the_first_frame_paints_every_widget_in_column_order :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "b", column("bee", "bye"))
	put(t, &f, "a", column("ay", "aye"))
	testing.expect(t, paint(&f))
	list := f.rec.last.list
	// Each widget is a column of two 10-tall texts and a button 18 tall, with 8 between; widgets are 8 apart.
	height := f32(10 + 8 + 10 + 8 + 18)
	testing.expect_value(t, len(list.damage), 2)
	testing.expect_value(t, list.damage[0], layout.Rect{INSET, 0, COLUMN, height})
	testing.expect_value(t, list.damage[1], layout.Rect{INSET, height + 8, COLUMN, height})
	testing.expect_value(t, rect_of(t, &f, "a", 1), layout.Rect{INSET, 0, COLUMN, height})
	testing.expect_value(t, rect_of(t, &f, "b", 1), layout.Rect{INSET, height + 8, COLUMN, height})
	texts := glyph_texts(list)
	defer delete(texts)
	testing.expect_value(t, texts[0], "ay")
	testing.expect_value(t, texts[3], "bee")
}

@(test)
a_new_tree_with_one_changed_leaf_damages_only_that_leaf :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	put(t, &f, "b", column("x", "y"))
	testing.expect(t, paint(&f))
	before := f.store.counters
	leaf := rect_of(t, &f, "a", 3)

	put(t, &f, "a", column("one", "tre"))
	region := retained.dirty_region(&f.store)
	testing.expect_value(t, len(region), 1)
	testing.expect_value(t, region[0], leaf)
	testing.expect(t, paint(&f))

	list := f.rec.last.list
	testing.expect_value(t, len(list.damage), 1)
	testing.expect_value(t, list.damage[0], leaf)
	// The leaf is the only node whose ops are drawn: no widget b, no sibling text, no button.
	testing.expect_value(t, len(list.ops), 1)
	run, ok := list.ops[0].(draw.Glyph_Run)
	testing.expect(t, ok)
	testing.expect_value(t, run.text, "tre")

	// Only the leaf was laid out, and not through the whole tree.
	after := f.store.counters
	testing.expect_value(t, after.full_layouts, before.full_layouts)
	testing.expect_value(t, after.subtree_layouts - before.subtree_layouts, 1)
	testing.expect_value(t, after.nodes_laid_out - before.nodes_laid_out, 1)
	testing.expect_value(t, rect_of(t, &f, "a", 3), leaf)
}

@(test)
spliced_status_dots_center_on_the_first_text_line :: proc(t: ^testing.T) {
	for replace_parent in ([?]bool{false, true}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)

		for kind, step in ([?]abi.Node_Kind{.Text, .Status, .Text, .Status, .Status}) {
			before := f.store.counters
			parent_kind: abi.Node_Kind = .Column if replace_parent && step % 2 == 1 else .Box
			text := "c\nd" if step == 4 else "a\nb"
			put(t, &f, "a", encode({
				{key = 1, kind = .Column, parent = -1},
				{key = 2, kind = .Text, parent = 0, text = "Above"},
				{key = 3, kind = parent_kind, parent = 0},
				{key = 4, kind = kind, parent = 2, text = text, state = u32(abi.Status_State.Stale)},
				{key = 5, kind = .Status, parent = 0, text = "Unchanged"},
			}))
			testing.expect(t, paint(&f))
			if step > 0 {
				testing.expect_value(t, f.store.counters.full_layouts, before.full_layouts)
				testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, 1)
			}

			bounds := rect_of(t, &f, "a", 4)
			testing.expect_value(t, bounds, layout.Rect{INSET, 18, COLUMN, 20})
			dots, lines := 0, 0
			for op in f.rec.last.list.ops {
				if quad, ok := op.(draw.Quad); ok && quad.fill == .Status_Stale {
					dots += 1
					testing.expect_value(t, quad.rect, layout.Rect{INSET, 19, 8, 8})
				}
				if run, ok := op.(draw.Glyph_Run); ok && run.clip == bounds {
					testing.expect_value(t, run.x, INSET + (14 if kind == .Status else 0))
					testing.expect_value(t, run.baseline, f32(26 + lines * 10))
					testing.expect_value(t, run.text, text[lines * 2:][:1])
					testing.expect(t, !run.ellipsis)
					lines += 1
				}
			}
			testing.expect_value(t, dots, 1 if kind == .Status else 0)
			testing.expect_value(t, lines, 2)
		}
	}
}

@(test)
a_subtree_layout_matches_laying_the_whole_tree_out :: proc(t: ^testing.T) {
	spliced, whole: Fixture
	setup(&spliced)
	setup(&whole)
	defer teardown(&spliced)
	defer teardown(&whole)

	put(t, &spliced, "a", column("one", "two"))
	testing.expect(t, paint(&spliced))
	put(t, &spliced, "a", column("one", "a longer line of text that wraps"))
	// A leaf growing a line changes its height, so the layout falls back to the whole tree.
	testing.expect(t, paint(&spliced))
	put(t, &spliced, "a", column("uno", "a longer line of text that wraps"))
	testing.expect(t, paint(&spliced))
	testing.expect(t, spliced.store.counters.subtree_layouts > 0)

	put(t, &whole, "a", column("uno", "a longer line of text that wraps"))
	testing.expect(t, paint(&whole))
	for key in 1 ..= u64(4) {
		testing.expect_value(t, rect_of(t, &spliced, "a", key), rect_of(t, &whole, "a", key))
	}

	// Painting everything again from the spliced layout gives the whole-tree ops, text included.
	retained.set_visible(&spliced.store, false)
	retained.set_visible(&spliced.store, true)
	testing.expect(t, paint(&spliced))
	testing.expect_value(t, len(spliced.rec.last.list.ops), len(whole.rec.last.list.ops))
	for op, i in whole.rec.last.list.ops {
		want, is_run := op.(draw.Glyph_Run)
		got, got_run := spliced.rec.last.list.ops[i].(draw.Glyph_Run)
		testing.expect_value(t, got_run, is_run)
		if is_run {
			testing.expect_value(t, got, want)
		} else {
			quad, is_quad := op.(draw.Quad)
			got_quad, got_is_quad := spliced.rec.last.list.ops[i].(draw.Quad)
			testing.expect_value(t, got_is_quad, is_quad)
			testing.expect_value(t, got_quad, quad)
		}
	}
}

@(test)
fractional_damage_selects_every_neighbor_in_the_rounded_region :: proc(t: ^testing.T) {
	box_starts := [3]f32{0, 21, 43}
	row_starts := [3]f32{INSET, INSET + 37, INSET + 75}
	for kind in ([?]abi.Node_Kind{.Box, .Row}) {
		for scale in ([?]f32{1, 2}) {
			for changed in 0 ..< 3 {
				f: Fixture
				measurer := layout.Fixed_Measurer{advance = 10, metrics = {ascent = 10.5, descent = 3}}
				width: f32 = (73.5 if kind == .Box else 104.5) + 2 * INSET
				retained.init(&f.store, layout.fixed_measurer(&measurer), width)
				retained.set_visible(&f.store, true)
				defer teardown(&f)
				specs := []Spec{
					{key = 1, kind = kind, parent = -1},
					{key = 2, kind = .Button, parent = 0, text = "a"},
					{key = 3, kind = .Button, parent = 0, text = "b"},
					{key = 4, kind = .Button, parent = 0, text = "c"},
				}
				put(t, &f, "a", encode(specs))
				initial: draw.Draw_List
				defer draw.destroy(&initial)
				testing.expect(t, retained.frame(&f.store, &initial, scale))
				leaf := rect_of(t, &f, "a", u64(changed + 2))
				testing.expect_value(t, leaf.h, f32(21.5))
				specs[changed + 1].text = "x"
				put(t, &f, "a", encode(specs))
				testing.expect(t, retained.paint(&f.store, draw.recording_painter(&f.rec), scale))
				list := f.rec.last.list
				want := leaf
				if scale == 1 {
					want.h = 22
					if kind == .Box {
						want.y = box_starts[changed]
						want.w = 74
					} else {
						want.x = row_starts[changed]
						want.w = 30
					}
				}
				testing.expect_value(t, len(list.damage), 1)
				testing.expect_value(t, list.damage[0], want)
				first, count := changed, 1
				if kind == .Box && scale == 1 && changed < 2 {
					first, count = 0, 2
				}
				quads := 0
				for op in list.ops {
					if quad, ok := op.(draw.Quad); ok {
						testing.expect_value(t, quad.rect, rect_of(t, &f, "a", u64(first + quads + 2)))
						quads += 1
					}
				}
				testing.expect_value(t, quads, count)
				testing.expect(t, !retained.frame(&f.store, &initial, scale))
			}
		}
	}
}

@(test)
a_leaf_that_changes_height_relayouts_and_damages_what_moved :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	put(t, &f, "b", column("x", "y"))
	testing.expect(t, paint(&f))
	b_before := rect_of(t, &f, "b", 1)
	before := f.store.counters

	// Twenty-five characters wrap to two lines at 200 wide, so the widget grows by a line and b moves down.
	put(t, &f, "a", column("one", "xxxxxxxxxxxx xxxxxxxxxxxx"))
	testing.expect(t, paint(&f))
	b_after := rect_of(t, &f, "b", 1)
	testing.expect_value(t, b_after.y, b_before.y + 10)
	testing.expect_value(t, f.store.counters.full_layouts - before.full_layouts, 1)
	testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, 1)
	testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, 5)
	testing.expect(t, f.rec.last.list.damage[0].h > 10)
	covers :: proc(damage: [dynamic]layout.Rect, rect: layout.Rect) -> bool {
		for r in damage {
			if r.y <= rect.y && r.y + r.h >= rect.y + rect.h {
				return true
			}
		}
		return false
	}
	covered := covers(f.rec.last.list.damage, b_before) && covers(f.rec.last.list.damage, b_after)
	testing.expect(t, covered, "widget b, which moved, is not in the damage")
}

@(test)
completed_subtree_work_is_counted_before_a_later_fallback :: proc(t: ^testing.T) {
	tree :: proc(kind: abi.Node_Kind, a, b: string) -> []byte {
		return encode({
			{key = 1, kind = .Column, parent = -1},
			{key = 2, kind = .Text, parent = 0, text = a},
			{key = 3, kind = kind, parent = 0},
			{key = 4, kind = .Text, parent = 2, text = b},
		})
	}
	for kind in ([?]abi.Node_Kind{.Row, .Card}) {
		f: Fixture
		setup(&f)
		if kind == .Card {
			retained.set_width(&f.store, 24 + 2 * INSET)
		}
		put(t, &f, "a", tree(kind, "one", "two"))
		testing.expect(t, paint(&f))
		before := f.store.counters
		put(t, &f, "a", tree(kind, "uno", "dos"))
		testing.expect(t, paint(&f))
		testing.expect_value(t, f.store.counters.full_layouts - before.full_layouts, 1)
		testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, 1)
		testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, 5)
		texts := glyph_texts(f.rec.last.list)
		testing.expect(t, len(texts) > 0)
		if len(texts) > 0 {
			testing.expect_value(t, texts[0], "uno" if kind == .Row else "un")
		}
		delete(texts)
		teardown(&f)
	}
}

@(test)
prepared_subtree_work_is_counted_when_superseded :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	before := f.store.counters
	put(t, &f, "a", column("uno", "two"))
	_ = retained.dirty_region(&f.store)
	put(t, &f, "a", column("dos", "two"))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.store.counters.full_layouts, before.full_layouts)
	testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, 2)
	testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, 2)
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 1)
	if len(texts) == 1 {
		testing.expect_value(t, texts[0], "dos")
	}
}

@(test)
many_leaf_updates_collapse_damage_without_losing_pixels :: proc(t: ^testing.T) {
	for count in ([?]int{16, 17, 128}) {
		for width in ([?]f32{WIDTH, 0}) {
			f: Fixture
			setup(&f)
			retained.set_width(&f.store, width)
			specs := make([]Spec, count + 1)
			specs[0] = {key = 1, kind = .Column, parent = -1}
			for i in 1 ..= count {
				specs[i] = {key = u64(i + 1), kind = .Progress, parent = 0, value = 0.25}
			}
			put(t, &f, "a", encode(specs))
			testing.expect_value(t, paint(&f), width > 0)
			before := f.store.counters
			for i in 1 ..= count {
				specs[i].value = 0.75
			}
			put(t, &f, "a", encode(specs))
			testing.expect_value(t, paint(&f), width > 0)
			list := f.rec.last.list
			if width > 0 {
				testing.expect_value(t, len(list.damage), count if count <= 16 else 1)
				testing.expect_value(t, len(list.ops), count * 2)
				if count > 16 && len(list.damage) == 1 {
					testing.expect_value(t, list.damage[0], rect_of(t, &f, "a", 1))
				}
				testing.expect_value(t, f.store.counters.full_layouts, before.full_layouts)
				testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, count)
				testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, count)
			} else {
				testing.expect_value(t, len(list.damage), 0)
				testing.expect_value(t, len(list.ops), 0)
			}
			testing.expect(t, !paint(&f))
			delete(specs)
			teardown(&f)
		}
	}
}

@(test)
an_ancestor_row_forces_a_whole_tree_layout :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	tree :: proc(text: string) -> []byte {
		return encode({
			{key = 1, kind = .Row, parent = -1},
			{key = 2, kind = .Column, parent = 0},
			{key = 3, kind = .Text, parent = 1, text = text},
			{key = 4, kind = .Text, parent = 0, text = "side"},
		})
	}
	put(t, &f, "a", tree("abc"))
	testing.expect(t, paint(&f))
	before := f.store.counters
	put(t, &f, "a", tree("abcdef"))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.store.counters.subtree_layouts, before.subtree_layouts)
	testing.expect_value(t, f.store.counters.full_layouts - before.full_layouts, 1)
}

@(test)
reopening_repaints_everything_from_the_retained_layout :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	painted := len(f.rec.last.list.ops)
	retained.set_visible(&f.store, false)
	put(t, &f, "a", column("one", "two"), .Unchanged)
	testing.expect(t, !paint(&f))
	before := f.store.counters
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(&f))
	testing.expect_value(t, len(f.rec.last.list.ops), painted)
	testing.expect_value(t, f.store.counters.nodes_laid_out, before.nodes_laid_out)
}

@(test)
widgets_sit_in_the_same_inset_column_as_the_composer_and_the_bar :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", encode({
		{key = 1, kind = .Card, parent = -1, text = "Title"},
		{key = 2, kind = .Text, parent = 0, text = "body"},
	}))
	testing.expect(t, paint(&f))
	card := rect_of(t, &f, "a", 1)
	testing.expect_value(t, card.x, tokens.POPOVER_INSET)
	testing.expect_value(t, card.w, WIDTH - 2 * tokens.POPOVER_INSET)
	body := rect_of(t, &f, "a", 2)
	testing.expect(t, body.x > card.x && body.x + body.w < card.x + card.w)
	// The margin beside the column is not part of any widget.
	_, hit := retained.hit_test(&f.store, tokens.POPOVER_INSET / 2, card.y + card.h / 2)
	testing.expect(t, !hit)
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			testing.expect(t, run.x >= card.x && run.x + run.width <= card.x + card.w)
		}
	}
}

@(test)
a_new_width_lays_every_widget_out_again :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	retained.set_width(&f.store, 100)
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).w, 100 - 2 * INSET)
	testing.expect_value(t, f.rec.last.list.damage[0].w, COLUMN)
	retained.set_width(&f.store, 100)
	testing.expect(t, !paint(&f))
}

@(test)
a_node_added_or_removed_damages_its_parent :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	grown := encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = "one"},
		{key = 3, kind = .Text, parent = 0, text = "two"},
		{key = 4, kind = .Button, parent = 0, text = "Go", handler = 7},
		{key = 5, kind = .Badge, parent = 0, text = "new"},
	})
	put(t, &f, "a", grown)
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.store.counters.full_layouts, 2)
	testing.expect_value(t, len(f.rec.last.list.damage), 1)
	testing.expect_value(t, f.rec.last.list.damage[0].y, 0)

	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.rec.last.list.damage[0].y, 0)
	testing.expect_value(t, len(f.rec.last.list.damage), 1)
}

@(test)
resizing_damages_old_and_new_widget_bounds :: proc(t: ^testing.T) {
	covers :: proc(region: [dynamic]layout.Rect, rect: layout.Rect) -> bool {
		if rect.w <= 0 || rect.h <= 0 {
			return true
		}
		for r in region {
			if r.x <= rect.x && r.y <= rect.y && r.x + r.w >= rect.x + rect.w && r.y + r.h >= rect.y + rect.h {
				return true
			}
		}
		return false
	}
	for widths in ([?][2]f32{{100, 200}, {200, 100}, {100, 0}, {0, 100}}) {
		for hidden in ([?]bool{false, true}) {
			for pending in ([?]bool{false, true}) {
				f: Fixture
				setup(&f)
				retained.set_width(&f.store, widths[0])
				put(t, &f, "a", encode({{key = 1, kind = .Text, parent = -1, text = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}}))
				put(t, &f, "b", column("one", "two"))
				paint(&f)
				old_a := rect_of(t, &f, "a", 1)
				old_b := rect_of(t, &f, "b", 1)
				before := f.store.counters
				if hidden {
					retained.set_visible(&f.store, false)
				}
				if pending {
					put(t, &f, "b", column("new", "two"))
				}
				retained.set_width(&f.store, 50)
				_ = retained.dirty_region(&f.store)
				retained.set_width(&f.store, widths[1])
				if hidden {
					testing.expect_value(t, len(retained.dirty_region(&f.store)), 0)
					testing.expect_value(t, f.store.counters.nodes_laid_out, before.nodes_laid_out)
					retained.set_visible(&f.store, true)
				}
				testing.expect(t, paint(&f))
				new_a := rect_of(t, &f, "a", 1)
				new_b := rect_of(t, &f, "b", 1)
				testing.expect_value(t, new_a.w, max(widths[1] - 2 * INSET, 0))
				testing.expect_value(t, new_b.w, max(widths[1] - 2 * INSET, 0))
				for rect in ([?]layout.Rect{old_a, old_b, new_a, new_b}) {
					testing.expect(t, covers(f.rec.last.list.damage, rect), "resize omitted painted bounds")
				}
				retained.set_width(&f.store, widths[1])
				testing.expect(t, !paint(&f))
				teardown(&f)
			}
		}
	}
}

@(test)
status_dots_stay_inside_their_nodes_when_rows_compress :: proc(t: ^testing.T) {
	for width in ([?]f32{360, 10, 0}) {
		f: Fixture
		setup(&f)
		retained.set_width(&f.store, width)
		for state in ([?]abi.Status_State{.Ok, .Unavailable, .Sign_In_Required, .Stale}) {
			put(t, &f, "a", encode({
				{key = 1, kind = .Row, parent = -1},
				{key = 2, kind = .Status, parent = 0, state = u32(state)},
				{key = 3, kind = .Badge, parent = 0, text = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
			}))
			paint(&f)
			bounds := rect_of(t, &f, "a", 2)
			dots := 0
			for op in f.rec.last.list.ops {
				if quad, ok := op.(draw.Quad); ok && quad.fill != .Badge {
					dots += 1
					r := quad.rect
					testing.expect(t, r.x >= bounds.x && r.y >= bounds.y)
					testing.expect(t, r.x + r.w <= bounds.x + bounds.w && r.y + r.h <= bounds.y + bounds.h)
					testing.expect_value(t, r.w, r.h)
				}
			}
			if bounds.w > 0 {
				testing.expect_value(t, dots, 1)
			}
		}
		teardown(&f)
	}
}

@(test)
the_kit_nodes_draw_quads_and_glyph_runs :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", encode({
		{key = 1, kind = .Card, parent = -1, text = "Title"},
		{key = 2, kind = .Progress, parent = 0, value = 0.5},
		{key = 3, kind = .Status, parent = 0, text = "Down", state = u32(abi.Status_State.Unavailable)},
		{key = 4, kind = .Badge, parent = 0, text = "b"},
	}))
	testing.expect(t, paint(&f))
	fills: [dynamic]draw.Fill
	defer delete(fills)
	for op in f.rec.last.list.ops {
		if quad, ok := op.(draw.Quad); ok {
			append(&fills, quad.fill)
		}
	}
	testing.expect_value(t, len(fills), 5)
	want := [?]draw.Fill{.Card, .Progress_Track, .Progress_Fill, .Status_Unavailable, .Badge}
	for fill, i in want {
		testing.expect_value(t, fills[i], fill)
	}
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 3)
}

@(test)
hit_testing_reads_the_painted_tree :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", column("one", "two"))
	_, ok := retained.find(&f.store, "a", 4)
	testing.expect(t, !ok, "a tree that was not painted has no places to click")
	testing.expect(t, paint(&f))
	button, found := retained.find(&f.store, "a", 4)
	testing.expect(t, found)
	testing.expect_value(t, button.kind, abi.Node_Kind.Button)
	testing.expect_value(t, button.handler, Maybe(u32)(7))
	hit, hit_ok := retained.hit_test(&f.store, button.rect.x + 1, button.rect.y + 1)
	testing.expect(t, hit_ok)
	testing.expect_value(t, hit.key, 4)
	testing.expect_value(t, hit.widget, "a")
	hit, hit_ok = retained.hit_test(&f.store, button.rect.x + 1, 1)
	testing.expect_value(t, hit.key, 2)
	_, hit_ok = retained.hit_test(&f.store, -5, 1)
	testing.expect(t, !hit_ok)
}

card :: proc(title: string) -> []byte {
	return encode({{key = 1, kind = .Card, parent = -1, text = title}})
}

@(test)
the_widget_list_orders_the_column_and_names_listed_widgets_before_the_rest :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "zulu", card("Z"))
	put(t, &f, "alpha", card("A"))
	retained.set_list(&f.store, {"zulu", "mike"})
	put(t, &f, "mike", card("M"))

	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 3)
	testing.expect_value(t, ids[0], "zulu")
	testing.expect_value(t, ids[1], "mike")
	testing.expect_value(t, ids[2], "alpha")
}

@(test)
a_listed_widget_shows_loading_until_its_first_tree_arrives :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	retained.set_list(&f.store, {"a"})
	sum, ok := retained.summary(&f.store, "a")
	testing.expect(t, ok)
	testing.expect_value(t, sum.host, kit.Host_State.Loading)
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect(t, slice.contains(texts[:], "Loading…"))

	put(t, &f, "a", card("Real"))
	sum, _ = retained.summary(&f.store, "a")
	testing.expect_value(t, sum.host, nil)
	testing.expect(t, paint(&f))
	texts2 := glyph_texts(f.rec.last.list)
	defer delete(texts2)
	testing.expect(t, slice.contains(texts2[:], "Real"))
	testing.expect(t, !slice.contains(texts2[:], "Loading…"))
}

@(test)
a_widget_the_list_drops_before_its_first_tree_is_dropped :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	retained.set_list(&f.store, {"a", "b"})
	retained.set_list(&f.store, {"b"})
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 1)
	testing.expect_value(t, ids[0], "b")
}

@(test)
replacing_the_list_drops_a_loading_widget_that_slides_into_a_visited_slot :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	retained.set_list(&f.store, {"a", "b", "c"})
	retained.set_list(&f.store, {"c"})
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 1)
	testing.expect_value(t, ids[0], "c")
	_, a_ok := retained.summary(&f.store, "a")
	_, b_ok := retained.summary(&f.store, "b")
	c, c_ok := retained.summary(&f.store, "c")
	testing.expect(t, !a_ok)
	testing.expect(t, !b_ok)
	testing.expect(t, c_ok)
	testing.expect_value(t, c.host, kit.Host_State.Loading)
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 2)
	testing.expect(t, slice.contains(texts[:], "c"))
	testing.expect(t, slice.contains(texts[:], "Loading…"))
}

@(test)
replacing_the_list_with_nothing_drops_every_loading_widget :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	retained.set_list(&f.store, {"a", "b", "c"})
	retained.set_list(&f.store, []string{})
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 0)
	for id in ([]string{"a", "b", "c"}) {
		_, ok := retained.summary(&f.store, id)
		testing.expect(t, !ok)
	}
	testing.expect(t, !paint(&f))
}

@(test)
removing_a_widget_clears_where_it_was_and_moves_the_rest_up :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", card("First"))
	put(t, &f, "b", card("Second"))
	retained.set_list(&f.store, {"a", "b"})
	testing.expect(t, paint(&f))
	gone := rect_of(t, &f, "a", 1)
	before := rect_of(t, &f, "b", 1)

	testing.expect(t, retained.remove(&f.store, "a"))
	testing.expect(t, !retained.remove(&f.store, "a"))
	testing.expect(t, retained.has_pending(&f.store))
	testing.expect(t, paint(&f))
	after := rect_of(t, &f, "b", 1)
	testing.expect(t, after.y < before.y)
	covers := false
	for r in f.rec.last.list.damage {
		covers |= r.y <= gone.y && r.y + r.h >= gone.y + gone.h
	}
	testing.expect(t, covers, "the removed widget's place was not cleared")
	testing.expect(t, !retained.has_pending(&f.store))
}

@(test)
the_core_error_card_draws_through_the_kit :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	r: bytes.Reader
	msg, err := wire.read(bytes.reader_init(&r, transmute([]byte)string(ERROR_CARD_FRAME)))
	if !testing.expect(t, err.kind == .None) {
		return
	}
	defer wire.destroy(msg)
	m, is_tree := msg.(wire.Widget_Tree)
	if !testing.expect(t, is_tree && session.apply(&f.store, msg)) {
		return
	}
	got, found := retained.get(&f.store, m.extension_id)
	if !testing.expect(t, found && bytes.equal(got, m.tree)) {
		return
	}
	sum, ok := retained.summary(&f.store, "Widget")
	testing.expect(t, ok)
	testing.expect_value(t, sum.host, nil)
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect(t, slice.contains(texts[:], "Widget"))
	// The failure wraps in the widget column, which is narrower than the window by the inset.
	testing.expect(t, slice.contains(texts[:], "Build failed:"))
	testing.expect(t, slice.contains(texts[:], "x"))
	card, unavailable := false, false
	for op in f.rec.last.list.ops {
		if quad, is_quad := op.(draw.Quad); is_quad {
			card |= quad.fill == .Card
			unavailable |= quad.fill == .Status_Unavailable
		}
	}
	testing.expect(t, card)
	testing.expect(t, unavailable)
}

@(test)
a_host_state_replaces_the_tree_until_the_next_one :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	put(t, &f, "a", card("Real"))
	testing.expect(t, !retained.set_host_state(&f.store, "missing", .Stopped_Responding))
	testing.expect(t, retained.set_host_state(&f.store, "a", .Stopped_Responding))
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	// The fixed font is wide, so the status line is cut short; its start is what shows.
	testing.expect(t, slice.any_of_proc(texts[:], proc(text: string) -> bool {return strings.has_prefix(text, "Stopped")}))

	put(t, &f, "a", card("Real"))
	sum, _ := retained.summary(&f.store, "a")
	testing.expect_value(t, sum.host, nil)
}

@(test)
a_stopped_message_from_the_core_shows_the_stopped_state_until_the_next_tree :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)

	testing.expect(t, session.is_widget_message(wire.Widget_Stopped{extension_id = "a"}))
	put(t, &f, "a", card("Real"))
	testing.expect(t, session.apply(&f.store, wire.Widget_Stopped{extension_id = "a"}))
	sum, _ := retained.summary(&f.store, "a")
	testing.expect_value(t, sum.host, kit.Host_State.Stopped_Responding)
	testing.expect(t, !session.apply(&f.store, wire.Widget_Stopped{extension_id = "missing"}))

	put(t, &f, "a", card("Real"))
	sum, _ = retained.summary(&f.store, "a")
	testing.expect_value(t, sum.host, nil)
}

// push_list pushes a widget list the inbox owns, as the wire codec would allocate it.
push_list :: proc(inbox: ^session.Inbox, ids: []string) {
	entries := make([]wire.Widget_Entry, len(ids))
	for id, i in ids {
		entries[i] = {extension_id = strings.clone(id)}
	}
	session.push(inbox, wire.Widget_List{widgets = entries})
}

// launch_render is the messages a core sends at every start: the widget list, then a tree per widget.
launch_render :: proc(inbox: ^session.Inbox, ids: []string, trees: [][]byte) {
	push_list(inbox, ids)
	for id, i in ids {
		session.push(inbox, wire.Widget_Tree{extension_id = strings.clone(id), tree = slice.clone(trees[i])})
	}
}

// texts_of paints the next frame in full and returns what it drew.
texts_of :: proc(t: ^testing.T, f: ^Fixture) -> [dynamic]string {
	retained.set_visible(&f.store, false)
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(f))
	return glyph_texts(f.rec.last.list)
}

has_text_prefix :: proc(texts: []string, prefix: string) -> bool {
	for text in texts {
		if strings.has_prefix(text, prefix) {
			return true
		}
	}
	return false
}

@(test)
a_restarting_core_keeps_every_tree_under_a_restarting_banner :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	one, two := card("Alpha real"), card("Zulu real")
	defer delete(one)
	defer delete(two)
	launch_render(&inbox, {"alpha", "zulu"}, {one, two})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, paint(&f))
	before_bytes, _ := retained.get(&f.store, "alpha")
	kept := slice.clone(before_bytes)
	defer delete(kept)

	session.push_core_change(&inbox, .Restarting, "wire to the core closed")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	testing.expect(t, paint(&f))

	// Every widget is still there, with the tree the dead core sent, and the banner is above them.
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 2)
	after_bytes, _ := retained.get(&f.store, "alpha")
	testing.expect_value(t, string(after_bytes), string(kept))
	sum, _ := retained.summary(&f.store, "alpha")
	testing.expect_value(t, sum.host, nil)
	texts := texts_of(t, &f)
	defer delete(texts)
	// The banner's status line wraps in the popover's width, so its detail arrives as several runs.
	testing.expect(t, len(texts) >= 4)
	last := len(texts)
	testing.expect_value(t, texts[0], kit.CORE_RESTARTING)
	testing.expect_value(t, strings.join(texts[1:last - 2], " ", context.temp_allocator), kit.CORE_RESTARTING_DETAIL)
	testing.expect_value(t, texts[last - 2], "Alpha real")
	testing.expect_value(t, texts[last - 1], "Zulu real")

	// A second restart changes nothing the banner says.
	session.push_core_change(&inbox, .Restarting, "core exited before listening")
	testing.expect(t, !session.drain(&inbox, &f.store))
}

@(test)
the_restarted_cores_launch_render_replaces_trees_in_place_and_clears_the_banner :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	old_a, old_z := card("Alpha old"), card("Zulu old")
	new_a := card("Alpha new")
	defer delete(old_a)
	defer delete(old_z)
	defer delete(new_a)
	launch_render(&inbox, {"alpha", "zulu"}, {old_a, old_z})
	session.push_core_change(&inbox, .Restarting, "wire to the core closed")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, paint(&f))

	// The new core's widget list alone keeps the old trees and the banner.
	push_list(&inbox, {"alpha", "zulu"})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	listed := texts_of(t, &f)
	defer delete(listed)
	testing.expect_value(t, listed[0], kit.CORE_RESTARTING)
	testing.expect(t, slice.contains(listed[:], "Alpha old"))
	testing.expect(t, slice.contains(listed[:], "Zulu old"))
	got, _ := retained.get(&f.store, "zulu")
	testing.expect_value(t, string(got), string(old_z))

	session.push(&inbox, wire.Widget_Tree{extension_id = strings.clone("alpha"), tree = slice.clone(new_a)})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect(t, slice.contains(texts[:], "Alpha new"))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	partial := texts_of(t, &f)
	defer delete(partial)
	testing.expect_value(t, partial[0], kit.CORE_RESTARTING)
	testing.expect(t, slice.contains(partial[:], "Alpha new"))
	testing.expect(t, slice.contains(partial[:], "Zulu old"))

	session.push(&inbox, wire.Widget_Tree{extension_id = strings.clone("zulu"), tree = slice.clone(old_z)})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Connected)
	all := texts_of(t, &f)
	defer delete(all)
	testing.expect_value(t, len(all), 2)
	testing.expect_value(t, all[0], "Alpha new")
	testing.expect_value(t, all[1], "Zulu old")
	testing.expect(t, !has_text_prefix(all[:], "Core"))
}

@(test)
a_connection_alone_does_not_clear_the_banner :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	one := card("Alpha real")
	defer delete(one)
	launch_render(&inbox, {"alpha"}, {one})
	session.push_core_change(&inbox, .Restarting, "wire to the core closed")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	// The supervisor's connected state is never pushed.
	testing.expect(t, !session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
}

@(test)
a_restarted_cores_widget_list_drops_widgets_it_no_longer_has :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	a, b := card("Alpha"), card("Gone")
	defer delete(a)
	defer delete(b)
	launch_render(&inbox, {"alpha", "gone"}, {a, b})
	testing.expect(t, session.drain(&inbox, &f.store))
	session.push_core_change(&inbox, .Restarting, "wire to the core closed")
	push_list(&inbox, {"alpha", "fresh"})
	testing.expect(t, session.drain(&inbox, &f.store))

	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 2)
	testing.expect_value(t, ids[0], "alpha")
	testing.expect_value(t, ids[1], "fresh")
	sum, _ := retained.summary(&f.store, "fresh")
	testing.expect_value(t, sum.host, kit.Host_State.Loading)
	_, found := retained.get(&f.store, "gone")
	testing.expect(t, !found)
}

@(test)
a_down_core_keeps_every_tree_and_says_how_to_recover :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	one := card("Alpha real")
	defer delete(one)
	launch_render(&inbox, {"alpha"}, {one})
	session.push_core_change(&inbox, .Restarting, "wire to the core closed")
	session.push_core_change(&inbox, .Down, "the core stopped 8 times in a row")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Down)
	testing.expect(t, paint(&f))

	texts := texts_of(t, &f)
	defer delete(texts)
	testing.expect_value(t, texts[0], kit.CORE_DOWN)
	testing.expect(t, strings.has_prefix(texts[1], "Quit Daddy Menu"))
	testing.expect(t, slice.contains(texts[:], "Alpha real"))
	testing.expect(t, !has_text_prefix(texts[:], "Core restarting"))
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 1)
}

@(test)
an_empty_relaunch_list_clears_the_banner_and_old_widgets :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	tree := card("Old")
	defer delete(tree)
	launch_render(&inbox, {"old"}, {tree})
	session.push_core_change(&inbox, .Restarting, "closed")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, paint(&f))

	push_list(&inbox, {})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Connected)
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 0)
	_, banner := retained.get(&f.store, "")
	testing.expect(t, !banner)
	testing.expect(t, paint(&f))
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 0)
}

@(test)
stopped_and_removed_launch_results_complete_the_relaunch :: proc(t: ^testing.T) {
	for stopped_last in ([?]bool{false, true}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		inbox: session.Inbox
		defer session.destroy(&inbox)
		tree := card("Old")
		defer delete(tree)
		launch_render(&inbox, {"stopped", "removed"}, {tree, tree})
		session.push_core_change(&inbox, .Restarting, "closed")
		push_list(&inbox, {"stopped", "removed"})
		testing.expect(t, session.drain(&inbox, &f.store))
		testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)

		stopped := wire.Widget_Stopped{extension_id = "stopped"}
		removed := wire.Widget_Removed{extension_id = "removed"}
		first, last: wire.Message
		if stopped_last {
			first, last = removed, stopped
		} else {
			first, last = stopped, removed
		}
		testing.expect(t, session.apply(&f.store, first))
		testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
		testing.expect(t, session.apply(&f.store, last))
		testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Connected)
		_, found := retained.get(&f.store, "removed")
		testing.expect(t, !found)
		sum, _ := retained.summary(&f.store, "stopped")
		testing.expect_value(t, sum.host, kit.Host_State.Stopped_Responding)
	}
}

@(test)
only_valid_pending_launch_results_advance_the_relaunch :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	tree := card("Old")
	defer delete(tree)
	launch_render(&inbox, {"a", "b"}, {tree, tree})
	session.push_core_change(&inbox, .Restarting, "closed")
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Tree{extension_id = "a", tree = tree}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	push_list(&inbox, {"a", "b"})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Tree{extension_id = "b", tree = {1, 2, 3}}))
	got, _ := retained.get(&f.store, "b")
	testing.expect_value(t, string(got), string(tree))
	testing.expect(t, session.apply(&f.store, wire.Widget_Stopped{extension_id = "a"}))
	testing.expect(t, session.apply(&f.store, wire.Widget_Stopped{extension_id = "a"}))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Removed{extension_id = "unlisted"}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	push_list(&inbox, {"a", "b"})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, session.apply(&f.store, wire.Widget_Tree{extension_id = "b", tree = tree}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Connected)
}

@(test)
a_second_restart_waits_for_its_own_launch_results :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	inbox: session.Inbox
	defer session.destroy(&inbox)
	tree := card("Old")
	defer delete(tree)
	launch_render(&inbox, {"a", "b"}, {tree, tree})
	session.push_core_change(&inbox, .Restarting, "closed")
	push_list(&inbox, {"a", "b"})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Tree{extension_id = "a", tree = tree}))
	session.push_core_change(&inbox, .Restarting, "closed again")
	testing.expect(t, !session.drain(&inbox, &f.store))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Tree{extension_id = "b", tree = tree}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	push_list(&inbox, {"a", "b"})
	testing.expect(t, session.drain(&inbox, &f.store))
	testing.expect(t, !session.apply(&f.store, wire.Widget_Tree{extension_id = "b", tree = tree}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Restarting)
	testing.expect(t, session.apply(&f.store, wire.Widget_Tree{extension_id = "a", tree = tree}))
	testing.expect_value(t, retained.core_state(&f.store), retained.Core_State.Connected)
}
