#+build darwin
package metal_test

import "core:math"
import "core:testing"
import "../../shell/atlas"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/metal"

// text_engine makes the shell's text engine, failing the test when Core Text has no system font.
text_engine :: proc(t: ^testing.T, text: ^atlas.Text) -> bool {
	ok := atlas.text_init(text)
	testing.expect(t, ok, "no system font")
	return ok
}

// text_scene is a draw list of text in every style, an ellipsis, a color glyph, and a quad the text sits over. The
// palette's card is light in both appearances until the dark card tokens exist, so the dark scene draws its card with a
// fill dark enough for the near-white dark text to read on.
text_scene :: proc(list: ^draw.Draw_List, appearance := metal.Appearance.Light) {
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	card := draw.Fill.Card if appearance == .Light else .Button
	append(&list.ops,
		draw.Quad{rect = {8, 8, 144, 84}, fill = card, radius = 10},
		draw.Glyph_Run{text = "Hello, menu", style = .Title, x = 16, baseline = 28},
		draw.Glyph_Run{text = "Body text 0123", style = .Body, x = 16, baseline = 48},
		draw.Glyph_Run{text = "Label ABC xyz", style = .Label, x = 16, baseline = 64},
		draw.Glyph_Run{text = "Cut short", style = .Body, ellipsis = true, x = 16, baseline = 80},
		draw.Glyph_Run{text = "a😀", style = .Title, x = 112, baseline = 28},
	)
}

@(test)
text_matches_its_reference_at_1x_light :: proc(t: ^testing.T) {
	expect_text_reference(t, 1, .Light, "text@1x-light.png")
}

@(test)
text_matches_its_reference_at_1x_dark :: proc(t: ^testing.T) {
	expect_text_reference(t, 1, .Dark, "text@1x-dark.png")
}

@(test)
text_matches_its_reference_at_2x_light :: proc(t: ^testing.T) {
	expect_text_reference(t, 2, .Light, "text@2x-light.png")
}

@(test)
text_matches_its_reference_at_2x_dark :: proc(t: ^testing.T) {
	expect_text_reference(t, 2, .Dark, "text@2x-dark.png")
}

expect_text_reference :: proc(t: ^testing.T, scale: f32, appearance: metal.Appearance, name: string) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	p, ok := make_text_painter(t, scale, &text)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	metal.set_appearance(&p, appearance)
	list: draw.Draw_List
	defer draw.destroy(&list)
	text_scene(&list, appearance)
	metal.paint(&p, list)
	testing.expect(t, p.counters.glyphs > 0)
	testing.expect_value(t, p.counters.skipped, 0)

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	expect_readable(t, pixels, p.width, scale)
	compare_reference(t, name, pixels, p.width, p.height, TEXT_TOLERANCE, TEXT_OUTLIERS)
}

// expect_readable checks that the "Hello, menu" band of the text scene reads against the card the scene drew: its
// brightest and darkest pixels, as relative luminance, are at least 3:1 apart (WCAG's bar for large text).
expect_readable :: proc(t: ^testing.T, pixels: []byte, width: int, scale: f32) {
	luminance :: proc(px: [4]u8) -> f32 {
		linear :: proc(c: u8) -> f32 {
			v := f32(c) / 255
			return v / 12.92 if v <= 0.03928 else math.pow((v + 0.055) / 1.055, 2.4)
		}
		// Premultiplied BGRA of the card and the text already composited, compared as stored.
		return 0.2126 * linear(px[2]) + 0.7152 * linear(px[1]) + 0.0722 * linear(px[0])
	}
	lo, hi := f32(1), f32(0)
	for y in int(14 * scale) ..< int(30 * scale) {
		for x in int(16 * scale) ..< int(100 * scale) {
			l := luminance(pixel(pixels, width, x, y))
			lo, hi = min(lo, l), max(hi, l)
		}
	}
	testing.expectf(t, (hi + 0.05) / (lo + 0.05) >= 3, "text does not read against its card: contrast %v", (hi + 0.05) / (lo + 0.05))
}

make_text_painter :: proc(t: ^testing.T, scale: f32, text: ^atlas.Text) -> (p: metal.Painter, ok: bool) {
	ok = metal.init(&p, WIDTH, HEIGHT, scale, text)
	testing.expect(t, ok, "no Metal device, or the shaders do not build")
	return
}

@(test)
text_is_tinted_by_the_appearance :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	darkest, lightest: [2]int
	for appearance in ([]metal.Appearance{.Light, .Dark}) {
		p, ok := make_text_painter(t, 2, &text)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		metal.set_appearance(&p, appearance)
		list: draw.Draw_List
		defer draw.destroy(&list)
		append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
		append(&list.ops, draw.Glyph_Run{text = "HHHH", style = .Title, x = 10, baseline = 40})
		metal.paint(&p, list)
		pixels := make([]byte, p.width * p.height * 4)
		defer delete(pixels)
		testing.expect(t, metal.read_pixels(&p, pixels))
		// The brightest ink of the run, per premultiplied channel, tells black text from white.
		ink, alpha := 0, 0
		for y in 0 ..< p.height {
			for x in 0 ..< p.width {
				px := pixel(pixels, p.width, x, y)
				ink = max(ink, int(px[0]))
				alpha = max(alpha, int(px[3]))
			}
		}
		testing.expect(t, alpha > 150, "no text was drawn")
		if appearance == .Light {
			darkest = {ink, alpha}
		} else {
			lightest = {ink, alpha}
		}
	}
	testing.expect(t, darkest[0] < 40, "light appearance text is not dark")
	testing.expect(t, lightest[0] > 150, "dark appearance text is not light")
}

