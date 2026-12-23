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
the_composer_takes_a_field_and_a_status_row_only_while_it_has_a_status :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	g := composer.geometry(&v.c, WIDTH)
	field_height := LINE + 2 * tokens.FIELD_PADDING_Y
	testing.expect_value(t, g.field, layout.Rect{tokens.POPOVER_INSET, tokens.POPOVER_INSET, WIDTH - 2 * tokens.POPOVER_INSET, field_height})
	testing.expect_value(t, g.text_x, tokens.POPOVER_INSET + tokens.FIELD_PADDING_X)
	testing.expect_value(t, g.text_top, tokens.POPOVER_INSET + tokens.FIELD_PADDING_Y)
	testing.expect_value(t, g.baseline, g.text_top + 10)
	testing.expect_value(t, g.line_height, LINE)
	// With nothing to say there is no status row, so nothing is left between the field and what is under it.
	testing.expect(t, !composer.has_status(&v.c))
	testing.expect_value(t, g.height, g.field.y + field_height + tokens.POPOVER_INSET)
	testing.expect_value(t, composer.height(&v.c), g.height)
	idle := g.height

	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	g = composer.geometry(&v.c, WIDTH)
	testing.expect(t, composer.has_status(&v.c))
	testing.expect_value(t, g.status.y, g.field.y + field_height + tokens.FIELD_STATUS_GAP)
	testing.expect_value(t, g.status.h, LINE)
	testing.expect_value(t, g.height, g.status.y + LINE + tokens.POPOVER_INSET)
	testing.expect_value(t, composer.height(&v.c), g.height)
	testing.expect_value(t, g.height - idle, tokens.FIELD_STATUS_GAP + LINE)
}

@(test)
the_status_row_collapses_again_when_the_status_goes_empty :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	idle := composer.height(&v.c)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect(t, composer.height(&v.c) > idle)
	// A turn that changed something leaves the status empty, and the bar says what changed.
	composer.apply(&v.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = {{surface = wire.SURFACE_EXTENSION, name = "clock", kind = wire.CHANGE_CREATED}}})
	testing.expect(t, !composer.has_status(&v.c))
	testing.expect_value(t, composer.height(&v.c), idle)
	paint(&v)
	_, drawn := status_run(&v)
	testing.expect(t, !drawn)
}

@(test)
while_a_turn_is_busy_a_long_status_is_cut_to_one_line_so_progress_moves_nothing :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	working := composer.height(&v.c)
	composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = strings.repeat("long ", 40, context.temp_allocator)})
	testing.expect_value(t, composer.height(&v.c), working)
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, ok := status_run(&v)
	if testing.expect(t, ok) {
		testing.expect(t, run.ellipsis)
		testing.expect(t, run.x + run.width <= composer.stop_rect(&v.c).x - tokens.GAP)
		testing.expect_value(t, run.baseline, g.status.y + 10)
	}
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
a_running_request_is_legible_with_no_editing_caret :: proc(t: ^testing.T) {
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
		testing.expect_value(t, run.fill, draw.Fill.Text)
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
	// A turn that changed something has no status, so it draws no dot: the bar says what changed.
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	composer.apply(&v.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED})
	paint(&v)
	testing.expect_value(t, len(quads(&v, .Status_Ok)), 0)
}

