#+build darwin
package images_test

import "core:testing"
import "../../shell/images"

LOGO :: #load("testdata/logo.png")
HALF :: #load("testdata/half.png")
PHOTO :: #load("testdata/photo.jpg")
WIDE :: #load("testdata/wide.png")
HUGE :: #load("testdata/huge.png")
CORRUPT :: #load("testdata/corrupt.png")
NOT_AN_IMAGE :: #load("testdata/not-an-image.bin")

// pixel is the BGRA bytes of the pixel at x, y.
pixel :: proc(p: images.Picture, x, y: int) -> [4]byte {
	at := (y * p.width + x) * 4
	return {p.pixels[at], p.pixels[at + 1], p.pixels[at + 2], p.pixels[at + 3]}
}

near :: proc(a, b: [4]byte, tolerance: int) -> bool {
	for i in 0 ..< 4 {
		if abs(int(a[i]) - int(b[i])) > tolerance {
			return false
		}
	}
	return true
}

@(test)
a_png_decodes_to_premultiplied_bgra_at_its_size :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	p, failure := images.get(&c, LOGO)
	testing.expect_value(t, failure, images.Failure.None)
	testing.expect_value(t, p.width, 24)
	testing.expect_value(t, p.height, 12)
	if len(p.pixels) != 24 * 12 * 4 {
		testing.fail_now(t, "the bitmap is not tightly packed 4 bytes a pixel")
	}
	testing.expect_value(t, pixel(p, 2, 5), [4]byte{0, 0, 255, 255})
	testing.expect_value(t, pixel(p, 20, 5), [4]byte{255, 0, 0, 255})
	testing.expect_value(t, pixel(p, 3, 11), [4]byte{0, 0, 0, 0})
}

@(test)
a_translucent_pixel_is_premultiplied :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	p, failure := images.get(&c, HALF)
	testing.expect_value(t, failure, images.Failure.None)
	got := pixel(p, 1, 1)
	testing.expectf(t, near(got, {0, 0, 128, 128}, 1), "got %v, want about [0 0 128 128]", got)
}

@(test)
a_jpeg_decodes :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	p, failure := images.get(&c, PHOTO)
	testing.expect_value(t, failure, images.Failure.None)
	testing.expect_value(t, p.width, 16)
	testing.expect_value(t, p.height, 16)
	got := pixel(p, 8, 8)
	testing.expectf(t, near(got, {0, 200, 0, 255}, 6), "got %v, want about [0 200 0 255]", got)
}

@(test)
jpeg_orientation_sets_both_dimensions_and_pixel_positions :: proc(t: ^testing.T) {
	fixtures := [?][]byte{
		#load("testdata/orientation-1.jpg"), #load("testdata/orientation-2.jpg"),
		#load("testdata/orientation-3.jpg"), #load("testdata/orientation-4.jpg"),
		#load("testdata/orientation-5.jpg"), #load("testdata/orientation-6.jpg"),
		#load("testdata/orientation-7.jpg"), #load("testdata/orientation-8.jpg"),
		#load("testdata/portrait.jpg"),
	}
	colors := [4][4]byte{{0, 0, 255, 255}, {0, 200, 0, 255}, {255, 0, 0, 255}, {0, 255, 255, 255}}
	corners := [9][4]int{{0, 1, 2, 3}, {1, 0, 3, 2}, {3, 2, 1, 0}, {2, 3, 0, 1}, {0, 2, 1, 3}, {2, 0, 3, 1}, {3, 1, 2, 0}, {1, 3, 0, 2}, {2, 0, 3, 1}}
	sizes := [9][2]int{{64, 32}, {64, 32}, {64, 32}, {64, 32}, {32, 64}, {32, 64}, {32, 64}, {32, 64}, {384, 512}}
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	for data, i in fixtures {
		images.begin_frame(&c)
		p, failure := images.get(&c, data)
		testing.expect_value(t, failure, images.Failure.None)
		testing.expect_value(t, p.width, sizes[i][0])
		testing.expect_value(t, p.height, sizes[i][1])
		if failure != .None || p.width != sizes[i][0] || p.height != sizes[i][1] {
			continue
		}
		for color, corner in corners[i] {
			x := p.width / 4 + (corner % 2) * p.width / 2
			y := p.height / 4 + (corner / 2) * p.height / 2
			testing.expectf(t, near(pixel(p, x, y), colors[color], 6), "orientation %d corner %d: %v", i + 1, corner, pixel(p, x, y))
		}
	}
}

