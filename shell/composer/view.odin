package composer

import "core:math"
import "../draw"
import "../layout"
import "../textfield"
import "../tokens"

// MAX_LINES bounds the field's height; longer requests scroll inside it.
MAX_LINES :: 6

// Geometry is the composer in window points from the popover's top left.
Geometry :: struct {
	field:        layout.Rect,
	text_x:       f32,
	text_top:     f32,
	baseline:     f32,
	line_height:  f32,
	inner_width:  f32,
	status:       layout.Rect,
	status_ascent: f32,
	height:       f32,
}

set_measurer :: proc(c: ^Composer, m: layout.Measurer) {
	c.m = m
}

// Each visual line retains byte offsets, so wrapping never edits the request.
@(private)
Line :: struct {
	start, end: int,
}

@(private)
lines :: proc(c: ^Composer, width: f32) -> [dynamic]Line {
	text := textfield.display(&c.field)
	out := make([dynamic]Line)
	bounds := textfield.boundaries(&c.field)
	defer delete(bounds)
	start := 0
	for {
		end := start
		for end < len(text) && text[end] != '\n' && text[end] != '\r' {
			end += 1
		}
		pos := start
		for pos < end {
			n := c.m.fit(c.m.data, text[pos:end], .Body, max(width - tokens.CARET_WIDTH, 0))
			next := pos
			for b in bounds {
				if b > pos + n {
					break
				}
				if b > pos {
					next = b
				}
			}
			if next == pos {
				for b in bounds {
					if b > pos {
						next = min(b, end)
						break
					}
				}
			}
			// Prefer a word boundary without dropping spaces from the editing model.
			if next < end {
				for i := len(bounds) - 1; i >= 0; i -= 1 {
					b := bounds[i]
					if b <= pos {
						break
					}
					if b <= next && text[b - 1] == ' ' {
						next = b
						break
					}
				}
			}
			append(&out, Line{pos, next})
			pos = next
		}
		if start == end {
			append(&out, Line{start, end})
		}
		if end == len(text) {
			break
		}
		start = end + 1
		if text[end] == '\r' && start < len(text) && text[start] == '\n' {
			start += 1
		}
	}
	return out
}

geometry :: proc(c: ^Composer, width: f32) -> Geometry {
	body := c.m.metrics(c.m.data, .Body)
	label := c.m.metrics(c.m.data, .Label)
	line := body.ascent + body.descent + body.leading
	g: Geometry
	g.field = {tokens.FIELD_INSET, tokens.FIELD_INSET, max(width - 2 * tokens.FIELD_INSET, 0), line + 2 * tokens.FIELD_PADDING_Y}
	g.text_x = g.field.x + tokens.FIELD_PADDING_X
	g.text_top = g.field.y + tokens.FIELD_PADDING_Y
	g.baseline = g.text_top + body.ascent
	g.line_height = line
	g.inner_width = max(g.field.w - 2 * tokens.FIELD_PADDING_X, 0)
	if width > 0 {
		rows := lines(c, g.inner_width)
		g.field.h = f32(min(len(rows), MAX_LINES)) * line + 2 * tokens.FIELD_PADDING_Y
		delete(rows)
	}
	g.status = {g.text_x, g.field.y + g.field.h + tokens.FIELD_STATUS_GAP, g.inner_width, label.ascent + label.descent + label.leading}
	g.status_ascent = label.ascent
	g.height = g.status.y + g.status.h + tokens.FIELD_INSET
	return g
}

height :: proc(c: ^Composer, width: f32 = -1) -> f32 {
	return geometry(c, c.width if width < 0 else width).height
}

@(private)
line_at :: proc(rows: []Line, offset: int) -> int {
	for row, i in rows {
		if offset < row.end || i == len(rows) - 1 || offset < rows[i + 1].start {
			return i
		}
	}
	return 0
}

@(private)
x_at :: proc(c: ^Composer, row: Line, offset: int, x: f32) -> f32 {
	text := textfield.display(&c.field)
	return x + c.m.width(c.m.data, text[row.start:clamp(offset, row.start, row.end)], .Body)
}

