#+build darwin
package metal_test

import "core:testing"
import "../../shell/draw"
import "../../shell/images"
import "../../shell/layout"
import "../../shell/metal"

BLUE :: [4]u8{255, 0, 0, 255}
RED :: [4]u8{0, 0, 255, 255}
CLEAR :: [4]u8{0, 0, 0, 0}

// split_bitmap is a 4 by 4 bitmap of premultiplied BGRA, blue in its two left columns and red in its two right.
split_bitmap :: proc() -> (pixels: [64]byte) {
	for y in 0 ..< 4 {
		for x in 0 ..< 4 {
			c := BLUE if x < 2 else RED
			for i in 0 ..< 4 {
				pixels[(y * 4 + x) * 4 + i] = c[i]
			}
		}
	}
	return
}

// image_op is the split bitmap drawn over dest, shown through rect.
image_op :: proc(bitmap: []byte, rect, dest: layout.Rect, id: u64 = 1, radius: f32 = 0) -> draw.Image {
	return draw.Image{rect = rect, dest = dest, radius = radius, id = id, width = 4, height = 4, pixels = bitmap}
}

// paint_images paints ops into a painter at scale and returns its canvas.
paint_images :: proc(t: ^testing.T, p: ^metal.Painter, ops: ..draw.Op) -> (pixels: []byte) {
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops, ..ops)
	metal.paint(p, list)
	pixels = make([]byte, p.width * p.height * 4)
	testing.expect(t, metal.read_pixels(p, pixels))
	return
}

expect_texture_budget :: proc(t: ^testing.T, p: ^metal.Painter) {
	allocated := 0
	for _, entry in p.image_textures {
		allocated += int(entry.texture->allocatedSize())
	}
	testing.expect_value(t, p.image_bytes, allocated)
	testing.expect(t, allocated <= 6 << 20, "Metal allocations outgrew 6 MiB")
	testing.expect(t, len(p.image_textures) <= 128, "the texture cache outgrew 128 entries")
}

@(test)
an_image_draws_its_bitmap_over_its_box_at_both_scales :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	for scale in 1 ..= 2 {
		p, ok := make_painter(t, f32(scale))
		if !ok {
			return
		}
		defer metal.destroy(&p)
		box := layout.Rect{10, 10, 16, 16}
		pixels := paint_images(t, &p, image_op(bitmap[:], box, box))
		defer delete(pixels)
		at :: proc(pixels: []byte, p: ^metal.Painter, scale, x, y: int) -> [4]u8 {
			return pixel(pixels, p.width, x * scale + scale / 2, y * scale + scale / 2)
		}
		testing.expect_value(t, at(pixels, &p, scale, 14, 18), BLUE)
		testing.expect_value(t, at(pixels, &p, scale, 22, 18), RED)
		testing.expect_value(t, at(pixels, &p, scale, 9, 18), CLEAR)
		testing.expect_value(t, at(pixels, &p, scale, 26, 18), CLEAR)
		testing.expect_value(t, at(pixels, &p, scale, 18, 9), CLEAR)
		testing.expect_value(t, at(pixels, &p, scale, 18, 26), CLEAR)
		testing.expect_value(t, p.counters.images, 1)
		testing.expect_value(t, p.counters.skipped, 0)
	}
}

@(test)
a_rounded_or_circular_mask_cuts_the_corners_of_the_box :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{10, 10, 16, 16}
	pixels := paint_images(t, &p, image_op(bitmap[:], box, box, 1, 8), image_op(bitmap[:], {40, 10, 16, 16}, {40, 10, 16, 16}, 1, 3))
	defer delete(pixels)
	// The circle leaves the corner clear and the middle of its edges drawn.
	testing.expect_value(t, pixel(pixels, p.width, 10, 10), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 25, 25), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 18, 18)[3], 255)
	testing.expect_value(t, pixel(pixels, p.width, 18, 10)[3] > 128, true)
	// A small radius cuts only the very corner of the second box.
	testing.expect_value(t, pixel(pixels, p.width, 40, 10), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 43, 13), BLUE)
}

@(test)
a_contained_bitmap_leaves_the_box_clear_around_it :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	pixels := paint_images(t, &p, image_op(bitmap[:], {10, 10, 16, 16}, {10, 14, 16, 8}))
	defer delete(pixels)
	testing.expect_value(t, pixel(pixels, p.width, 18, 11), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 18, 24), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 12, 18), BLUE)
	testing.expect_value(t, pixel(pixels, p.width, 24, 18), RED)
}

@(test)
a_covering_bitmap_is_cropped_to_the_box :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	pixels := paint_images(t, &p, image_op(bitmap[:], {10, 10, 16, 16}, {2, 10, 32, 16}))
	defer delete(pixels)
	testing.expect_value(t, pixel(pixels, p.width, 8, 18), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 28, 18), CLEAR)
	testing.expect_value(t, pixel(pixels, p.width, 13, 18), BLUE)
	testing.expect_value(t, pixel(pixels, p.width, 22, 18), RED)
}

@(test)
an_image_is_cut_to_its_clip :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{10, 10, 16, 16}
	op := image_op(bitmap[:], box, box)
	op.clip = layout.Rect{10, 10, 8, 16}
	pixels := paint_images(t, &p, op)
	defer delete(pixels)
	testing.expect_value(t, pixel(pixels, p.width, 14, 18), BLUE)
	testing.expect_value(t, pixel(pixels, p.width, 22, 18), CLEAR)
}

