#+build darwin
package atlas_test

import "core:testing"
import "../../shell/atlas"
import "../../shell/tokens"

// Fake_Rasterizer makes a solid w by h bitmap of the page kind chosen by key.glyph, and counts what it was asked.
Fake_Rasterizer :: struct {
	calls:  int,
	scales: [dynamic]u32,
	// size is the bitmap's side in pixels.
	size:   int,
	// color_from is the first glyph id that rasterizes to a color bitmap.
	color_from: u32,
}

fake :: proc(f: ^Fake_Rasterizer) -> atlas.Rasterizer {
	return {
		data = f,
		rasterize = proc(data: rawptr, key: atlas.Key, allocator := context.allocator) -> (atlas.Bitmap, bool) {
			f := (^Fake_Rasterizer)(data)
			f.calls += 1
			append(&f.scales, key.scale)
			kind := atlas.Page_Kind.Color if f.color_from != 0 && key.glyph >= f.color_from else .Coverage
			n := f.size * f.size * atlas.BYTES_PER_PIXEL[kind]
			pixels := make([]byte, n, allocator)
			for &b in pixels {
				b = 0xff
			}
			return {kind = kind, width = f.size, height = f.size, left = -1, top = f.size, pixels = pixels}, true
		},
	}
}

key :: proc(glyph: u32, scale: u32 = 1000) -> atlas.Key {
	return {font = 1, glyph = glyph, size = 13000, scale = scale}
}

// small is an atlas of two 32 pixel pages per kind, which fits four 14 pixel glyphs a page.
small :: proc(a: ^atlas.Atlas, f: ^Fake_Rasterizer) {
	f.size = 14
	atlas.init(a, fake(f), {page_size = 32, max_pages = {.Coverage = 2, .Color = 1}})
}

@(test)
the_same_key_returns_the_same_slot_and_rasterizes_once :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)

	first, ok := atlas.slot(&a, key(1))
	testing.expect(t, ok)
	again, again_ok := atlas.slot(&a, key(1))
	testing.expect(t, again_ok)
	testing.expect_value(t, again, first)
	testing.expect_value(t, f.calls, 1)
	testing.expect_value(t, a.counters.rasterized, 1)
	testing.expect_value(t, a.counters.hits, 1)

	other, _ := atlas.slot(&a, key(2))
	testing.expect(t, other.x != first.x || other.y != first.y || other.page != first.page, "two glyphs share a slot")
	testing.expect_value(t, f.calls, 2)
}

@(test)
slots_keep_their_glyph_across_frames :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)

	atlas.begin_frame(&a)
	first, _ := atlas.slot(&a, key(1))
	for _ in 0 ..< 5 {
		atlas.begin_frame(&a)
	}
	again, _ := atlas.slot(&a, key(1))
	testing.expect_value(t, again, first)
	testing.expect_value(t, f.calls, 1)
}

@(test)
slot_metrics_and_texture_coordinates_describe_the_bitmap :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)

	s, _ := atlas.slot(&a, key(1))
	testing.expect_value(t, s.w, 14)
	testing.expect_value(t, s.h, 14)
	testing.expect_value(t, s.left, -1)
	testing.expect_value(t, s.top, 14)
	testing.expect_value(t, s.uv, [4]f32{f32(s.x) / 32, f32(s.y) / 32, f32(s.x + 14) / 32, f32(s.y + 14) / 32})
	testing.expect_value(t, s.page.kind, atlas.Page_Kind.Coverage)
}

@(test)
color_glyphs_land_on_the_color_page :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	f.color_from = 100
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)

	plain, _ := atlas.slot(&a, key(1))
	emoji, ok := atlas.slot(&a, key(100))
	testing.expect(t, ok)
	testing.expect_value(t, plain.page.kind, atlas.Page_Kind.Coverage)
	testing.expect_value(t, emoji.page.kind, atlas.Page_Kind.Color)
	pixels := atlas.page_pixels(&a, emoji.page)
	testing.expect_value(t, len(pixels), 32 * 32 * 4)
	testing.expect_value(t, pixels[(emoji.y * 32 + emoji.x) * 4 + 3], 0xff)
	testing.expect_value(t, len(atlas.page_pixels(&a, plain.page)), 32 * 32)
}

