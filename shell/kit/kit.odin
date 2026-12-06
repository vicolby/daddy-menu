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
}

// STRUCTURAL is every node kind that only places or flows others, or is drawn as part of another kit node: a table
// row draws only the separator that sets it off, which belongs to the table.
@(rodata)
STRUCTURAL := [?]abi.Node_Kind{.Box, .Row, .Column, .Text, .Table_Row}

Button_State :: enum {
	Normal,
	Pressed,
}

// separated reports a table row that has a row above it, so a separator sets it off. i is the node's index in view.
separated :: proc(view: abi.Tree, i: int) -> bool {
	return i > 0 && view.nodes[i].kind == .Table_Row && view.nodes[i - 1].kind != .Table
}

// emit appends the quads of one node, whose layout rect is rect, to list. Its text is drawn from its runs, and fill_of
// names their color. lead is the layout node's first line band, which a status dot centers in.
// separated is for a table row: it draws the hairline on the row's top edge.
emit :: proc(view: abi.Tree, node: abi.Node, rect: layout.Rect, lead: f32, list: ^draw.Draw_List, button: Button_State = .Normal, separated := false) {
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
		case .Normal:
		case .Pressed:
			fill = .Button_Pressed
		}
		append(&list.ops, draw.Quad{rect = rect, fill = fill, radius = tokens.BUTTON_RADIUS})
	case .Icon_Button:
		// An icon button has no plate at rest, so only the glyph shows. Pressed, a subtle plate sits behind it.
		switch button {
		case .Normal:
		case .Pressed:
			append(&list.ops, draw.Quad{rect = rect, fill = .Badge, radius = tokens.BUTTON_RADIUS})
		}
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

// fill_of is the color role of the text a node of kind draws, in a run of style. An icon button's glyph is secondary, and primary while pressed.
fill_of :: proc(kind: abi.Node_Kind, button: Button_State = .Normal, style: tokens.Text_Style = .Body) -> draw.Fill {
	#partial switch kind {
	case .Card:
		// A card's title is primary. Its update time, the only label-style run of a card, is secondary.
		return .Text_Secondary if style == .Label else .Text
	case .Badge:
		return .Text_Secondary
	case .Button:
		return .Text_On_Accent
	case .Icon_Button:
		return .Text if button == .Pressed else .Text_Secondary
	}
	return .Text
}
