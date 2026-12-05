package retained

import abi "../abi"
import wire "../wire"

// button_down captures a painted button. Only button_up can activate it.
button_down :: proc(s: ^Store, x, y: f32) {
	button_cancel(s)
	s.pointer_x, s.pointer_y = x, y
	if !s.visible || s.core != .Connected {
		return
	}
	hit, ok := hit_test(s, x, y)
	if !ok || !is_button(hit.kind) {
		return
	}
	if hit.handler == nil {
		return
	}
	e := s.entries[hit.widget]
	e.armed, e.pressed = hit.key, hit.key
	repaint(s)
}

// button_move clears the pressed look outside, and restores it on reentry.
button_move :: proc(s: ^Store, x, y: f32) {
	s.pointer_x, s.pointer_y = x, y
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
	for e in s.order {
		if e.armed != nil || e.pressed != nil {
			e.armed, e.pressed = nil, nil
			repaint(s)
		}
	}
}

button_up :: proc(s: ^Store, x, y: f32) -> (msg: wire.Input, ok: bool) {
	defer button_cancel(s)
	if !s.visible || s.core != .Connected {
		return
	}
	hit, found := hit_test(s, x, y)
	if !found || !is_button(hit.kind) {
		return
	}
	e := s.entries[hit.widget]
	handler, takes_input := hit.handler.?
	if !takes_input || e.armed != hit.key {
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
					return is_button(node.kind) && node.hash == old.hash
				}
			}
			break
		}
	}
	return false
}

// is_button reports the kinds a press can capture.
@(private)
is_button :: proc(kind: abi.Node_Kind) -> bool {
	return kind == .Button || kind == .Icon_Button
}
