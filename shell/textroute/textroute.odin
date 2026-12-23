// Package textroute sends the text input of the window to whatever takes it: an open list of options, or else the field
// of a widget that has the keyboard, or else the composer. An open list consumes typing, pasting, cutting, and
// input-method updates. The platform's input method and the test driver both speak through it, so what the driver
// types is what a person typing does.
//
// Its interface is the operations of the platform's text client, and it hides which of them is live.
package textroute

import "../composer"
import "../layout"
import "../lineedit"
import "../retained"
import "../textfield"

// Route is the two places text can go. It is cheap to make and holds no state of its own.
Route :: struct {
	store:    ^retained.Store,
	composer: ^composer.Composer,
}

insert :: proc(r: Route, text: string, replace: Maybe(textfield.Range)) {
	if retained.menu_open(r.store) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.insert_text_utf16(e, text, replace)
		return
	}
	composer.insert_text_utf16(r.composer, text, replace)
}

mark :: proc(r: Route, text: string, selected: textfield.Range, replace: Maybe(textfield.Range)) {
	if retained.menu_open(r.store) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.set_marked_text_utf16(e, text, selected, replace)
		return
	}
	composer.set_marked_text_utf16(r.composer, text, selected, replace)
}

unmark :: proc(r: Route) {
	if retained.menu_open(r.store) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.unmark_text(e)
		return
	}
	composer.unmark_text(r.composer)
}

cancel_marked :: proc(r: Route) {
	if retained.menu_open(r.store) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.cancel_marked_text(e)
		return
	}
	composer.cancel_marked_text(r.composer)
}

// command runs a key command.
command :: proc(r: Route, command: textfield.Command) {
	if retained.menu_command(r.store, command) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.run_command(e, command)
		return
	}
	composer.run_command(r.composer, command)
}

// cancel is the Escape key: it closes an open list, and reports whether there was one.
cancel :: proc(r: Route) -> bool {
	if !retained.menu_open(r.store) {
		return false
	}
	retained.close_menu(r.store)
	return true
}

paste :: proc(r: Route, text: string) {
	if retained.menu_open(r.store) {
		return
	}
	if e := retained.focused_edit(r.store); e != nil {
		lineedit.paste_text(e, text)
		return
	}
	composer.paste_text(r.composer, text)
}

// copy is the selection for the pasteboard.
copy :: proc(r: Route) -> string {
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.copy_text(e)
	}
	return composer.copy_text(r.composer)
}

cut :: proc(r: Route, allocator := context.allocator) -> string {
	if retained.menu_open(r.store) {
		return ""
	}
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.cut_text(e, allocator)
	}
	return composer.cut_text(r.composer, allocator)
}

selected :: proc(r: Route) -> textfield.Range {
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.selected_range_utf16(e)
	}
	return composer.selected_range_utf16(r.composer)
}

marked :: proc(r: Route) -> (textfield.Range, bool) {
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.marked_range_utf16(e)
	}
	return composer.marked_range_utf16(r.composer)
}

clamp :: proc(r: Route, range: textfield.Range) -> textfield.Range {
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.clamp_utf16(e, range)
	}
	return composer.clamp_utf16(r.composer, range)
}

substring :: proc(r: Route, range: textfield.Range) -> string {
	if e := retained.focused_edit(r.store); e != nil {
		return lineedit.substring_utf16(e, range)
	}
	return composer.substring_utf16(r.composer, range)
}

first_rect :: proc(r: Route, range: textfield.Range) -> layout.Rect {
	if retained.focused_edit(r.store) != nil {
		return retained.field_first_rect(r.store, range)
	}
	return composer.first_rect_utf16(r.composer, range)
}

index_at :: proc(r: Route, x, y: f32) -> int {
	if retained.focused_edit(r.store) != nil {
		return retained.field_index_at(r.store, x)
	}
	return composer.index_at_utf16(r.composer, x, y)
}
