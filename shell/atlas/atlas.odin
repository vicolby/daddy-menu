// Package atlas is the shell's glyph atlas: glyph bitmaps rasterized once per glyph key into shared CPU pages, which a
// painter uploads to its textures. It owns bitmaps only, so it knows neither Metal nor Core Text: a Rasterizer makes the
// bitmaps, and the atlas packs, counts, bounds, and evicts them.
//
// The atlas belongs to the shell process, not to a window. Closing and reopening the popover reuses every glyph already
// rasterized, so nothing is rasterized on the frame path for a glyph already seen.
//
// A page holds one kind of bitmap: Coverage (one byte of coverage per pixel, tinted by the painter) for ordinary text,
// and Color (premultiplied BGRA) for color glyphs such as emoji.
//
// Memory is bounded by LIMITS, the one place the bound is stated: a fixed number of fixed-size pages per kind, allocated
// as needed. The eviction policy is page-granular least recently used. Packing is by shelves and a glyph is never
// removed alone, so when a kind is full and has no room for a new glyph, the page of that kind that was used least
// recently, by frame, is cleared and reused, and every glyph on it is forgotten. A page used in the current frame is
// never evicted, so a slot taken in a frame stays valid for that frame. If no page may be evicted the glyph has no slot
// this frame, and the caller skips it.
package atlas

import "core:mem"

// Page_Kind is what a page stores.
Page_Kind :: enum u8 {
	Coverage,
	Color,
}

// BYTES_PER_PIXEL is the size of a pixel of each kind of page.
@(rodata)
BYTES_PER_PIXEL := [Page_Kind]int {
	.Coverage = 1,
	.Color    = 4,
}

// Limits bounds an atlas: every page is page_size pixels square, and max_pages of each kind may exist.
Limits :: struct {
	page_size: int,
	max_pages: [Page_Kind]int,
}

// LIMITS is the memory bound of the shell's atlas: 8 coverage pages of 256 KiB and 2 color pages of 1 MiB, 4 MiB in all.
// The closed-popover memory budget in ARCHITECTURE.md is sized with this number.
LIMITS :: Limits {
	page_size = 512,
	max_pages = {.Coverage = 8, .Color = 2},
}

// MAX_BYTES is the most memory LIMITS lets an atlas hold in pages.
MAX_BYTES :: LIMITS.page_size * LIMITS.page_size * (LIMITS.max_pages[.Coverage] * 1 + LIMITS.max_pages[.Color] * 4)

// Key names one rasterized glyph. Every field is a u32 so a key has no padding to hash.
// size and scale are in thousandths: 13 points at 2 backing pixels per point is size 13000 and scale 2000.
// subpixel is the quarter pixel, 0 to 3, the glyph origin sits right of a whole backing pixel.
Key :: struct {
	font:     u32,
	glyph:    u32,
	size:     u32,
	scale:    u32,
	subpixel: u32,
}

Page_Id :: struct {
	kind:  Page_Kind,
	index: int,
}

// Slot is where a glyph is: its rect in pixels on a page, the same rect as texture coordinates (u0, v0, u1, v1), and its
// metrics. left and top place the bitmap's top left corner from the glyph origin in backing pixels: the bitmap starts
// left pixels right of the origin and top pixels above the baseline. A glyph with no ink, such as a space, has a
// zero size.
Slot :: struct {
	page:  Page_Id,
	x, y:  int,
	w, h:  int,
	uv:    [4]f32,
	left:  int,
	top:   int,
}

// Bitmap is a rasterized glyph: tightly packed rows of width * bytes per pixel bytes, allocated by the Rasterizer.
Bitmap :: struct {
	kind:          Page_Kind,
	width, height: int,
	left, top:     int,
	pixels:        []byte,
}

// Rasterizer makes the bitmap of one glyph key, in allocator. It reports false when the glyph cannot be drawn.
Rasterizer :: struct {
	data:      rawptr,
	rasterize: proc(data: rawptr, key: Key, allocator := context.allocator) -> (Bitmap, bool),
}

// Change is a region of a page that changed since the last take_changes, in pixels.
Change :: struct {
	page:       Page_Id,
	x, y, w, h: int,
}

// Counters is what the atlas did, for tests and the stats view.
Counters :: struct {
	// rasterized is bitmaps made; hits is slot calls answered from the atlas.
	rasterized:     int,
	hits:           int,
	evicted_pages:  int,
	evicted_glyphs: int,
	// overflows is glyphs that got no slot: too large for a page, or no page free to evict this frame.
	overflows:      int,
}

