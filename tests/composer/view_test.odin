package composer_test

import "core:strings"
import "core:testing"
import "../../shell/composer"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/textfield"
import "../../shell/tokens"
import wire "../../shell/wire"

// The popover is 360 points wide; the fixed measurer sets every code point 7 wide and every line 13 tall.
WIDTH :: f32(360)
ADVANCE :: f32(7)
LINE :: f32(13)

View_Rig :: struct {
	using rig: Rig,
	fixed:     layout.Fixed_Measurer,
	list:      draw.Draw_List,
}

view_setup :: proc(v: ^View_Rig) {
	setup(&v.rig)
	v.fixed = {advance = ADVANCE, metrics = {ascent = 10, descent = 3}}
	composer.set_measurer(&v.c, layout.fixed_measurer(&v.fixed))
}

view_teardown :: proc(v: ^View_Rig) {
	draw.destroy(&v.list)
	teardown(&v.rig)
}

// paint is one frame of the composer.
paint :: proc(v: ^View_Rig) {
	draw.clear(&v.list)
	composer.emit(&v.c, WIDTH, &v.list)
}

quads :: proc(v: ^View_Rig, fill: draw.Fill) -> (found: [dynamic]draw.Quad) {
	found = make([dynamic]draw.Quad, context.temp_allocator)
	for op in v.list.ops {
		if q, ok := op.(draw.Quad); ok && q.fill == fill {
			append(&found, q)
		}
	}
	return
}

runs :: proc(v: ^View_Rig) -> (found: [dynamic]draw.Glyph_Run) {
	found = make([dynamic]draw.Glyph_Run, context.temp_allocator)
	for op in v.list.ops {
		if g, ok := op.(draw.Glyph_Run); ok {
			append(&found, g)
		}
	}
	return
}

// text_run is the run that draws the field's text, the one in the body style.
text_run :: proc(v: ^View_Rig) -> (run: draw.Glyph_Run, ok: bool) {
	for g in runs(v) {
		if g.style == .Body {
			return g, true
		}
	}
	return
}

status_run :: proc(v: ^View_Rig) -> (run: draw.Glyph_Run, ok: bool) {
	for g in runs(v) {
		if g.style == .Label {
			return g, true
		}
	}
	return
}

@(test)
the_composer_takes_a_field_and_a_status_row_at_the_top :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	g := composer.geometry(&v.c, WIDTH)
	field_height := LINE + 2 * tokens.FIELD_PADDING_Y
	testing.expect_value(t, g.field, layout.Rect{tokens.FIELD_INSET, tokens.FIELD_INSET, WIDTH - 2 * tokens.FIELD_INSET, field_height})
	testing.expect_value(t, g.text_x, tokens.FIELD_INSET + tokens.FIELD_PADDING_X)
	testing.expect_value(t, g.text_top, tokens.FIELD_INSET + tokens.FIELD_PADDING_Y)
	testing.expect_value(t, g.baseline, g.text_top + 10)
	testing.expect_value(t, g.line_height, LINE)
	testing.expect_value(t, g.status.y, g.field.y + field_height + tokens.FIELD_STATUS_GAP)
	testing.expect_value(t, g.status.h, LINE)
	testing.expect_value(t, g.height, g.status.y + LINE + tokens.FIELD_INSET)
	testing.expect_value(t, composer.height(&v.c), g.height)
}

@(test)
the_height_does_not_change_with_the_state_so_the_widgets_below_never_move :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	idle := composer.height(&v.c)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	testing.expect_value(t, composer.height(&v.c), idle)
	composer.apply(&v.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "a very long reason"})
	testing.expect_value(t, composer.height(&v.c), idle)
}

@(test)
an_empty_unfocused_field_draws_its_box_and_a_placeholder :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	box := quads(&v, .Card)
	if testing.expect_value(t, len(box), 1) {
		testing.expect_value(t, box[0].rect, g.field)
		testing.expect_value(t, box[0].radius, tokens.FIELD_RADIUS)
		testing.expect_value(t, box[0].border, tokens.FIELD_BORDER)
		testing.expect_value(t, box[0].border_fill, draw.Fill.Card_Border)
	}
	run, ok := text_run(&v)
	if testing.expect(t, ok) {
		testing.expect_value(t, run.text, composer.PLACEHOLDER)
		testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
		testing.expect_value(t, run.x, g.text_x)
		testing.expect_value(t, run.baseline, g.baseline)
	}
	testing.expect_value(t, len(quads(&v, .Text)), 0)
}

@(test)
a_focused_field_has_a_focus_ring_and_a_caret :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	box := quads(&v, .Card)
	if testing.expect_value(t, len(box), 1) {
		testing.expect_value(t, box[0].border_fill, draw.Fill.Focus)
	}
	carets := quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect_value(t, carets[0].rect, layout.Rect{g.text_x, g.text_top, tokens.CARET_WIDTH, LINE})
	}
}

