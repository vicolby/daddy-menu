// The shell: a menu bar app that keeps a core running and tells it when the popover opens and closes.
package main

import "core:fmt"
import "core:os"
import "core:path/filepath"
import "core:thread"
import CA "vendor:darwin/QuartzCore"
import "atlas"
import "changebar"
import "composer"
import "header"
import "hostcounters"
import "images"
import "input"
import "layout"
import "metal"
import "platform"
import "popover"
import "retained"
import "session"
import "supervisor"
import "textfield"
import "textroute"
import wire "wire"

Core :: struct {
	supervisor: supervisor.Supervisor,
	popover:    popover.Popover,
	// text outlives every painter: the atlas it holds is what lets the popover reopen without rasterizing a glyph.
	text:       atlas.Text,
	text_ready: bool,
	// pictures decodes the bitmaps of image nodes. Like text it belongs to the process, so reopening the popover decodes nothing again.
	pictures:   images.Cache,
	painter:    metal.Painter,
	// store holds every widget's tree. Only the main thread touches it; the supervise thread hands messages over in inbox.
	store:      retained.Store,
	inbox:      session.Inbox,
	// composer is the text field and turn status at the top of the popover, shown through the store's top region.
	composer:   composer.Composer,
	// bar is the Keep/Undo bar under the composer, shown through the same top region.
	bar:        changebar.Bar,
	header:     header.Header,
	// dragging_text is whether the left button went down in the composer, so a drag selects text.
	dragging_text: bool,
	fallback:   layout.Fixed_Measurer,
	scale:      f32,
	// notify, when set, is called from the supervise thread after a widget message or core state change is pushed to inbox.
	notify:     proc(core: ^Core),
	socket:     string,
	dir:        string,
}

