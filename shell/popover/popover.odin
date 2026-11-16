// Package popover is the shell's logic for the popover window, above whatever drives the window.
// The platform layer drives it on macOS and the test driver drives it in tests, through the same inputs.
package popover

import "core:sync"
import wire "../wire"

// Window is what the popover asks of its driver.
// show and hide are requests; the driver reports each change through visibility_changed.
Window :: struct {
	data:          rawptr,
	show:          proc(data: rawptr),
	hide:          proc(data: rawptr),
	size:          proc(data: rawptr) -> (width, height, scale: f64),
	request_frame: proc(data: rawptr),
}

// Link sends one message to the core. A message sent without a wire is lost, and connected repairs that.
Link :: struct {
	data: rawptr,
	send: proc(data: rawptr, msg: wire.Message),
}

// Popover is driven from the thread that owns its window, except connected, which may come from any thread.
Popover :: struct {
	window:  Window,
	link:    Link,
	// lock makes recording a visibility change and telling the core one step, so the core never ends on a stale value.
	lock:    sync.Mutex,
	visible: bool,
}

init :: proc(p: ^Popover, window: Window, link: Link) {
	p^ = Popover {
		window = window,
		link   = link,
	}
}

is_visible :: proc(p: ^Popover) -> bool {
	sync.guard(&p.lock)
	return p.visible
}

// tray_clicked opens a closed popover and closes an open one.
tray_clicked :: proc(p: ^Popover) {
	if is_visible(p) {
		p.window.hide(p.window.data)
	} else {
		p.window.show(p.window.data)
	}
}

open :: proc(p: ^Popover) {
	if !is_visible(p) {
		p.window.show(p.window.data)
	}
}

close :: proc(p: ^Popover) {
	if is_visible(p) {
		p.window.hide(p.window.data)
	}
}

// visibility_changed is the driver reporting that the window became visible or hidden, whoever asked.
visibility_changed :: proc(p: ^Popover, visible: bool) {
	{
		sync.guard(&p.lock)
		if p.visible == visible {
			return
		}
		p.visible = visible
		p.link.send(p.link.data, wire.Visibility{visible = visible})
	}
	if visible {
		p.window.request_frame(p.window.data)
	}
}

// connected tells a newly connected core the current visibility.
connected :: proc(p: ^Popover) {
	sync.guard(&p.lock)
	p.link.send(p.link.data, wire.Visibility{visible = p.visible})
}

// input sends a user interaction to the core. A closed popover has nothing to press, so it sends nothing.
input :: proc(p: ^Popover, msg: wire.Input) {
	sync.guard(&p.lock)
	if p.visible {
		p.link.send(p.link.data, msg)
	}
}