@(test)
a_new_scale_is_a_new_glyph_rasterized_at_that_scale :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)

	one, _ := atlas.slot(&a, key(1, 1000))
	two, _ := atlas.slot(&a, key(1, 2000))
	testing.expect(t, one != two)
	testing.expect_value(t, f.calls, 2)
	testing.expect_value(t, f.scales[0], 1000)
	testing.expect_value(t, f.scales[1], 2000)
	// Going back to the first display finds the first bitmap again.
	back, _ := atlas.slot(&a, key(1, 1000))
	testing.expect_value(t, back, one)
	testing.expect_value(t, f.calls, 2)
}

@(test)
changes_report_each_new_glyph_once_until_taken :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)
	changes: [dynamic]atlas.Change
	defer delete(changes)

	atlas.take_changes(&a, &changes)
	testing.expect_value(t, len(changes), 0)

	one, _ := atlas.slot(&a, key(1))
	two, _ := atlas.slot(&a, key(2))
	atlas.take_changes(&a, &changes)
	testing.expect_value(t, len(changes), 1)
	testing.expect_value(t, changes[0].page, one.page)
	// The change covers both glyphs, and no more.
	testing.expect(t, changes[0].x <= one.x && changes[0].y <= one.y)
	testing.expect(t, changes[0].x + changes[0].w >= two.x + two.w && changes[0].y + changes[0].h >= two.y + two.h)
	testing.expect(t, changes[0].w * changes[0].h < 32 * 32)

	clear(&changes)
	atlas.take_changes(&a, &changes)
	testing.expect_value(t, len(changes), 0)
	_, _ = atlas.slot(&a, key(1))
	atlas.take_changes(&a, &changes)
	testing.expect_value(t, len(changes), 0)
}

@(test)
a_full_atlas_evicts_its_least_recently_used_page_and_stays_within_the_bound :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	bound := 2 * 32 * 32 + 1 * 32 * 32 * 4
	testing.expect_value(t, atlas.max_bytes(&a), bound)

	// Four glyphs fill a page. Page 0 holds glyphs 1 to 4, page 1 holds 5 to 8.
	for frame in 0 ..< 2 {
		atlas.begin_frame(&a)
		for g in 0 ..< 4 {
			_, ok := atlas.slot(&a, key(u32(1 + frame * 4 + g)))
			testing.expect(t, ok)
		}
	}
	testing.expect_value(t, a.counters.evicted_pages, 0)
	// Glyph 1 is used again, so page 1 is the least recently used.
	atlas.begin_frame(&a)
	_, _ = atlas.slot(&a, key(1))
	atlas.begin_frame(&a)
	fresh, ok := atlas.slot(&a, key(9))
	testing.expect(t, ok)
	testing.expect_value(t, a.counters.evicted_pages, 1)
	testing.expect_value(t, a.counters.evicted_glyphs, 4)
	testing.expect_value(t, fresh.page.index, 1)

	calls := f.calls
	_, _ = atlas.slot(&a, key(1))
	testing.expect_value(t, f.calls, calls)
	_, _ = atlas.slot(&a, key(5))
	testing.expect_value(t, f.calls, calls + 1)
	testing.expect(t, atlas.bytes(&a) <= bound, "the atlas grew past its bound")
}

@(test)
churning_many_glyphs_never_exceeds_the_bound :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	bound := atlas.max_bytes(&a)
	for g in 0 ..< 200 {
		atlas.begin_frame(&a)
		_, ok := atlas.slot(&a, key(u32(1 + g)))
		testing.expect(t, ok)
		testing.expect(t, atlas.bytes(&a) <= bound)
	}
	testing.expect_value(t, a.counters.rasterized, 200)
}

@(test)
a_page_in_use_this_frame_is_never_evicted :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)
	slots: [8]atlas.Slot
	for g in 0 ..< 8 {
		ok: bool
		slots[g], ok = atlas.slot(&a, key(u32(1 + g)))
		testing.expect(t, ok)
	}
	// Both pages were used this frame, so a ninth glyph has no room and the earlier slots stay valid.
	_, ok := atlas.slot(&a, key(9))
	testing.expect(t, !ok)
	testing.expect_value(t, a.counters.overflows, 1)
	testing.expect_value(t, a.counters.evicted_pages, 0)
	again, again_ok := atlas.slot(&a, key(1))
	testing.expect(t, again_ok)
	testing.expect_value(t, again, slots[0])
	// The next frame may evict.
	atlas.begin_frame(&a)
	_, ok = atlas.slot(&a, key(9))
	testing.expect(t, ok)
}

