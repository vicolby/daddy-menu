// Package app is the shell's composition root: the popover, the inbox the core's messages wait in, the retained store,
// the composer, the Keep/Undo bar and the header that shows the two, wired to each other, and the routing of the
// window's pointer, wheel, visibility and text input among them.
// The shipped shell and the development test driver both build the popover from it, so what the driver presses,
// scrolls and types goes through the same routing a person's mouse and keyboard do.
// Each caller supplies the window (show, hide, size, and how a frame is painted), the link to the core, and a Host.
// Everything here runs on the main thread, except what popover and session document as safe from another.
package app

import "base:runtime"
import "../changebar"
import "../composer"
import "../header"
import "../images"
import "../input"
import "../layout"
import "../platform"
import "../popover"
import "../retained"
import "../session"
import "../textfield"
import "../textroute"
import wire "../wire"

// Host is what the app asks of the process it runs in.
Host :: struct {
	data:                rawptr,
	// quit is the user asking to quit with Cmd+Q in the popover. It decides with request_quit.
	quit:                proc(data: rawptr),
	// pasteboard_text is the text on the pasteboard, which Cmd+V pastes.
	pasteboard_text:     proc(data: rawptr, allocator: runtime.Allocator) -> string,
	// set_pasteboard_text puts the text Cmd+C copies or Cmd+X cuts on the pasteboard.
	set_pasteboard_text: proc(data: rawptr, text: string),
}

// App is the popover and what it shows. It must not move after init, since the parts point at each other.
App :: struct {
	popover:       popover.Popover,
	// inbox is where the supervise thread hands over the core's messages for the main thread to drain.
	inbox:         session.Inbox,
	// store holds every widget's tree. Only the main thread touches it.
	store:         retained.Store,
	// pictures decodes the bitmaps of image nodes. It lives as long as the app, so reopening the popover decodes
	// nothing again.
	pictures:      images.Cache,
	// composer is the text field and turn status at the top of the popover, shown through the store's top region.
	composer:      composer.Composer,
	// bar is the Keep/Undo bar under the composer, shown through the same top region.
	bar:           changebar.Bar,
	header:        header.Header,
	host:          Host,
	// dragging_text is whether the left button went down in the composer, so a drag selects text.
	dragging_text: bool,
}

// init makes the popover, shown in window and talking to the core through link. The rest waits for start, since a
// window may only measure text once it exists.
init :: proc(a: ^App, window: popover.Window, link: popover.Link, host: Host) {
	popover.init(&a.popover, window, link)
	a.host = host
}

// start makes the store, the composer, the Keep/Undo bar and the header, measuring text with measurer in a popover
// width points wide, and puts the composer and the bar above the column of widgets.
start :: proc(a: ^App, measurer: layout.Measurer, width: f32) {
	retained.init(&a.store, measurer, width)
	images.init(&a.pictures, images.imageio_decoder())
	retained.set_images(&a.store, &a.pictures)
	retained.set_sender(&a.store, retained.Sender {
		data = a,
		send = proc(data: rawptr, msg: wire.Input) {
			popover.input(&(^App)(data).popover, msg)
		},
		focus_changed = proc(data: rawptr, field: bool) {
			// The keyboard is the field's while it has it, so the composer shows no caret then.
			a := (^App)(data)
			composer.set_focused(&a.composer, a.store.visible && !field)
		},
	})
	// A change of the composer or the bar asks the store for a frame, a submit goes to the core through the popover,
	// and so do Stop, Keep and Undo.
	changed :: proc(data: rawptr) {
		a := (^App)(data)
		retained.top_changed(&a.store)
		if popover.is_visible(&a.popover) {
			request_frame(a)
		}
	}
	composer.init(&a.composer, composer.Host {
		data = a,
		send = proc(data: rawptr, text: string) -> bool {
			return popover.submit(&(^App)(data).popover, text)
		},
		stop = proc(data: rawptr) -> bool {
			return popover.stop(&(^App)(data).popover)
		},
		changed = changed,
	})
	composer.set_measurer(&a.composer, measurer)
	changebar.init(&a.bar, changebar.Host {
		data = a,
		send = proc(data: rawptr, action: u8) -> bool {
			p := &(^App)(data).popover
			return popover.keep(p) if action == wire.ACTION_KEEP else popover.undo(p)
		},
		changed = changed,
	})
	changebar.set_measurer(&a.bar, measurer)
	a.header = header.Header{&a.composer, &a.bar}
	retained.set_top(&a.store, header.top(&a.header))
}