@(test)
typed_text_is_drawn_and_the_caret_follows_it :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, "hello")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, ok := text_run(&v)
	if testing.expect(t, ok) {
		testing.expect_value(t, run.text, "hello")
		testing.expect_value(t, run.fill, draw.Fill.Text)
		testing.expect_value(t, run.x, g.text_x)
		testing.expect_value(t, run.width, 5 * ADVANCE)
	}
	carets := quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect_value(t, carets[0].rect.x, g.text_x + 5 * ADVANCE)
	}
	composer.run_command(&v.c, .Move_Left)
	paint(&v)
	carets = quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect_value(t, carets[0].rect.x, g.text_x + 4 * ADVANCE)
	}
}

@(test)
a_selection_is_a_highlight_over_its_text_and_hides_the_caret :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, "hello")
	composer.run_command(&v.c, .Move_Left)
	composer.run_command(&v.c, .Select_Left)
	composer.run_command(&v.c, .Select_Left)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	highlight := quads(&v, .Selection)
	if testing.expect_value(t, len(highlight), 1) {
		testing.expect_value(t, highlight[0].rect, layout.Rect{g.text_x + 2 * ADVANCE, g.text_top, 2 * ADVANCE, LINE})
	}
	testing.expect_value(t, len(quads(&v, .Text)), 0)
}

@(test)
marked_text_is_underlined_and_the_caret_sits_inside_it :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, "ab")
	composer.set_marked_text(&v.c, "にほん", {len("に"), len("に")})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, ok := text_run(&v)
	if testing.expect(t, ok) {
		testing.expect_value(t, run.text, "abにほん")
	}
	// The underline is a text-colored quad under the marked range, and the caret is the other.
	lines := quads(&v, .Text)
	if !testing.expect_value(t, len(lines), 2) {
		return
	}
	underline, caret := lines[0], lines[1]
	if underline.rect.w < caret.rect.w {
		underline, caret = caret, underline
	}
	testing.expect_value(t, underline.rect.x, g.text_x + 2 * ADVANCE)
	testing.expect_value(t, underline.rect.w, 3 * ADVANCE)
	testing.expect_value(t, underline.rect.h, tokens.MARKED_UNDERLINE)
	testing.expect(t, underline.rect.y >= g.baseline && underline.rect.y < g.text_top + LINE)
	testing.expect_value(t, caret.rect.x, g.text_x + 3 * ADVANCE)
}

@(test)
a_field_that_cannot_be_edited_is_drawn_dim_with_no_caret :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, "add a clock")
	_ = composer.submit(&v.c)
	paint(&v)
	run, ok := text_run(&v)
	if testing.expect(t, ok) {
		testing.expect_value(t, run.text, "add a clock")
		testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
	}
	testing.expect_value(t, len(quads(&v, .Text)), 0)
	box := quads(&v, .Card)
	if testing.expect_value(t, len(box), 1) {
		testing.expect_value(t, box[0].border_fill, draw.Fill.Card_Border)
	}
}

@(test)
the_status_row_is_empty_when_idle_and_shows_the_turn_when_not :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	paint(&v)
	_, has := status_run(&v)
	testing.expect(t, !has)

	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, ok := status_run(&v)
	if testing.expect(t, ok) {
		testing.expect_value(t, run.text, "Sending…")
		testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
		testing.expect_value(t, run.x, g.status.x + tokens.STATUS_DOT + tokens.STATUS_GAP)
		testing.expect(t, !run.ellipsis)
	}
	dots := quads(&v, .Focus)
	// The focus ring only shows in the field when focused, so the one Focus quad is the running dot.
	if testing.expect_value(t, len(dots), 1) {
		testing.expect_value(t, dots[0].rect.w, tokens.STATUS_DOT)
		testing.expect_value(t, dots[0].radius, tokens.STATUS_RADIUS)
		testing.expect(t, dots[0].rect.y >= g.status.y && dots[0].rect.y + dots[0].rect.h <= g.status.y + g.status.h)
	}
}

@(test)
each_outcome_has_its_own_dot_color :: proc(t: ^testing.T) {
	Case :: struct {
		result: wire.Turn_Result,
		fill:   draw.Fill,
	}
	cases := [?]Case {
		{wire.Turn_Result{outcome = wire.OUTCOME_CHANGED}, .Status_Ok},
		{wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING}, .Status_Unavailable},
		{wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "no"}, .Failure},
	}
	for c in cases {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, "x")
		_ = composer.submit(&v.c)
		composer.apply(&v.c, c.result)
		paint(&v)
		testing.expect_value(t, len(quads(&v, c.fill)), 1)
	}
}

@(test)
a_status_too_long_for_the_row_is_cut_with_an_ellipsis :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	composer.apply(&v.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = strings.repeat("long ", 40, context.temp_allocator)})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, ok := status_run(&v)
	if testing.expect(t, ok) {
		testing.expect(t, run.ellipsis)
		testing.expect(t, run.width <= g.status.w - tokens.STATUS_DOT - tokens.STATUS_GAP)
		testing.expect(t, strings.has_prefix(run.text, "Failed: long long"))
		testing.expect(t, len(run.text) < len("Failed: ") + 200)
	}
}

