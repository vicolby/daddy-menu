package composer

import "../draw"
import "../layout"
import "../textfield"
import "../tokens"

// Geometry is where the composer's parts sit in the popover, in points from its top left.
// The composer takes the same height in every state, so the widgets below it never move when a turn starts or ends.
Geometry :: struct {
	// field is the box of the field. text_x is where its text starts, text_top the top of the text's line, baseline the
	// text's baseline, and line_height the line's height. inner_width is the room the text has.
	field:        layout.Rect,
	text_x:       f32,
	text_top:     f32,
	baseline:     f32,
	line_height:  f32,
	inner_width:  f32,
	// status is the row under the field, and height the whole composer.
	status:       layout.Rect,
	status_ascent: f32,
	height:       f32,
}

// set_measurer gives the composer the text measurement its layout and hit testing use.
set_measurer :: proc(c: ^Composer, m: layout.Measurer) {
	c.m = m
}

// geometry is the layout of the composer in a popover width points wide.
geometry :: proc(c: ^Composer, width: f32) -> Geometry {
	body := c.m.metrics(c.m.data, .Body)
	label := c.m.metrics(c.m.data, .Label)
	line := body.ascent + body.descent + body.leading
	status_height := label.ascent + label.descent + label.leading

	g: Geometry
	g.field = layout.Rect{tokens.FIELD_INSET, tokens.FIELD_INSET, max(width - 2 * tokens.FIELD_INSET, 0), line + 2 * tokens.FIELD_PADDING_Y}
	g.text_x = g.field.x + tokens.FIELD_PADDING_X
	g.text_top = g.field.y + tokens.FIELD_PADDING_Y
	g.baseline = g.text_top + body.ascent
	g.line_height = line
	g.inner_width = max(g.field.w - 2 * tokens.FIELD_PADDING_X, 0)
	g.status = layout.Rect{g.text_x, g.field.y + g.field.h + tokens.FIELD_STATUS_GAP, g.inner_width, status_height}
	g.status_ascent = label.ascent
	g.height = g.status.y + g.status.h + tokens.FIELD_INSET
	return g
}

// height is how tall the composer is, which the column of widgets starts below.
height :: proc(c: ^Composer) -> f32 {
	return geometry(c, 0).height
}

// emit appends the ops that draw the composer in a popover width points wide to list. It also scrolls the field's text
// as far as keeping the caret in view takes, which is why it takes the composer mutably.
// It is the draw of a retained.Top region once the composer is its data.
emit :: proc(c: ^Composer, width: f32, list: ^draw.Draw_List) {
	c.width = width
	g := geometry(c, width)
	text := textfield.display(&c.field)
	reveal_caret(c, g)

	editable := editable(c)
	ring := c.focused && editable
	append(&list.ops, draw.Quad {
		rect        = g.field,
		fill        = .Card,
		radius      = tokens.FIELD_RADIUS,
		border      = tokens.FIELD_BORDER,
		border_fill = .Focus if ring else .Card_Border,
	})

	clip := layout.Rect{g.text_x, g.field.y, g.inner_width, g.field.h}
	selection := textfield.selection(&c.field)
	if textfield.has_selection(&c.field) {
		from, to := x_at(c, g, selection.start), x_at(c, g, selection.end)
		append(&list.ops, draw.Quad{rect = {from, g.text_top, to - from, g.line_height}, fill = .Selection, clip = clip})
	}
	if marked, has := c.field.marked.?; has {
		from, to := x_at(c, g, marked.start), x_at(c, g, marked.end)
		append(&list.ops, draw.Quad{rect = {from, g.baseline + 1, to - from, tokens.MARKED_UNDERLINE}, fill = .Text, clip = clip})
	}

	if text == "" {
		append(&list.ops, draw.Glyph_Run {
			text     = PLACEHOLDER,
			style    = .Body,
			x        = g.text_x,
			baseline = g.baseline,
			width    = c.m.width(c.m.data, PLACEHOLDER, .Body),
			fill     = .Text_Secondary,
			clip     = clip,
		})
	} else {
		append(&list.ops, draw.Glyph_Run {
			text     = text,
			style    = .Body,
			x        = g.text_x - c.scroll,
			baseline = g.baseline,
			width    = c.m.width(c.m.data, text, .Body),
			fill     = .Text if editable else .Text_Secondary,
			clip     = clip,
		})
	}
	if ring && !textfield.has_selection(&c.field) {
		x := x_at(c, g, textfield.caret(&c.field))
		append(&list.ops, draw.Quad{rect = {x, g.text_top, tokens.CARET_WIDTH, g.line_height}, fill = .Text, clip = clip})
	}

	emit_status(c, g, list)
}