@(test)
a_bitmap_over_the_stored_side_is_scaled_down_keeping_its_proportions :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	p, failure := images.get(&c, WIDE)
	testing.expect_value(t, failure, images.Failure.None)
	testing.expect_value(t, p.width, images.MAX_SIDE)
	testing.expect_value(t, p.height, images.MAX_SIDE / 2)
}

@(test)
a_source_over_the_pixel_cap_is_too_large_and_never_decoded :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	_, failure := images.get(&c, HUGE)
	testing.expect_value(t, failure, images.Failure.Too_Large)
	testing.expect_value(t, c.counters.decodes, 0)
	testing.expect(t, c.bytes == 0)
}

@(test)
corrupt_data_fails_once_and_is_remembered :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	for _ in 0 ..< 3 {
		_, failure := images.get(&c, CORRUPT)
		testing.expect_value(t, failure, images.Failure.Corrupt)
	}
	testing.expect_value(t, c.counters.decodes, 0)
}

@(test)
a_file_cut_short_is_corrupt_without_asking_the_decoder :: proc(t: ^testing.T) {
	// A system decoder draws a cut-off picture as a blank bitmap, so the cache refuses it before the decoder sees it.
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	logo, photo := LOGO, PHOTO
	for data in ([?][]byte{CORRUPT, logo[:len(logo) - 1], photo[:len(photo) - 2]}) {
		_, failure := images.get(&c, data)
		testing.expect_value(t, failure, images.Failure.Corrupt)
	}
	testing.expect_value(t, c.counters.probes, 0)
}

@(test)
a_decoder_that_fails_makes_a_remembered_corrupt :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.Decoder {
		probe = proc(_: rawptr, _: []byte) -> (int, int, images.Failure) {return 4, 4, .None},
		decode = proc(_: rawptr, _: []byte, _, _: int, _: []byte) -> bool {return false},
	})
	defer images.destroy(&c)
	data := sized_png(4, 4, 1)
	for _ in 0 ..< 3 {
		_, failure := images.get(&c, data[:])
		testing.expect_value(t, failure, images.Failure.Corrupt)
	}
	testing.expect_value(t, c.counters.decodes, 1)
	testing.expect(t, c.bytes == 0)
}

@(test)
bytes_that_are_not_a_png_or_a_jpeg_are_unsupported_without_asking_the_decoder :: proc(t: ^testing.T) {
	Spy :: struct {
		calls: int,
	}
	spy: Spy
	c: images.Cache
	images.init(&c, images.Decoder {
		data = &spy,
		probe = proc(data: rawptr, encoded: []byte) -> (int, int, images.Failure) {
			(^Spy)(data).calls += 1
			return 1, 1, .None
		},
		decode = proc(data: rawptr, encoded: []byte, width, height: int, pixels: []byte) -> bool {
			(^Spy)(data).calls += 1
			return true
		},
	})
	defer images.destroy(&c)
	gif := []byte{'G', 'I', 'F', '8', '9', 'a', 1, 0, 1, 0}
	for data in ([?][]byte{NOT_AN_IMAGE, gif, {}, {0x89, 'P', 'N'}}) {
		_, failure := images.get(&c, data)
		testing.expect_value(t, failure, images.Failure.Unsupported)
	}
	testing.expect_value(t, spy.calls, 0)
}

@(test)
equal_bytes_share_one_decode :: proc(t: ^testing.T) {
	c: images.Cache
	images.init(&c, images.imageio_decoder())
	defer images.destroy(&c)
	a, _ := images.get(&c, LOGO)
	copied := make([]byte, len(LOGO))
	defer delete(copied)
	copy(copied, LOGO)
	b, _ := images.get(&c, copied)
	testing.expect_value(t, a.id, b.id)
	testing.expect_value(t, c.counters.decodes, 1)
	other, _ := images.get(&c, PHOTO)
	testing.expect(t, other.id != a.id)
}

// Sized is a decoder that makes a bitmap of the size its input's byte 8 and 9 say, in units of 64 pixels, so a test
// can fill the budget without decoding anything.
Sized :: struct {
	decodes: int,
}

