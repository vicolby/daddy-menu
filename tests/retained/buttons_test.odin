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

	testing.expect(t, retained.set_button_busy(&f.store, "a", 0, true))
	testing.expect(t, paint(&f))
	testing.expect(t, !retained.set_button_busy(&f.store, "a", 0, true))
	testing.expect(t, !paint(&f), "unchanged busy state is idle")
	retained.button_down(&f.store, x, y)
	_, ok = retained.button_up(&f.store, x, y)
	testing.expect(t, !ok, "a busy button ignores input")
	testing.expect(t, !paint(&f))
	testing.expect(t, !retained.set_button_busy(&f.store, "missing", 0, true))
	testing.expect(t, retained.set_button_busy(&f.store, "a", 0, false))
	testing.expect(t, paint(&f))
}

@(test)
replacing_a_captured_button_cancels_activation_and_core_loss_clears_activity :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	r := rect_of(t, &f, "a", 4)
	x, y := r.x + r.w / 2, r.y + r.h / 2
	retained.button_down(&f.store, x, y)
	put(t, &f, "a", encode({{key = 4, kind = .Button, parent = -1, text = "Replacement", handler = 8}}))
	testing.expect(t, paint(&f))
	r = rect_of(t, &f, "a", 4)
	_, ok := retained.button_up(&f.store, r.x + r.w / 2, r.y + r.h / 2)
	testing.expect(t, !ok, "capture cannot transfer to a replacement")
	testing.expect(t, retained.set_button_busy(&f.store, "a", 8, true))
	retained.set_core_state(&f.store, .Restarting)
	testing.expect(t, paint(&f))
	retained.set_core_state(&f.store, .Connected)
	testing.expect(t, paint(&f))
	r = rect_of(t, &f, "a", 4)
	x, y = r.x + r.w / 2, r.y + r.h / 2
	retained.button_down(&f.store, x, y)
	_, ok = retained.button_up(&f.store, x, y)
	testing.expect(t, ok, "core loss cannot leave stale busy state")
}

@(test)
a_tree_update_repaints_the_button_whose_capture_it_cancels :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	r := rect_of(t, &f, "a", 4)
	retained.button_down(&f.store, r.x + r.w / 2, r.y + r.h / 2)
	testing.expect(t, paint(&f))
	put(t, &f, "a", column("new", "two"))
	testing.expect(t, paint(&f))
	repainted := false
	for op in f.rec.last.list.ops {
		if quad, ok := op.(draw.Quad); ok && quad.fill == .Button {
			repainted = true
		}
	}
	testing.expect(t, repainted, "clearing capture must repaint the old pressed pixels")
}
