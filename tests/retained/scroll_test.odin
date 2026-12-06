package retained_test

import "core:testing"
import "../../shell/draw"
import "../../shell/kit"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/tokens"

// SHORT is a window too short for three widgets under a TOP point top region.
SHORT :: f32(120)
TOP :: f32(40)

// overflowing paints three widgets under a top region in a window too short for them.
overflowing :: proc(t: ^testing.T, f: ^Fixture, top: ^Top_Fake) {
	setup(f)
	retained.set_height(&f.store, SHORT)
	top^ = Top_Fake{height = TOP, marker = .Card}
	retained.set_top(&f.store, top_region(top))
	put(t, f, "a", column("one", "two"))
	put(t, f, "b", column("three", "four"))
	put(t, f, "c", column("five", "six"))
	testing.expect(t, paint(f))
	testing.expect(t, bottom_of(t, f, "c") > SHORT, "the widgets fit the window")
}

bottom_of :: proc(t: ^testing.T, f: ^Fixture, widget: string, loc := #caller_location) -> f32 {
	r := rect_of(t, f, widget, 1, loc)
	return r.y + r.h
}

// below_the_top reports whether every op and damage rect of the last frame stays in the window under the top region.
below_the_top :: proc(t: ^testing.T, f: ^Fixture, loc := #caller_location) {
	for r in f.rec.last.list.damage {
		testing.expectf(t, r.y >= TOP && r.y + r.h <= SHORT, "damage %v reaches outside the column", r, loc = loc)
	}
	for op in f.rec.last.list.ops {
		clip: Maybe(layout.Rect)
		switch v in op {
		case draw.Quad:
			clip = v.clip
		case draw.Glyph_Run:
			clip = v.clip
		case draw.Path, draw.Image:
			testing.fail_now(t, "no widget draws a path or an image", loc)
		}
		c, clipped := clip.?
		testing.expectf(t, clipped && c.y >= TOP && c.y + c.h <= SHORT, "op %v is not cut to the column", op, loc = loc)
	}
}

@(test)
a_column_taller_than_the_window_scrolls_under_the_top_region :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	before := rect_of(t, &f, "a", 1).y
	emits := top.emits

	testing.expect(t, retained.scroll_by(&f.store, 15))
	testing.expect(t, retained.has_pending(&f.store))
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, before - 15)
	testing.expect_value(t, top.emits, emits)
	below_the_top(t, &f)
	testing.expect(t, !retained.has_pending(&f.store))
}

@(test)
scrolling_stops_at_either_end_of_the_column :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)

	testing.expect(t, !retained.scroll_by(&f.store, -10), "the column is already at its top")
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect(t, retained.scroll_by(&f.store, 10000))
	testing.expect(t, paint(&f))
	// The last widget keeps the same inset from the window's bottom edge as the column has from its sides.
	testing.expect_value(t, bottom_of(t, &f, "c"), SHORT - INSET)
	below_the_top(t, &f)
	testing.expect(t, !retained.scroll_by(&f.store, 10), "the column is already at its end")
	testing.expect(t, retained.scroll_by(&f.store, -10000))
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
}

@(test)
a_column_that_fits_the_window_does_not_scroll :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	retained.set_height(&f.store, 480)
	top := Top_Fake{height = TOP, marker = .Card}
	retained.set_top(&f.store, top_region(&top))
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	testing.expect(t, !retained.scroll_by(&f.store, 10))
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
}

@(test)
only_the_visible_part_of_a_scrolled_widget_takes_hits :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	testing.expect(t, retained.scroll_by(&f.store, 15))
	testing.expect(t, paint(&f))
	a := rect_of(t, &f, "a", 1)
	testing.expect(t, a.y < TOP && a.y + a.h > TOP)
	_, hit := retained.hit_test(&f.store, a.x + 1, TOP - 1)
	testing.expect(t, !hit, "a point on the top region hit the widget scrolled under it")
	_, hit = retained.hit_test(&f.store, a.x + 1, TOP + 1)
	testing.expect(t, hit)
	c := rect_of(t, &f, "c", 1)
	testing.expect(t, c.y + c.h > SHORT)
	_, hit = retained.hit_test(&f.store, c.x + 1, SHORT + 1)
	testing.expect(t, !hit, "a point below the window hit a widget")
}

