package retained

import "core:strings"
import abi "../abi"
import "../composer"
import "../draw"
import "../kit"
import "../layout"
import "../lineedit"
import "../textfield"
import "../tokens"
import wire "../wire"

// Fields and selects are the two nodes whose state the user changes before the widget knows of it. The store holds
// that state, since it is the one place that knows where a node is painted: which field has the keyboard, the text
// being edited in it, and the open list of one select. The widget still owns every value. A field's text and a choice
// reach the widget only as a message, and the next tree the widget sends says what the value is.

// Sender is where the store reports what the user does in a field. send takes the message each edit of the text makes
// as it happens, which a press and a choice do not need, since the caller of button_up is handed those. focus_changed
// says whether a field has the keyboard now, so the composer can give it up and take it back.
Sender :: struct {
	data:          rawptr,
	send:          proc(data: rawptr, msg: wire.Input),
	focus_changed: proc(data: rawptr, field: bool),
}

// Field_Edit is the retained edit state of one field in a widget.
@(private)
Field_Edit :: struct {
	widget:   string,
	key:      u64,
	edit:     lineedit.Edit,
	// dragging is whether the pointer went down in the field and has not come up, so a drag selects.
	dragging: bool,
}

// Open_Menu is the select whose list of options is open. At most one is.
@(private)
Open_Menu :: struct {
	widget: string,
	key:    u64,
	// armed is the option the pointer went down on, which only a release over the same one chooses.
	armed:  Maybe(int),
	first:  int,
	cursor: int,
}

// set_sender says where the messages an edit makes go. Without one they go nowhere.
set_sender :: proc(s: ^Store, sender: Sender) {
	s.sender = sender
}

// focus_field gives the field with key in widget's painted tree the keyboard, and reports whether it is a field. The
// core must be connected, since an edit with no one to hear it would be a value the widget never had.
focus_field :: proc(s: ^Store, widget: string, key: u64) -> bool {
	if !s.visible || s.core != .Connected {
		return false
	}
	e := s.entries[widget] or_return
	if !e.painted {
		return false
	}
	i := node_index(e.base.view, key) or_return
	if e.base.view.nodes[i].kind != .Field {
		return false
	}
	if f := s.focus; f != nil && f.widget == widget && f.key == key {
		return true
	}
	view := current(e).view
	at := node_index(view, key) or_return
	node := view.nodes[at]
	blur_field(s)
	close_menu(s)
	f := field_edit(e, key)
	if f == nil {
		f = new(Field_Edit)
		f.widget, f.key = e.id, key
		lineedit.init(&f.edit, lineedit.Host{data = s, changed = field_changed}, prop_string(view, node, .Text))
		append(&e.fields, f)
	}
	s.focus = f
	damage_rect(s, field_rect(e, i))
	if s.sender.focus_changed != nil {
		s.sender.focus_changed(s.sender.data, true)
	}
	return true
}

// blur_field takes the keyboard from the field that has it. A composition in progress ends as it stands, as a click
// anywhere ends it, and what it committed is sent.
blur_field :: proc(s: ^Store) {
	if s.focus == nil {
		return
	}
	lineedit.unmark_text(&s.focus.edit)
	drop_focus(s)
}

// end_input ends what the user was doing in a field or a list without telling the widget, as when the window closes, the
// core goes away, or the widget does.
@(private)
end_input :: proc(s: ^Store) {
	if s.focus != nil {
		lineedit.cancel_marked_text(&s.focus.edit)
		drop_focus(s)
	}
	close_menu(s)
}

// drop_focus ends the focus without telling the widget anything, for a field that is gone or cannot be reached.
@(private)
drop_focus :: proc(s: ^Store) {
	f := s.focus
	if f == nil {
		return
	}
	if e, found := s.entries[f.widget]; found && e.painted {
		if i, has := node_index(e.base.view, f.key); has {
			damage_rect(s, field_rect(e, i))
		}
	}
	s.focus = nil
	f.dragging = false
	f.edit.scroll = 0
	if s.sender.focus_changed != nil {
		s.sender.focus_changed(s.sender.data, false)
	}
}