@(test)
text_longer_than_the_field_scrolls_to_keep_the_caret_in_view :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, strings.repeat("x", 100, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, _ := text_run(&v)
	testing.expect(t, run.x < g.text_x)
	carets := quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect(t, carets[0].rect.x >= g.text_x)
		testing.expect(t, carets[0].rect.x + carets[0].rect.w <= g.text_x + g.inner_width)
	}
	clip, has_clip := run.clip.?
	if testing.expect(t, has_clip) {
		testing.expect_value(t, clip.x, g.text_x)
		testing.expect_value(t, clip.w, g.inner_width)
	}

	composer.run_command(&v.c, .Move_Home)
	paint(&v)
	run, _ = text_run(&v)
	testing.expect_value(t, run.x, g.text_x)
}

@(test)
moving_the_caret_back_into_view_scrolls_only_as_far_as_needed :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, strings.repeat("x", 100, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run_at_end, _ := text_run(&v)
	// One step left is still in view, so the text does not move.
	composer.run_command(&v.c, .Move_Left)
	paint(&v)
	run, _ := text_run(&v)
	testing.expect_value(t, run.x, run_at_end.x)
	// Far enough left to leave the view, the caret lands on the left edge.
	for _ in 0 ..< 60 {
		composer.run_command(&v.c, .Move_Left)
	}
	paint(&v)
	carets := quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect_value(t, carets[0].rect.x, g.text_x)
	}
}

@(test)
a_click_places_the_caret_at_the_nearest_boundary :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "hello")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 10), 1)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 11), 2)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x - 20), 0)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 500), 5)
}

@(test)
a_click_lands_between_graphemes_never_inside_one :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	flag := "\U0001F1EF\U0001F1F5"
	type(&v.rig, strings.concatenate({"a", flag, "b"}, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	// The fixed measurer gives the flag two code points, so 14 wide: boundaries at 0, 7, 21 and 28.
	for x, i in ([?]f32{0, 7, 21, 28}) {
		offsets := [?]int{0, 1, 1 + len(flag), 2 + len(flag)}
		testing.expect_value(t, composer.offset_at(&v.c, g.text_x + x), offsets[i])
	}
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 16), 1 + len(flag))
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 12), 1)
}

@(test)
clicking_and_dragging_move_the_caret_and_the_selection :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "hello world")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.click(&v.c, g.text_x + 2 * ADVANCE)
	testing.expect_value(t, textfield.caret(&v.c.field), 2)
	testing.expect(t, !textfield.has_selection(&v.c.field))
	composer.drag(&v.c, g.text_x + 7 * ADVANCE)
	testing.expect_value(t, textfield.selected_text(&v.c.field), "llo w")
	composer.drag(&v.c, g.text_x)
	testing.expect_value(t, textfield.selected_text(&v.c.field), "he")
}

@(test)
a_click_ends_a_composition_in_progress_before_moving_the_caret :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "ab")
	composer.set_marked_text(&v.c, "ni", {2, 2})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.click(&v.c, g.text_x)
	testing.expect(t, !textfield.has_marked(&v.c.field))
	testing.expect_value(t, textfield.display(&v.c.field), "abni")
	testing.expect_value(t, textfield.caret(&v.c.field), 0)
}

@(test)
the_candidate_window_is_placed_at_the_range_being_composed :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "ab")
	composer.set_marked_text(&v.c, "にほ", {len("にほ"), len("にほ")})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	rect := composer.range_rect(&v.c, textfield.marked_range(&v.c.field))
	testing.expect_value(t, rect, layout.Rect{g.text_x + 2 * ADVANCE, g.text_top, 2 * ADVANCE, LINE})
	empty := composer.range_rect(&v.c, textfield.Range{1, 1})
	testing.expect_value(t, empty, layout.Rect{g.text_x + ADVANCE, g.text_top, 0, LINE})
}

// Counting_Measurer is the fixed measurer that counts how many times text is measured.
Counting_Measurer :: struct {
	fixed:  layout.Fixed_Measurer,
	widths: int,
}

counting_measurer :: proc(c: ^Counting_Measurer) -> layout.Measurer {
	inner := layout.fixed_measurer(&c.fixed)
	return layout.Measurer {
		data = c,
		width = proc(data: rawptr, text: string, style: tokens.Text_Style) -> f32 {
			c := (^Counting_Measurer)(data)
			c.widths += 1
			return layout.fixed_measurer(&c.fixed).width(&c.fixed, text, style)
		},
		fit = inner.fit,
		metrics = inner.metrics,
	}
}

@(test)
a_click_in_a_long_request_measures_a_few_times_not_once_per_character :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	counting := Counting_Measurer {
		fixed = v.fixed,
	}
	measurer := counting_measurer(&counting)
	composer.set_measurer(&v.c, measurer)
	long := strings.repeat("a", 4000)
	defer delete(long)
	type(&v.rig, long)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)

	counting.widths = 0
	got := composer.offset_at(&v.c, g.text_x + 70)
	// The field is scrolled to its end, so 70 points in is the scroll plus 70, and every character is 7 wide.
	want := int((v.c.scroll + 70) / ADVANCE + 0.5)
	testing.expect_value(t, got, want)
	testing.expectf(t, counting.widths <= 64, "a click on 4000 characters measured text %d times", counting.widths)
}