// destroy frees what start made. The inbox is the caller's to destroy, once nothing can push to it.
destroy :: proc(a: ^App) {
	retained.destroy(&a.store)
	images.destroy(&a.pictures)
	composer.destroy(&a.composer)
	changebar.destroy(&a.bar)
}

// request_frame asks the window for a frame.
request_frame :: proc(a: ^App) {
	a.popover.window.request_frame(a.popover.window.data)
}

// drain applies what the core said since the last drain to the store, the composer and the bar, and reports whether
// anything shown changed.
drain :: proc(a: ^App) -> bool {
	return session.drain(&a.inbox, &a.store, &a.composer, &a.bar)
}

// request_quit decides a quit: while a turn or a change is unresolved it opens the popover to say so and reports false.
request_quit :: proc(a: ^App) -> bool {
	return session.request_quit(&a.inbox, &a.store, &a.composer, &a.bar, &a.popover)
}

// visibility_changed is the window becoming visible, width by height points, or hidden, whoever asked.
visibility_changed :: proc(a: ^App, visible: bool, width, height: f64) {
	composer.set_focused(&a.composer, visible)
	if !visible {
		// The platform drops an input method's composition when the popover closes, so the field does too.
		composer.cancel_marked_text(&a.composer)
	}
	if visible {
		retained.set_width(&a.store, f32(width))
		retained.set_height(&a.store, f32(height))
	}
	retained.set_visible(&a.store, visible)
	popover.visibility_changed(&a.popover, visible)
}

// mouse_pressed is the left button going down at a point of the popover, in window points from its top left.
mouse_pressed :: proc(a: ^App, x, y: f32) {
	if composer.press_stop(&a.composer, x, y) {
		return
	}
	in_top := retained.in_top(&a.store, x, y)
	a.dragging_text = in_top && composer.in_field(&a.composer, x, y)
	if in_top {
		// A click above the column is not in a field or a list of a widget, so those end, committing a composition.
		retained.blur_field(&a.store)
		retained.close_menu(&a.store)
	}
	if a.dragging_text {
		composer.click(&a.composer, x, y)
		return
	}
	// The input method drops its composition on any click, so the field commits it, or Enter would wait on a
	// composition nothing will finish.
	composer.unmark_text(&a.composer)
	if in_top {
		_ = header.press_bar(&a.header, x, y)
		return
	}
	input.down(&a.store, x, y)
	if retained.has_pending(&a.store) {
		request_frame(a)
	}
}

// mouse_dragged is the pointer moving with the left button down, after mouse_pressed.
mouse_dragged :: proc(a: ^App, x, y: f32) {
	if a.dragging_text {
		composer.drag(&a.composer, x, y)
		return
	}
	input.move(&a.store, x, y)
	if retained.has_pending(&a.store) {
		request_frame(a)
	}
}

// mouse_released is the left button coming up. A release over the button it went down on sends that press to the core.
mouse_released :: proc(a: ^App, x, y: f32) {
	if msg, ok := input.up(&a.store, x, y); ok {
		popover.input(&a.popover, msg)
	}
	a.dragging_text = false
	if retained.has_pending(&a.store) {
		request_frame(a)
	}
}

// scrolled is wheel movement of delta points at a point of the popover. It reports whether it asked for a frame.
scrolled :: proc(a: ^App, x, y, delta: f32) -> bool {
	if !header.scroll(&a.header, &a.store, x, y, delta) {
		return false
	}
	request_frame(a)
	return true
}

