// Package draw is the renderer seam: a draw list of quads, glyph runs, paths, and images for the damaged region, and the
// Painter that consumes it. A host adds a backend by implementing Painter; the retained store never knows which one it feeds.
// Colors are roles, not values; each painter resolves them, so the draw list stays platform-free.
package draw

import "base:builtin"
import "../layout"
import "../tokens"

// Fill names the color role a quad, path, or glyph run is painted with. The roles and their colors are the tokens' Role.
Fill :: tokens.Role

// Point is one path vertex.
Point :: struct {
	x, y: f32,
}

// Quad is a filled rectangle. The zero value of every field after fill is a square quad with no border and no clip.
// Lengths are in points. A painter rounds the corners by radius, which it limits to half the shorter side, and draws the
// border inside rect over the fill.
Quad :: struct {
	rect:        layout.Rect,
	fill:        Fill,
	radius:      f32,
	border:      f32,
	border_fill: Fill,
	// clip, when set, cuts the quad to that rectangle on top of the damage region.
	clip:        Maybe(layout.Rect),
}

// Glyph_Run is one line of text. text aliases the store's retained tree and is valid until the painter returns.
// When ellipsis is set, tokens.ELLIPSIS follows text, and width covers both.
Glyph_Run :: struct {
	text:     string,
	style:    tokens.Text_Style,
	ellipsis: bool,
	x:        f32,
	baseline: f32,
	width:    f32,
	// fill is the color role of the text. The zero value is the color of body text.
	fill:     Fill,
	// clip, when set, crops the run's ink to that rectangle, so ink never lands outside the node whose damage clears it.
	clip:     Maybe(layout.Rect),
}

// Path is a polyline, filled when closed. No v1 node produces one; the kind is here so a backend implements it once.
Path :: struct {
	points: []Point,
	closed: bool,
	fill:   Fill,
}

// Image is a decoded bitmap drawn into a box. The image node produces it.
// The bitmap is stretched over dest, and only what lies inside rect shows: rect's corners are rounded by radius, which a
// painter limits to half the shorter side. So dest is rect for a bitmap that fills its box, smaller than rect for one that
// is contained, with the box left clear around it, and larger than rect for one that covers, with the overflow cut off.
// id names the bytes the bitmap was decoded from, so a painter can keep its texture for as long as the same id comes
// back. pixels is width * height * 4 bytes of premultiplied BGRA, tightly packed, and valid until the painter returns.
Image :: struct {
	rect:   layout.Rect,
	dest:   layout.Rect,
	radius: f32,
	id:     u64,
	width:  int,
	height: int,
	pixels: []byte,
	// clip, when set, cuts the image to that rectangle on top of the damage region.
	clip:   Maybe(layout.Rect),
}

Op :: union {
	Quad,
	Glyph_Run,
	Path,
	Image,
}

// Draw_List is what one frame paints: ops in paint order and the damage region.
// Ops may extend outside damage. The painter must clip to damage, leaving everything outside it untouched.
// Damage must align to the painter's backing-pixel grid, and ops must include every contribution to those pixels;
// retained.frame prepares both using the painter's scale.
Draw_List :: struct {
	damage: [dynamic]layout.Rect,
	ops:    [dynamic]Op,
}

destroy :: proc(list: ^Draw_List) {
	delete(list.damage)
	delete(list.ops)
	list^ = {}
}

// clear empties the list and keeps its storage.
clear :: proc(list: ^Draw_List) {
	builtin.clear(&list.damage)
	builtin.clear(&list.ops)
}

// Painter consumes draw lists. paint is called once per frame and only with a non-empty damage region.
Painter :: struct {
	data:  rawptr,
	paint: proc(data: rawptr, list: Draw_List),
}
