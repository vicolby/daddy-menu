package changebar

import "../draw"
import "../layout"
import "../tokens"

// Geometry is where the bar's parts sit, in points from the top left of the popover, for a bar whose top edge is at top.
// The bar takes no room while it is None. Its rows do not wrap, so its height follows only how many rows and buttons it has.
Geometry :: struct {
	// card is the bar's card. text_x is where its rows start, and inner_width is the room they have.
	card:         layout.Rect,
	text_x:       f32,
	inner_width:  f32,
	// first_row is the top of the first row, row_height the height of every row.
	first_row:    f32,
	row_height:   f32,
	ascent:       f32,
	// keep and undo are the buttons' rects, which are empty when the button is not shown.
	keep:         layout.Rect,
	undo:         layout.Rect,
	// height is how much of the popover the bar takes, its card and the gap below it.
	height:       f32,
}

// geometry is the layout of the bar in a popover width points wide, with its top edge at top.
geometry :: proc(b: ^Bar, top, width: f32) -> (g: Geometry) {
	if b.phase == .None || len(b.rows) == 0 {
		return
	}
	label := b.m.metrics(b.m.data, .Label)
	g.row_height = label.ascent + label.descent + label.leading
	g.ascent = label.ascent

	inset := tokens.POPOVER_INSET
	g.card = layout.Rect{inset, top, max(width - 2 * inset, 0), 0}
	g.text_x = g.card.x + tokens.FIELD_PADDING_X
	g.inner_width = max(g.card.w - 2 * tokens.FIELD_PADDING_X, 0)
	g.first_row = top + tokens.FIELD_PADDING_Y

	y := g.first_row + f32(len(b.rows)) * g.row_height + f32(len(b.rows) - 1) * tokens.BAR_ROW_GAP
	if shown(b, .Keep) || shown(b, .Undo) {
		height := g.row_height + 2 * tokens.BUTTON_PADDING_Y
		y += tokens.FIELD_STATUS_GAP * 2
		// The primary button is the rightmost.
		right := g.text_x + g.inner_width
		if shown(b, .Keep) {
			w := button_width(b, KEEP_LABEL)
			g.keep = layout.Rect{right - w, y, w, height}
			right -= w + tokens.GAP
		}
		if shown(b, .Undo) {
			w := button_width(b, UNDO_LABEL)
			g.undo = layout.Rect{right - w, y, w, height}
		}
		y += height
	}
	g.card.h = y + tokens.FIELD_PADDING_Y - top
	g.height = g.card.h + tokens.POPOVER_INSET
	return
}

@(private)
button_width :: proc(b: ^Bar, label: string) -> f32 {
	return b.m.width(b.m.data, label, .Label) + 2 * tokens.BUTTON_PADDING_X
}

// height is how tall the bar is.
height :: proc(b: ^Bar) -> f32 {
	return geometry(b, 0, b.width).height
}

// emit appends the ops that draw the bar in a popover width points wide, with its top edge at top, to list.
emit :: proc(b: ^Bar, top, width: f32, list: ^draw.Draw_List) {
	b.width = width
	g := geometry(b, top, width)
	if g.height == 0 {
		return
	}
	append(&list.ops, draw.Quad {
		rect        = g.card,
		fill        = .Card,
		radius      = tokens.FIELD_RADIUS,
		border      = tokens.FIELD_BORDER,
		border_fill = .Card_Border,
	})
	for row, i in b.rows {
		y := g.first_row + f32(i) * (g.row_height + tokens.BAR_ROW_GAP)
		emit_row(b, g, row, y, list)
	}
	if shown(b, .Keep) {
		emit_button(b, g.keep, KEEP_LABEL, enabled(b, .Keep), true, list)
	}
	if shown(b, .Undo) {
		emit_button(b, g.undo, UNDO_LABEL, enabled(b, .Undo), false, list)
	}
}