@(test)
a_finished_turns_long_failure_wraps_in_full_under_the_field :: proc(t: ^testing.T) {
	// A failure is the last word on a turn and says how to recover, so the user must be able to read all of it.
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "x")
	_ = composer.submit(&v.c)
	composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	detail := "Claude Code is not signed in, or its credentials were rejected. Run \"claude\" in a terminal to sign in, then try again."
	composer.apply(&v.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = detail})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	text_x := g.status.x + tokens.STATUS_DOT + tokens.STATUS_GAP
	labels := make([dynamic]draw.Glyph_Run, context.temp_allocator)
	for run in runs(&v) {
		if run.style == .Label {
			append(&labels, run)
		}
	}
	testing.expect(t, len(labels) > 1)
	words := make([dynamic]string, context.temp_allocator)
	for run, i in labels {
		testing.expect(t, !run.ellipsis)
		testing.expect_value(t, run.x, text_x)
		testing.expect(t, run.x + run.width <= g.status.x + g.status.w)
		testing.expect_value(t, run.baseline, g.status.y + 10 + f32(i) * LINE)
		append(&words, run.text)
	}
	testing.expect_value(t, strings.join(words[:], " ", context.temp_allocator), composer.status(&v.c).text)
	testing.expect_value(t, g.status.h, f32(len(labels)) * LINE)
	testing.expect_value(t, g.height, g.status.y + g.status.h + tokens.POPOVER_INSET)
	testing.expect_value(t, composer.height(&v.c), g.height)
	// The dot stays beside the first line.
	dots := quads(&v, .Failure)
	if testing.expect_value(t, len(dots), 1) {
		testing.expect(t, dots[0].rect.y >= g.status.y && dots[0].rect.y + dots[0].rect.h <= g.status.y + LINE)
	}
}

@(test)
text_longer_than_the_field_wraps_and_keeps_the_caret_in_view :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, strings.repeat("x", 100, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	run, _ := text_run(&v)
	testing.expect_value(t, run.x, g.text_x)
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
moving_the_caret_back_to_the_start_scrolls_vertically :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, strings.repeat("x", 4000, context.temp_allocator))
	paint(&v)
	testing.expect(t, v.c.scroll > 0)
	at_end := v.c.scroll
	composer.run_command(&v.c, .Move_Left)
	paint(&v)
	testing.expect_value(t, v.c.scroll, at_end)
	composer.run_command(&v.c, .Move_Home)
	paint(&v)
	testing.expect_value(t, v.c.scroll, 0)
}

@(test)
a_click_places_the_caret_at_the_nearest_boundary :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "hello")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 10, g.text_top), 1)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 11, g.text_top), 2)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x - 20, g.text_top), 0)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 500, g.text_top), 5)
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
		testing.expect_value(t, composer.offset_at(&v.c, g.text_x + x, g.text_top), offsets[i])
	}
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 16, g.text_top), 1 + len(flag))
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x + 12, g.text_top), 1)
}

@(test)
clicking_and_dragging_move_the_caret_and_the_selection :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "hello world")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.click(&v.c, g.text_x + 2 * ADVANCE, g.text_top)
	testing.expect_value(t, textfield.caret(&v.c.field), 2)
	testing.expect(t, !textfield.has_selection(&v.c.field))
	composer.drag(&v.c, g.text_x + 7 * ADVANCE, g.text_top)
	testing.expect_value(t, textfield.selected_text(&v.c.field), "llo w")
	composer.drag(&v.c, g.text_x, g.text_top)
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
	composer.click(&v.c, g.text_x, g.text_top)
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
	fitted_bytes: int,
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
		fit = proc(data: rawptr, text: string, style: tokens.Text_Style, width: f32) -> int {
			c := (^Counting_Measurer)(data)
			c.fitted_bytes += len(text)
			return layout.fixed_measurer(&c.fixed).fit(&c.fixed, text, style, width)
		},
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
	got := composer.offset_at(&v.c, g.text_x + 70, g.text_top)
	// 4000 characters wrap into 87 lines of 46. The first visible line is 81; x=70 selects column 10.
	want := 3736
	testing.expect_value(t, got, want)
	testing.expectf(t, counting.widths <= 64, "a click on 4000 characters measured text %d times", counting.widths)
}

