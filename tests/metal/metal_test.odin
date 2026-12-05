#+build darwin
package metal_test

import "core:testing"
import "core:slice"
import CA "vendor:darwin/QuartzCore"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/metal"
import "../../shell/retained"
import "../../shell/tokens"
import "../treegen"

WIDTH :: f32(160)
HEIGHT :: f32(100)

@(test)
fractional_button_updates_preserve_unchanged_neighbors :: proc(t: ^testing.T) {
	for scale in ([?]f32{1, 2}) {
		p, ok := make_painter(t, scale)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		measurer := layout.Fixed_Measurer{advance = 10, metrics = {ascent = 10.5, descent = 3}}
		store: retained.Store
		retained.init(&store, layout.fixed_measurer(&measurer), WIDTH)
		defer retained.destroy(&store)
		retained.set_visible(&store, true)
		specs := []treegen.Spec{
			{key = 1, kind = .Box, parent = -1},
			{key = 2, kind = .Button, parent = 0, text = "a"},
			{key = 3, kind = .Button, parent = 0, text = "b"},
			{key = 4, kind = .Button, parent = 0, text = "c"},
		}
		encoded := treegen.encode(specs)
		retained.put(&store, "buttons", encoded)
		delete(encoded)
		testing.expect(t, retained.paint(&store, metal.painter(&p), scale))
		before := make([]byte, p.width * p.height * 4)
		after := make([]byte, len(before))
		defer delete(before)
		defer delete(after)
		testing.expect(t, metal.read_pixels(&p, before))
		if scale == 1 {
			expect_near(t, pixel(before, p.width, 10 + int(tokens.POPOVER_INSET), 21), {182, 86, 19, 191})
		}
		for changed in 0 ..< 3 {
			specs[changed + 1].text = "x"
			encoded = treegen.encode(specs)
			retained.put(&store, "buttons", encoded)
			delete(encoded)
			testing.expect(t, retained.paint(&store, metal.painter(&p), scale))
			testing.expect(t, metal.read_pixels(&p, after))
			testing.expect(t, slice.equal(before, after), "partial update changed unchanged quad pixels")
		}
	}
}

@(test)
every_fill_role_has_a_renderer_color :: proc(t: ^testing.T) {
	for fill in draw.Fill {
		color := metal.fill_color(fill, .Light)
		testing.expectf(t, color.a > 0, "%v has no color", fill)
	}
}

@(test)
borders_cover_the_fill_when_either_inset_dimension_is_nonpositive :: proc(t: ^testing.T) {
	for scale in ([]f32{1, 2}) {
		p, ok := make_painter(t, scale)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		list: draw.Draw_List
		defer draw.destroy(&list)
		pixels := make([]byte, p.width * p.height * 4)
		defer delete(pixels)
		rects := [3]layout.Rect{{10, 10, 5, 20}, {30, 10, 20, 5}, {60, 10, 5, 5}}
		for border in ([]f32{2.5, 3}) {
			for radius in ([]f32{0, 2.5}) {
				draw.clear(&list)
				append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
				for rect in rects {
					append(&list.ops, draw.Quad{rect = rect, fill = .Button, radius = radius, border = border, border_fill = .Status_Ok})
				}
				append(&list.ops, draw.Quad{rect = {100, 50, 20, 20}, fill = .Button, radius = radius, border = border, border_fill = .Status_Ok})
				metal.paint(&p, list)
				testing.expect(t, metal.read_pixels(&p, pixels))
				for rect in rects {
					x := int((rect.x + rect.w / 2) * scale)
					y := int((rect.y + rect.h / 2) * scale)
					expect_near(t, pixel(pixels, p.width, x, y), {89, 184, 51, 255})
				}
				expect_near(t, pixel(pixels, p.width, int(110 * scale), int(60 * scale)), {242, 115, 26, 255})
				testing.expect_value(t, pixel(pixels, p.width, 5, 5), [4]u8{})
			}
		}
	}
}

// pixel is the premultiplied BGRA pixel at x, y of a canvas read back at width pixels per row.
pixel :: proc(pixels: []byte, width, x, y: int) -> [4]u8 {
	i := (y * width + x) * 4
	return {pixels[i], pixels[i + 1], pixels[i + 2], pixels[i + 3]}
}

// expect_near checks a pixel against a color, allowing one level for rounding in the blend.
expect_near :: proc(t: ^testing.T, got, want: [4]u8) {
	for c in 0 ..< 4 {
		testing.expectf(t, abs(int(got[c]) - int(want[c])) <= 1, "pixel %v, want %v", got, want)
	}
}