@(test)
a_column_that_shrinks_gives_back_the_scroll_it_no_longer_needs :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	testing.expect(t, retained.scroll_by(&f.store, 10000))
	testing.expect(t, paint(&f))

	testing.expect(t, retained.remove(&f.store, "c"))
	testing.expect(t, retained.remove(&f.store, "b"))
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
	testing.expect(t, !retained.scroll_by(&f.store, 10))
}

@(test)
a_hidden_column_does_not_scroll :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_visible(&f.store, false)
	testing.expect(t, !retained.scroll_by(&f.store, 15))
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
}

// ROOMY is a window that holds one marked widget under the top region but not the whole column.
ROOMY :: f32(130)

// edited marks widget with the badge an edited widget carries.
edited :: proc(widget: string) -> retained.Mark {
	return retained.Mark{widget, kit.NOT_KEPT_EDITED}
}

@(test)
a_widget_marked_above_the_window_scrolls_into_view :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	testing.expect(t, retained.scroll_by(&f.store, 10000))
	testing.expect(t, paint(&f))
	testing.expect(t, rect_of(t, &f, "a", 1).y < TOP)

	testing.expect(t, retained.set_marks(&f.store, {edited("a")}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
	below_the_top(t, &f)
}

@(test)
a_widget_marked_below_the_window_scrolls_into_view_with_the_bottom_inset :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_height(&f.store, ROOMY)

	testing.expect(t, retained.set_marks(&f.store, {edited("b")}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, bottom_of(t, &f, "b"), ROOMY - INSET)
}

@(test)
a_marked_widget_taller_than_the_window_comes_into_view_top_first :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)

	testing.expect(t, retained.set_marks(&f.store, {edited("b")}))
	testing.expect(t, paint(&f))
	testing.expect(t, bottom_of(t, &f, "b") > SHORT - INSET, "the marked widget fits the window")
	testing.expect_value(t, rect_of(t, &f, "b", 1).y, TOP)
}

@(test)
a_mark_already_shown_does_not_pull_the_column_back :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	testing.expect(t, retained.set_marks(&f.store, {edited("a")}))
	testing.expect(t, paint(&f))
	testing.expect(t, retained.scroll_by(&f.store, 10000))
	testing.expect(t, paint(&f))
	scrolled := rect_of(t, &f, "a", 1).y

	// The user scrolled away from it, and the same mark arriving again leaves the column where they put it.
	testing.expect(t, !retained.set_marks(&f.store, {edited("a")}))
	put(t, &f, "a", column("one", "two!"))
	testing.expect(t, !paint(&f), "the change to a widget out of view painted")
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, scrolled)
}

@(test)
a_marked_widget_whose_tree_comes_later_scrolls_into_view_when_it_does :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)

	testing.expect(t, retained.set_marks(&f.store, {retained.Mark{"d", kit.NOT_KEPT_NEW}}))
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
	retained.set_height(&f.store, ROOMY)
	put(t, &f, "d", column("seven", "eight"))
	testing.expect(t, paint(&f))
	testing.expect_value(t, bottom_of(t, &f, "d"), ROOMY - INSET)
}

@(test)
a_widget_marked_while_the_window_is_hidden_is_in_view_when_it_opens :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_height(&f.store, ROOMY)
	retained.set_visible(&f.store, false)
	testing.expect(t, retained.set_marks(&f.store, {edited("c")}))
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(&f))
	testing.expect_value(t, bottom_of(t, &f, "c"), ROOMY - INSET)
}

@(test)
a_marked_widget_stays_in_view_while_the_column_above_it_grows :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_height(&f.store, ROOMY)
	testing.expect(t, retained.set_marks(&f.store, {edited("b")}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, bottom_of(t, &f, "b"), ROOMY - INSET)

	// A widget's first tree is often a loading state, and the trees that follow can be taller.
	put(t, &f, "a", taller())
	paint(&f)
	testing.expect_value(t, bottom_of(t, &f, "b"), ROOMY - INSET)
}