@(test)
soft_wrap_caret_affinity_survives_navigation_click_drag_and_ime_queries :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	type(&v.rig, strings.concatenate({strings.repeat("a", 40, context.temp_allocator), " ", strings.repeat("b", 10, context.temp_allocator), " ", strings.repeat("c", 40, context.temp_allocator)}, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.run_command(&v.c, .Move_Up)
	testing.expect_value(t, textfield.caret(&v.c.field), 52)
	testing.expect_value(t, composer.range_rect(&v.c, {52, 52}).y, g.text_top + LINE)
	paint(&v)
	carets := quads(&v, .Text)
	if testing.expect_value(t, len(carets), 1) {
		testing.expect_value(t, carets[0].rect.y, g.text_top + LINE)
	}
	composer.run_command(&v.c, .Move_Up)
	testing.expect_value(t, textfield.caret(&v.c.field), 40)
	composer.run_command(&v.c, .Select_Down)
	testing.expect_value(t, textfield.selection(&v.c.field), textfield.Range{40, 52})
	composer.run_command(&v.c, .Select_Down)
	testing.expect_value(t, textfield.selection(&v.c.field), textfield.Range{40, 92})
	composer.click(&v.c, g.text_x + 1000, g.text_top)
	testing.expect_value(t, textfield.caret(&v.c.field), 41)
	testing.expect_value(t, composer.first_rect_utf16(&v.c, {41, 41}).y, g.text_top)
	testing.expect_value(t, composer.first_rect_utf16(&v.c, {41, 42}).y, g.text_top + LINE)
	composer.drag(&v.c, g.text_x + 1000, g.text_top + LINE)
	testing.expect_value(t, textfield.selection(&v.c.field), textfield.Range{41, 52})
	testing.expect_value(t, composer.range_rect(&v.c, {52, 52}).y, g.text_top + LINE)
	composer.run_command(&v.c, .Move_Down)
	testing.expect_value(t, textfield.caret(&v.c.field), 63)
	composer.run_command(&v.c, .Move_Left)
	testing.expect_value(t, composer.range_rect(&v.c, {62, 62}).y, g.text_top + 2 * LINE)
}

@(test)
edits_that_keep_the_caret_preserve_its_visual_wrap_side :: proc(t: ^testing.T) {
	Case :: struct { action: string, select_forward: bool, length: int }
	for item in ([?]Case{
		{"deleteForward:", false, 99},
		{"deleteToEndOfLine:", false, 100},
		{"deleteToEndOfParagraph:", false, 46},
		{"deleteBackward:", true, 96},
		{"deleteWordBackward:", true, 96},
		{"deleteToBeginningOfLine:", true, 96},
		{"deleteToBeginningOfParagraph:", true, 96},
		{"delete-document-start", true, 96},
		{"cut", true, 96},
		{"insert", false, 100},
		{"mark", false, 100},
		{"cancel", false, 100},
	}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		composer.set_focused(&v.c, true)
		composer.paste_text(&v.c, strings.repeat("x", 100, context.temp_allocator))
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		if item.select_forward {
			composer.click(&v.c, g.text_x + 4 * ADVANCE, g.text_top + LINE)
			composer.drag(&v.c, g.text_x + 1000, g.text_top)
		} else {
			composer.click(&v.c, g.text_x + 1000, g.text_top)
		}
		testing.expect_value(t, textfield.caret(&v.c.field), 46)
		switch item.action {
		case "delete-document-start":
			composer.run_command(&v.c, .Delete_To_Start)
		case "cut":
			cut := composer.cut_text(&v.c)
			testing.expect_value(t, cut, "xxxx")
			delete(cut)
		case "insert":
			composer.insert_text_utf16(&v.c, "", nil)
		case "mark", "cancel":
			composer.set_marked_text_utf16(&v.c, "z" if item.action == "cancel" else "", {0, 0})
			if item.action == "cancel" { composer.cancel_marked_text(&v.c) }
		case:
			command, ok := composer.command_for_selector(item.action)
			if testing.expect(t, ok) { composer.run_command(&v.c, command) }
		}
		testing.expect_value(t, textfield.display(&v.c.field), strings.repeat("x", item.length, context.temp_allocator))
		testing.expect_value(t, textfield.caret(&v.c.field), 46)
		paint(&v)
		testing.expect_value(t, v.c.scroll, 0)
		testing.expect_value(t, composer.first_rect_utf16(&v.c, {46, 46}).y, g.text_top)
		carets := quads(&v, .Text)
		if testing.expect_value(t, len(carets), 1) {
			testing.expect_value(t, carets[0].rect.x, g.text_x + 46 * ADVANCE)
			testing.expect_value(t, carets[0].rect.y, g.text_top)
		}
		composer.run_command(&v.c, .Move_Up)
		testing.expect_value(t, textfield.caret(&v.c.field), 0)
	}
}

@(test)
rejected_insertions_preserve_wrap_affinity_at_the_size_limit :: proc(t: ^testing.T) {
	for marked in ([?]bool{false, true}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		composer.paste_text(&v.c, strings.repeat("x", textfield.MAX_BYTES, context.temp_allocator))
		paint(&v)
		composer.scroll_text(&v.c, -100000)
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		composer.click(&v.c, g.text_x + 1000, g.text_top)
		if marked {
			composer.set_marked_text_utf16(&v.c, "z", {1, 1})
		} else {
			composer.paste_text(&v.c, "z")
		}
		paint(&v)
		testing.expect_value(t, len(textfield.display(&v.c.field)), textfield.MAX_BYTES)
		testing.expect_value(t, textfield.caret(&v.c.field), 46)
		testing.expect(t, !textfield.has_marked(&v.c.field))
		testing.expect_value(t, composer.first_rect_utf16(&v.c, {46, 46}).y, g.text_top)
		composer.run_command(&v.c, .Move_Line_Start)
		testing.expect_value(t, textfield.caret(&v.c.field), 0)
	}
}

@(test)
accepted_insertions_clear_affinity_when_the_caret_moves :: proc(t: ^testing.T) {
	for marked in ([?]bool{false, true}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		composer.paste_text(&v.c, strings.repeat("x", 100, context.temp_allocator))
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		composer.click(&v.c, g.text_x + 1000, g.text_top)
		text := strings.repeat("z", 46, context.temp_allocator)
		if marked {
			composer.set_marked_text_utf16(&v.c, text, {46, 46})
		} else {
			composer.insert_text_utf16(&v.c, text, nil)
		}
		paint(&v)
		testing.expect_value(t, textfield.caret(&v.c.field), 92)
		testing.expect_value(t, composer.first_rect_utf16(&v.c, {92, 92}).y, g.text_top + 2 * LINE)
		testing.expect_value(t, textfield.display(&v.c.field), strings.concatenate({strings.repeat("x", 46, context.temp_allocator), text, strings.repeat("x", 54, context.temp_allocator)}, context.temp_allocator))
		if marked {
			composer.cancel_marked_text(&v.c)
			paint(&v)
			testing.expect_value(t, textfield.display(&v.c.field), strings.repeat("x", 100, context.temp_allocator))
			testing.expect_value(t, textfield.caret(&v.c.field), 46)
			testing.expect_value(t, composer.first_rect_utf16(&v.c, {46, 46}).y, g.text_top + LINE)
		}
	}
}

@(test)
negative_coordinates_navigate_above_the_scrolled_viewport :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	v.fixed.metrics = {ascent = 20, descent = 4}
	type(&v.rig, "0\n1\n2\n3\n4\n5\n6\n7\n8\n9")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.click(&v.c, g.text_x, g.text_top)
	testing.expect_value(t, textfield.caret(&v.c.field), 8)
	testing.expect_value(t, composer.offset_at(&v.c, g.text_x, g.text_top - g.line_height), 6)
	composer.run_command(&v.c, .Move_Up)
	testing.expect_value(t, textfield.caret(&v.c.field), 6)
	paint(&v)
	testing.expect_value(t, v.c.scroll, 3 * g.line_height)
}

