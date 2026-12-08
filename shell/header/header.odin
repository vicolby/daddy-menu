// Package header is the popover's top region: the composer, and the Keep/Undo bar under it. It is the retained store's
// one Top region, so the widgets below start under both, and it routes a press at a point to the part that owns the point.
// The composer grows to its line cap; the bar takes room only while it has something to say.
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

// scroll is wheel movement at a point of the popover. Over an open select list it scrolls that list. Otherwise it
// closes an open list, then scrolls the composer's text when the point is in that field and the column of widgets
// otherwise. It reports whether a frame is due.
scroll :: proc(h: ^Header, store: ^retained.Store, x, y, delta: f32) -> bool {
	if retained.scroll_menu(store, x, y, delta) {
		return retained.has_pending(store)
	}
	retained.close_menu(store)
	if composer.in_field(h.composer, x, y) {
		composer.scroll_text(h.composer, delta)
		return retained.has_pending(store)
	}
	moved := retained.scroll_by(store, delta)
	return moved || retained.has_pending(store)
}

// press_bar is a press at a point in the bar's part of the top region, and reports whether it landed on a button.
press_bar :: proc(h: ^Header, x, y: f32) -> bool {
	return changebar.click(h.bar, bar_top(h), x, y)
}

@(private)
height_of :: proc(data: rawptr, width: f32) -> f32 {
	h := (^Header)(data)
	return composer.height(h.composer, width) + changebar.height(h.bar)
}

@(private)
emit_of :: proc(data: rawptr, width: f32, list: ^draw.Draw_List) {
	emit((^Header)(data), width, list)
}