// focused_edit is the edit of the field that has the keyboard, or nil when none does. The text input routes to it.
focused_edit :: proc(s: ^Store) -> ^lineedit.Edit {
	return &s.focus.edit if s.focus != nil else nil
}

// Field_Info is the state of the field that has the keyboard, as the driver reports it.
Field_Info :: struct {
	widget:    string,
	key:       u64,
	text:      string,
	selection: textfield.Range,
	marked:    Maybe(textfield.Range),
}

field_info :: proc(s: ^Store) -> (info: Field_Info, ok: bool) {
	f := s.focus
	if f == nil {
		return
	}
	return Field_Info {
		widget = f.widget,
		key = f.key,
		text = lineedit.text(&f.edit),
		selection = textfield.selection(&f.edit.field),
		marked = f.edit.field.marked,
	}, true
}

// field_first_rect is where a range of the focused field's text, in UTF-16 units, is drawn, which an input method puts
// its candidate window beside. It is empty when no field has the keyboard.
field_first_rect :: proc(s: ^Store, r: textfield.Range) -> layout.Rect {
	f := s.focus
	if f == nil {
		return {}
	}
	hit, found := find(s, f.widget, f.key)
	if !found {
		return {}
	}
	bytes := textfield.range_from_utf16(&f.edit.field, r)
	inner := kit.field_inner(hit.rect)
	x0 := inner.x - f.edit.scroll + prefix_width(s, f, bytes.start)
	x1 := inner.x - f.edit.scroll + prefix_width(s, f, bytes.end)
	return {x0, inner.y, max(x1 - x0, tokens.CARET_WIDTH), inner.h}
}

// field_index_at is the UTF-16 index of the character boundary nearest to a point of the window in the focused field.
field_index_at :: proc(s: ^Store, x: f32) -> int {
	f := s.focus
	if f == nil {
		return 0
	}
	hit, found := find(s, f.widget, f.key)
	if !found {
		return 0
	}
	return textfield.to_utf16(&f.edit.field, offset_at(s, f, hit.rect, x))
}

// prefix_width is how far into the text the byte offset is drawn.
@(private)
prefix_width :: proc(s: ^Store, f: ^Field_Edit, offset: int) -> f32 {
	text := lineedit.text(&f.edit)
	return s.m.width(s.m.data, text[:clamp(offset, 0, len(text))], .Body)
}