@(test)
line_paragraph_and_document_commands_respect_their_boundaries :: proc(t: ^testing.T) {
	Case :: struct { selector: string, caret: int, selected: string, text: string }
	text := strings.concatenate({"abc\r\n", strings.repeat("x", 70, context.temp_allocator), "\rdef"}, context.temp_allocator)
	cases := [?]Case {
		{"moveToBeginningOfLine:", 51, "", text},
		{"moveToLeftEndOfLine:", 51, "", text},
		{"moveToEndOfLine:", 75, "", text},
		{"moveToRightEndOfLine:", 75, "", text},
		{"moveToBeginningOfParagraph:", 5, "", text},
		{"moveToEndOfParagraph:", 75, "", text},
		{"moveToBeginningOfDocument:", 0, "", text},
		{"moveToEndOfDocument:", 79, "", text},
		{"moveToBeginningOfLineAndModifySelection:", 51, "xxxxxxxxx", text},
		{"moveToEndOfLineAndModifySelection:", 75, "xxxxxxxxxxxxxxx", text},
		{"moveToBeginningOfParagraphAndModifySelection:", 5, strings.repeat("x", 55, context.temp_allocator), text},
		{"moveToEndOfParagraphAndModifySelection:", 75, "xxxxxxxxxxxxxxx", text},
		{"moveToBeginningOfDocumentAndModifySelection:", 0, text[:60], text},
		{"moveToEndOfDocumentAndModifySelection:", 79, text[60:], text},
		{"deleteToBeginningOfLine:", 51, "", strings.concatenate({text[:51], text[60:]}, context.temp_allocator)},
		{"deleteToEndOfLine:", 60, "", strings.concatenate({text[:60], text[75:]}, context.temp_allocator)},
		{"deleteToBeginningOfParagraph:", 5, "", strings.concatenate({text[:5], text[60:]}, context.temp_allocator)},
		{"deleteToEndOfParagraph:", 60, "", strings.concatenate({text[:60], text[75:]}, context.temp_allocator)},
	}
	for item in cases {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, text)
		paint(&v)
		textfield.set_caret_at(&v.c.field, 60)
		command, ok := composer.command_for_selector(item.selector)
		if !testing.expectf(t, ok, "%s", item.selector) { continue }
		composer.run_command(&v.c, command)
		testing.expect_value(t, textfield.caret(&v.c.field), item.caret)
		testing.expect_value(t, composer.selected_text(&v.c), item.selected)
		testing.expect_value(t, textfield.display(&v.c.field), item.text)
	}
}

