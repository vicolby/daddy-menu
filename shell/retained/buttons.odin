package retained

import wire "../wire"

// button_down captures a painted button. Only button_up can activate it.
button_down :: proc(s: ^Store, x, y: f32) {
	button_cancel(s)
	if !s.visible || s.core != .Connected {
		return
	}
	hit, ok := hit_test(s, x, y)
	if !ok || hit.kind != .Button {
		return
	}
	handler, takes_input := hit.handler.?
	e := s.entries[hit.widget]
	if !takes_input || e.busy[handler] {
		return
	}
	e.armed, e.pressed = hit.key, hit.key
	repaint(s)
}

// button_move clears the pressed look outside, and restores it on reentry.
button_move :: proc(s: ^Store, x, y: f32) {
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
	if !found || hit.kind != .Button {
		return
	}
	e := s.entries[hit.widget]
	handler, takes_input := hit.handler.?
	if !takes_input || e.armed != hit.key || e.busy[handler] {
		return
	}
	return wire.Input{extension_id = hit.widget, handler = handler, payload = hit.payload}, true
}

set_button_busy :: proc(s: ^Store, widget: string, handler: u32, busy: bool) -> bool {
	e := s.entries[widget] or_return
	if e.busy[handler] == busy {
		return false
	}
	if busy {
		e.busy[handler] = true
	} else {
		delete_key(&e.busy, handler)
	}
	if key, armed := e.armed.?; armed && busy {
		if hit, found := find(s, widget, key); found && hit.handler == handler {
			e.armed, e.pressed = nil, nil
		}
	}
	repaint(s)
	return true
}