// offset_at is the byte offset of the character boundary nearest to x in the field drawn in rect.
@(private)
offset_at :: proc(s: ^Store, f: ^Field_Edit, rect: layout.Rect, x: f32) -> int {
	bounds := textfield.boundaries(&f.edit.field)
	defer delete(bounds)
	target := x - kit.field_inner(rect).x + f.edit.scroll
	lo, hi := 0, len(bounds) - 1
	for lo < hi {
		mid := (lo + hi) / 2
		if prefix_width(s, f, bounds[mid]) < target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo > 0 && target - prefix_width(s, f, bounds[lo - 1]) <= prefix_width(s, f, bounds[lo]) - target {
		lo -= 1
	}
	return bounds[lo]
}

// field_changed is the focused field saying it changed: it is drawn again, and the widget is told when its text is new.
@(private)
field_changed :: proc(data: rawptr, text: bool) {
	s := (^Store)(data)
	f := s.focus
	if f == nil {
		return
	}
	hit, found := find(s, f.widget, f.key)
	if !found {
		return
	}
	damage_rect(s, hit.rect)
	if !text || s.sender.send == nil || !s.visible || s.core != .Connected {
		return
	}
	handler, takes_input := hit.handler.?
	if !takes_input {
		return
	}
	s.sender.send(s.sender.data, wire.Input{extension_id = hit.widget, handler = handler, payload = hit.payload, action = wire.INPUT_TEXT, value = transmute([]byte)f.edit.last})
}

@(private)
field_edit :: proc(e: ^Entry, key: u64) -> ^Field_Edit {
	for f in e.fields {
		if f.key == key {
			return f
		}
	}
	return nil
}

@(private)
destroy_fields :: proc(e: ^Entry) {
	for f in e.fields {
		lineedit.destroy(&f.edit)
		free(f)
	}
	delete(e.fields)
	e.fields = nil
}

@(private)
sync_fields :: proc(s: ^Store, e: ^Entry, view: abi.Tree) {
	for index := len(e.fields) - 1; index >= 0; index -= 1 {
		f := e.fields[index]
		i, has := node_index(view, f.key)
		if !has || view.nodes[i].kind != .Field {
			if s.focus == f {
				lineedit.cancel_marked_text(&f.edit)
				drop_focus(s)
			}
			lineedit.destroy(&f.edit)
			free(f)
			ordered_remove(&e.fields, index)
			continue
		}
		if lineedit.sync(&f.edit, prop_string(view, view.nodes[i], .Text)) {
			if hit, painted := find(s, e.id, f.key); painted {
				damage_rect(s, hit.rect)
			}
		}
	}
}

// open_menu opens the list of options of the select with key in widget's painted tree, and reports whether it is one.
open_menu :: proc(s: ^Store, widget: string, key: u64) -> bool {
	if !s.visible || s.core != .Connected {
		return false
	}
	e := s.entries[widget] or_return
	if !e.painted {
		return false
	}
	i := node_index(e.base.view, key) or_return
	if e.base.view.nodes[i].kind != .Select {
		return false
	}
	blur_field(s)
	close_menu(s)
	s.menu = new(Open_Menu)
	s.menu.widget, s.menu.key = strings.clone(widget), key
	damage_rect(s, field_rect(e, i))
	if menu, _, ok := menu_view(s); ok {
		s.menu.cursor = max(menu.selected, 0)
		reveal_option(s)
		damage_rect(s, menu.rect)
	}
	return true
}

// close_menu closes the open list, if any, and clears where it was drawn.
close_menu :: proc(s: ^Store) {
	if s.menu == nil {
		return
	}
	if menu, anchor, ok := menu_view(s); ok {
		damage_rect(s, menu.rect)
		damage_rect(s, anchor)
	}
	drop_menu(s)
}

@(private)
drop_menu :: proc(s: ^Store) {
	m := s.menu
	s.menu = nil
	delete(m.widget)
	free(m)
}

// menu_open is whether a select's list is open.
menu_open :: proc(s: ^Store) -> bool {
	return s.menu != nil
}

// menu_options are the options of the open list, in the order the widget gave them, valid until the store next changes.
menu_options :: proc(s: ^Store) -> []string {
	_, _, _ = menu_view(s)
	return s.options[:]
}

// menu_option_rect is where option index of the open list is drawn, in the window.
menu_option_rect :: proc(s: ^Store, index: int) -> (rect: layout.Rect, ok: bool) {
	menu, _, open := menu_view(s)
	if !open || index < menu.first || index >= len(menu.options) || f32(index - menu.first + 1) * menu.row > menu.rect.h - 2 * tokens.MENU_INSET + 0.5 {
		return
	}
	return {menu.rect.x + tokens.MENU_INSET, menu.rect.y + tokens.MENU_INSET + f32(index - menu.first) * menu.row, menu.rect.w - 2 * tokens.MENU_INSET, menu.row}, true
}

// menu_selected is the index of the option the open list's select shows, or -1 for none.
menu_selected :: proc(s: ^Store) -> int {
	menu, _, open := menu_view(s)
	return menu.selected if open else -1
}

// choose_option chooses option index of the open list, as a release over it does, and closes the list. The message
// aliases the store and is valid until the store next changes. Choosing the value the select already shows closes
// the list and says nothing.
choose_option :: proc(s: ^Store, index: int) -> (msg: wire.Input, ok: bool) {
	menu, _, open := menu_view(s)
	if !open || index < 0 || index >= len(menu.options) {
		return
	}
	hit, found := find(s, s.menu.widget, s.menu.key)
	handler, takes_input := hit.handler.?
	if found && takes_input && index != menu.selected {
		msg = wire.Input{extension_id = hit.widget, handler = handler, payload = hit.payload, action = wire.INPUT_CHOICE, value = transmute([]byte)menu.options[index]}
		ok = true
	}
	close_menu(s)
	return
}

// menu_view is the open list as it is drawn now, and the rect of the select it opens from. It is false when no list is
// open, or when the select is no longer painted.
@(private)
menu_view :: proc(s: ^Store) -> (menu: kit.Menu, anchor: layout.Rect, ok: bool) {
	m := s.menu
	if m == nil {
		return
	}
	e := s.entries[m.widget] or_return
	if !e.painted {
		return
	}
	i := node_index(e.base.view, m.key) or_return
	node := e.base.view.nodes[i]
	if node.kind != .Select {
		return
	}
	clear(&s.options)
	list := prop_bytes(e.base.view, node, .Options)
	value := prop_string(e.base.view, node, .Text)
	selected := -1
	for k in 0 ..< abi.option_count(list) {
		option, _ := abi.option_at(list, k)
		if option == value && selected < 0 {
			selected = k
		}
		append(&s.options, option)
	}
	anchor = field_rect(e, i)
	rect, row := kit.menu_rect(s.m, anchor, len(s.options), s.height, s.top_painted_h)
	rows := max(int((rect.h - 2 * tokens.MENU_INSET) / row + 0.5), 0)
	m.first = clamp(m.first, 0, max(len(s.options) - rows, 0))
	return kit.Menu{rect = rect, row = row, options = s.options[:], selected = selected, first = m.first, highlight = m.cursor}, anchor, true
}

scroll_menu :: proc(s: ^Store, x, y, delta: f32) -> bool {
	menu, _, open := menu_view(s)
	if !open || x < menu.rect.x || x >= menu.rect.x + menu.rect.w || y < menu.rect.y || y >= menu.rect.y + menu.rect.h {
		return false
	}
	if delta != delta || delta == 0 {
		return true
	}
	rows := max(int((menu.rect.h - 2 * tokens.MENU_INSET) / menu.row + 0.5), 0)
	step := int(clamp(delta / menu.row, -f32(len(menu.options)), f32(len(menu.options))))
	if step == 0 {
		step = 1 if delta > 0 else -1
	}
	next := clamp(s.menu.first + step, 0, max(len(menu.options) - rows, 0))
	if next != s.menu.first {
		s.menu.first = next
		s.menu.armed = nil
		damage_rect(s, menu.rect)
	}
	return true
}

menu_command :: proc(s: ^Store, command: composer.Command) -> bool {
	if s.menu == nil {
		return false
	}
	menu, _, open := menu_view(s)
	if !open {
		close_menu(s)
		return true
	}
	#partial switch command {
	case .Move_Up, .Move_Down:
		step := -1 if command == .Move_Up else 1
		s.menu.cursor = clamp(s.menu.cursor + step, 0, max(len(menu.options) - 1, 0))
		s.menu.armed = nil
		reveal_option(s)
		damage_rect(s, menu.rect)
	case .Submit, .Newline:
		if len(menu.options) == 0 {
			close_menu(s)
		} else if _, drawn := menu_option_rect(s, s.menu.cursor); !drawn {
			s.menu.armed = nil
			reveal_option(s)
			damage_rect(s, menu.rect)
		} else if msg, send := choose_option(s, s.menu.cursor); send && s.sender.send != nil {
			s.sender.send(s.sender.data, msg)
		}
	case:
	}
	return true
}

