// Package header is the popover's top region: the composer, and the Keep/Undo bar under it. It is the retained store's
// one Top region, so the widgets below start under both, and it routes a press at a point to the part that owns the point.
// The composer keeps its height in every state; the bar takes room only while it has something to say, so the widgets
// move when it appears or goes and at no other time.
package header

import "../changebar"
import "../composer"
import "../draw"
import "../retained"

// Header is the two parts of the top region. It does not own them.
Header :: struct {
	composer: ^composer.Composer,
	bar:      ^changebar.Bar,
}

// top is the retained store's Top region that draws h.
top :: proc(h: ^Header) -> retained.Top {
	return retained.Top{data = h, height = height_of, emit = emit_of}
}

height :: proc(h: ^Header) -> f32 {
	return composer.height(h.composer) + changebar.height(h.bar)
}

// emit appends the ops of both parts in a popover width points wide to list.
emit :: proc(h: ^Header, width: f32, list: ^draw.Draw_List) {
	composer.emit(h.composer, width, list)
	changebar.emit(h.bar, composer.height(h.composer), width, list)
}

// bar_top is the top edge of the bar, which is the composer's bottom.
bar_top :: proc(h: ^Header) -> f32 {
	return composer.height(h.composer)
}

// in_composer is whether a point of the popover, known to be in the top region, is in the composer.
in_composer :: proc(h: ^Header, y: f32) -> bool {
	return y < bar_top(h)
}

// press_bar is a press at a point in the bar's part of the top region, and reports whether it landed on a button.
press_bar :: proc(h: ^Header, x, y: f32) -> bool {
	return changebar.click(h.bar, bar_top(h), x, y)
}

@(private)
height_of :: proc(data: rawptr) -> f32 {
	return height((^Header)(data))
}

@(private)
emit_of :: proc(data: rawptr, width: f32, list: ^draw.Draw_List) {
	emit((^Header)(data), width, list)
}