@(test)
line_deletion_keeps_other_lines_and_waits_for_composition_and_running_turns :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "abc\ndef")
	paint(&v)
	command, _ := composer.command_for_selector("deleteToBeginningOfLine:")
	composer.run_command(&v.c, command)
	testing.expect_value(t, textfield.display(&v.c.field), "abc\n")
	composer.run_command(&v.c, command)
	testing.expect_value(t, textfield.display(&v.c.field), "abc\n")
	composer.set_marked_text(&v.c, "日本", {6, 6})
	composer.run_command(&v.c, command)
	testing.expect_value(t, textfield.display(&v.c.field), "abc\n日本")
	testing.expect(t, textfield.has_marked(&v.c.field))
	composer.unmark_text(&v.c)
	composer.run_command(&v.c, .Select_All)
	composer.run_command(&v.c, command)
	testing.expect_value(t, textfield.display(&v.c.field), "")
	type(&v.rig, "abc\ndef")
	_ = composer.submit(&v.c)
	composer.run_command(&v.c, command)
	testing.expect_value(t, textfield.display(&v.c.field), "abc\ndef")
}

@(test)
maximum_multiline_paste_stays_usable_and_can_be_stopped :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, strings.repeat("a\n", 32768, context.temp_allocator))
	paint(&v)
	// With nothing to say there is no status row under the field.
	testing.expect_value(t, composer.height(&v.c), 6 * LINE + 2 * tokens.FIELD_PADDING_Y + 2 * tokens.POPOVER_INSET)
	composer.run_command(&v.c, .Move_Up)
	testing.expect_value(t, textfield.caret(&v.c.field), 65534)
	testing.expect(t, composer.submit(&v.c))
	paint(&v)
	button := composer.stop_rect(&v.c)
	testing.expect(t, composer.press_stop(&v.c, button.x + button.w / 2, button.y + button.h / 2))
	testing.expect_value(t, v.stops, 1)
}