@(private)
Shelf :: struct {
	y, h, used: int,
}

@(private)
Page :: struct {
	pixels:    []byte,
	shelves:   [dynamic]Shelf,
	// next_y is the first row below every shelf.
	next_y:    int,
	last_used: int,
	// dirty is the region to upload, and has_dirty says whether there is one.
	dirty:     Change,
	has_dirty: bool,
}

Atlas :: struct {
	rasterizer: Rasterizer,
	limits:     Limits,
	counters:   Counters,
	pages:      [Page_Kind][dynamic]Page,
	entries:    map[Key]Slot,
	frame:      int,
}

init :: proc(a: ^Atlas, rasterizer: Rasterizer, limits: Limits = LIMITS) {
	a^ = Atlas {
		rasterizer = rasterizer,
		limits     = limits,
	}
}

destroy :: proc(a: ^Atlas) {
	for kind in Page_Kind {
		for &page in a.pages[kind] {
			delete(page.pixels)
			delete(page.shelves)
		}
		delete(a.pages[kind])
	}
	delete(a.entries)
	a^ = {}
}

// begin_frame starts a frame. Pages that slot touches from now on cannot be evicted until the next begin_frame.
begin_frame :: proc(a: ^Atlas) {
	a.frame += 1
}

// max_bytes is the most memory a's pages can hold.
max_bytes :: proc(a: ^Atlas) -> int {
	total := 0
	for kind in Page_Kind {
		total += a.limits.max_pages[kind] * a.limits.page_size * a.limits.page_size * BYTES_PER_PIXEL[kind]
	}
	return total
}

// bytes is the memory a's pages hold now.
bytes :: proc(a: ^Atlas) -> int {
	total := 0
	for kind in Page_Kind {
		for page in a.pages[kind] {
			total += len(page.pixels)
		}
	}
	return total
}

page_size :: proc(a: ^Atlas) -> int {
	return a.limits.page_size
}

// page_pixels is the bitmap of a page: page_size rows of page_size pixels, one or four bytes each.
page_pixels :: proc(a: ^Atlas, id: Page_Id) -> []byte {
	return a.pages[id.kind][id.index].pixels
}

// page_count is how many pages of kind exist, for a painter that keeps a texture for each.
page_count :: proc(a: ^Atlas, kind: Page_Kind) -> int {
	return len(a.pages[kind])
}

// slot is where the bitmap of key is, rasterizing it first when the atlas has not seen the key. It reports false when
// the glyph cannot be drawn or has no room this frame.
slot :: proc(a: ^Atlas, key: Key) -> (Slot, bool) {
	if found, ok := a.entries[key]; ok {
		a.counters.hits += 1
		if found.w > 0 {
			a.pages[found.page.kind][found.page.index].last_used = a.frame
		}
		return found, true
	}
	bitmap, ok := a.rasterizer.rasterize(a.rasterizer.data, key, context.allocator)
	if !ok {
		a.counters.overflows += 1
		return {}, false
	}
	defer delete(bitmap.pixels)
	s, placed := place(a, bitmap)
	if !placed {
		a.counters.overflows += 1
		return {}, false
	}
	a.counters.rasterized += 1
	a.entries[key] = s
	return s, true
}

// take_changes appends the regions that changed since the last call to out, one per page, and forgets them.
take_changes :: proc(a: ^Atlas, out: ^[dynamic]Change) {
	for kind in Page_Kind {
		for &page in a.pages[kind] {
			if page.has_dirty {
				append(out, page.dirty)
				page.has_dirty = false
			}
		}
	}
}