main :: proc() {
	exe_dir, exe_err := os.get_executable_directory(context.allocator)
	if exe_err != nil {
		fmt.eprintfln("shell: cannot find the core helper: %v", exe_err)
		os.exit(1)
	}
	helper, join_err := filepath.join({exe_dir, "core"})
	if join_err != nil {
		fmt.eprintfln("shell: cannot find the core helper: %v", join_err)
		os.exit(1)
	}
	dir, dir_ok := supervisor.socket_dir()
	if !dir_ok {
		fmt.eprintln("shell: cannot create the socket directory")
		os.exit(1)
	}
	socket, socket_err := filepath.join({dir, "core.sock"})
	if socket_err != nil {
		fmt.eprintfln("shell: cannot name the socket: %v", socket_err)
		os.exit(1)
	}

	process := supervisor.Process_Spawner {
		helper = helper,
	}
	core := Core {
		socket = socket,
		dir    = dir,
	}
	supervisor.init(&core.supervisor, supervisor.real_clock(), supervisor.real_spawner(&process), supervisor.real_sockets(), socket)
	link := popover.Link {
		data = &core.supervisor,
		send = proc(data: rawptr, msg: wire.Message) -> bool {
			return supervisor.send((^supervisor.Supervisor)(data), msg).kind == .None
		},
	}

	when TEST_DRIVER {
		set_test_backoff(&core.supervisor)
		if len(os.args) == 2 && os.args[1] == "--test-driver" {
			run_test_driver(&core, link)
		}
	}

	window := popover.Window {
		show = proc(_: rawptr) {platform.show()},
		hide = proc(_: rawptr) {platform.hide()},
		size = proc(_: rawptr) -> (width, height, scale: f64) {
			return platform.window_size()
		},
		request_frame = proc(data: rawptr) {
			paint((^Core)(data))
		},
	}
	window.data = &core
	core.notify = proc(core: ^Core) {
		platform.post(core, proc(data: rawptr) {
			core := (^Core)(data)
			if session.drain(&core.inbox, &core.store, &core.composer, &core.bar) {
				paint(core)
			}
		})
	}
	popover.init(&core.popover, window, link)
	thread.create_and_start_with_poly_data(&core, supervise)
	platform.run({
		data = &core,
		ready = proc(data: rawptr) {
			core := (^Core)(data)
			width, height, scale := platform.window_size()
			core.scale = f32(scale)
			core.text_ready = atlas.text_init(&core.text)
			if !core.text_ready {
				fmt.eprintln("shell: no system font, the popover will paint no text")
			}
			measurer := layout.fixed_measurer(&core.fallback)
			core.fallback = {advance = 7, metrics = {ascent = 10, descent = 3}}
			if core.text_ready {
				measurer = layout.core_text_measurer(&core.text.shaper.styles)
			}
			retained.init(&core.store, measurer, f32(width))
			images.init(&core.pictures, images.imageio_decoder())
			retained.set_images(&core.store, &core.pictures)
			retained.set_sender(&core.store, retained.Sender {
				data = core,
				send = proc(data: rawptr, msg: wire.Input) {
					popover.input(&(^Core)(data).popover, msg)
				},
				focus_changed = proc(data: rawptr, field: bool) {
					// The keyboard is the field's while it has it, so the composer shows no caret then.
					core := (^Core)(data)
					composer.set_focused(&core.composer, core.store.visible && !field)
				},
			})
			start_composer(core, measurer)
			if !metal.init(&core.painter, f32(width), f32(height), f32(scale), &core.text if core.text_ready else nil) {
				fmt.eprintln("shell: no Metal device, the popover will not paint")
				return
			}
			layer := CA.MetalLayer.layer()
			platform.attach_layer((^platform.Object)(layer))
			metal.attach(&core.painter, layer, {
				start = proc(_: rawptr) {platform.start_display_link()},
				stop = proc(_: rawptr) {platform.stop_display_link()},
			})
		},
		tray_clicked = proc(data: rawptr) {
			popover.tray_clicked(&(^Core)(data).popover)
		},
		quit = proc(data: rawptr) {
			quit((^Core)(data))
		},
		visibility_changed = proc(data: rawptr, visible: bool) {
			core := (^Core)(data)
			metal.set_visible(&core.painter, visible)
			composer.set_focused(&core.composer, visible)
			if !visible {
				// The platform drops an input method's composition when the popover closes, so the field does too.
				composer.cancel_marked_text(&core.composer)
			}
			if visible {
				metal.set_appearance(&core.painter, .Dark if platform.dark_appearance() else .Light)
				width, height, _ := platform.window_size()
				retained.set_width(&core.store, f32(width))
				retained.set_height(&core.store, f32(height))
			}
			retained.set_visible(&core.store, visible)
			popover.visibility_changed(&core.popover, visible)
		},
		display_tick = proc(data: rawptr) {
			metal.on_display_link(&(^Core)(data).painter)
		},
		mouse_pressed = proc(data: rawptr, x, y: f32) {
			core := (^Core)(data)
			if composer.press_stop(&core.composer, x, y) {
				return
			}
			in_top := retained.in_top(&core.store, x, y)
			core.dragging_text = in_top && composer.in_field(&core.composer, x, y)
			if in_top {
				// A click above the column is not in a field or a list of a widget, so those end, committing a composition.
				retained.blur_field(&core.store)
				retained.close_menu(&core.store)
			}
			if core.dragging_text {
				composer.click(&core.composer, x, y)
			} else {
				// The input method drops its composition on any click, so the field commits it, or Enter would wait
				// on a composition nothing will finish.
				composer.unmark_text(&core.composer)
				if in_top {
					_ = header.press_bar(&core.header, x, y)
				} else {
					input.down(&core.store, x, y)
					if retained.has_pending(&core.store) {
						core.popover.window.request_frame(core.popover.window.data)
					}
				}
			}
		},
		mouse_dragged = proc(data: rawptr, x, y: f32) {
			core := (^Core)(data)
			if core.dragging_text {
				composer.drag(&core.composer, x, y)
			} else {
				input.move(&core.store, x, y)
				if retained.has_pending(&core.store) {
					core.popover.window.request_frame(core.popover.window.data)
				}
			}
		},
		mouse_released = proc(data: rawptr, x, y: f32) {
			core := (^Core)(data)
			if msg, ok := input.up(&core.store, x, y); ok {
				popover.input(&core.popover, msg)
			}
			core.dragging_text = false
			if retained.has_pending(&core.store) {
				core.popover.window.request_frame(core.popover.window.data)
			}
		},
		scrolled = proc(data: rawptr, x, y, delta: f32) {
			core := (^Core)(data)
			if header.scroll(&core.header, &core.store, x, y, delta) {
				core.popover.window.request_frame(core.popover.window.data)
			}
		},
		text = text_client(&core),
	})
}