@(test)
stop_is_a_compact_pill_centered_on_the_status_line :: proc(t: ^testing.T) {
	for state in ([?]composer.State{.Running, .Stopping}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, "request")
		_ = composer.submit(&v.c)
		composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
		if state == .Stopping { _ = composer.stop(&v.c) }
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		button := composer.stop_rect(&v.c)
		// Only a hair taller than the status line, centered on it, and clear of the field above.
		testing.expect_value(t, button.h, g.status_line + 2 * tokens.BADGE_PADDING_Y)
		testing.expect_value(t, button.y + button.h / 2, g.status.y + g.status_line / 2)
		testing.expect(t, button.y >= g.field.y + g.field.h)
		testing.expect_value(t, button.x + button.w, g.text_x + g.inner_width)
		fills := quads(&v, .Badge)
		if testing.expect_value(t, len(fills), 1) {
			testing.expect_value(t, fills[0].rect, button)
			testing.expect_value(t, fills[0].radius, tokens.BADGE_RADIUS)
		}
		// The label sits on the status text's baseline, so the two read as one row.
		for run in runs(&v) {
			if run.text == "Stop" {
				testing.expect_value(t, run.baseline, g.status.y + g.status_ascent)
				testing.expect_value(t, run.x, button.x + tokens.BUTTON_PADDING_X)
			}
		}
	}
}

@(test)
quit_warning_fits_beside_stop_in_every_busy_state :: proc(t: ^testing.T) {
	// Quit must explain the refusal in full at the standard popover width, even with Stop beside it.
	for state in ([?]composer.State{.Sending, .Running, .Stopping}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, "request")
		_ = composer.submit(&v.c)
		if state != .Sending { composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED}) }
		if state == .Stopping { _ = composer.stop(&v.c) }
		composer.quit_refused(&v.c)
		paint(&v)
		run, ok := status_run(&v)
		if testing.expect(t, ok) {
			testing.expect_value(t, run.text, "Wait for the turn before quitting")
			testing.expect(t, !run.ellipsis)
			testing.expect(t, run.x + run.width <= composer.stop_rect(&v.c).x - tokens.GAP)
		}
		testing.expect_value(t, composer.state(&v.c), state)
	}
}

@(test)
busy_status_draws_only_status_and_stop_labels :: proc(t: ^testing.T) {
	for state in ([?]composer.State{.Sending, .Running, .Stopping}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, "request")
		_ = composer.submit(&v.c)
		if state != .Sending { composer.apply(&v.c, wire.Turn_Status{state = wire.TURN_ACCEPTED}) }
		if state == .Stopping { _ = composer.stop(&v.c) }
		paint(&v)
		labels := 0
		for run in runs(&v) {
			if run.style == .Label {
				labels += 1
				testing.expect(t, run.text == composer.status(&v.c).text || run.text == "Stop")
			}
		}
		testing.expect_value(t, labels, 2)
	}
}

@(test)
selection_starting_at_a_soft_wrap_does_not_highlight_the_preceding_row :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, strings.repeat("x", 70, context.temp_allocator))
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	composer.click(&v.c, g.text_x, g.text_top + LINE)
	composer.run_command(&v.c, .Select_Right)
	paint(&v)
	highlights := quads(&v, .Selection)
	if testing.expect_value(t, len(highlights), 1) {
		testing.expect_value(t, highlights[0].rect.y, g.text_top + LINE)
	}
}

@(test)
layout_measurement_work_is_bounded_for_maximum_pastes :: proc(t: ^testing.T) {
	for text in ([?]string{strings.repeat("x", 65536, context.temp_allocator), strings.repeat("a\n", 32768, context.temp_allocator), strings.repeat("a\u2028", 16384, context.temp_allocator), strings.repeat("a\u2029", 16384, context.temp_allocator)}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		counting := Counting_Measurer{fixed = v.fixed}
		composer.set_measurer(&v.c, counting_measurer(&counting))
		type(&v.rig, text)
		paint(&v)
		testing.expectf(t, counting.fitted_bytes <= 4 * len(text), "layout measured %d bytes for %d input bytes", counting.fitted_bytes, len(text))
	}
}