@(test)
an_image_over_a_quad_blends_like_a_quad :: proc(t: ^testing.T) {
	// A half transparent premultiplied pixel is composited over what lies under it, not replaced.
	half := [4]byte{0, 0, 128, 128}
	bitmap: [4 * 4 * 4]byte
	for i in 0 ..< 16 {
		copy(bitmap[i * 4:], half[:])
	}
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{10, 10, 16, 16}
	pixels := paint_images(t, &p, draw.Quad{rect = {0, 0, 40, 40}, fill = .Card}, image_op(bitmap[:], box, box))
	defer delete(pixels)
	under := pixel(pixels, p.width, 5, 5)
	over := pixel(pixels, p.width, 18, 18)
	testing.expect(t, over[2] > under[2], "the image did not add its red over the card")
	testing.expect(t, over[3] > under[3], "the image did not raise the alpha over the card")
}

@(test)
the_same_picture_keeps_one_texture_across_paints_and_a_new_one_makes_another :: proc(t: ^testing.T) {
	bitmap := split_bitmap()
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{10, 10, 16, 16}
	for _ in 0 ..< 3 {
		delete(paint_images(t, &p, image_op(bitmap[:], box, box, 7)))
	}
	testing.expect_value(t, p.counters.images, 3)
	testing.expect_value(t, p.counters.image_textures, 1)
	delete(paint_images(t, &p, image_op(bitmap[:], box, box, 8)))
	testing.expect_value(t, p.counters.image_textures, 2)
}

@(test)
texture_memory_stays_within_its_budget_however_many_pictures_come_and_go :: proc(t: ^testing.T) {
	bitmap := make([]byte, 256 * 256 * 4)
	defer delete(bitmap)
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{0, 0, 32, 32}
	for id in 1 ..= 40 {
		op := image_op(bitmap, box, box, u64(id))
		op.width, op.height = 256, 256
		delete(paint_images(t, &p, op))
		expect_texture_budget(t, &p)
	}
	testing.expect_value(t, p.counters.image_textures, 40)
	testing.expect(t, p.counters.image_evictions > 0, "nothing was ever evicted")
	// What was drawn in the last frame is still resident, so drawing it again makes no texture.
	op := image_op(bitmap, box, box, 40)
	op.width, op.height = 256, 256
	delete(paint_images(t, &p, op))
	testing.expect_value(t, p.counters.image_textures, 40)
}

@(test)
a_frame_of_pictures_over_the_budget_draws_what_fits_and_skips_the_rest :: proc(t: ^testing.T) {
	bitmap := make([]byte, 256 * 256 * 4)
	defer delete(bitmap)
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{0, 0, 32, 32}
	ops: [20]draw.Op
	for i in 0 ..< len(ops) {
		op := image_op(bitmap, box, box, u64(i + 1))
		op.width, op.height = 256, 256
		ops[i] = op
	}
	delete(paint_images(t, &p, ..ops[:]))
	expect_texture_budget(t, &p)
	testing.expect(t, p.counters.images > 0 && p.counters.images < len(ops))
	testing.expect_value(t, p.counters.images + p.counters.skipped, len(ops))
}

@(test)
the_texture_budget_holds_four_maximum_square_pictures :: proc(t: ^testing.T) {
	bitmap := make([]byte, images.MAX_SIDE * images.MAX_SIDE * 4)
	defer delete(bitmap)
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	ops: [4]draw.Op
	for &op, i in ops {
		op = draw.Image{rect = {0, 0, 32, 32}, dest = {0, 0, 32, 32}, id = u64(i + 1), width = images.MAX_SIDE, height = images.MAX_SIDE, pixels = bitmap}
	}
	delete(paint_images(t, &p, ..ops[:]))
	expect_texture_budget(t, &p)
	testing.expect_value(t, p.counters.images, 4)
	testing.expect_value(t, p.counters.skipped, 0)
}

@(test)
small_chart_updates_evict_old_textures_and_keep_the_latest :: proc(t: ^testing.T) {
	bitmap: [16 * 16 * 4]byte
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	op := draw.Image{rect = {0, 0, 16, 16}, dest = {0, 0, 16, 16}, width = 16, height = 16, pixels = bitmap[:]}
	for id in 1 ..= 260 {
		op.id = u64(id)
		delete(paint_images(t, &p, op))
		expect_texture_budget(t, &p)
	}
	testing.expect(t, p.counters.image_evictions > 0)
	delete(paint_images(t, &p, op))
	testing.expect_value(t, p.counters.image_textures, 260)
	testing.expect_value(t, p.counters.skipped, 0)
}

@(test)
a_frame_cannot_evict_its_own_textures_to_fit_more_entries :: proc(t: ^testing.T) {
	bitmap: [16 * 16 * 4]byte
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	ops: [129]draw.Op
	for &op, i in ops {
		op = draw.Image{rect = {0, 0, 16, 16}, dest = {0, 0, 16, 16}, id = u64(i + 1), width = 16, height = 16, pixels = bitmap[:]}
	}
	delete(paint_images(t, &p, ..ops[:]))
	expect_texture_budget(t, &p)
	testing.expect_value(t, p.counters.images, 128)
	testing.expect_value(t, p.counters.skipped, 1)
	testing.expect_value(t, p.counters.image_evictions, 0)
}

@(test)
a_bitmap_that_does_not_match_its_size_is_skipped :: proc(t: ^testing.T) {
	short: [8]byte
	p, ok := make_painter(t, 1)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	box := layout.Rect{10, 10, 16, 16}
	pixels := paint_images(t, &p, image_op(short[:], box, box))
	defer delete(pixels)
	testing.expect_value(t, p.counters.skipped, 1)
	testing.expect_value(t, p.counters.images, 0)
	testing.expect_value(t, p.image_bytes, 0)
}
