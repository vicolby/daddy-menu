package popover_test

import "core:testing"
import "../../shell/popover"
import wire "../../shell/wire"

// Fake is a window driver that does what it is asked at once, and a link that records what it sends.
Fake :: struct {
	p:      ^popover.Popover,
	shows:  int,
	hides:  int,
	frames: int,
	sent:   [dynamic]wire.Message,
	// connected is whether the link has a wire. Setup makes it true.
	connected: bool,
}

fake_window :: proc(f: ^Fake) -> popover.Window {
	return {
		data = f,
		show = proc(data: rawptr) {
			f := (^Fake)(data)
			f.shows += 1
			popover.visibility_changed(f.p, true)
		},
		hide = proc(data: rawptr) {
			f := (^Fake)(data)
			f.hides += 1
			popover.visibility_changed(f.p, false)
		},
		size = proc(_: rawptr) -> (width, height, scale: f64) {
			return 360, 480, 2
		},
		request_frame = proc(data: rawptr) {
			f := (^Fake)(data)
			assert(popover.is_visible(f.p))
			f.frames += 1
		},
	}
}

fake_link :: proc(f: ^Fake) -> popover.Link {
	return {
		data = f,
		send = proc(data: rawptr, msg: wire.Message) -> bool {
			f := (^Fake)(data)
			if !f.connected {
				return false
			}
			append(&f.sent, msg)
			return true
		},
	}
}

setup :: proc(p: ^popover.Popover, f: ^Fake) {
	f.p = p
	f.connected = true
	popover.init(p, fake_window(f), fake_link(f))
}

expect_sent :: proc(t: ^testing.T, f: ^Fake, want: ..bool, loc := #caller_location) {
	if !testing.expect_value(t, len(f.sent), len(want), loc) {
		return
	}
	for v, i in want {
		visibility, ok := f.sent[i].(wire.Visibility)
		if testing.expect_value(t, ok, true, loc) {
			testing.expect_value(t, visibility.visible, v, loc)
		}
	}
}

@(test)
a_tray_click_toggles_the_window :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)

	popover.tray_clicked(&p)
	testing.expect_value(t, f.shows, 1)
	testing.expect(t, popover.is_visible(&p))
	popover.tray_clicked(&p)
	testing.expect_value(t, f.hides, 1)
	testing.expect(t, !popover.is_visible(&p))
	expect_sent(t, &f, true, false)
}

@(test)
open_and_close_ask_only_when_needed :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)

	popover.close(&p)
	testing.expect_value(t, f.hides, 0)
	popover.open(&p)
	popover.open(&p)
	testing.expect_value(t, f.shows, 1)
	popover.close(&p)
	popover.close(&p)
	testing.expect_value(t, f.hides, 1)
	expect_sent(t, &f, true, false)
}

@(test)
a_window_the_driver_closed_reports_hidden_once :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)

	popover.open(&p)
	// Escape or an outside click: the platform layer hides the window itself and reports it.
	popover.visibility_changed(&p, false)
	popover.visibility_changed(&p, false)
	testing.expect(t, !popover.is_visible(&p))
	expect_sent(t, &f, true, false)

	popover.tray_clicked(&p)
	testing.expect_value(t, f.shows, 2)
	expect_sent(t, &f, true, false, true)
}

@(test)
a_new_wire_hears_the_current_visibility :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)

	popover.connected(&p)
	popover.open(&p)
	popover.connected(&p)
	expect_sent(t, &f, false, true, true)
}

@(test)
opening_requests_one_frame_and_hidden_changes_request_none :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)

	popover.visibility_changed(&p, false)
	testing.expect_value(t, f.frames, 0)
	popover.open(&p)
	testing.expect_value(t, f.frames, 1)
	popover.visibility_changed(&p, true)
	popover.connected(&p)
	testing.expect_value(t, f.frames, 1)
	popover.close(&p)
	testing.expect_value(t, f.frames, 1)
	popover.open(&p)
	testing.expect_value(t, f.frames, 2)
}

@(test)
a_submit_goes_to_the_core_as_a_turn :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)
	testing.expect(t, popover.submit(&p, "add a clock"))
	if testing.expect_value(t, len(f.sent), 1) {
		submit, ok := f.sent[0].(wire.Turn_Submit)
		testing.expect(t, ok)
		testing.expect_value(t, submit.text, "add a clock")
	}
}

@(test)
a_submit_with_no_wire_reports_that_the_core_never_heard_it :: proc(t: ^testing.T) {
	p: popover.Popover
	f: Fake
	defer delete(f.sent)
	setup(&p, &f)
	f.connected = false
	testing.expect(t, !popover.submit(&p, "add a clock"))
	testing.expect_value(t, len(f.sent), 0)
}
