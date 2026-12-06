package kit

import "../draw"
import "../layout"
import "../tokens"

// Field_Paint is what a field shows, from the edit state the store holds for it. text is what is drawn, which for a
// secret field is its mask, and every offset is a byte offset into text. A field that is not focused shows no caret
// and no selection.
Field_Paint :: struct {
	text:        string,
	placeholder: string,
	focused:     bool,
	caret:       int,
	selection:   [2]int,
	marked:      Maybe([2]int),
	// scroll is how far the text is moved left, in points, so the caret stays inside a field narrower than its text.
	scroll:      f32,
}

// field_inner is the area of a field its text is drawn in, which is also what the text is cut to.
field_inner :: proc(rect: layout.Rect) -> layout.Rect {
	return {rect.x + tokens.FIELD_PADDING_X, rect.y + tokens.FIELD_PADDING_Y, max(rect.w - 2 * tokens.FIELD_PADDING_X, 0), max(rect.h - 2 * tokens.FIELD_PADDING_Y, 0)}
}

// field_scroll is the scroll that keeps the caret inside the field's text area, moving from scroll as little as it can.
field_scroll :: proc(m: layout.Measurer, rect: layout.Rect, text: string, caret: int, scroll: f32) -> f32 {
	inner := field_inner(rect)
	at := m.width(m.data, text[:caret], .Body)
	total := m.width(m.data, text, .Body)
	next := scroll
	if at - next > inner.w - tokens.CARET_WIDTH {
		next = at - inner.w + tokens.CARET_WIDTH
	}
	if at < next {
		next = at
	}
	return clamp(next, 0, max(total + tokens.CARET_WIDTH - inner.w, 0))
}

// emit_field appends a field's plate, selection, text, composition underline, and caret. The field draws in the
// composer's look, with the focus ring in place of the border while it takes text.
emit_field :: proc(m: layout.Measurer, rect: layout.Rect, paint: Field_Paint, list: ^draw.Draw_List) {
	append(&list.ops, draw.Quad {
		rect        = rect,
		fill        = .Card,
		radius      = tokens.FIELD_RADIUS,
		border      = tokens.FIELD_BORDER,
		border_fill = .Focus if paint.focused else .Card_Border,
	})
	inner := field_inner(rect)
	metrics := m.metrics(m.data, .Body)
	x := inner.x - paint.scroll
	at :: proc(m: layout.Measurer, text: string, offset: int, x: f32) -> f32 {
		return x + m.width(m.data, text[:offset], .Body)
	}
	if paint.focused && paint.selection[0] < paint.selection[1] {
		x0, x1 := at(m, paint.text, paint.selection[0], x), at(m, paint.text, paint.selection[1], x)
		append(&list.ops, draw.Quad{rect = {x0, inner.y, max(x1 - x0, tokens.CARET_WIDTH), inner.h}, fill = .Selection, clip = inner})
	}
	if marked, has := paint.marked.?; has && paint.focused {
		x0, x1 := at(m, paint.text, marked[0], x), at(m, paint.text, marked[1], x)
		append(&list.ops, draw.Quad{rect = {x0, inner.y + metrics.ascent + 1, x1 - x0, tokens.MARKED_UNDERLINE}, fill = .Text, clip = inner})
	}
	shown := paint.text if paint.text != "" else paint.placeholder
	if shown != "" {
		append(&list.ops, draw.Glyph_Run {
			text     = shown,
			style    = .Body,
			x        = x,
			baseline = inner.y + metrics.ascent,
			width    = m.width(m.data, shown, .Body),
			fill     = .Text_Secondary if paint.text == "" else .Text,
			clip     = inner,
		})
	}
	if paint.focused && paint.selection[0] == paint.selection[1] {
		append(&list.ops, draw.Quad{rect = {at(m, paint.text, paint.caret, x), inner.y, tokens.CARET_WIDTH, inner.h}, fill = .Text, clip = inner})
	}
}