// make_painter makes an offscreen painter, failing the test when the machine has no Metal device.
make_painter :: proc(t: ^testing.T, scale: f32) -> (p: metal.Painter, ok: bool) {
	ok = metal.init(&p, WIDTH, HEIGHT, scale)
	testing.expect(t, ok, "no Metal device, or the shaders do not build")
	return
}

// scene is a fixed draw list that uses every quad feature: rounded corners, borders, clips, translucent overlap, and
// rects off the pixel grid. It lists a glyph run too, which a painter with no text engine skips.
scene :: proc(list: ^draw.Draw_List) {
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops,
		draw.Quad{rect = {8, 8, 144, 84}, fill = .Card, radius = 10, border = 1, border_fill = .Progress_Fill},
		draw.Quad{rect = {16, 16, 40, 14}, fill = .Badge, radius = 7},
		draw.Quad{rect = {104, 16, 40, 20}, fill = .Button, radius = 6, border = 2, border_fill = .Status_Ok},
		draw.Quad{rect = {16, 44, 128, 6}, fill = .Progress_Track, radius = 3},
		draw.Quad{rect = {16, 44, 96, 6}, fill = .Progress_Fill, radius = 3, clip = layout.Rect{16, 44, 64, 6}},
		draw.Quad{rect = {16, 62, 8, 8}, fill = .Status_Ok, radius = 4},
		draw.Quad{rect = {30, 62, 8, 8}, fill = .Status_Unavailable, radius = 4},
		draw.Quad{rect = {44, 62, 8, 8}, fill = .Status_Sign_In_Required, radius = 4},
		draw.Quad{rect = {58, 62, 8, 8}, fill = .Status_Stale, radius = 4, border = 1, border_fill = .Status_Unavailable},
		draw.Quad{rect = {100.5, 60.5, 30, 20}, fill = .Button, radius = 4},
		draw.Quad{rect = {110.25, 66.25, 30, 14}, fill = .Badge},
		draw.Glyph_Run{text = "skipped", width = 49},
	)
}

@(test)
the_scene_matches_its_reference_at_1x :: proc(t: ^testing.T) {
	expect_reference(t, 1, "scene@1x.png")
}

@(test)
the_scene_matches_its_reference_at_2x :: proc(t: ^testing.T) {
	expect_reference(t, 2, "scene@2x.png")
}

expect_reference :: proc(t: ^testing.T, scale: f32, name: string) {
	p, ok := make_painter(t, scale)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	scene(&list)
	metal.paint(&p, list)

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	compare_reference(t, name, pixels, p.width, p.height)
}

@(test)
corners_borders_and_clips_paint_where_they_should :: proc(t: ^testing.T) {
	p, ok := make_painter(t, 2)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops,
		// A button-colored rounded quad with a 2 point border in another color.
		draw.Quad{rect = {10, 10, 40, 40}, fill = .Button, radius = 12, border = 2, border_fill = .Status_Ok},
		// The same quad cut to its left half.
		draw.Quad{rect = {60, 10, 40, 40}, fill = .Status_Ok, clip = layout.Rect{60, 10, 20, 40}},
	)
	metal.paint(&p, list)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))

	// The corner is rounded away, the center is the fill, and the edge midpoint is the border.
	testing.expect_value(t, pixel(pixels, p.width, 20, 20), [4]u8{})
	center := pixel(pixels, p.width, 60, 60)
	expect_near(t, center, {242, 115, 26, 255})
	edge := pixel(pixels, p.width, 20 + 20, 20 + 1)
	expect_near(t, edge, {89, 184, 51, 255})
	// Outside the shape stays empty.
	testing.expect_value(t, pixel(pixels, p.width, 5, 5), [4]u8{})

	// The clip keeps the left half and nothing of the right.
	expect_near(t, pixel(pixels, p.width, 130, 60), {89, 184, 51, 255})
	testing.expect_value(t, pixel(pixels, p.width, 170, 60), [4]u8{})
}