// quit asks to end the shell and the core. The status item's Quit and Cmd+Q in the focused popover both come here.
quit :: proc(core: ^Core) {
	if !session.request_quit(&core.inbox, &core.store, &core.composer, &core.bar, &core.popover) {
		return
	}
	stop(core)
	os.exit(0)
}

// stop ends the core for good, with the wire closed first so it leaves on its own, and removes the socket it listened on.
stop :: proc(core: ^Core) {
	supervisor.shutdown(&core.supervisor)
	_ = os.remove(core.socket)
	_ = os.remove(core.dir)
}

// paint draws the next frame of the retained store into the popover, if it is open.
paint :: proc(core: ^Core) {
	hostcounters.frame_requested()
	if core.painter.attached {
		_ = retained.paint(&core.store, metal.painter(&core.painter), core.scale)
	}
}

// supervise runs on its own thread, blocked on the wire, and hands what the core says and the supervisor's state to the
// main thread. When the core is down for good the thread ends and the popover says so: the shell stays, because a
// blank or missing popover would not tell anyone how to recover.
supervise :: proc(core: ^Core) {
	for {
		switch e in supervisor.next(&core.supervisor) {
		case wire.Message:
			if session.is_core_message(e) {
				session.push(&core.inbox, e)
				if core.notify != nil {
					core.notify(core)
				}
				continue
			}
			fmt.eprintfln("shell: ignoring unexpected %v", e)
			wire.destroy(e)
		case supervisor.State:
			report(e)
			#partial switch e.kind {
			case .Connected:
				popover.connected(&core.popover)
			case .Restarting:
				session.push_core_change(&core.inbox, .Restarting, e.reason)
				if core.notify != nil {
					core.notify(core)
				}
			case .Down:
				session.push_core_change(&core.inbox, .Down, e.reason)
				_ = os.remove(core.socket)
				_ = os.remove(core.dir)
				if core.notify != nil {
					core.notify(core)
				}
				return
			}
		}
	}
}

report :: proc(state: supervisor.State) {
	#partial switch state.kind {
	case .Connected:
		fmt.eprintfln("shell: connected to core pid=%d, negotiated protocol %d.%d", state.pid, state.version.major, state.version.minor)
	case .Restarting:
		fmt.eprintfln("shell: core restarting attempt=%d delay=%v reason=%s", state.attempt, state.delay, state.reason)
	case .Down:
		fmt.eprintfln("shell: core down: %s", state.reason)
	}
}

// start_composer puts the composer, and the Keep/Undo bar under it, above the column of widgets. Their changes ask the
// store for a frame, a submit goes to the core through the popover, and so do Keep and Undo.
start_composer :: proc(core: ^Core, measurer: layout.Measurer) {
	changed :: proc(data: rawptr) {
		core := (^Core)(data)
		retained.top_changed(&core.store)
		if popover.is_visible(&core.popover) {
			paint(core)
		}
	}
	composer.init(&core.composer, composer.Host {
		data = core,
		send = proc(data: rawptr, text: string) -> bool {
			return popover.submit(&(^Core)(data).popover, text)
		},
		stop = proc(data: rawptr) -> bool {
			return popover.stop(&(^Core)(data).popover)
		},
		changed = changed,
	})
	composer.set_measurer(&core.composer, measurer)
	changebar.init(&core.bar, changebar.Host {
		data = core,
		send = proc(data: rawptr, action: u8) -> bool {
			p := &(^Core)(data).popover
			return popover.keep(p) if action == wire.ACTION_KEEP else popover.undo(p)
		},
		changed = changed,
	})
	changebar.set_measurer(&core.bar, measurer)
	core.header = header.Header{&core.composer, &core.bar}
	retained.set_top(&core.store, header.top(&core.header))
}