@(test)
an_evicted_page_is_uploaded_whole :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	defer atlas.destroy(&a)
	changes: [dynamic]atlas.Change
	defer delete(changes)
	for g in 0 ..< 9 {
		atlas.begin_frame(&a)
		_, _ = atlas.slot(&a, key(u32(1 + g)))
	}
	atlas.take_changes(&a, &changes)
	whole := 0
	for c in changes {
		if c.x == 0 && c.y == 0 && c.w == 32 && c.h == 32 {
			whole += 1
		}
	}
	testing.expect(t, whole >= 1, "a reused page keeps stale pixels in its texture")
}

@(test)
a_glyph_larger_than_a_page_has_no_slot :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	small(&a, &f)
	f.size = 40
	defer atlas.destroy(&a)
	atlas.begin_frame(&a)
	_, ok := atlas.slot(&a, key(1))
	testing.expect(t, !ok)
	testing.expect_value(t, a.counters.overflows, 1)
}

@(test)
the_default_bound_is_stated_once_and_is_small :: proc(t: ^testing.T) {
	f: Fake_Rasterizer
	defer delete(f.scales)
	a: atlas.Atlas
	atlas.init(&a, fake(&f))
	defer atlas.destroy(&a)
	testing.expect_value(t, atlas.max_bytes(&a), atlas.MAX_BYTES)
	testing.expect(t, atlas.MAX_BYTES <= 8 * 1024 * 1024)
	testing.expect_value(t, atlas.bytes(&a), 0)
}

// Core Text.

@(test)
core_text_rasterizes_a_glyph_at_the_backing_scale :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	glyphs: [dynamic]atlas.Shaped
	defer delete(glyphs)
	atlas.shape(&s, "H", .Body, &glyphs)
	testing.expect_value(t, len(glyphs), 1)

	r := atlas.core_text_rasterizer(&s)
	sizes: [2][2]int
	for scale, i in ([2]u32{1000, 2000}) {
		k := atlas.Key{font = glyphs[0].font, glyph = glyphs[0].glyph, size = glyphs[0].size, scale = scale}
		bitmap, ok := r.rasterize(r.data, k, context.temp_allocator)
		testing.expect(t, ok)
		testing.expect_value(t, bitmap.kind, atlas.Page_Kind.Coverage)
		testing.expect_value(t, len(bitmap.pixels), bitmap.width * bitmap.height)
		lit := 0
		for b in bitmap.pixels {
			lit += 1 if b > 0 else 0
		}
		testing.expect(t, lit > 0, "an H with no coverage")
		// The bitmap's top edge is above the baseline, as the slot's metrics promise.
		testing.expect(t, bitmap.top > 0)
		sizes[i] = {bitmap.width, bitmap.height}
	}
	testing.expect(t, sizes[1].x > sizes[0].x && sizes[1].y > sizes[0].y, "2x was not rasterized larger than 1x")
	testing.expect(t, sizes[1].y >= 2 * (sizes[0].y - 2), "2x looks like a scaled 1x bitmap")
}

@(test)
core_text_subpixel_offsets_move_coverage :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	glyphs: [dynamic]atlas.Shaped
	defer delete(glyphs)
	atlas.shape(&s, "l", .Body, &glyphs)
	r := atlas.core_text_rasterizer(&s)
	k := atlas.Key{font = glyphs[0].font, glyph = glyphs[0].glyph, size = glyphs[0].size, scale = 1000}
	a, _ := r.rasterize(r.data, k, context.temp_allocator)
	k.subpixel = 2
	b, _ := r.rasterize(r.data, k, context.temp_allocator)
	same := a.width == b.width && a.height == b.height
	if same {
		differs := false
		for i in 0 ..< len(a.pixels) {
			differs ||= a.pixels[i] != b.pixels[i]
		}
		testing.expect(t, differs, "half a pixel of offset drew the same bitmap")
	}
}