@(test)
a_frame_confined_to_one_region_encodes_only_that_region :: proc(t: ^testing.T) {
	p, ok := make_painter(t, 2)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	scene(&list)
	metal.paint(&p, list)
	before := make([]byte, p.width * p.height * 4)
	defer delete(before)
	testing.expect(t, metal.read_pixels(&p, before))
	first := p.counters
	testing.expect_value(t, first.passes, 1)
	testing.expect_value(t, first.pixels, p.width * p.height)

	// The ops cover the whole window, the damage a 20 by 10 point corner: only that corner may change.
	draw.clear(&list)
	append(&list.damage, layout.Rect{100, 60, 20, 10})
	append(&list.ops, draw.Quad{rect = {0, 0, WIDTH, HEIGHT}, fill = .Status_Stale})
	metal.paint(&p, list)
	after := make([]byte, p.width * p.height * 4)
	defer delete(after)
	testing.expect(t, metal.read_pixels(&p, after))

	testing.expect_value(t, p.counters.frames, 2)
	testing.expect_value(t, p.counters.passes - first.passes, 1)
	testing.expect_value(t, p.counters.pixels - first.pixels, 40 * 20)
	testing.expect_value(t, p.counters.quads - first.quads, 1)
	changed := 0
	for y in 0 ..< p.height {
		for x in 0 ..< p.width {
			inside := x >= 200 && x < 240 && y >= 120 && y < 140
			same := pixel(before, p.width, x, y) == pixel(after, p.width, x, y)
			if inside {
				expect_near(t, pixel(after, p.width, x, y), {51, 191, 230, 255})
			} else if !same {
				changed += 1
			}
		}
	}
	testing.expect_value(t, changed, 0)
}

@(test)
overlapping_damage_rects_paint_their_overlap_once :: proc(t: ^testing.T) {
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, 20, 20}, layout.Rect{10, 10, 20, 20})
	append(&list.ops, draw.Quad{rect = {0, 0, 40, 40}, fill = .Card})
	metal.paint(&p, list)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	testing.expect_value(t, p.counters.passes, 2)
	// A translucent fill blended twice would differ from the fill painted once.
	testing.expect_value(t, pixel(pixels, p.width, 15, 15), pixel(pixels, p.width, 5, 5))
}

@(test)
glyph_runs_paths_and_images_are_skipped_without_error :: proc(t: ^testing.T) {
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	points := []draw.Point{{0, 0}, {10, 0}, {10, 10}}
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops, draw.Glyph_Run{text = "hello", width = 35}, draw.Path{points = points, closed = true}, draw.Image{rect = {0, 0, 10, 10}, id = 1})
	metal.paint(&p, list)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	testing.expect_value(t, p.counters.skipped, 3)
	testing.expect_value(t, p.counters.quads, 0)
	for b in pixels {
		testing.expect_value(t, b, 0)
	}
}

@(test)
new_and_resized_canvases_are_transparent_outside_partial_damage :: proc(t: ^testing.T) {
	for scale in ([]f32{1, 2}) {
		p, ok := make_painter(t, scale)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		backend := metal.painter(&p)
		list: draw.Draw_List
		defer draw.destroy(&list)
		for resized in 0 ..< 2 {
			if resized == 1 {
				metal.resize(&p, WIDTH / 2, HEIGHT / 2, scale)
			}
			pixels := make([]byte, p.width * p.height * 4)
			defer delete(pixels)
			testing.expect(t, metal.read_pixels(&p, pixels))
			for b in pixels {
				testing.expect_value(t, b, 0)
			}
			draw.clear(&list)
			small_list(&list)
			backend.paint(backend.data, list)
			testing.expect(t, metal.read_pixels(&p, pixels))
			expect_near(t, pixel(pixels, p.width, 5, 5), {153, 153, 153, 153})
			for y in 0 ..< p.height {
				for x in 0 ..< p.width {
					if x >= int(20 * scale) || y >= int(20 * scale) {
						testing.expect_value(t, pixel(pixels, p.width, x, y), [4]u8{})
					}
				}
			}
		}
	}
}

@(test)
translucent_borders_composite_over_the_fill :: proc(t: ^testing.T) {
	for scale in ([]f32{1, 2}) {
		p, ok := make_painter(t, scale)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		list: draw.Draw_List
		defer draw.destroy(&list)
		append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
		append(&list.ops,
			draw.Quad{rect = {10, 10, 40, 40}, fill = .Button, radius = 8, border = 2, border_fill = .Badge},
			draw.Quad{rect = {60, 10, 40, 40}, fill = .Card, border = 2, border_fill = .Badge},
		)
		metal.paint(&p, list)
		pixels := make([]byte, p.width * p.height * 4)
		defer delete(pixels)
		testing.expect(t, metal.read_pixels(&p, pixels))
		expect_near(t, pixel(pixels, p.width, int(30 * scale), int(10 * scale)), {222, 112, 37, 255})
		expect_near(t, pixel(pixels, p.width, int(30 * scale), int(30 * scale)), {242, 115, 26, 255})
		expect_near(t, pixel(pixels, p.width, int(80 * scale), int(10 * scale)), {148, 144, 142, 171})
		expect_near(t, pixel(pixels, p.width, int(80 * scale), int(30 * scale)), {153, 153, 153, 153})
	}
}