sized_decoder :: proc(s: ^Sized) -> images.Decoder {
	return images.Decoder {
		data = s,
		probe = proc(data: rawptr, encoded: []byte) -> (int, int, images.Failure) {
			return int(encoded[8]) * 64, int(encoded[9]) * 64, .None
		},
		decode = proc(data: rawptr, encoded: []byte, width, height: int, pixels: []byte) -> bool {
			(^Sized)(data).decodes += 1
			return true
		},
	}
}

// sized_png is bytes that sniff as a PNG, and a fake decoder reads as a bitmap of w by h units, told apart by tag.
sized_png :: proc(w, h, tag: byte) -> [23]byte {
	return {0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', w, h, tag, 0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
}

// Two payloads of equal length and different bytes are different pictures. A later get of the first bytes is the same
// picture and does not decode again. A cache that compared only the length would return the first picture for the second.
@(test)
same_length_pictures_decode_apart_and_an_unchanged_one_stays_decoded :: proc(t: ^testing.T) {
	s: Sized
	c: images.Cache
	images.init(&c, sized_decoder(&s))
	defer images.destroy(&c)
	first := sized_png(8, 8, 1)
	second := sized_png(8, 8, 2)
	images.begin_frame(&c)
	a, first_failure := images.get(&c, first[:])
	testing.expect_value(t, first_failure, images.Failure.None)
	testing.expect_value(t, s.decodes, 1)
	images.begin_frame(&c)
	b, second_failure := images.get(&c, second[:])
	testing.expect_value(t, second_failure, images.Failure.None)
	testing.expect(t, a.id != b.id)
	testing.expect_value(t, s.decodes, 2)
	images.begin_frame(&c)
	again, repeat_failure := images.get(&c, first[:])
	testing.expect_value(t, repeat_failure, images.Failure.None)
	testing.expect_value(t, again.id, a.id)
	testing.expect_value(t, s.decodes, 2)
}

@(test)
decoded_bitmaps_never_exceed_the_budget_and_the_least_recently_used_go_first :: proc(t: ^testing.T) {
	s: Sized
	c: images.Cache
	images.init(&c, sized_decoder(&s))
	defer images.destroy(&c)
	// 8 by 8 units is 512 by 512 pixels, 1 MiB: four fill the budget.
	one, two, three, four, five := sized_png(8, 8, 1), sized_png(8, 8, 2), sized_png(8, 8, 3), sized_png(8, 8, 4), sized_png(8, 8, 5)
	for data in ([?]^[23]byte{&one, &two, &three, &four}) {
		_, failure := images.get(&c, data[:])
		testing.expect_value(t, failure, images.Failure.None)
	}
	testing.expect_value(t, c.bytes, images.MAX_BYTES)
	images.begin_frame(&c)
	// Touch one so it is the most recently used, then add a fifth: two is the oldest, so it goes.
	images.get(&c, one[:])
	images.begin_frame(&c)
	_, failure := images.get(&c, five[:])
	testing.expect_value(t, failure, images.Failure.None)
	testing.expect(t, c.bytes <= images.MAX_BYTES)
	testing.expect_value(t, s.decodes, 5)
	images.get(&c, one[:])
	testing.expect_value(t, s.decodes, 5)
	images.get(&c, two[:])
	testing.expect_value(t, s.decodes, 6)
	testing.expect(t, c.bytes <= images.MAX_BYTES)
}

@(test)
a_bitmap_in_use_this_frame_is_never_evicted_so_the_one_that_does_not_fit_fails :: proc(t: ^testing.T) {
	s: Sized
	c: images.Cache
	images.init(&c, sized_decoder(&s))
	defer images.destroy(&c)
	images.begin_frame(&c)
	for tag in 1 ..= 4 {
		picture := sized_png(8, 8, byte(tag))
		_, failure := images.get(&c, picture[:])
		testing.expect_value(t, failure, images.Failure.None)
	}
	// All four are in use in this frame, so a fifth has nowhere to go.
	five := sized_png(8, 8, 5)
	_, failure := images.get(&c, five[:])
	testing.expect_value(t, failure, images.Failure.Over_Budget)
	testing.expect(t, c.bytes <= images.MAX_BYTES)
	// A later frame frees the room.
	images.begin_frame(&c)
	_, failure = images.get(&c, five[:])
	testing.expect_value(t, failure, images.Failure.None)
	testing.expect(t, c.bytes <= images.MAX_BYTES)
}