// route is where the window's text goes now: an open list, else the field of a widget that has the keyboard, else the
// composer.
route :: proc(a: ^App) -> textroute.Route {
	return textroute.Route{&a.store, &a.composer}
}

// run_command runs a key command where the window's text goes, as a key binding's selector does.
run_command :: proc(a: ^App, command: composer.Command) {
	textroute.command(route(a), command)
	edited(a)
}

// edited paints what a text operation changed in a field, as the composer does for its own edits. The composer asks
// for its own frames, so this only matters when a field took the operation.
@(private)
edited :: proc(a: ^App) {
	if popover.is_visible(&a.popover) && retained.has_pending(&a.store) {
		request_frame(a)
	}
}

// text_client is the text input of the window as the platform's text input system sees it, which is the focused field
// of a widget or else the composer.
text_client :: proc(a: ^App) -> platform.Text_Client {
	range_of :: proc(r: platform.Text_Range) -> textfield.Range {
		return {r.start, r.end}
	}
	maybe_range :: proc(r: Maybe(platform.Text_Range)) -> Maybe(textfield.Range) {
		if range, has := r.?; has {
			return range_of(range)
		}
		return nil
	}
	return platform.Text_Client {
		data = a,
		insert = proc(data: rawptr, text: string, replace: Maybe(platform.Text_Range)) {
			a := (^App)(data)
			textroute.insert(route(a), text, maybe_range(replace))
			edited(a)
		},
		mark = proc(data: rawptr, text: string, selected: platform.Text_Range, replace: Maybe(platform.Text_Range)) {
			a := (^App)(data)
			textroute.mark(route(a), text, range_of(selected), maybe_range(replace))
			edited(a)
		},
		unmark = proc(data: rawptr) {
			a := (^App)(data)
			textroute.unmark(route(a))
			edited(a)
		},
		command = proc(data: rawptr, selector: string) -> bool {
			a := (^App)(data)
			if selector == "cancelOperation:" && textroute.cancel(route(a)) {
				edited(a)
				return true
			}
			command, known := composer.command_for_selector(selector)
			if known {
				run_command(a, command)
			}
			return known
		},
		shortcut = proc(data: rawptr, key: string) -> bool {
			a := (^App)(data)
			r := route(a)
			switch key {
			case "a":
				textroute.command(r, .Select_All)
			case "c":
				if text := textroute.copy(r); text != "" {
					a.host.set_pasteboard_text(a.host.data, text)
				}
			case "x":
				text := textroute.cut(r, context.temp_allocator)
				if text != "" {
					a.host.set_pasteboard_text(a.host.data, text)
				}
			case "v":
				textroute.paste(r, a.host.pasteboard_text(a.host.data, context.temp_allocator))
			case "q":
				a.host.quit(a.host.data)
			case:
				return false
			}
			edited(a)
			return true
		},
		selected = proc(data: rawptr) -> platform.Text_Range {
			r := textroute.selected(route((^App)(data)))
			return {r.start, r.end}
		},
		marked = proc(data: rawptr) -> (platform.Text_Range, bool) {
			r, has := textroute.marked(route((^App)(data)))
			return {r.start, r.end}, has
		},
		clamp = proc(data: rawptr, r: platform.Text_Range) -> platform.Text_Range {
			clamped := textroute.clamp(route((^App)(data)), range_of(r))
			return {clamped.start, clamped.end}
		},
		substring = proc(data: rawptr, r: platform.Text_Range) -> string {
			return textroute.substring(route((^App)(data)), range_of(r))
		},
		first_rect = proc(data: rawptr, r: platform.Text_Range) -> (x, y, w, h: f32) {
			rect := textroute.first_rect(route((^App)(data)), range_of(r))
			return rect.x, rect.y, rect.w, rect.h
		},
		index_at = proc(data: rawptr, x, y: f32) -> int {
			return textroute.index_at(route((^App)(data)), x, y)
		},
	}
}
