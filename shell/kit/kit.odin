// Package kit is the component kit: how every kit node of a view tree looks. Extensions name a card, a badge, a button,
// a progress bar, or a status and never style it, so every widget matches the host.
//
// Spacing, sizes, text styles, and colors come from tokens, and the kit draws only through draw roles, so no literal
// color lives here. SURFACE is the one list of the kit's nodes, and the reference images in tests/metal are checked
// against it.
package kit

import "core:math"
import abi "../abi"
import "../draw"
import "../images"
import "../layout"
import "../tokens"

// Entry is one kit node: its kind, and the name its reference images carry.
Entry :: struct {
	kind: abi.Node_Kind,
	name: string,
}

// SURFACE is every node kind the kit draws. A kind that is neither here nor in STRUCTURAL has no look decided.
@(rodata)
SURFACE := [?]Entry {
	{.Card, "card"},
	{.Badge, "badge"},
	{.Button, "button"},
	{.Progress, "progress"},
	{.Status, "status"},
	{.Icon_Button, "icon-button"},
	{.Table, "table"},
	{.Image, "image"},
	{.Field, "field"},
	{.Select, "select"},
}

// STRUCTURAL is every node kind that only places or flows others, or is drawn as part of another kit node: a table
// row draws only the separator that sets it off, which belongs to the table.
@(rodata)
STRUCTURAL := [?]abi.Node_Kind{.Box, .Row, .Column, .Text, .Table_Row}

// Button_State is how a node that takes a press looks: at rest, pressed, or for a select, open.
Button_State :: enum {
	Normal,
	Pressed,
	Open,
}

// separated reports a table row that has a row above it, so a separator sets it off. i is the node's index in view.
separated :: proc(view: abi.Tree, i: int) -> bool {
	return i > 0 && view.nodes[i].kind == .Table_Row && view.nodes[i - 1].kind != .Table
}

// emit appends the quads and images of one node, whose layout rect is rect, to list. Its text is drawn from its runs, and fill_of
// names their color. lead is the layout node's first line band, which a status dot centers in.
// separated is for a table row: it draws the hairline on the row's top edge.
// pictures decodes the bitmaps of image nodes, and is nil for a caller that has none, whose images are placeholders.
emit :: proc(view: abi.Tree, node: abi.Node, rect: layout.Rect, lead: f32, list: ^draw.Draw_List, button: Button_State = .Normal, separated := false, pictures: ^images.Cache = nil) {
	switch node.kind {
	case .Box, .Row, .Column, .Text, .Table:
	case .Table_Row:
		if separated {
			append(&list.ops, draw.Quad{rect = {rect.x, rect.y, rect.w, min(tokens.TABLE_SEPARATOR, rect.h)}, fill = .Card_Border})
		}
	case .Card:
		append(&list.ops, draw.Quad{rect = rect, fill = .Card, radius = tokens.CARD_RADIUS, border = tokens.CARD_BORDER, border_fill = .Card_Border})
	case .Badge:
		append(&list.ops, draw.Quad{rect = rect, fill = .Badge, radius = tokens.BADGE_RADIUS})
	case .Button:
		fill := draw.Fill.Button
		switch button {
		case .Normal, .Open:
		case .Pressed:
			fill = .Button_Pressed
		}
		append(&list.ops, draw.Quad{rect = rect, fill = fill, radius = tokens.BUTTON_RADIUS})
	case .Icon_Button:
		// An icon button has no plate at rest, so only the glyph shows. Pressed, a subtle plate sits behind it.
		switch button {
		case .Normal, .Open:
		case .Pressed:
			append(&list.ops, draw.Quad{rect = rect, fill = .Badge, radius = tokens.BUTTON_RADIUS})
		}
	case .Image:
		emit_image(view, node, rect, list, pictures)
	case .Field:
		// A field's look depends on its edit state, which only the store holds, so emit_field draws it.
	case .Select:
		border := draw.Fill.Focus if button == .Open else .Card_Border
		append(&list.ops, draw.Quad{rect = rect, fill = .Card, radius = tokens.FIELD_RADIUS, border = tokens.FIELD_BORDER, border_fill = border})
	case .Progress:
		append(&list.ops, draw.Quad{rect = rect, fill = .Progress_Track, radius = tokens.PROGRESS_RADIUS})
		value: f32
		for prop in abi.node_props(view, node) {
			if v, ok := prop.value.(f32); ok && prop.id == .Value && !math.is_nan(v) {
				value = clamp(v, 0, 1)
			}
		}
		if value > 0 {
			append(&list.ops, draw.Quad{rect = {rect.x, rect.y, rect.w * value, rect.h}, fill = .Progress_Fill, radius = tokens.PROGRESS_RADIUS})
		}
	case .Status:
		fill := draw.Fill.Status_Ok
		for prop in abi.node_props(view, node) {
			if state, ok := prop.value.(u32); ok && prop.id == .State {
				switch abi.Status_State(state) {
				case .Ok:
				case .Unavailable:
					fill = .Status_Unavailable
				case .Sign_In_Required:
					fill = .Status_Sign_In_Required
				case .Stale:
					fill = .Status_Stale
				}
			}
		}
		band := min(lead, rect.h) if lead > 0 else rect.h
		dot := min(tokens.STATUS_DOT, rect.w, band)
		append(&list.ops, draw.Quad{rect = {rect.x, rect.y + (band - dot) / 2, dot, dot}, fill = fill, radius = tokens.STATUS_RADIUS})
	}
}

