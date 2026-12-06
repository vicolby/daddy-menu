package retained_test

import "core:testing"
import abi "../../shell/abi"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/tokens"

// LOGO is a 24 by 12 PNG: red on its left half and blue on its right.
LOGO :: #load("../images/testdata/logo.png")
CORRUPT_PNG :: #load("../images/testdata/corrupt.png")

// picture_widget is a column holding one image node, key 2, of a box by width and height points.
picture_widget :: proc(data: []byte, width, height: u32, fit: abi.Image_Fit = .Contain, mask: abi.Image_Mask = .None) -> []byte {
	return encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Image, parent = 0, text = "Acme logo", image = data, fit = u32(fit), mask = u32(mask), width = width, height = height},
	})
}

image_op :: proc(t: ^testing.T, f: ^Fixture, loc := #caller_location) -> (image: draw.Image, found: bool) {
	for op in f.rec.last.list.ops {
		if v, ok := op.(draw.Image); ok {
			return v, true
		}
	}
	testing.expect(t, false, "no image op", loc = loc)
	return
}

@(test)
image_size_and_kind_updates_match_a_fresh_paint :: proc(t: ^testing.T) {
	for parent in ([?]abi.Node_Kind{.Box, .Column, .Card, .Row}) {
		for width in ([?]f32{WIDTH, 60 + 2 * INSET}) {
			f: Fixture
			setup(&f)
			defer teardown(&f)
			retained.set_width(&f.store, width)
			for size in ([?][2]u32{{40, 40}, {80, 80}, {80, 40}, {40, 80}, {20, 20}, {80, 80}, {0, 0}, {80, 80}}) {
				specs := []Spec{
					{key = 1, kind = parent, parent = -1},
					{key = 2, kind = .Image, parent = 0, image = LOGO, width = size[0], height = size[1], fit = u32(abi.Image_Fit.Contain), mask = u32(abi.Image_Mask.None)},
					{key = 3, kind = .Text, parent = 0, text = "next"},
				}
				if size[0] == 0 {
					specs[1] = Spec{key = 2, kind = .Text, parent = 0, text = "a longer label"}
				}
				put(t, &f, "logo", encode(specs))
				testing.expect(t, paint(&f))
				fresh: Fixture
				setup(&fresh)
				retained.set_width(&fresh.store, width)
				put(t, &fresh, "logo", encode(specs))
				testing.expect(t, paint(&fresh))
				for key in 1 ..= 3 {
					testing.expect_value(t, rect_of(t, &f, "logo", u64(key)), rect_of(t, &fresh, "logo", u64(key)))
				}
				if width == WIDTH && size[0] > 0 {
					box := rect_of(t, &f, "logo", 2)
					testing.expect_value(t, box.w, f32(size[0]))
					testing.expect_value(t, box.h, f32(size[1]))
				}
				teardown(&fresh)
			}
		}
	}
}

@(test)
an_image_draws_its_decoded_bitmap_in_its_box :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget(LOGO, 48, 24))
	testing.expect(t, paint(&f))

	box := rect_of(t, &f, "logo", 2)
	testing.expect_value(t, box, layout.Rect{INSET, 0, 48, 24})
	image, found := image_op(t, &f)
	testing.expect(t, found)
	testing.expect_value(t, image.rect, box)
	testing.expect_value(t, image.dest, box)
	testing.expect_value(t, image.radius, f32(0))
	testing.expect_value(t, image.width, 24)
	testing.expect_value(t, image.height, 12)
	testing.expect_value(t, len(image.pixels), 24 * 12 * 4)
	testing.expect(t, image.id != 0)
	// A picture that decoded is never also a placeholder, and its label is never drawn.
	_, plated := quad_at(&f, box)
	testing.expect(t, !plated, "a decoded image paints no placeholder plate")
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 0)
}

@(test)
contain_fits_the_whole_bitmap_in_the_box_and_centers_it :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget(LOGO, 48, 48, .Contain))
	testing.expect(t, paint(&f))
	box := rect_of(t, &f, "logo", 2)
	image, _ := image_op(t, &f)
	testing.expect_value(t, image.rect, box)
	testing.expect_value(t, image.dest, layout.Rect{box.x, box.y + 12, 48, 24})
}