@(test)
retained_breaks_share_visual_rows_and_atomic_caret_geometry :: proc(t: ^testing.T) {
	for separator in ([?]string{"\r", "\n", "\r\n", "\u2028", "\u2029"}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		composer.set_focused(&v.c, true)
		text := strings.concatenate({"abc", separator, "def"}, context.temp_allocator)
		type(&v.rig, text)
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		testing.expect_value(t, g.field.h, 2 * LINE + 2 * tokens.FIELD_PADDING_Y)
		body := make([dynamic]string, context.temp_allocator)
		for run in runs(&v) {
			if run.style == .Body { append(&body, run.text) }
		}
		if testing.expect_value(t, len(body), 2) {
			testing.expect_value(t, body[0], "abc")
			testing.expect_value(t, body[1], "def")
		}
		next := 3 + len(separator)
		testing.expect_value(t, composer.range_rect(&v.c, {3, 3}).y, g.text_top)
		testing.expect_value(t, composer.range_rect(&v.c, {next, next}).y, g.text_top + LINE)
		testing.expect_value(t, composer.first_rect_utf16(&v.c, {3, 3}).y, g.text_top)
		next_utf16 := 5 if separator == "\r\n" else 4
		testing.expect_value(t, composer.first_rect_utf16(&v.c, {next_utf16, next_utf16}).y, g.text_top + LINE)
		composer.click(&v.c, g.text_x + 1000, g.text_top)
		testing.expect_value(t, textfield.caret(&v.c.field), 3)
		composer.run_command(&v.c, .Move_Right)
		testing.expect_value(t, textfield.caret(&v.c.field), next)
		composer.run_command(&v.c, .Move_Left)
		testing.expect_value(t, textfield.caret(&v.c.field), 3)
		composer.run_command(&v.c, .Move_Down)
		testing.expect_value(t, textfield.caret(&v.c.field), len(text))
		composer.run_command(&v.c, .Move_Up)
		testing.expect_value(t, textfield.caret(&v.c.field), 3)
		composer.drag(&v.c, g.text_x, g.text_top + LINE)
		testing.expect_value(t, composer.selected_text(&v.c), separator)
		paint(&v)
		highlights := quads(&v, .Selection)
		if testing.expect_value(t, len(highlights), 1) {
			testing.expect_value(t, highlights[0].rect.y, g.text_top)
		}
		composer.run_command(&v.c, .Delete_Backward)
		testing.expect_value(t, textfield.display(&v.c.field), "abcdef")
		paint(&v)
		testing.expect_value(t, composer.geometry(&v.c, WIDTH).field.h, LINE + 2 * tokens.FIELD_PADDING_Y)
	}
}

@(test)
paragraph_commands_distinguish_line_and_paragraph_separators :: proc(t: ^testing.T) {
	for separator in ([?]string{"\r", "\n", "\r\n", "\u2028", "\u2029"}) {
		text := strings.concatenate({"abc", separator, "def"}, context.temp_allocator)
		prefix := strings.concatenate({"abc", separator}, context.temp_allocator)
		paragraph_start := 0 if separator == "\u2028" else len(prefix)
		paragraph_end := len(text) if separator == "\u2028" else 3
		Case :: struct { selector: string, from: int, to: int, selected: string, text: string }
		cases := [?]Case {
			{"moveToBeginningOfParagraph:", len(text), paragraph_start, "", text},
			{"moveToEndOfParagraph:", 0, paragraph_end, "", text},
			{"moveToBeginningOfParagraphAndModifySelection:", len(text), paragraph_start, text[paragraph_start:], text},
			{"moveToEndOfParagraphAndModifySelection:", 0, paragraph_end, text[:paragraph_end], text},
			{"deleteToBeginningOfParagraph:", len(text), paragraph_start, "", text[:paragraph_start]},
			{"deleteToEndOfParagraph:", 0, 0, "", text[paragraph_end:]},
			{"moveToBeginningOfLine:", len(text), len(prefix), "", text},
			{"moveToEndOfLine:", 0, 3, "", text},
			{"moveToBeginningOfParagraph:", 0, 0, "", text},
			{"moveToEndOfParagraph:", len(text), len(text), "", text},
			{"deleteToBeginningOfParagraph:", paragraph_start, paragraph_start, "", text},
			{"deleteToEndOfParagraph:", paragraph_end, paragraph_end, "", text},
		}
		for item in cases {
			v: View_Rig
			view_setup(&v)
			defer view_teardown(&v)
			type(&v.rig, text)
			paint(&v)
			textfield.set_caret_at(&v.c.field, item.from)
			command, ok := composer.command_for_selector(item.selector)
			if !testing.expect(t, ok) { continue }
			composer.run_command(&v.c, command)
			testing.expect_value(t, textfield.caret(&v.c.field), item.to)
			testing.expect_value(t, composer.selected_text(&v.c), item.selected)
			testing.expect_value(t, textfield.display(&v.c.field), item.text)
		}
	}
}

