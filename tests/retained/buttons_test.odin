package retained_test

import "core:testing"
import "../../shell/draw"
import "../../shell/retained"

@(test)
button_capture_accepts_zero_keys_and_handlers_and_stays_idle_without_changes :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "a", encode({{key = 0, kind = .Button, parent = -1, text = "Go", handler = 0}}))
	testing.expect(t, paint(&f))
	r := rect_of(t, &f, "a", 0)
	x, y := r.x + r.w / 2, r.y + r.h / 2
	_, activated := retained.button_up(&f.store, x, y)
	testing.expect(t, !activated, "release without down must not activate")
	retained.button_down(&f.store, x, y)
	testing.expect(t, paint(&f))
	retained.button_move(&f.store, -1, -1)
	testing.expect(t, paint(&f))
	retained.button_move(&f.store, x, y)
	testing.expect(t, paint(&f), "reentry restores the pressed state")
	msg, ok := retained.button_up(&f.store, x, y)
	testing.expect(t, ok)
	testing.expect_value(t, msg.handler, u32(0))
	testing.expect_value(t, msg.extension_id, "a")
	testing.expect(t, paint(&f))
	testing.expect(t, !paint(&f), "button state schedules no continuous frames")
	retained.button_move(&f.store, -1, -1)
	testing.expect(t, !paint(&f), "an uncaptured pointer schedules no frame")
}

@(test)
unchanged_button_keeps_capture_across_tree_updates :: proc(t: ^testing.T) {
	for outside in ([?]bool{false, true}) {
		for pending in ([?]bool{false, true}) {
			f: Fixture
			setup(&f)
			defer teardown(&f)
			put(t, &f, "a", column("one", "two"))
			testing.expect(t, paint(&f))
			r := rect_of(t, &f, "a", 4)
			retained.button_down(&f.store, r.x + r.w / 2, r.y + r.h / 2)
			if outside {
				retained.button_move(&f.store, -1, -1)
			}
			testing.expect(t, paint(&f))
			put(t, &f, "a", column("new", "two"))
			if !pending {
				testing.expect(t, paint(&f))
			}
			put(t, &f, "a", column("end", "two"))
			testing.expect(t, paint(&f))
			retained.repaint(&f.store)
			testing.expect(t, paint(&f))
			found := false
			for op in f.rec.last.list.ops {
				if quad, ok := op.(draw.Quad); ok && quad.rect == r {
					found = true
					testing.expect_value(t, quad.fill, draw.Fill.Button if outside else draw.Fill.Button_Pressed)
				}
			}
			testing.expect(t, found)
			if outside {
				retained.button_move(&f.store, r.x + r.w / 2, r.y + r.h / 2)
			}
			msg, ok := retained.button_up(&f.store, r.x + r.w / 2, r.y + r.h / 2)
			testing.expect(t, ok, "sibling status updates must not discard a click")
			testing.expect_value(t, msg.handler, u32(7))
			testing.expect_value(t, msg.extension_id, "a")
			testing.expect(t, paint(&f))
			testing.expect(t, !paint(&f))
		}
	}
}

@(test)
changed_or_removed_buttons_cancel_capture_even_before_paint :: proc(t: ^testing.T) {
	for replacement in ([]Spec{
		{key = 4, kind = .Button, parent = -1, text = "Changed", handler = 7},
		{key = 4, kind = .Button, parent = -1, text = "Go", handler = 8},
		{key = 5, kind = .Button, parent = -1, text = "Go", handler = 7},
		{key = 4, kind = .Button, parent = -1, text = "Go", handler = 7, payload = {1}},
		{key = 4, kind = .Text, parent = -1, text = "Go"},
	}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "a", column("one", "two"))
		testing.expect(t, paint(&f))
		r := rect_of(t, &f, "a", 4)
		retained.button_down(&f.store, r.x + r.w / 2, r.y + r.h / 2)
		testing.expect(t, paint(&f))
		put(t, &f, "a", encode({replacement}))
		put(t, &f, "a", column("one", "new"))
		testing.expect(t, paint(&f))
		repainted := false
		for op in f.rec.last.list.ops {
			if quad, ok := op.(draw.Quad); ok && quad.rect == r {
				repainted = true
				testing.expect_value(t, quad.fill, draw.Fill.Button)
			}
		}
		testing.expect(t, repainted, "cancelling capture must clear the old pressed pixels")
		_, ok := retained.button_up(&f.store, r.x + r.w / 2, r.y + r.h / 2)
		testing.expect(t, !ok, "capture cannot transfer to a replacement")
	}
}

@(test)
close_disconnect_host_state_and_removal_cancel_capture :: proc(t: ^testing.T) {
	for action in 0 ..< 4 {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "a", column("one", "two"))
		testing.expect(t, paint(&f))
		r := rect_of(t, &f, "a", 4)
		x, y := r.x + r.w / 2, r.y + r.h / 2
		retained.button_down(&f.store, x, y)
		switch action {
		case 0:
			retained.set_visible(&f.store, false)
			retained.set_visible(&f.store, true)
		case 1:
			retained.set_core_state(&f.store, .Restarting)
			retained.set_core_state(&f.store, .Connected)
		case 2:
			retained.set_host_state(&f.store, "a", .Stopped_Responding)
			put(t, &f, "a", column("one", "two"))
		case 3:
			retained.remove(&f.store, "a")
			put(t, &f, "a", column("one", "two"))
		}
		_, ok := retained.button_up(&f.store, x, y)
		testing.expect(t, !ok, "restoring the tree or connection must not restore capture")
		_ = paint(&f)
		retained.button_down(&f.store, x, y)
		_, ok = retained.button_up(&f.store, x, y)
		testing.expect(t, ok, "a fresh press must still activate")
	}
}