@(test)
oriented_portraits_use_their_displayed_proportions_for_contain_and_cover :: proc(t: ^testing.T) {
	for fit in ([?]abi.Image_Fit{.Contain, .Cover}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "portrait", picture_widget(#load("../images/testdata/portrait.jpg"), 48, 48, fit))
		testing.expect(t, paint(&f))
		box := rect_of(t, &f, "portrait", 2)
		image, _ := image_op(t, &f)
		testing.expect_value(t, image.width, 384)
		testing.expect_value(t, image.height, 512)
		want := layout.Rect{box.x + 6, box.y, 36, 48} if fit == .Contain else layout.Rect{box.x, box.y - 8, 48, 64}
		testing.expect_value(t, image.dest, want)
	}
}

@(test)
cover_fills_the_box_and_crops_the_overflow_evenly :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget(LOGO, 48, 48, .Cover))
	testing.expect(t, paint(&f))
	box := rect_of(t, &f, "logo", 2)
	image, _ := image_op(t, &f)
	testing.expect_value(t, image.rect, box)
	testing.expect_value(t, image.dest, layout.Rect{box.x - 24, box.y, 96, 48})
}

@(test)
fill_stretches_the_bitmap_over_the_box :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget(LOGO, 48, 48, .Fill))
	testing.expect(t, paint(&f))
	box := rect_of(t, &f, "logo", 2)
	image, _ := image_op(t, &f)
	testing.expect_value(t, image.dest, box)
}

@(test)
the_mask_rounds_the_box_or_makes_it_a_circle :: proc(t: ^testing.T) {
	for c in ([?]struct {
			mask:   abi.Image_Mask,
			radius: f32,
		}{{.None, 0}, {.Rounded, tokens.IMAGE_RADIUS}, {.Circle, 24}}) {
		f: Fixture
		setup(&f)
		put(t, &f, "logo", picture_widget(LOGO, 48, 48, .Cover, c.mask))
		testing.expect(t, paint(&f))
		image, _ := image_op(t, &f)
		testing.expect_value(t, image.radius, c.radius)
		teardown(&f)
	}
}

@(test)
bytes_that_do_not_decode_show_a_placeholder_plate_never_a_blank :: proc(t: ^testing.T) {
	for data in ([?][]byte{CORRUPT_PNG, {1, 2, 3}}) {
		f: Fixture
		setup(&f)
		put(t, &f, "logo", picture_widget(data, 48, 32, .Cover, .Rounded))
		testing.expect(t, paint(&f))
		box := rect_of(t, &f, "logo", 2)
		plate, plated := quad_at(&f, box)
		testing.expect(t, plated, "no placeholder plate")
		testing.expect_value(t, plate.fill, draw.Fill.Badge)
		testing.expect_value(t, plate.border_fill, draw.Fill.Card_Border)
		testing.expect_value(t, plate.border, tokens.CARD_BORDER)
		testing.expect_value(t, plate.radius, tokens.IMAGE_RADIUS)
		for op in f.rec.last.list.ops {
			_, is_image := op.(draw.Image)
			testing.expect(t, !is_image, "a failed decode drew an image")
		}
		teardown(&f)
	}
}

@(test)
an_image_with_no_bytes_is_refused_and_draws_nothing :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget({}, 48, 32, .Cover, .Rounded), .Rejected)
	testing.expect(t, !paint(&f), "a refused image was painted")
}

@(test)
the_placeholder_of_a_circle_mask_is_a_circle :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget({1, 2, 3}, 40, 40, .Cover, .Circle))
	testing.expect(t, paint(&f))
	plate, plated := quad_at(&f, rect_of(t, &f, "logo", 2))
	testing.expect(t, plated)
	testing.expect_value(t, plate.radius, f32(20))
}

@(test)
without_a_picture_cache_every_image_is_a_placeholder :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	retained.set_images(&f.store, nil)
	put(t, &f, "logo", picture_widget(LOGO, 48, 24))
	testing.expect(t, paint(&f))
	_, plated := quad_at(&f, rect_of(t, &f, "logo", 2))
	testing.expect(t, plated)
}

@(test)
an_image_in_a_scrolled_column_is_cut_to_the_column :: proc(t: ^testing.T) {
	f: Fixture
	top := Top_Fake{height = TOP, marker = .Card}
	setup(&f)
	defer teardown(&f)
	retained.set_height(&f.store, SHORT)
	retained.set_top(&f.store, top_region(&top))
	put(t, &f, "logo", picture_widget(LOGO, 48, 24))
	testing.expect(t, paint(&f))
	image, _ := image_op(t, &f)
	clip, clipped := image.clip.?
	testing.expect(t, clipped, "the image is not cut to the column")
	testing.expect(t, clip.y >= TOP && clip.y + clip.h <= SHORT, "the clip leaves the column")
}

@(test)
an_unchanged_picture_is_decoded_once_across_frames :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "logo", picture_widget(LOGO, 48, 24))
	testing.expect(t, paint(&f))
	// A different label changes the tree but not the picture.
	put(t, &f, "logo", encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Image, parent = 0, text = "Other label", image = LOGO, fit = u32(abi.Image_Fit.Contain), mask = u32(abi.Image_Mask.None), width = 48, height = 24},
	}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.pictures.counters.decodes, 1)
}