// emit_region is emit as the draw of a retained.Top region whose data is the composer.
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

	room := max(g.status.w - tokens.STATUS_DOT - tokens.STATUS_GAP, 0)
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
}

@(private)
dot_fill :: proc(tone: Tone) -> draw.Fill {
	switch tone {
	case .None, .Nothing, .Not_Started:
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

// reveal_caret scrolls the text just far enough that the caret is inside the field, and never past the end of the text.
@(private)
reveal_caret :: proc(c: ^Composer, g: Geometry) {
	text := textfield.display(&c.field)
	total := c.m.width(c.m.data, text, .Body)
	caret := prefix_width(c, textfield.caret(&c.field))
	if caret - c.scroll < 0 {
		c.scroll = caret
	} else if caret + tokens.CARET_WIDTH - c.scroll > g.inner_width {
		c.scroll = caret + tokens.CARET_WIDTH - g.inner_width
	}
	c.scroll = clamp(c.scroll, 0, max(total + tokens.CARET_WIDTH - g.inner_width, 0))
}

// prefix_width is how wide the text is up to a byte offset.
@(private)
prefix_width :: proc(c: ^Composer, offset: int) -> f32 {
	text := textfield.display(&c.field)
	return c.m.width(c.m.data, text[:clamp(offset, 0, len(text))], .Body)
}

// x_at is the x, in the popover, of a byte offset into the text.
@(private)
x_at :: proc(c: ^Composer, g: Geometry, offset: int) -> f32 {
	return g.text_x - c.scroll + prefix_width(c, offset)
}

// offset_at is the byte offset of the grapheme boundary nearest to x, a point in the popover. A click and a drag use it.
// The boundaries are in order and so are their widths, so it searches them and measures only a few of them.
offset_at :: proc(c: ^Composer, x: f32) -> int {
	g := geometry(c, c.width)
	target := x - g.text_x + c.scroll
	bounds := textfield.boundaries(&c.field)
	defer delete(bounds)
	// first is the first boundary at or past the target, or the last one.
	low, high := 0, len(bounds) - 1
	for low < high {
		mid := (low + high) / 2
		if prefix_width(c, bounds[mid]) >= target {
			high = mid
		} else {
			low = mid + 1
		}
	}
	at := prefix_width(c, bounds[low])
	if at < target || low == 0 {
		return bounds[low]
	}
	before := bounds[low - 1]
	if target - prefix_width(c, before) <= at - target {
		return before
	}
	return bounds[low]
}

// range_rect is where a byte range of the text is drawn in the popover, as the input method's candidate window is
// placed beside it. An empty range is a zero-width rect at its offset.
range_rect :: proc(c: ^Composer, r: textfield.Range) -> layout.Rect {
	g := geometry(c, c.width)
	from, to := x_at(c, g, r.start), x_at(c, g, r.end)
	return layout.Rect{from, g.text_top, max(to - from, 0), g.line_height}
}

// click places the caret at x, a point in the popover. A click ends a composition in progress first, committing it as
// it stands, since the caret is leaving it.
click :: proc(c: ^Composer, x: f32) {
	if textfield.has_marked(&c.field) {
		textfield.unmark(&c.field)
	}
	textfield.set_caret_at(&c.field, offset_at(c, x))
	changed(c)
}

// drag extends the selection from where the last click put the caret to x.
drag :: proc(c: ^Composer, x: f32) {
	textfield.set_caret_at(&c.field, offset_at(c, x), extend = true)
	changed(c)
}