// place copies bitmap into a page of its kind, making or evicting a page when none has room.
@(private)
place :: proc(a: ^Atlas, bitmap: Bitmap) -> (Slot, bool) {
	size := a.limits.page_size
	if bitmap.width <= 0 || bitmap.height <= 0 {
		return Slot{page = {kind = bitmap.kind}, left = bitmap.left, top = bitmap.top}, true
	}
	// A glyph keeps one pixel of margin on each side, so a sampler never reads its neighbor.
	w, h := bitmap.width + 2, bitmap.height + 2
	if w > size || h > size {
		return {}, false
	}
	kind := bitmap.kind
	index := -1
	x, y: int
	for i in 0 ..< len(a.pages[kind]) {
		if px, py, fits := fit(&a.pages[kind][i], size, w, h); fits {
			index, x, y = i, px, py
			break
		}
	}
	if index < 0 {
		if len(a.pages[kind]) < a.limits.max_pages[kind] {
			append(&a.pages[kind], Page{pixels = make([]byte, size * size * BYTES_PER_PIXEL[kind])})
			index = len(a.pages[kind]) - 1
		} else {
			index = least_recently_used(a, kind)
			if index < 0 {
				return {}, false
			}
			evict(a, kind, index)
		}
		fits: bool
		x, y, fits = fit(&a.pages[kind][index], size, w, h)
		assert(fits, "a glyph that fits a page did not fit an empty one")
	}
	page := &a.pages[kind][index]
	page.last_used = a.frame
	reserve(page, y, h, x + w)
	bpp := BYTES_PER_PIXEL[kind]
	stride := bitmap.width * bpp
	for row in 0 ..< bitmap.height {
		dst := ((y + 1 + row) * size + x + 1) * bpp
		copy(page.pixels[dst:][:stride], bitmap.pixels[row * stride:][:stride])
	}
	mark_dirty(page, Change{page = {kind, index}, x = x, y = y, w = w, h = h})
	inner_x, inner_y := x + 1, y + 1
	return Slot {
			page = {kind, index},
			x = inner_x,
			y = inner_y,
			w = bitmap.width,
			h = bitmap.height,
			uv = {
				f32(inner_x) / f32(size),
				f32(inner_y) / f32(size),
				f32(inner_x + bitmap.width) / f32(size),
				f32(inner_y + bitmap.height) / f32(size),
			},
			left = bitmap.left,
			top = bitmap.top,
		},
		true
}

// fit finds room for a w by h rect on page: the shortest shelf that is tall enough and has width left, else a new shelf.
@(private)
fit :: proc(page: ^Page, size, w, h: int) -> (x, y: int, ok: bool) {
	best := -1
	for shelf, i in page.shelves {
		if shelf.h >= h && shelf.used + w <= size && (best < 0 || shelf.h < page.shelves[best].h) {
			best = i
		}
	}
	if best >= 0 {
		return page.shelves[best].used, page.shelves[best].y, true
	}
	if page.next_y + h <= size {
		return 0, page.next_y, true
	}
	return 0, 0, false
}

// reserve records that the rect at y, h tall and reaching x_end is taken, opening a shelf at y when there is none.
@(private)
reserve :: proc(page: ^Page, y, h, x_end: int) {
	for &shelf in page.shelves {
		if shelf.y == y {
			shelf.used = x_end
			return
		}
	}
	append(&page.shelves, Shelf{y = y, h = h, used = x_end})
	page.next_y = y + h
}

@(private)
mark_dirty :: proc(page: ^Page, c: Change) {
	if !page.has_dirty {
		page.dirty, page.has_dirty = c, true
		return
	}
	x0, y0 := min(page.dirty.x, c.x), min(page.dirty.y, c.y)
	x1, y1 := max(page.dirty.x + page.dirty.w, c.x + c.w), max(page.dirty.y + page.dirty.h, c.y + c.h)
	page.dirty = Change{page = c.page, x = x0, y = y0, w = x1 - x0, h = y1 - y0}
}

// least_recently_used is the page of kind used longest ago, or -1 when every page was used this frame.
@(private)
least_recently_used :: proc(a: ^Atlas, kind: Page_Kind) -> int {
	best := -1
	for page, i in a.pages[kind] {
		if page.last_used < a.frame && (best < 0 || page.last_used < a.pages[kind][best].last_used) {
			best = i
		}
	}
	return best
}

// evict clears a page and forgets its glyphs. The whole page is uploaded next, so its texture holds no stale pixels.
@(private)
evict :: proc(a: ^Atlas, kind: Page_Kind, index: int) {
	page := &a.pages[kind][index]
	mem.zero_slice(page.pixels)
	clear(&page.shelves)
	page.next_y = 0
	size := a.limits.page_size
	page.dirty, page.has_dirty = Change{page = {kind, index}, w = size, h = size}, true
	gone := make([dynamic]Key)
	defer delete(gone)
	for key, s in a.entries {
		if s.w > 0 && s.page == (Page_Id{kind, index}) {
			append(&gone, key)
		}
	}
	for key in gone {
		delete_key(&a.entries, key)
	}
	a.counters.evicted_pages += 1
	a.counters.evicted_glyphs += len(gone)
}
