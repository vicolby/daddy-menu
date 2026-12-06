// Package images is the shell's decoded-image cache: the bitmaps of the view tree's image nodes, decoded once per
// distinct bytes into premultiplied BGRA, which the kit draws and a painter mirrors into textures. It owns bitmaps and
// the rules around them, so it knows neither Metal nor ImageIO: a Decoder makes the bitmaps, and the cache sniffs,
// counts, bounds, and evicts them.
//
// Only a PNG or a JPEG is decoded. The decoder reads a bitmap's size before it decodes it, so a source larger than
// MAX_SOURCE_SIDE on a side is refused without being decoded, and a larger one that is allowed is scaled down so its
// longest side is MAX_SIDE pixels, the 256 points of the biggest box at the largest backing scale.
//
// Memory is bounded by MAX_BYTES, the one place the bound is stated: the decoded bitmaps held at once. The eviction
// policy is least recently used by get. A bitmap got in the current frame is never evicted, so a Picture stays valid
// until the next begin_frame, which is as long as a painter reads it. When a bitmap does not fit even after every bitmap
// of earlier frames is dropped, get fails with Over_Budget and the kit draws the placeholder, never a blank.
//
// The cache belongs to the shell process, not to a window, so closing and reopening the popover reuses what it holds.
// The closed-popover resident budget this has to fit is in ARCHITECTURE.md. A cache is used from one thread.
package images

// MAX_BYTES is the most memory the cache holds in decoded bitmaps: 4 MiB, four bitmaps of the largest stored size.
MAX_BYTES :: 4 << 20

// MAX_SIDE is the longest side, in pixels, of a stored bitmap. A larger one is scaled down to it.
MAX_SIDE :: 512

// MAX_SOURCE_SIDE is the longest side, in pixels, of a source the decoder accepts, so the pixels a decoder briefly
// holds are bounded too: 1024 by 1024 is 4 MiB.
MAX_SOURCE_SIDE :: 1024

// MAX_ENTRIES is the most bitmaps and remembered failures the cache holds, so the failures, which cost no pixels, are bounded.
MAX_ENTRIES :: 128

// Failure is why there is no picture. Unsupported, Too_Large, and Corrupt are about the bytes and are remembered;
// Over_Budget is about the cache and is not.
Failure :: enum u8 {
	None,
	// Unsupported is bytes that are neither a PNG nor a JPEG.
	Unsupported,
	// Too_Large is a source over MAX_SOURCE_SIDE on a side.
	Too_Large,
	// Corrupt is a PNG or a JPEG the decoder could not decode.
	Corrupt,
	// Over_Budget is a bitmap that does not fit MAX_BYTES beside the ones in use in this frame.
	Over_Budget,
}

// Picture is a decoded bitmap: tightly packed rows of width * 4 premultiplied BGRA bytes, owned by the cache and valid
// until the next begin_frame. id names the bytes it was decoded from.
Picture :: struct {
	id:     u64,
	width:  int,
	height: int,
	pixels: []byte,
}

// Decoder is image decoding as a dependency.
// probe reads the encoded bytes' header and returns the size the stored bitmap has, which stored_size computes from the
// source's size, or Too_Large for a source over MAX_SOURCE_SIDE on a side, or Corrupt for bytes it cannot read.
// decode fills pixels, which holds width * height * 4 bytes, and reports false for bytes it cannot decode.
Decoder :: struct {
	data:   rawptr,
	probe:  proc(data: rawptr, encoded: []byte) -> (width, height: int, failure: Failure),
	decode: proc(data: rawptr, encoded: []byte, width, height: int, pixels: []byte) -> bool,
}

// Counters are what the cache has done, for tests. They only grow.
Counters :: struct {
	probes:    int,
	decodes:   int,
	evictions: int,
}

@(private)
Entry :: struct {
	failure: Failure,
	width:   int,
	height:  int,
	pixels:  []byte,
	// frame is the begin_frame count this entry was last got in, and tick the order of that get among all.
	frame:   u64,
	tick:    u64,
}

Cache :: struct {
	decoder:  Decoder,
	entries:  map[u64]Entry,
	// bytes is the decoded bitmaps held, at most MAX_BYTES.
	bytes:    int,
	frame:    u64,
	tick:     u64,
	counters: Counters,
}

init :: proc(c: ^Cache, decoder: Decoder) {
	c^ = Cache {
		decoder = decoder,
	}
}

destroy :: proc(c: ^Cache) {
	for _, e in c.entries {
		delete(e.pixels)
	}
	delete(c.entries)
	c^ = {}
}

// begin_frame starts a frame: what was got in earlier frames may be evicted now. Pictures got before it are not valid after.
begin_frame :: proc(c: ^Cache) {
	c.frame += 1
}

// stored_size is the size a decoder stores a source of width by height pixels at: the source, or scaled down keeping its
// proportions so the longer side is MAX_SIDE. A side is at least one pixel.
stored_size :: proc(width, height: int) -> (w, h: int) {
	longest := max(width, height)
	if longest <= MAX_SIDE {
		return width, height
	}
	return max(1, width * MAX_SIDE / longest), max(1, height * MAX_SIDE / longest)
}