// Menu is a select's open list of options, drawn in a layer over the widgets.
Menu :: struct {
	rect:     layout.Rect,
	row:      f32,
	options:  []string,
	selected: int,
}

// menu_rect is the open list of count options under a select whose rect is anchor, in a window height tall, which is
// zero for a window as tall as its content. The list opens above the select when it does not fit below. A list taller
// than the window shows the rows that fit.
menu_rect :: proc(m: layout.Measurer, anchor: layout.Rect, count: int, window: f32) -> (rect: layout.Rect, row: f32) {
	metrics := m.metrics(m.data, .Body)
	row = metrics.ascent + metrics.descent + metrics.leading + 2 * tokens.MENU_ROW_PADDING_Y
	rows := count
	if window > 0 {
		below := window - (anchor.y + anchor.h + tokens.MENU_GAP) - tokens.POPOVER_INSET
		above := anchor.y - tokens.MENU_GAP - tokens.POPOVER_INSET
		fit := int((below if below >= above || f32(count) * row + 2 * tokens.MENU_INSET <= below else above) / row)
		rows = clamp(count, 1, max(fit, 1))
	}
	h := f32(rows) * row + 2 * tokens.MENU_INSET
	y := anchor.y + anchor.h + tokens.MENU_GAP
	if window > 0 && y + h > window - tokens.POPOVER_INSET && anchor.y - tokens.MENU_GAP - h >= tokens.POPOVER_INSET {
		y = anchor.y - tokens.MENU_GAP - h
	}
	return {anchor.x, y, anchor.w, h}, row
}

// menu_option_at is the option under a point of an open list, or false outside its rows.
menu_option_at :: proc(menu: Menu, x, y: f32) -> (index: int, ok: bool) {
	r := menu.rect
	if x < r.x || x >= r.x + r.w || y < r.y + tokens.MENU_INSET || y >= r.y + r.h - tokens.MENU_INSET {
		return
	}
	index = int((y - r.y - tokens.MENU_INSET) / menu.row)
	return index, index >= 0 && index < len(menu.options)
}

// emit_menu appends an open list: its plate, the current option's highlight, and each option's text.
emit_menu :: proc(m: layout.Measurer, menu: Menu, list: ^draw.Draw_List) {
	r := menu.rect
	append(&list.ops, draw.Quad{rect = r, fill = .Card, radius = tokens.FIELD_RADIUS, border = tokens.FIELD_BORDER, border_fill = .Card_Border})
	metrics := m.metrics(m.data, .Body)
	rows := int((r.h - 2 * tokens.MENU_INSET) / menu.row + 0.5)
	for i in 0 ..< min(rows, len(menu.options)) {
		top := r.y + tokens.MENU_INSET + f32(i) * menu.row
		row := layout.Rect{r.x + tokens.MENU_INSET, top, r.w - 2 * tokens.MENU_INSET, menu.row}
		if i == menu.selected {
			append(&list.ops, draw.Quad{rect = row, fill = .Selection, radius = tokens.BUTTON_RADIUS})
		}
		text := menu.options[i]
		room := max(row.w - 2 * (tokens.FIELD_PADDING_X - tokens.MENU_INSET), 0)
		cut := m.width(m.data, text, .Body) > room
		if cut {
			ellipsis := m.width(m.data, tokens.ELLIPSIS, .Body)
			text = text[:m.fit(m.data, text, .Body, max(room - ellipsis, 0))]
		}
		append(&list.ops, draw.Glyph_Run {
			text     = text,
			style    = .Body,
			ellipsis = cut,
			x        = r.x + tokens.FIELD_PADDING_X,
			baseline = top + tokens.MENU_ROW_PADDING_Y + metrics.ascent,
			width    = m.width(m.data, text, .Body) + (m.width(m.data, tokens.ELLIPSIS, .Body) if cut else 0),
			fill     = .Text,
			clip     = row,
		})
	}
}