// emit draws only visible lines. Wheel scrolling leaves the caret in place; editing reveals it again.
emit :: proc(c: ^Composer, width: f32, list: ^draw.Draw_List) {
	c.width = width
	g := geometry(c, width)
	text := textfield.display(&c.field)
	rows := lines(c, g.inner_width)
	defer delete(rows)
	caret := textfield.caret(&c.field)
	caret_row := line_at(rows[:], caret)
	visible := g.field.h - 2 * tokens.FIELD_PADDING_Y
	top := f32(caret_row) * g.line_height
	if !c.manual_scroll {
		if top < c.scroll {
			c.scroll = top
		}
		if top + g.line_height > c.scroll + visible {
			c.scroll = top + g.line_height - visible
		}
	}
	c.scroll = clamp(c.scroll, 0, max(f32(len(rows)) * g.line_height - visible, 0))
	ring := c.focused && editable(c)
	append(&list.ops, draw.Quad {
		rect        = g.field,
		fill        = .Card,
		radius      = tokens.FIELD_RADIUS,
		border      = tokens.FIELD_BORDER,
		border_fill = .Focus if ring else .Card_Border,
	})
	clip := layout.Rect{g.text_x, g.text_top, g.inner_width, visible}
	sel := textfield.selection(&c.field)
	for row, i in rows {
		y := g.text_top + f32(i) * g.line_height - c.scroll
		if y + g.line_height <= clip.y || y >= clip.y + clip.h {
			continue
		}
		line := text[row.start:row.end]
		if textfield.has_selection(&c.field) && sel.end > row.start && sel.start <= row.end {
			x0, x1 := x_at(c, row, sel.start, g.text_x), x_at(c, row, sel.end, g.text_x)
			append(&list.ops, draw.Quad{rect = {x0, y, max(x1 - x0, tokens.CARET_WIDTH), g.line_height}, fill = .Selection, clip = clip})
		}
		if marked, has := c.field.marked.?; has && marked.end > row.start && marked.start <= row.end {
			x0, x1 := x_at(c, row, marked.start, g.text_x), x_at(c, row, marked.end, g.text_x)
			append(&list.ops, draw.Quad{rect = {x0, y + g.baseline - g.text_top + 1, x1 - x0, tokens.MARKED_UNDERLINE}, fill = .Text, clip = clip})
		}
		if text == "" {
			line = PLACEHOLDER
		}
		append(&list.ops, draw.Glyph_Run {
			text     = line,
			style    = .Body,
			x        = g.text_x,
			baseline = y + g.baseline - g.text_top,
			width    = c.m.width(c.m.data, line, .Body),
			fill     = .Text_Secondary if text == "" else .Text,
			clip     = clip,
		})
		if ring && !textfield.has_selection(&c.field) && i == caret_row {
			append(&list.ops, draw.Quad{rect = {x_at(c, row, caret, g.text_x), y, tokens.CARET_WIDTH, g.line_height}, fill = .Text, clip = clip})
		}
	}
	total := f32(len(rows)) * g.line_height
	if total > visible {
		thumb := max(visible * visible / total, 8)
		y := g.text_top + (visible - thumb) * c.scroll / (total - visible)
		append(&list.ops, draw.Quad{rect = {g.field.x + g.field.w - 5, y, 2, thumb}, fill = .Text_Secondary, radius = 1})
	}
	emit_status(c, g, list)
}

emit_region :: proc(data: rawptr, width: f32, list: ^draw.Draw_List) {
	emit((^Composer)(data), width, list)
}

@(private)
emit_status :: proc(c: ^Composer, g: Geometry, list: ^draw.Draw_List) {
	line := status(c)
	if line.tone == .None || line.text == "" {
		return
	}
	dot := min(tokens.STATUS_DOT, g.status.h)
	append(&list.ops, draw.Quad {
		rect   = {g.status.x, g.status.y + (g.status.h - dot) / 2, dot, dot},
		fill   = dot_fill(line.tone),
		radius = tokens.STATUS_RADIUS,
	})
	button := stop_rect(c)
	locked_width := c.m.width(c.m.data, "Locked", .Label)
	locked_x := button.x - tokens.GAP - locked_width
	room := max(g.status.w - tokens.STATUS_DOT - tokens.STATUS_GAP, 0)
	if !editable(c) {
		room = max(locked_x - tokens.GAP - g.status.x - tokens.STATUS_DOT - tokens.STATUS_GAP, 0)
	}
	text, ellipsis := line.text, false
	shown := c.m.width(c.m.data, text, .Label)
	if shown > room {
		cut := c.m.width(c.m.data, tokens.ELLIPSIS, .Label)
		text = text[:c.m.fit(c.m.data, text, .Label, max(room - cut, 0))]
		ellipsis = true
		shown = c.m.width(c.m.data, text, .Label) + cut
	}
	append(&list.ops, draw.Glyph_Run {
		text     = text,
		style    = .Label,
		ellipsis = ellipsis,
		x        = g.status.x + tokens.STATUS_DOT + tokens.STATUS_GAP,
		baseline = g.status.y + g.status_ascent,
		width    = shown,
		fill     = .Text_Secondary,
		clip     = g.status,
	})
	if !editable(c) {
		append(&list.ops, draw.Glyph_Run {
			text = "Locked", style = .Label, x = locked_x, baseline = g.status.y + g.status_ascent,
			width = locked_width, fill = .Text_Secondary, clip = g.status,
		})
		append(&list.ops, draw.Quad{rect = button, fill = .Badge, radius = tokens.BUTTON_RADIUS})
		append(&list.ops, draw.Glyph_Run {
			text     = "Stop",
			style    = .Label,
			x        = button.x + tokens.BUTTON_PADDING_X,
			baseline = g.status.y + g.status_ascent,
			width    = c.m.width(c.m.data, "Stop", .Label),
			fill     = .Text_Secondary if c.state == .Stopping else .Text,
			clip     = button,
		})
	}
}