// get returns the picture of encoded, decoding it if the cache does not hold it. Equal bytes are one picture.
get :: proc(c: ^Cache, encoded: []byte) -> (p: Picture, failure: Failure) {
	format := sniff(encoded)
	if format == .None {
		return {}, .Unsupported
	}
	id := identify(encoded)
	if e, held := &c.entries[id]; held {
		c.tick += 1
		e.frame, e.tick = c.frame, c.tick
		if e.failure != .None {
			return {}, e.failure
		}
		return Picture{id = id, width = e.width, height = e.height, pixels = e.pixels}, .None
	}
	if !complete(format, encoded) {
		return {}, remember_failure(c, id, .Corrupt)
	}
	c.counters.probes += 1
	width, height, bad := c.decoder.probe(c.decoder.data, encoded)
	if bad != .None {
		return {}, remember_failure(c, id, bad)
	}
	if width < 1 || height < 1 || width > MAX_SIDE || height > MAX_SIDE {
		return {}, remember_failure(c, id, .Corrupt)
	}
	size := width * height * 4
	if !make_room(c, size) {
		return {}, .Over_Budget
	}
	pixels := make([]byte, size)
	c.counters.decodes += 1
	if !c.decoder.decode(c.decoder.data, encoded, width, height, pixels) {
		delete(pixels)
		return {}, remember_failure(c, id, .Corrupt)
	}
	c.tick += 1
	c.entries[id] = Entry{width = width, height = height, pixels = pixels, frame = c.frame, tick = c.tick}
	c.bytes += size
	return Picture{id = id, width = width, height = height, pixels = pixels}, .None
}

@(private)
remember_failure :: proc(c: ^Cache, id: u64, failure: Failure) -> Failure {
	if len(c.entries) >= MAX_ENTRIES && !evict_one(c) {
		return failure
	}
	c.tick += 1
	c.entries[id] = Entry{failure = failure, frame = c.frame, tick = c.tick}
	return failure
}

// make_room evicts bitmaps of earlier frames, least recently used first, until size more bytes fit. It reports false,
// leaving everything in use in place, when they cannot.
@(private)
make_room :: proc(c: ^Cache, size: int) -> bool {
	for c.bytes + size > MAX_BYTES || len(c.entries) >= MAX_ENTRIES {
		if !evict_one(c) {
			return false
		}
	}
	return true
}

// evict_one drops the least recently used entry of an earlier frame, and reports false when there is none.
@(private)
evict_one :: proc(c: ^Cache) -> bool {
	oldest: u64
	found := false
	for id, e in c.entries {
		if e.frame == c.frame {
			continue
		}
		if !found || e.tick < c.entries[oldest].tick {
			oldest, found = id, true
		}
	}
	if !found {
		return false
	}
	e := c.entries[oldest]
	c.bytes -= len(e.pixels)
	delete(e.pixels)
	delete_key(&c.entries, oldest)
	c.counters.evictions += 1
	return true
}

@(private)
Format :: enum u8 {
	None,
	PNG,
	JPEG,
}

// sniff is the format encoded's signature names, or None for bytes that are neither a PNG nor a JPEG.
@(private)
sniff :: proc(encoded: []byte) -> Format {
	PNG_SIGNATURE :: [8]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if len(encoded) >= len(PNG_SIGNATURE) && (^[8]byte)(raw_data(encoded))^ == PNG_SIGNATURE {
		return .PNG
	}
	if len(encoded) >= 3 && encoded[0] == 0xff && encoded[1] == 0xd8 && encoded[2] == 0xff {
		return .JPEG
	}
	return .None
}

// complete reports whether encoded ends the way a whole file of its format does: a PNG with its IEND chunk, a JPEG with
// its end-of-image marker. A system decoder draws a file cut short as a blank bitmap without saying so, and a widget that
// embedded half a picture should see the placeholder, so this is checked here, in front of every decoder.
@(private)
complete :: proc(format: Format, encoded: []byte) -> bool {
	switch format {
	case .None:
		return false
	case .PNG:
		IEND :: [12]byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
		return len(encoded) >= len(IEND) && (^[12]byte)(raw_data(encoded[len(encoded) - len(IEND):]))^ == IEND
	case .JPEG:
		return len(encoded) >= 4 && encoded[len(encoded) - 2] == 0xff && encoded[len(encoded) - 1] == 0xd9
	}
	return false
}

// identify is the id of encoded: FNV-1a over its length and bytes. The cache trusts that two sources never collide, as
// they are one widget author's own pictures and a collision only shows one of them in place of another.
@(private)
identify :: proc(encoded: []byte) -> u64 {
	h := u64(14695981039346656037)
	length := u64(len(encoded))
	for i in 0 ..< 8 {
		h = (h ~ ((length >> (8 * u64(i))) & 0xff)) * 1099511628211
	}
	for b in encoded {
		h = (h ~ u64(b)) * 1099511628211
	}
	return h
}