@(test)
a_color_glyph_is_drawn_from_the_color_page_in_its_own_colors :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	p, ok := make_text_painter(t, 2, &text)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops, draw.Glyph_Run{text = "😀", style = .Title, x = 10, baseline = 40})
	metal.paint(&p, list)
	testing.expect_value(t, atlas.page_count(&text.atlas, .Color), 1)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	// A yellow face: red and green high, blue low, whatever the text color is.
	yellow := 0
	for y in 0 ..< p.height {
		for x in 0 ..< p.width {
			px := pixel(pixels, p.width, x, y)
			if px[3] == 255 && px[2] > 180 && px[1] > 140 && px[0] < 100 {
				yellow += 1
			}
		}
	}
	testing.expect(t, yellow > 50, "the emoji is not drawn in color")
}

@(test)
a_new_painter_draws_text_from_the_atlas_without_rasterizing_again :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	list: draw.Draw_List
	defer draw.destroy(&list)
	text_scene(&list)

	first: []byte
	defer delete(first)
	rasterized := 0
	// Each painter is a window that was opened, and gone when it closed.
	for window in 0 ..< 3 {
		p, ok := make_text_painter(t, 2, &text)
		if !ok {
			return
		}
		defer metal.destroy(&p)
		metal.paint(&p, list)
		pixels := make([]byte, p.width * p.height * 4)
		defer delete(pixels)
		testing.expect(t, metal.read_pixels(&p, pixels))
		if window == 0 {
			rasterized = text.atlas.counters.rasterized
			testing.expect(t, rasterized > 0)
			first = make([]byte, len(pixels))
			copy(first, pixels)
		} else {
			testing.expect_value(t, text.atlas.counters.rasterized, rasterized)
			for b, i in pixels {
				if b != first[i] {
					testing.expect(t, false, "a reopened window drew different pixels")
					break
				}
			}
		}
	}
}

@(test)
moving_to_another_scale_rasterizes_at_that_scale_and_back_again_costs_nothing :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	p, ok := make_text_painter(t, 1, &text)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	text_scene(&list)

	metal.paint(&p, list)
	at_1x := text.atlas.counters.rasterized
	metal.resize(&p, WIDTH, HEIGHT, 2)
	metal.paint(&p, list)
	at_2x := text.atlas.counters.rasterized
	testing.expect(t, at_2x >= 2 * at_1x - 2, "the 2x text was not rasterized again")
	metal.resize(&p, WIDTH, HEIGHT, 1)
	metal.paint(&p, list)
	testing.expect_value(t, text.atlas.counters.rasterized, at_2x)
}

@(test)
glyph_runs_are_skipped_when_the_painter_has_no_text_engine :: proc(t: ^testing.T) {
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	text_scene(&list)
	metal.paint(&p, list)
	testing.expect_value(t, p.counters.skipped, 5)
	testing.expect_value(t, p.counters.glyphs, 0)
}

@(test)
text_stays_inside_the_damage_region :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	p, ok := make_text_painter(t, 2, &text)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, 20, HEIGHT})
	append(&list.ops, draw.Glyph_Run{text = "WWWWWWWWWW", style = .Title, x = 4, baseline = 40})
	metal.paint(&p, list)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	inside, outside := 0, 0
	for y in 0 ..< p.height {
		for x in 0 ..< p.width {
			if pixel(pixels, p.width, x, y)[3] > 0 {
				if x < 40 {
					inside += 1
				} else {
					outside += 1
				}
			}
		}
	}
	testing.expect(t, inside > 0)
	testing.expect_value(t, outside, 0)
}

@(test)
a_clipped_run_leaves_no_ink_outside_its_clip :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	p, ok := make_text_painter(t, 2, &text)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	clip := layout.Rect{20, 20, 30, 12}
	append(&list.ops, draw.Glyph_Run{text = "HHHHHHHH", style = .Title, x = 10, baseline = 30, clip = clip})
	metal.paint(&p, list)
	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	inside, outside := 0, 0
	for y in 0 ..< p.height {
		for x in 0 ..< p.width {
			if pixel(pixels, p.width, x, y)[3] == 0 {
				continue
			}
			fx, fy := f32(x) / 2, f32(y) / 2
			if fx >= clip.x && fx < clip.x + clip.w && fy >= clip.y && fy < clip.y + clip.h {
				inside += 1
			} else {
				outside += 1
			}
		}
	}
	testing.expect(t, inside > 0, "the clip cut all the ink")
	testing.expect_value(t, outside, 0)
}