// emit_image draws an image node's bitmap into its box, or a placeholder plate when there is no bitmap to draw: bytes that
// are not a PNG or a JPEG, a picture over the limits, a decode that failed, or a cache with no room. The plate is the
// badge fill with the card's border, so it reads as an empty slot, never as a blank. The label is never drawn.
@(private)
emit_image :: proc(view: abi.Tree, node: abi.Node, rect: layout.Rect, list: ^draw.Draw_List, pictures: ^images.Cache) {
	if rect.w <= 0 || rect.h <= 0 {
		return
	}
	data: []byte
	fit := abi.Image_Fit.Contain
	mask := abi.Image_Mask.None
	for prop in abi.node_props(view, node) {
		switch v in prop.value {
		case []byte:
			if prop.id == .Image {
				data = v
			}
		case u32:
			#partial switch prop.id {
			case .Fit:
				fit = abi.Image_Fit(v)
			case .Mask:
				mask = abi.Image_Mask(v)
			}
		case f32, string:
		}
	}
	radius: f32
	switch mask {
	case .None:
	case .Rounded:
		radius = tokens.IMAGE_RADIUS
	case .Circle:
		radius = min(rect.w, rect.h) / 2
	}
	if pictures != nil {
		if picture, failure := images.get(pictures, data); failure == .None {
			append(&list.ops, draw.Image {
				rect   = rect,
				dest   = placement(rect, picture.width, picture.height, fit),
				radius = radius,
				id     = picture.id,
				width  = picture.width,
				height = picture.height,
				pixels = picture.pixels,
			})
			return
		}
	}
	append(&list.ops, draw.Quad{rect = rect, fill = .Badge, radius = radius, border = tokens.CARD_BORDER, border_fill = .Card_Border})
}

// placement is where a bitmap of width by height pixels is drawn for fit in box. A contained bitmap is whole and
// centered with the box left clear around it, a covering one fills the box and is cropped evenly, a filled one is stretched.
@(private)
placement :: proc(box: layout.Rect, width, height: int, fit: abi.Image_Fit) -> layout.Rect {
	if fit == .Fill || width <= 0 || height <= 0 {
		return box
	}
	sx, sy := box.w / f32(width), box.h / f32(height)
	scale := min(sx, sy) if fit == .Contain else max(sx, sy)
	w, h := f32(width) * scale, f32(height) * scale
	return {box.x + (box.w - w) / 2, box.y + (box.h - h) / 2, w, h}
}

// fill_of is the color role of the text a node of kind draws, in a run of style. An icon button's glyph is secondary, and primary while pressed.
fill_of :: proc(kind: abi.Node_Kind, button: Button_State = .Normal, style: tokens.Text_Style = .Body) -> draw.Fill {
	#partial switch kind {
	case .Card:
		// A card's title is primary. Its update time, the only label-style run of a card, is secondary.
		return .Text_Secondary if style == .Label else .Text
	case .Select:
		// A select's chevron is secondary to its value.
		return .Text_Secondary if style == .Icon else .Text
	case .Badge:
		return .Text_Secondary
	case .Button:
		return .Text_On_Accent
	case .Icon_Button:
		return .Text if button == .Pressed else .Text_Secondary
	}
	return .Text
}
