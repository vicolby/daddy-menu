#+build darwin
package metal_test

import "core:encoding/endian"
import "core:fmt"
import "core:hash"
import "core:image/png"
import "core:os"
import "core:testing"

// REFERENCE_DIR holds the reference images. They are straight (not premultiplied) RGBA PNGs.
REFERENCE_DIR :: #directory + "testdata/"

// TOLERANCE is how far, per premultiplied channel, a pixel may differ from its reference: room for rounding in the
// premultiplied to straight round trip and in a GPU's blending, not for a shape that moved.
TOLERANCE :: 2

// TEXT_TOLERANCE is how far, per premultiplied channel, a text pixel may differ from its reference.
// TEXT_OUTLIERS is how many pixels may exceed it. Core Text's fringe on macos-26 is a handful of texels, and the
// worst channel delta is not stable across runners: 61 on one, then 96 on a single pixel. Four is below the smallest
// mark in these references, which differs from its card on at least five pixels by more than TEXT_TOLERANCE.
TEXT_TOLERANCE :: 64
TEXT_OUTLIERS :: 4

// compare_reference checks canvas pixels (premultiplied BGRA) against the reference image name. With
// DM_UPDATE_REFERENCES set it writes the image instead, so a visual change is reviewed as a diff of the PNG.
// DM_METAL_EVIDENCE_DIR also saves actual rendered PNGs there without changing the references.
// outliers is how many pixels may exceed tolerance. Quad references allow none.
compare_reference :: proc(t: ^testing.T, name: string, pixels: []byte, width, height: int, tolerance := TOLERANCE, outliers := 0) {
	path := fmt.tprintf("%s%s", REFERENCE_DIR, name)
	if dir, found := os.lookup_env_alloc("DM_METAL_EVIDENCE_DIR", context.temp_allocator); found && dir != "" {
		encoded := encode_png(pixels, width, height)
		defer delete(encoded)
		testing.expect(t, os.write_entire_file(fmt.tprintf("%s/%s", dir, name), encoded) == nil, "cannot write rendered evidence")
	}
	if update, found := os.lookup_env_alloc("DM_UPDATE_REFERENCES", context.temp_allocator); found && update != "" {
		encoded := encode_png(pixels, width, height)
		defer delete(encoded)
		testing.expect(t, os.write_entire_file(path, encoded) == nil, "cannot write the reference")
		return
	}
	data, read_err := os.read_entire_file(path, context.allocator)
	if !testing.expectf(t, read_err == nil, "missing reference %s; run with DM_UPDATE_REFERENCES=1 to create it", path) {
		return
	}
	defer delete(data)
	img, err := png.load_from_bytes(data, {.alpha_add_if_missing})
	if !testing.expectf(t, err == nil, "cannot decode %s: %v", path, err) {
		return
	}
	defer png.destroy(img)
	if !testing.expectf(t, img.width == width && img.height == height && img.channels == 4 && img.depth == 8, "%s is %dx%d, want %dx%d", name, img.width, img.height, width, height) {
		return
	}
	reference := img.pixels[:]
	worst, bad := 0, 0
	for i in 0 ..< width * height {
		a := int(reference[i * 4 + 3])
		// The canvas is BGRA and premultiplied; the reference is RGBA and straight.
		want := [4]int{
			(int(reference[i * 4 + 2]) * a + 127) / 255,
			(int(reference[i * 4 + 1]) * a + 127) / 255,
			(int(reference[i * 4]) * a + 127) / 255,
			a,
		}
		for c in 0 ..< 4 {
			diff := abs(int(pixels[i * 4 + c]) - want[c])
			worst = max(worst, diff)
			if diff > tolerance {
				bad += 1
				break
			}
		}
	}
	testing.expectf(t, bad <= outliers, "%s: %d pixels differ from the reference by more than %d (worst %d)", name, bad, tolerance, worst)
}

// encode_png writes canvas pixels as a straight RGBA PNG, using stored (uncompressed) deflate blocks.
encode_png :: proc(pixels: []byte, width, height: int) -> []byte {
	raw := make([]byte, height * (1 + width * 4))
	defer delete(raw)
	for y in 0 ..< height {
		row := raw[y * (1 + width * 4):]
		row[0] = 0
		for x in 0 ..< width {
			i := (y * width + x) * 4
			a := int(pixels[i + 3])
			straight :: proc(c: byte, a: int) -> byte {
				return 0 if a == 0 else byte(min((int(c) * 255 + a / 2) / a, 255))
			}
			row[1 + x * 4 + 0] = straight(pixels[i + 2], a)
			row[1 + x * 4 + 1] = straight(pixels[i + 1], a)
			row[1 + x * 4 + 2] = straight(pixels[i], a)
			row[1 + x * 4 + 3] = byte(a)
		}
	}

	zlib: [dynamic]byte
	defer delete(zlib)
	append(&zlib, 0x78, 0x01)
	for offset := 0; offset < len(raw) || offset == 0; offset += 65535 {
		block := raw[offset:min(offset + 65535, len(raw))]
		final: byte = 1 if offset + 65535 >= len(raw) else 0
		append(&zlib, final, byte(len(block)), byte(len(block) >> 8), byte(~len(block)), byte(~len(block) >> 8))
		append(&zlib, ..block)
	}
	adler: [4]byte
	endian.put_u32(adler[:], .Big, hash.adler32(raw))
	append(&zlib, ..adler[:])

	out: [dynamic]byte
	append(&out, 0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n')
	header: [13]byte
	endian.put_u32(header[0:], .Big, u32(width))
	endian.put_u32(header[4:], .Big, u32(height))
	header[8], header[9] = 8, 6
	append_chunk(&out, "IHDR", header[:])
	append_chunk(&out, "IDAT", zlib[:])
	append_chunk(&out, "IEND", nil)
	return out[:]
}

append_chunk :: proc(out: ^[dynamic]byte, kind: string, data: []byte) {
	length: [4]byte
	endian.put_u32(length[:], .Big, u32(len(data)))
	append(out, ..length[:])
	start := len(out)
	append(out, kind)
	append(out, ..data)
	crc: [4]byte
	endian.put_u32(crc[:], .Big, hash.crc32(out[start:]))
	append(out, ..crc[:])
}