@(private)
dot_fill :: proc(tone: Tone) -> draw.Fill {
	switch tone {
	case .None, .Nothing, .Not_Started, .Stopped:
		return .Status_Unavailable
	case .Running:
		return .Focus
	case .Changed:
		return .Status_Ok
	case .Failed:
		return .Failure
	}
	return .Status_Unavailable
}

// offset_at maps a point to a grapheme on the visual line under it.
offset_at :: proc(c: ^Composer, x: f32, y: f32 = -1) -> int {
	g := geometry(c, c.width)
	rows := lines(c, g.inner_width)
	defer delete(rows)
	point_y := g.text_top if y < 0 else y
	row_index := clamp(int(math.floor((point_y - g.text_top + c.scroll) / g.line_height)), 0, len(rows) - 1)
	row := rows[row_index]
	bounds := textfield.boundaries(&c.field)
	defer delete(bounds)
	best := row.start
	distance := max(f32)
	for b in bounds {
		if b < row.start || b > row.end {
			continue
		}
		at := x_at(c, row, b, g.text_x)
		d := abs(at - x)
		if d < distance {
			best, distance = b, d
		}
	}
	return best
}

// range_rect returns the first visual line of a range for the input method's candidate window.
range_rect :: proc(c: ^Composer, r: textfield.Range) -> layout.Rect {
	g := geometry(c, c.width)
	rows := lines(c, g.inner_width)
	defer delete(rows)
	i := line_at(rows[:], r.start)
	row := rows[i]
	from := x_at(c, row, r.start, g.text_x)
	to := x_at(c, row, r.end, g.text_x)
	return {from, g.text_top + f32(i) * g.line_height - c.scroll, max(to - from, 0), g.line_height}
}

click :: proc(c: ^Composer, x: f32, y: f32 = -1) {
	c.manual_scroll = false
	c.preferred_x = nil
	if textfield.has_marked(&c.field) {
		textfield.unmark(&c.field)
	}
	textfield.set_caret_at(&c.field, offset_at(c, x, y))
	changed(c)
}

drag :: proc(c: ^Composer, x: f32, y: f32 = -1) {
	c.manual_scroll = false
	c.preferred_x = nil
	textfield.set_caret_at(&c.field, offset_at(c, x, y), extend = true)
	changed(c)
}

// stop_rect is the Stop control's painted and clickable rectangle.
stop_rect :: proc(c: ^Composer) -> layout.Rect {
	if editable(c) {
		return {}
	}
	g := geometry(c, c.width)
	width := c.m.width(c.m.data, "Stop", .Label) + 2 * tokens.BUTTON_PADDING_X
	return {g.text_x + g.inner_width - width, g.status.y - tokens.BUTTON_PADDING_Y, width, g.status.h + 2 * tokens.BUTTON_PADDING_Y}
}

// press_stop is shared by native input and the test driver.
press_stop :: proc(c: ^Composer, x, y: f32) -> bool {
	r := stop_rect(c)
	if r.w <= 0 || x < r.x || x >= r.x + r.w || y < r.y || y >= r.y + r.h {
		return false
	}
	return stop(c)
}

// scroll_text scrolls in points without changing the selection or the request.
scroll_text :: proc(c: ^Composer, delta: f32) {
	g := geometry(c, c.width)
	rows := lines(c, g.inner_width)
	defer delete(rows)
	visible := g.field.h - 2 * tokens.FIELD_PADDING_Y
	next := clamp(c.scroll + delta, 0, max(f32(len(rows)) * g.line_height - visible, 0))
	if next == c.scroll {
		return
	}
	c.scroll = next
	c.manual_scroll = true
	changed(c)
}

in_field :: proc(c: ^Composer, x, y: f32) -> bool {
	r := geometry(c, c.width).field
	return x >= r.x && x < r.x + r.w && y >= r.y && y < r.y + r.h
}

// move_vertical uses the same visual lines as drawing, selection, and the input method.
@(private)
move_vertical :: proc(c: ^Composer, direction: int, extend: bool) {
	if textfield.has_marked(&c.field) {
		return
	}
	g := geometry(c, c.width)
	caret := textfield.caret(&c.field)
	rect := range_rect(c, {caret, caret})
	if _, has := c.preferred_x.?; !has {
		c.preferred_x = rect.x
	}
	x, _ := c.preferred_x.?
	target_y := rect.y + f32(direction) * g.line_height
	target := offset_at(c, x, target_y)
	if target_y + c.scroll < g.text_top {
		target = 0
	}
	textfield.set_caret_at(&c.field, target, extend = extend)
}