@(test)
nonpositive_quad_dimensions_draw_nothing :: proc(t: ^testing.T) {
	for scale in ([]f32{1, 2}) {
		p, ok := make_painter(t, scale)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		list: draw.Draw_List
		defer draw.destroy(&list)
		append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
		for rect in ([]layout.Rect{{42.5, 12, 0, 18}, {12, 42.5, 18, 0}, {42.5, 12, -0.25, 18}, {12, 42.5, 18, -0.25}}) {
			append(&list.ops, draw.Quad{rect = rect, fill = .Button, radius = 2, border = 1, border_fill = .Badge})
		}
		metal.paint(&p, list)
		pixels := make([]byte, p.width * p.height * 4)
		defer delete(pixels)
		testing.expect(t, metal.read_pixels(&p, pixels))
		testing.expect_value(t, p.counters.quads, 0)
		for b in pixels {
			testing.expect_value(t, b, 0)
		}
	}
}

// Fake_Link is a display link that only counts.
Fake_Link :: struct {
	starts, stops: int,
}

fake_link :: proc(f: ^Fake_Link) -> metal.Display_Link {
	return {
		data = f,
		start = proc(data: rawptr) {
			(^Fake_Link)(data).starts += 1
		},
		stop = proc(data: rawptr) {
			(^Fake_Link)(data).stops += 1
		},
	}
}

attached_painter :: proc(t: ^testing.T, link: ^Fake_Link) -> (p: metal.Painter, ok: bool) {
	p, ok = make_painter(t, 2)
	if ok {
		metal.attach(&p, CA.MetalLayer.layer(), fake_link(link))
	}
	return
}

small_list :: proc(list: ^draw.Draw_List) {
	append(&list.damage, layout.Rect{0, 0, 20, 20})
	append(&list.ops, draw.Quad{rect = {0, 0, 20, 20}, fill = .Card})
}

@(test)
no_frames_are_requested_while_nothing_is_dirty :: proc(t: ^testing.T) {
	link: Fake_Link
	p, ok := attached_painter(t, &link)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	metal.set_visible(&p, true)
	testing.expect_value(t, link.starts, 0)
	testing.expect(t, !metal.is_link_running(&p))

	// A tick, or an empty draw list, with nothing dirty asks for nothing.
	metal.on_display_link(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	metal.paint(&p, list)
	testing.expect_value(t, link.starts, 0)
	testing.expect_value(t, p.counters.frames, 0)

	// A frame starts the link once, however many frames wait, and the tick that shows them stops it.
	small_list(&list)
	metal.paint(&p, list)
	metal.paint(&p, list)
	testing.expect_value(t, link.starts, 1)
	testing.expect(t, metal.is_link_running(&p))
	metal.on_display_link(&p)
	testing.expect_value(t, link.stops, 1)
	testing.expect(t, !metal.is_link_running(&p))
	testing.expect_value(t, p.counters.presents, 1)

	// Idle again: a stray tick changes nothing.
	metal.on_display_link(&p)
	testing.expect_value(t, link.starts, 1)
	testing.expect_value(t, link.stops, 1)
	testing.expect_value(t, p.counters.presents, 1)
}

@(test)
no_frames_are_requested_or_drawn_while_no_window_is_visible :: proc(t: ^testing.T) {
	link: Fake_Link
	p, ok := attached_painter(t, &link)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	small_list(&list)

	// Attached painters start hidden.
	metal.paint(&p, list)
	testing.expect_value(t, link.starts, 0)
	testing.expect_value(t, p.counters.frames, 0)
	testing.expect_value(t, p.counters.hidden, 1)

	// Hiding with a frame waiting drops it and stops the link.
	metal.set_visible(&p, true)
	metal.paint(&p, list)
	testing.expect(t, metal.is_link_running(&p))
	metal.set_visible(&p, false)
	testing.expect(t, !metal.is_link_running(&p))
	testing.expect_value(t, link.stops, 1)
	metal.on_display_link(&p)
	testing.expect_value(t, p.counters.presents, 0)
	metal.paint(&p, list)
	testing.expect_value(t, link.starts, 1)
	testing.expect_value(t, p.counters.hidden, 2)
}