// route is where the window's text goes now: the field of a widget that has the keyboard, else the composer.
route :: proc(core: ^Core) -> textroute.Route {
	return textroute.Route{&core.store, &core.composer}
}

// edited paints what a text operation changed in a field, as the composer does for its own edits. The composer asks
// for its own frames, so this only matters when a field took the operation.
edited :: proc(core: ^Core) {
	if popover.is_visible(&core.popover) && retained.has_pending(&core.store) {
		paint(core)
	}
}

// text_client is the text input of the window as the platform's text input system sees it, which is the focused field
// of a widget or else the composer.
text_client :: proc(core: ^Core) -> platform.Text_Client {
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
		data = core,
		insert = proc(data: rawptr, text: string, replace: Maybe(platform.Text_Range)) {
			core := (^Core)(data)
			textroute.insert(route(core), text, maybe_range(replace))
			edited(core)
		},
		mark = proc(data: rawptr, text: string, selected: platform.Text_Range, replace: Maybe(platform.Text_Range)) {
			core := (^Core)(data)
			textroute.mark(route(core), text, range_of(selected), maybe_range(replace))
			edited(core)
		},
		unmark = proc(data: rawptr) {
			core := (^Core)(data)
			textroute.unmark(route(core))
			edited(core)
		},
		command = proc(data: rawptr, selector: string) -> bool {
			core := (^Core)(data)
			if selector == "cancelOperation:" && textroute.cancel(route(core)) {
				edited(core)
				return true
			}
			command, known := composer.command_for_selector(selector)
			if known {
				textroute.command(route(core), command)
				edited(core)
			}
			return known
		},
		shortcut = proc(data: rawptr, key: string) -> bool {
			core := (^Core)(data)
			r := route(core)
			switch key {
			case "a":
				textroute.command(r, .Select_All)
			case "c":
				if text := textroute.copy(r); text != "" {
					platform.set_pasteboard_text(text)
				}
			case "x":
				text := textroute.cut(r, context.temp_allocator)
				if text != "" {
					platform.set_pasteboard_text(text)
				}
			case "v":
				textroute.paste(r, platform.pasteboard_text(context.temp_allocator))
			case "q":
				quit(core)
			case:
				return false
			}
			edited(core)
			return true
		},
		selected = proc(data: rawptr) -> platform.Text_Range {
			r := textroute.selected(route((^Core)(data)))
			return {r.start, r.end}
		},
		marked = proc(data: rawptr) -> (platform.Text_Range, bool) {
			r, has := textroute.marked(route((^Core)(data)))
			return {r.start, r.end}, has
		},
		clamp = proc(data: rawptr, r: platform.Text_Range) -> platform.Text_Range {
			clamped := textroute.clamp(route((^Core)(data)), range_of(r))
			return {clamped.start, clamped.end}
		},
		substring = proc(data: rawptr, r: platform.Text_Range) -> string {
			return textroute.substring(route((^Core)(data)), range_of(r))
		},
		first_rect = proc(data: rawptr, r: platform.Text_Range) -> (x, y, w, h: f32) {
			rect := textroute.first_rect(route((^Core)(data)), range_of(r))
			return rect.x, rect.y, rect.w, rect.h
		},
		index_at = proc(data: rawptr, x, y: f32) -> int {
			return textroute.index_at(route((^Core)(data)), x, y)
		},
	}
}