@(private)
reveal_option :: proc(s: ^Store) {
	menu, _, open := menu_view(s)
	if !open {
		return
	}
	rows := max(int((menu.rect.h - 2 * tokens.MENU_INSET) / menu.row + 0.5), 1)
	s.menu.first = clamp(s.menu.first, max(s.menu.cursor - rows + 1, 0), s.menu.cursor)
}

// menu_down is a pointer going down while a list is open, which belongs to the list: on an option it arms it, and
// anywhere else it closes the list.
@(private)
menu_down :: proc(s: ^Store, x, y: f32) {
	menu, _, ok := menu_view(s)
	if ok {
		if index, inside := kit.menu_option_at(menu, x, y); inside {
			s.menu.armed = index
			return
		}
	}
	close_menu(s)
}

// menu_up is a pointer coming up while a list is open. Only the option it went down on is chosen.
@(private)
menu_up :: proc(s: ^Store, x, y: f32) -> (msg: wire.Input, ok: bool) {
	menu, _, open := menu_view(s)
	if !open {
		close_menu(s)
		return
	}
	armed, was_armed := s.menu.armed.?
	s.menu.armed = nil
	if index, inside := kit.menu_option_at(menu, x, y); inside && was_armed && index == armed {
		return choose_option(s, index)
	}
	return
}