@(test)
scrolling_lets_go_of_a_marked_widget :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_height(&f.store, ROOMY)
	testing.expect(t, retained.set_marks(&f.store, {edited("b")}))
	testing.expect(t, paint(&f))
	testing.expect(t, retained.scroll_by(&f.store, -10000))
	testing.expect(t, paint(&f))

	put(t, &f, "a", taller())
	paint(&f)
	testing.expect_value(t, rect_of(t, &f, "a", 1).y, TOP)
}

// taller is column with a third text, as a widget whose next tree has more to show.
taller :: proc() -> []byte {
	return encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = "one"},
		{key = 3, kind = .Text, parent = 0, text = "two"},
		{key = 5, kind = .Text, parent = 0, text = "and more"},
		{key = 4, kind = .Button, parent = 0, text = "Go", handler = 7},
	})
}

@(test)
a_widget_stays_in_view_while_its_trees_arrive_after_its_mark_clears :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	retained.set_height(&f.store, ROOMY)
	testing.expect(t, retained.set_marks(&f.store, {edited("c")}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, bottom_of(t, &f, "c"), ROOMY - INSET)

	// Undo clears the mark and restores the widget, whose new instance shows a short loading tree before its data.
	testing.expect(t, retained.set_marks(&f.store, {}))
	put(t, &f, "c", shorter())
	paint(&f)
	put(t, &f, "c", taller())
	paint(&f)
	testing.expect_value(t, bottom_of(t, &f, "c"), ROOMY - INSET)
}

// shorter is a column with one text, as a widget's loading tree.
shorter :: proc() -> []byte {
	return encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = "Loading"},
	})
}

// edge_lines are the quads of the last frame that draw a hairline across the window at the top of the column.
edge_lines :: proc(f: ^Fixture) -> (lines: int) {
	for op in f.rec.last.list.ops {
		if q, ok := op.(draw.Quad); ok && q.rect == (layout.Rect{0, TOP, WIDTH, tokens.SCROLL_EDGE}) && q.fill == .Card_Border {
			lines += 1
		}
	}
	return
}

// A column scrolled under the top region is cut at the region's bottom edge, so a hairline marks that edge while
// anything is under it, drawn over the widgets, and is gone once the column is back at its top.
@(test)
a_hairline_marks_the_edge_a_scrolled_column_is_cut_at :: proc(t: ^testing.T) {
	f: Fixture
	top: Top_Fake
	overflowing(t, &f, &top)
	defer teardown(&f)
	testing.expect_value(t, edge_lines(&f), 0)

	testing.expect(t, retained.scroll_by(&f.store, 15))
	testing.expect(t, paint(&f))
	testing.expect_value(t, edge_lines(&f), 1)
	ops := f.rec.last.list.ops
	last, is_quad := ops[len(ops) - 1].(draw.Quad)
	testing.expect(t, is_quad && last.rect.y == TOP, "the hairline is not drawn over the widgets")
	below_the_top(t, &f)

	// Scrolling further repaints the widgets under it, and the hairline with them.
	testing.expect(t, retained.scroll_by(&f.store, 5))
	testing.expect(t, paint(&f))
	testing.expect_value(t, edge_lines(&f), 1)

	testing.expect(t, retained.scroll_by(&f.store, -10000))
	testing.expect(t, paint(&f))
	testing.expect_value(t, edge_lines(&f), 0)
	edge := layout.Rect{0, TOP, WIDTH, tokens.SCROLL_EDGE}
	cleared := false
	for r in f.rec.last.list.damage {
		cleared ||= r.x <= edge.x && r.y <= edge.y && r.x + r.w >= edge.x + edge.w && r.y + r.h >= edge.y + edge.h
	}
	testing.expect(t, cleared, "the hairline's strip is not repainted when the column returns to its top")
}
