package draw_test

import "core:testing"
import "../../shell/draw"
import "../../shell/layout"

@(test)
the_recording_painter_keeps_the_last_draw_list_and_counts :: proc(t: ^testing.T) {
	r: draw.Recording_Painter
	defer draw.destroy_recording(&r)
	painter := draw.recording_painter(&r)

	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, 10, 10})
	append(&list.ops, draw.Quad{rect = {0, 0, 10, 10}, fill = .Card})
	painter.paint(painter.data, list)

	testing.expect_value(t, r.frames, 1)
	testing.expect_value(t, r.ops, 1)
	testing.expect_value(t, len(r.last.list.damage), 1)
	testing.expect_value(t, len(r.last.list.ops), 1)

	draw.clear(&list)
	append(&list.ops, draw.Quad{rect = {1, 2, 3, 4}, fill = .Badge}, draw.Quad{rect = {5, 6, 7, 8}, fill = .Button})
	painter.paint(painter.data, list)
	testing.expect_value(t, r.frames, 2)
	testing.expect_value(t, r.ops, 3)
	testing.expect_value(t, len(r.last.list.ops), 2)
	testing.expect_value(t, len(r.last.list.damage), 0)
}

@(test)
the_recording_owns_its_text_and_paths :: proc(t: ^testing.T) {
	r: draw.Recording_Painter
	defer draw.destroy_recording(&r)
	painter := draw.recording_painter(&r)

	text := make([]byte, 3)
	copy(text, "abc")
	points := make([]draw.Point, 2)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.ops, draw.Glyph_Run{text = string(text), width = 21}, draw.Path{points = points})
	painter.paint(painter.data, list)

	// The caller reuses its buffers after painting; what was recorded must not change.
	text[0] = 'z'
	delete(text)
	delete(points)

	run, is_run := r.last.list.ops[0].(draw.Glyph_Run)
	testing.expect(t, is_run)
	testing.expect_value(t, run.text, "abc")
	path, is_path := r.last.list.ops[1].(draw.Path)
	testing.expect(t, is_path)
	testing.expect_value(t, len(path.points), 2)
}

@(test)
a_draw_list_clears_for_reuse :: proc(t: ^testing.T) {
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, 1, 1})
	append(&list.ops, draw.Quad{})
	draw.clear(&list)
	testing.expect_value(t, len(list.damage), 0)
	testing.expect_value(t, len(list.ops), 0)
}

@(test)
a_quad_is_square_unbordered_and_unclipped_until_asked :: proc(t: ^testing.T) {
	q := draw.Quad{rect = {1, 2, 3, 4}, fill = .Card}
	testing.expect_value(t, q.radius, 0)
	testing.expect_value(t, q.border, 0)
	_, clipped := q.clip.?
	testing.expect(t, !clipped)
}

@(test)
every_fill_role_has_a_token_color :: proc(t: ^testing.T) {
	for fill in draw.Fill {
		color := draw.fill_color(fill)
		testing.expectf(t, color.a > 0, "%v has no color", fill)
	}
}