// field_down is a pointer going down in a field: the field takes the keyboard, the caret goes under the pointer, and a
// drag selects from there.
@(private)
field_down :: proc(s: ^Store, hit: Hit, x: f32, extend: bool) {
	if !focus_field(s, hit.widget, hit.key) {
		return
	}
	f := s.focus
	lineedit.unmark_text(&f.edit)
	lineedit.set_caret_at(&f.edit, offset_at(s, f, hit.rect, x), extend)
	f.dragging = true
}

// field_drag is the pointer moving with the button down in the field, which selects from where it went down.
@(private)
field_drag :: proc(s: ^Store, x: f32) -> bool {
	f := s.focus
	if f == nil || !f.dragging {
		return false
	}
	if hit, found := find(s, f.widget, f.key); found {
		lineedit.set_caret_at(&f.edit, offset_at(s, f, hit.rect, x), extend = true)
	}
	return true
}

// release_field ends a drag, and reports whether there was one.
@(private)
release_field :: proc(s: ^Store) -> bool {
	f := s.focus
	if f == nil || !f.dragging {
		return false
	}
	f.dragging = false
	return true
}

// emit_field appends the field's text and editing state.
@(private)
emit_field :: proc(s: ^Store, e: ^Entry, view: abi.Tree, node: abi.Node, rect: layout.Rect, list: ^draw.Draw_List) {
	paint := kit.Field_Paint {
		placeholder = lineedit.one_line(prop_string(view, node, .Placeholder), context.temp_allocator),
	}
	if f := field_edit(e, node.key); f != nil {
		paint.text = lineedit.text(&f.edit)
		paint.focused = s.focus == f
		if paint.focused {
			field := &f.edit.field
			paint.caret = textfield.caret(field)
			selection := textfield.selection(field)
			paint.selection = {selection.start, selection.end}
			if marked, has := field.marked.?; has {
				paint.marked = [2]int{marked.start, marked.end}
			}
			f.edit.scroll = kit.field_scroll(s.m, rect, paint.text, paint.caret, f.edit.scroll)
			paint.scroll = f.edit.scroll
		}
	} else {
		paint.text = lineedit.one_line(prop_string(view, node, .Text), context.temp_allocator)
	}
	kit.emit_field(s.m, rect, paint, list)
}

// damage_rect asks the next frame to paint again what is in r, a rect of the window. It is how an edit or a list opening
// reaches the screen without repainting every widget.
@(private)
damage_rect :: proc(s: ^Store, r: layout.Rect) {
	append(&s.vacated, r)
	invalidate(s)
}

// field_rect is the window rect of node i of e's painted tree.
@(private)
field_rect :: proc(e: ^Entry, i: int) -> layout.Rect {
	r := e.base_layout.nodes[i].rect
	r.y += e.y
	return r
}

// node_index is the index of the node with key in view.
@(private)
node_index :: proc(view: abi.Tree, key: u64) -> (index: int, ok: bool) {
	for node, i in view.nodes {
		if node.key == key {
			return i, true
		}
	}
	return
}

@(private)
prop_string :: proc(view: abi.Tree, node: abi.Node, id: abi.Prop_Id) -> string {
	for prop in abi.node_props(view, node) {
		if prop.id == id {
			if value, ok := prop.value.(string); ok {
				return value
			}
		}
	}
	return ""
}

@(private)
prop_bytes :: proc(view: abi.Tree, node: abi.Node, id: abi.Prop_Id) -> []byte {
	for prop in abi.node_props(view, node) {
		if prop.id == id {
			if value, ok := prop.value.([]byte); ok {
				return value
			}
		}
	}
	return nil
}
