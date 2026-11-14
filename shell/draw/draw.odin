// Package draw is the renderer seam: a draw list of quads, glyph runs, paths, and images for the damaged region, and the
// Painter that consumes it. A host adds a backend by implementing Painter; the retained store never knows which one it feeds.
// Colors are roles, not values, so a painter takes them from the design tokens and the draw list stays platform-free.
package draw

import "base:builtin"
import "../layout"
import "../tokens"

// Fill names the token color a quad, path, or glyph run is painted with.
Fill :: enum u8 {
	Card,
	Badge,
	Button,
	Progress_Track,
	Progress_Fill,
	Status_Ok,
	Status_Unavailable,
	Status_Sign_In_Required,
	Status_Stale,
}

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
}

// Path is a polyline, filled when closed. No v1 node produces one; the kind is here so a backend implements it once.
Path :: struct {
	points: []Point,
	closed: bool,
	fill:   Fill,
}

// Image is a bitmap placed in a rect. No v1 node produces one.
Image :: struct {
	rect: layout.Rect,
	id:   u64,
}

Op :: union {
	Quad,
	Glyph_Run,
	Path,
	Image,
}

// Draw_List is what one frame paints: ops in paint order and the damage region.
// Ops may extend outside damage. The painter must clip to damage, leaving everything outside it untouched.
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

// fill_color is the token color of a fill role.
fill_color :: proc(fill: Fill) -> tokens.Color {
	switch fill {
	case .Card:
		return tokens.CARD_COLOR
	case .Badge:
		return tokens.BADGE_COLOR
	case .Button:
		return tokens.BUTTON_COLOR
	case .Progress_Track:
		return tokens.PROGRESS_TRACK_COLOR
	case .Progress_Fill:
		return tokens.PROGRESS_FILL_COLOR
	case .Status_Ok:
		return tokens.STATUS_OK_COLOR
	case .Status_Unavailable:
		return tokens.STATUS_UNAVAILABLE_COLOR
	case .Status_Sign_In_Required:
		return tokens.STATUS_SIGN_IN_REQUIRED_COLOR
	case .Status_Stale:
		return tokens.STATUS_STALE_COLOR
	}
	return {}
}