@(test)
core_text_emoji_use_the_color_page :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	a: atlas.Atlas
	atlas.init(&a, atlas.core_text_rasterizer(&s))
	defer atlas.destroy(&a)
	glyphs: [dynamic]atlas.Shaped
	defer delete(glyphs)
	atlas.shape(&s, "a😀", .Body, &glyphs)
	testing.expect_value(t, len(glyphs), 2)

	atlas.begin_frame(&a)
	kinds: [2]atlas.Page_Kind
	for g, i in glyphs {
		slot, ok := atlas.slot(&a, {font = g.font, glyph = g.glyph, size = g.size, scale = 2000})
		testing.expect(t, ok)
		kinds[i] = slot.page.kind
		if i == 1 {
			testing.expect(t, slot.w > 0 && slot.h > 0)
			colored := false
			pixels := atlas.page_pixels(&a, slot.page)
			size := atlas.page_size(&a)
			for y in slot.y ..< slot.y + slot.h {
				for x in slot.x ..< slot.x + slot.w {
					p := pixels[(y * size + x) * 4:][:4]
					colored ||= p[3] > 0 && (p[0] != p[1] || p[1] != p[2])
				}
			}
			testing.expect(t, colored, "the emoji bitmap has no color")
		}
	}
	testing.expect_value(t, kinds[0], atlas.Page_Kind.Coverage)
	testing.expect_value(t, kinds[1], atlas.Page_Kind.Color)
}

@(test)
shaping_gives_one_glyph_per_character_with_increasing_positions :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	glyphs: [dynamic]atlas.Shaped
	defer delete(glyphs)
	atlas.shape(&s, "abc d", .Title, &glyphs)
	testing.expect_value(t, len(glyphs), 5)
	for g, i in glyphs {
		testing.expect_value(t, g.size, u32(tokens.TEXT_SIZE[.Title] * 1000))
		if i > 0 {
			testing.expect(t, g.x > glyphs[i - 1].x)
		}
	}
	// The emphasized style is another font from the regular one.
	regular: [dynamic]atlas.Shaped
	defer delete(regular)
	atlas.shape(&s, "a", .Body, &regular)
	testing.expect(t, regular[0].font != glyphs[0].font)

	clear(&glyphs)
	atlas.shape(&s, "", .Body, &glyphs)
	testing.expect_value(t, len(glyphs), 0)
}

@(test)
placing_a_run_rasterizes_each_glyph_once_and_reuses_it_after_a_pause :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	a: atlas.Atlas
	atlas.init(&a, atlas.core_text_rasterizer(&s))
	defer atlas.destroy(&a)
	placed: [dynamic]atlas.Placed
	defer delete(placed)

	atlas.begin_frame(&a)
	atlas.place_run(&a, &s, {text = "Hello", style = .Body, x = 10, baseline = 20}, 2, &placed)
	testing.expect_value(t, len(placed), 5)
	// "Hello" has four distinct glyphs; the two l's share a bitmap unless they fall on different quarter pixels.
	rasterized := a.counters.rasterized
	testing.expect(t, rasterized == 4 || rasterized == 5, "unexpected glyph count")
	for p in placed {
		testing.expect(t, p.x >= 18 && p.x < 80, "glyph outside the run")
	}

	// A popover closing and opening again draws the same text: nothing is rasterized.
	for _ in 0 ..< 3 {
		clear(&placed)
		atlas.begin_frame(&a)
		atlas.place_run(&a, &s, {text = "Hello", style = .Body, x = 10, baseline = 20}, 2, &placed)
		testing.expect_value(t, len(placed), 5)
	}
	testing.expect_value(t, a.counters.rasterized, rasterized)
}

@(test)
a_backing_scale_change_rasterizes_at_the_new_scale :: proc(t: ^testing.T) {
	s: atlas.Shaper
	testing.expect(t, atlas.shaper_init(&s))
	defer atlas.shaper_destroy(&s)
	a: atlas.Atlas
	atlas.init(&a, atlas.core_text_rasterizer(&s))
	defer atlas.destroy(&a)
	one, two: [dynamic]atlas.Placed
	defer delete(one)
	defer delete(two)

	atlas.begin_frame(&a)
	atlas.place_run(&a, &s, {text = "H", style = .Body, x = 0, baseline = 10}, 1, &one)
	atlas.begin_frame(&a)
	atlas.place_run(&a, &s, {text = "H", style = .Body, x = 0, baseline = 10}, 2, &two)
	testing.expect_value(t, a.counters.rasterized, 2)
	testing.expect(t, two[0].slot.w > one[0].slot.w && two[0].slot.h > one[0].slot.h)
}