@(test)
consecutive_and_trailing_breaks_grow_and_scroll_without_changing_the_request :: proc(t: ^testing.T) {
	for separator in ([?]string{"\r", "\n", "\r\n", "\u2028", "\u2029"}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		text := strings.concatenate({separator, "abc", separator, separator}, context.temp_allocator)
		type(&v.rig, text)
		paint(&v)
		testing.expect_value(t, composer.geometry(&v.c, WIDTH).field.h, 4 * LINE + 2 * tokens.FIELD_PADDING_Y)
		composer.run_command(&v.c, .Select_Up)
		testing.expect_value(t, composer.selected_text(&v.c), separator)
		composer.run_command(&v.c, .Select_All)
		text = strings.concatenate({"first", strings.repeat(separator, 8, context.temp_allocator), "last"}, context.temp_allocator)
		composer.paste_text(&v.c, text)
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		testing.expect_value(t, g.field.h, 6 * LINE + 2 * tokens.FIELD_PADDING_Y)
		testing.expect_value(t, v.c.scroll, 3 * LINE)
		testing.expect_value(t, composer.range_rect(&v.c, {len(text), len(text)}).y, g.text_top + 5 * LINE)
		composer.scroll_text(&v.c, -10000)
		paint(&v)
		testing.expect_value(t, v.c.scroll, 0)
		first, ok := text_run(&v)
		if testing.expect(t, ok) { testing.expect_value(t, first.text, "first") }
		testing.expect(t, composer.submit(&v.c))
		testing.expect_value(t, v.sent[0], text)
	}
}

@(test)
soft_wrap_affinity_survives_both_unicode_hard_breaks :: proc(t: ^testing.T) {
	for separator in ([?]string{"\u2028", "\u2029"}) {
		v: View_Rig
		view_setup(&v)
		defer view_teardown(&v)
		type(&v.rig, strings.concatenate({strings.repeat("a", 60, context.temp_allocator), separator, "end"}, context.temp_allocator))
		paint(&v)
		g := composer.geometry(&v.c, WIDTH)
		composer.click(&v.c, g.text_x + 1000, g.text_top)
		testing.expect_value(t, textfield.caret(&v.c.field), 46)
		testing.expect_value(t, composer.range_rect(&v.c, {46, 46}).y, g.text_top)
		composer.run_command(&v.c, .Move_Down)
		testing.expect_value(t, textfield.caret(&v.c.field), 60)
		testing.expect_value(t, composer.range_rect(&v.c, {60, 60}).y, g.text_top + LINE)
		composer.run_command(&v.c, .Move_Down)
		testing.expect_value(t, textfield.caret(&v.c.field), 66)
		testing.expect_value(t, composer.range_rect(&v.c, {66, 66}).y, g.text_top + 2 * LINE)
		composer.run_command(&v.c, .Move_Up)
		testing.expect_value(t, textfield.caret(&v.c.field), 60)
		composer.run_command(&v.c, .Move_Up)
		testing.expect_value(t, textfield.caret(&v.c.field), 46)
	}
}

@(test)
empty_paragraph_commands_stay_empty :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	for command in ([?]textfield.Command{.Move_Paragraph_Start, .Move_Paragraph_End, .Select_Paragraph_Start, .Select_Paragraph_End, .Delete_Paragraph_Start, .Delete_Paragraph_End}) {
		composer.run_command(&v.c, command)
		testing.expect_value(t, textfield.display(&v.c.field), "")
		testing.expect_value(t, textfield.caret(&v.c.field), 0)
	}
}
