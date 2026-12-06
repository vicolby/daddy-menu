package retained

import abi "../abi"
import wire "../wire"

// button_down captures a painted button, or takes a field or a select. Only button_up can activate a button, and only
// a release over the select it went down on opens it. While a list is open the pointer belongs to the list.
button_down :: proc(s: ^Store, x, y: f32) {
	button_cancel(s)
	s.pointer_x, s.pointer_y = x, y
	if !s.visible || s.core != .Connected {
		return
	}
	if s.menu != nil {
		menu_down(s, x, y)
		return
	}
	hit, ok := hit_test(s, x, y)
	if ok && hit.kind == .Field && hit.handler != nil {
		field_down(s, hit, x, false)
		return
	}
	blur_field(s)
	if !ok || !arms(hit.kind) {
		return
	}
	if hit.handler == nil {
		return
	}
	e := s.entries[hit.widget]
	e.armed, e.pressed = hit.key, hit.key
	repaint(s)
}

// button_move clears the pressed look outside, and restores it on reentry. It also drags the selection of a field.
button_move :: proc(s: ^Store, x, y: f32) {
	s.pointer_x, s.pointer_y = x, y
	if field_drag(s, x) {
		return
	}
	hit, ok := hit_test(s, x, y)
	for e in s.order {
		key, armed := e.armed.?
		if !armed {
			continue
		}
		next: Maybe(u64)
		if ok && hit.widget == e.id && hit.key == key {
			next = key
		}
		if next != e.pressed {
			e.pressed = next
			repaint(s)
		}
	}
}

button_cancel :: proc(s: ^Store) {
	release_field(s)
	if s.menu != nil {
		s.menu.armed = nil
	}
	for e in s.order {
		if e.armed != nil || e.pressed != nil {
			e.armed, e.pressed = nil, nil
			repaint(s)
		}
	}
}

// button_up returns the message a release makes: the press of a button, or the choice of an option of an open list. The
// message is valid until the store next changes.
button_up :: proc(s: ^Store, x, y: f32) -> (msg: wire.Input, ok: bool) {
	defer button_cancel(s)
	if !s.visible || s.core != .Connected {
		return
	}
	if s.menu != nil {
		return menu_up(s, x, y)
	}
	hit, found := hit_test(s, x, y)
	if !found || !arms(hit.kind) {
		return
	}
	e := s.entries[hit.widget]
	handler, takes_input := hit.handler.?
	if !takes_input || e.armed != hit.key {
		return
	}
	if hit.kind == .Select {
		open_menu(s, hit.widget, hit.key)
		return
	}
	return wire.Input{extension_id = hit.widget, handler = handler, payload = hit.payload}, true
}

@(private)
button_unchanged :: proc(e: ^Entry, view: abi.Tree) -> bool {
	key := e.armed.? or_return
	for old in current(e).view.nodes {
		if old.key == key {
			for node in view.nodes {
				if node.key == key {
					return arms(node.kind) && node.hash == old.hash
				}
			}
			break
		}
	}
	return false
}

// is_button reports the kinds a press can activate.
@(private)
is_button :: proc(kind: abi.Node_Kind) -> bool {
	return kind == .Button || kind == .Icon_Button
}

// arms reports the kinds a pointer going down captures, until it comes up.
@(private)
arms :: proc(kind: abi.Node_Kind) -> bool {
	return is_button(kind) || kind == .Select
}