@(private)
emit_row :: proc(b: ^Bar, g: Geometry, row: Row, y: f32, list: ^draw.Draw_List) {
	x, room := g.text_x, g.inner_width
	if row.tone != .None {
		dot := min(tokens.STATUS_DOT, g.row_height)
		append(&list.ops, draw.Quad {
			rect   = {g.text_x, y + (g.row_height - dot) / 2, dot, dot},
			fill   = dot_fill(row.tone),
			radius = tokens.STATUS_RADIUS,
		})
	}
	// Every row's text starts after the dot's column, so a list of names sits under the row above it.
	indent := tokens.STATUS_DOT + tokens.STATUS_GAP
	x += indent
	room = max(room - indent, 0)

	// The detail is the quieter text after the row's own, and it keeps its room: a text too long for the bar gives way
	// first, and a detail longer than half of it is cut too.
	detail, detail_cut, detail_width := "", false, f32(0)
	gap := f32(0)
	if row.detail != "" {
		gap = tokens.STATUS_GAP
		detail, detail_cut, detail_width = fitted(b, row.detail, max(room / 2 - gap, 0))
	}
	text, ellipsis, text_width := fitted(b, row.text, max(room - detail_width - gap, 0))
	append(&list.ops, draw.Glyph_Run {
		text     = text,
		style    = .Label,
		ellipsis = ellipsis,
		x        = x,
		baseline = y + g.ascent,
		width    = text_width,
		fill     = .Text if row.tone == .None || row.change else .Text_Secondary,
		clip     = layout.Rect{g.text_x, y, g.inner_width, g.row_height},
	})
	if detail != "" {
		append(&list.ops, draw.Glyph_Run {
			text     = detail,
			style    = .Label,
			ellipsis = detail_cut,
			x        = x + text_width + gap,
			baseline = y + g.ascent,
			width    = detail_width,
			fill     = .Text_Secondary,
			clip     = layout.Rect{g.text_x, y, g.inner_width, g.row_height},
		})
	}
}

// fitted is text cut to fit room points, with an ellipsis when it was cut, and the width it takes.
@(private)
fitted :: proc(b: ^Bar, text: string, room: f32) -> (shown: string, ellipsis: bool, width: f32) {
	shown = text
	width = b.m.width(b.m.data, text, .Label)
	if width > room {
		cut := b.m.width(b.m.data, tokens.ELLIPSIS, .Label)
		shown = text[:b.m.fit(b.m.data, text, .Label, max(room - cut, 0))]
		ellipsis = true
		width = b.m.width(b.m.data, shown, .Label) + cut
	}
	return
}

@(private)
emit_button :: proc(b: ^Bar, rect: layout.Rect, label: string, enabled, primary: bool, list: ^draw.Draw_List) {
	// A button that cannot be pressed is quiet, and the primary one loses its accent, so it never looks like it works.
	fill := draw.Fill.Button if primary && enabled else draw.Fill.Badge
	text := draw.Fill.Text_On_Accent if primary && enabled else (draw.Fill.Text if enabled else draw.Fill.Text_Secondary)
	append(&list.ops, draw.Quad{rect = rect, fill = fill, radius = tokens.BUTTON_RADIUS})
	width := b.m.width(b.m.data, label, .Label)
	metrics := b.m.metrics(b.m.data, .Label)
	append(&list.ops, draw.Glyph_Run {
		text     = label,
		style    = .Label,
		x        = rect.x + (rect.w - width) / 2,
		baseline = rect.y + (rect.h - (metrics.ascent + metrics.descent + metrics.leading)) / 2 + metrics.ascent,
		width    = width,
		fill     = text,
		clip     = rect,
	})
}

@(private)
dot_fill :: proc(tone: Tone) -> draw.Fill {
	switch tone {
	case .None:
		return .Status_Unavailable
	case .Changed:
		return .Status_Ok
	case .Running:
		return .Focus
	case .Failed:
		return .Failure
	}
	return .Status_Unavailable
}

// button_at is the button under a point of the popover, for a bar whose top edge is at top. A button that is not shown has
// no place, and one that is shown but not enabled is still found, so a press on it is a press that does nothing.
button_at :: proc(b: ^Bar, top, x, y: f32) -> (button: Button, found: bool) {
	g := geometry(b, top, b.width)
	if shown(b, .Keep) && inside(g.keep, x, y) {
		return .Keep, true
	}
	if shown(b, .Undo) && inside(g.undo, x, y) {
		return .Undo, true
	}
	return
}

// click is a press at a point of the popover. It presses the button there, if there is one, and reports whether the
// point was on a button.
click :: proc(b: ^Bar, top, x, y: f32) -> bool {
	button, found := button_at(b, top, x, y)
	if !found {
		return false
	}
	_ = press(b, button)
	return true
}

@(private)
inside :: proc(r: layout.Rect, x, y: f32) -> bool {
	return r.w > 0 && r.h > 0 && x >= r.x && x < r.x + r.w && y >= r.y && y < r.y + r.h
}

// button_rect is where a button is for a bar whose top edge is at top, which a test uses to press it at its center.
button_rect :: proc(b: ^Bar, top: f32, button: Button) -> layout.Rect {
	g := geometry(b, top, b.width)
	return g.keep if button == .Keep else g.undo
}
