package composer

import "core:math"
import "core:strings"
import "core:unicode/utf8"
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
	// status_line is the height of one line of the status; a finished turn's status may take several.
	status_line:  f32,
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
Text_Break :: enum { None, Line, Paragraph }

@(private)
break_at :: proc(text: string, offset: int) -> (kind: Text_Break, width: int) {
	r, size := utf8.decode_rune_in_string(text[offset:])
	width = size
	switch r {
	case '\r':
		kind = .Paragraph
		if offset + width < len(text) && text[offset + width] == '\n' {
			width += 1
		}
	case '\n', '\u2029':
		kind = .Paragraph
	case '\u2028':
		kind = .Line
	}
	return
}

@(private)
lines :: proc(c: ^Composer, width: f32) -> [dynamic]Line {
	text := textfield.display(&c.field)
	out := make([dynamic]Line)
	bounds := textfield.boundaries(&c.field)
	defer delete(bounds)
	start := 0
	boundary := 0
	for {
		end := start
		break_width := 0
		for end < len(text) {
			kind, width := break_at(text, end)
			if kind != .None {
				break_width = width
				break
			}
			end += width
		}
		pos := start
		for pos < end {
			for boundary < len(bounds) && bounds[boundary] <= pos {
				boundary += 1
			}
			limit := min(boundary + 31, len(bounds) - 1)
			n: int
			for {
				fit_end := min(bounds[limit], end)
				n = c.m.fit(c.m.data, text[pos:fit_end], .Body, max(width - tokens.CARET_WIDTH, 0))
				if n < fit_end - pos || fit_end == end {
					break
				}
				limit = min(boundary + 2 * (limit - boundary + 1) - 1, len(bounds) - 1)
			}
			last := boundary
			for last + 1 < len(bounds) && bounds[last + 1] <= min(pos + n, end) {
				last += 1
			}
			next := min(bounds[last], end)
			if next < end {
				for i := last; i >= boundary; i -= 1 {
					b := bounds[i]
					if text[b - 1] == ' ' {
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
		start = end + break_width
	}
	return out
}

geometry :: proc(c: ^Composer, width: f32) -> Geometry {
	g, rows := arrange(c, width)
	delete(rows)
	return g
}

@(private)
arrange :: proc(c: ^Composer, width: f32) -> (g: Geometry, rows: [dynamic]Line) {
	body := c.m.metrics(c.m.data, .Body)
	label := c.m.metrics(c.m.data, .Label)
	line := body.ascent + body.descent + body.leading
	g.field = {tokens.POPOVER_INSET, tokens.POPOVER_INSET, max(width - 2 * tokens.POPOVER_INSET, 0), line + 2 * tokens.FIELD_PADDING_Y}
	g.text_x = g.field.x + tokens.FIELD_PADDING_X
	g.text_top = g.field.y + tokens.FIELD_PADDING_Y
	g.baseline = g.text_top + body.ascent
	g.line_height = line
	g.inner_width = max(g.field.w - 2 * tokens.FIELD_PADDING_X, 0)
	rows = lines(c, g.inner_width)
	g.field.h = f32(min(len(rows), MAX_LINES)) * line + 2 * tokens.FIELD_PADDING_Y
	g.status_line = label.ascent + label.descent + label.leading
	g.status = {g.text_x, g.field.y + g.field.h + tokens.FIELD_STATUS_GAP, g.inner_width, g.status_line}
	g.status_ascent = label.ascent
	// A busy status changes with every step, so it keeps to one line and moves nothing. A finished turn's status is its
	// last word, often how to recover from a failure, so it takes the lines it needs.
	if editable(c) && has_status(c) {
		wrapped := status_rows(c, g)
		g.status.h = f32(max(len(wrapped), 1)) * g.status_line
		delete(wrapped)
	}
	// A status that says nothing takes no row, so nothing is left between the field and what is under it.
	if !has_status(c) {
		g.height = g.field.y + g.field.h + tokens.POPOVER_INSET
		return
	}
	g.height = g.status.y + g.status.h + tokens.POPOVER_INSET
	return
}

// has_status is whether the status line says anything, and so takes its row.
has_status :: proc(c: ^Composer) -> bool {
	line := status(c)
	return line.tone != .None && line.text != ""
}

height :: proc(c: ^Composer, width: f32 = -1) -> f32 {
	return geometry(c, c.width if width < 0 else width).height
}

@(private)
line_at :: proc(rows: []Line, offset: int, upstream := false) -> int {
	for row, i in rows {
		if offset < row.end || upstream && offset == row.end || i == len(rows) - 1 || offset < rows[i + 1].start {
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
	g, rows := arrange(c, width)
	text := textfield.display(&c.field)
	defer delete(rows)
	caret := textfield.caret(&c.field)
	caret_row := line_at(rows[:], caret, c.upstream)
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
		if textfield.has_selection(&c.field) && sel.end > row.start && (sel.start < row.end || sel.start <= row.end && i + 1 < len(rows) && rows[i + 1].start > row.end) {
			x0, x1 := x_at(c, row, sel.start, g.text_x), x_at(c, row, sel.end, g.text_x)
			append(&list.ops, draw.Quad{rect = {x0, y, max(x1 - x0, tokens.CARET_WIDTH), g.line_height}, fill = .Selection, clip = clip})
		}
		if marked, has := c.field.marked.?; has && marked.end > row.start && marked.start < row.end {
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
	if !has_status(c) {
		return
	}
	dot := min(tokens.STATUS_DOT, g.status_line)
	append(&list.ops, draw.Quad {
		rect   = {g.status.x, g.status.y + (g.status_line - dot) / 2, dot, dot},
		fill   = dot_fill(line.tone),
		radius = tokens.STATUS_RADIUS,
	})
	if editable(c) {
		wrapped := status_rows(c, g)
		defer delete(wrapped)
		for row, i in wrapped {
			append(&list.ops, draw.Glyph_Run {
				text     = row,
				style    = .Label,
				x        = g.status.x + tokens.STATUS_DOT + tokens.STATUS_GAP,
				baseline = g.status.y + g.status_ascent + f32(i) * g.status_line,
				width    = c.m.width(c.m.data, row, .Label),
				fill     = .Text_Secondary,
				clip     = g.status,
			})
		}
		return
	}
	button := stop_rect_in(c, g)
	room := max(button.x - tokens.GAP - g.status.x - tokens.STATUS_DOT - tokens.STATUS_GAP, 0)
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
	append(&list.ops, draw.Quad{rect = button, fill = .Badge, radius = tokens.BADGE_RADIUS})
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

// status_rows is the status wrapped to the room beside its dot. The rows alias the status text; the caller deletes the array.
@(private)
status_rows :: proc(c: ^Composer, g: Geometry) -> [dynamic]string {
	out := make([dynamic]string)
	room := g.inner_width - tokens.STATUS_DOT - tokens.STATUS_GAP
	rest := status(c).text
	for rest != "" {
		row, next, ok := layout.break_line(c.m, rest, .Label, room)
		if !ok {
			break
		}
		append(&out, row)
		rest = strings.trim_left(next, " ")
	}
	return out
}

@(private)
dot_fill :: proc(tone: Tone) -> draw.Fill {
	switch tone {
	case .None, .Nothing, .Not_Started, .Stopped:
		return .Status_Unavailable
	case .Running:
		return .Focus
	case .Failed:
		return .Failure
	}
	return .Status_Unavailable
}

// offset_at maps a point to a grapheme on the visual line under it.
offset_at :: proc(c: ^Composer, x, y: f32) -> int {
	g, rows := arrange(c, c.width)
	defer delete(rows)
	offset, _ := hit_test(c, g, rows[:], x, y)
	return offset
}

@(private)
hit_test :: proc(c: ^Composer, g: Geometry, rows: []Line, x, y: f32) -> (offset: int, upstream: bool) {
	row_index := clamp(int(math.floor((y - g.text_top + c.scroll) / g.line_height)), 0, len(rows) - 1)
	return hit_row(c, g, rows, row_index, x)
}

@(private)
hit_row :: proc(c: ^Composer, g: Geometry, rows: []Line, index: int, x: f32) -> (offset: int, upstream: bool) {
	row := rows[index]
	bounds := textfield.boundaries(&c.field)
	defer delete(bounds)
	best := row.start
	distance := max(f32)
	for b in bounds {
		if b < row.start {
			continue
		}
		if b > row.end {
			break
		}
		at := x_at(c, row, b, g.text_x)
		d := abs(at - x)
		if d < distance {
			best, distance = b, d
		}
	}
	return best, best == row.end && index + 1 < len(rows) && rows[index + 1].start == best
}

// range_rect returns the first visual line of a range for the input method's candidate window.
range_rect :: proc(c: ^Composer, r: textfield.Range) -> layout.Rect {
	g, rows := arrange(c, c.width)
	defer delete(rows)
	i := line_at(rows[:], r.start, c.upstream && r.start == r.end && r.start == textfield.caret(&c.field))
	row := rows[i]
	from := x_at(c, row, r.start, g.text_x)
	to := x_at(c, row, r.end, g.text_x)
	return {from, g.text_top + f32(i) * g.line_height - c.scroll, max(to - from, 0), g.line_height}
}

click :: proc(c: ^Composer, x, y: f32) {
	c.manual_scroll = false
	c.preferred_x = nil
	if textfield.has_marked(&c.field) {
		textfield.unmark(&c.field)
	}
	g, rows := arrange(c, c.width)
	defer delete(rows)
	offset, upstream := hit_test(c, g, rows[:], x, y)
	textfield.set_caret_at(&c.field, offset)
	c.upstream = upstream
	changed(c)
}

drag :: proc(c: ^Composer, x, y: f32) {
	c.manual_scroll = false
	c.preferred_x = nil
	if textfield.has_marked(&c.field) {
		return
	}
	g, rows := arrange(c, c.width)
	defer delete(rows)
	offset, upstream := hit_test(c, g, rows[:], x, y)
	textfield.set_caret_at(&c.field, offset, extend = true)
	c.upstream = upstream
	changed(c)
}

// stop_rect is the Stop control's painted and clickable rectangle.
stop_rect :: proc(c: ^Composer) -> layout.Rect {
	if editable(c) {
		return {}
	}
	return stop_rect_in(c, geometry(c, c.width))
}

@(private)
stop_rect_in :: proc(c: ^Composer, g: Geometry) -> layout.Rect {
	width := c.m.width(c.m.data, "Stop", .Label) + 2 * tokens.BUTTON_PADDING_X
	// A compact pill: only the badge inset taller than the status line it sits beside, so it stays centered on that line.
	return {g.text_x + g.inner_width - width, g.status.y - tokens.BADGE_PADDING_Y, width, g.status_line + 2 * tokens.BADGE_PADDING_Y}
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
	g, rows := arrange(c, c.width)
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
	g, rows := arrange(c, c.width)
	defer delete(rows)
	caret := textfield.caret(&c.field)
	index := line_at(rows[:], caret, c.upstream)
	if _, has := c.preferred_x.?; !has {
		c.preferred_x = x_at(c, rows[index], caret, g.text_x)
	}
	x, _ := c.preferred_x.?
	target, upstream := hit_row(c, g, rows[:], clamp(index + direction, 0, len(rows) - 1), x)
	if index + direction < 0 {
		target, upstream = 0, false
	} else if index + direction >= len(rows) {
		target, upstream = len(textfield.display(&c.field)), false
	}
	textfield.set_caret_at(&c.field, target, extend = extend)
	c.upstream = upstream
}

@(private)
Boundary :: enum { Line_Start, Line_End, Paragraph_Start, Paragraph_End }

@(private)
move_boundary :: proc(c: ^Composer, boundary: Boundary, extend: bool, erase := false) {
	if textfield.has_marked(&c.field) || erase && !editable(c) {
		return
	}
	caret := textfield.caret(&c.field)
	if erase && textfield.has_selection(&c.field) {
		textfield.delete_backward(&c.field)
		c.upstream = c.upstream && textfield.caret(&c.field) == caret
		return
	}
	text := textfield.display(&c.field)
	target := caret
	upstream := false
	switch boundary {
	case .Line_Start, .Line_End:
		_, rows := arrange(c, c.width)
		defer delete(rows)
		index := line_at(rows[:], target, c.upstream)
		row := rows[index]
		target = row.start if boundary == .Line_Start else row.end
		upstream = boundary == .Line_End && index + 1 < len(rows) && rows[index + 1].start == target
	case .Paragraph_Start:
		start := 0
		for offset := 0; offset < target; {
			kind, width := break_at(text, offset)
			offset += width
			if kind == .Paragraph {
				start = offset
			}
		}
		target = start
	case .Paragraph_End:
		for target < len(text) {
			kind, width := break_at(text, target)
			if kind == .Paragraph {
				break
			}
			target += width
		}
	}
	textfield.set_caret_at(&c.field, target, extend = extend || erase)
	if erase && textfield.has_selection(&c.field) {
		textfield.delete_backward(&c.field)
	}
	if erase {
		upstream = c.upstream && textfield.caret(&c.field) == caret
	}
	c.upstream = upstream
}
