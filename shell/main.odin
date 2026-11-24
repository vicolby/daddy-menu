// The shell: a menu bar app that keeps a core running and tells it when the popover opens and closes.
package main

import "core:fmt"
import "core:os"
import "core:path/filepath"
import "core:thread"
import CA "vendor:darwin/QuartzCore"
import "atlas"
import "input"
import "layout"
import "metal"
import "platform"
import "popover"
import "retained"
import "session"
import "supervisor"
import wire "wire"

Core :: struct {
	supervisor: supervisor.Supervisor,
	popover:    popover.Popover,
	// text outlives every painter: the atlas it holds is what lets the popover reopen without rasterizing a glyph.
	text:       atlas.Text,
	text_ready: bool,
	painter:    metal.Painter,
	// store holds every widget's tree. Only the main thread touches it; the supervise thread hands messages over in inbox.
	store:      retained.Store,
	inbox:      session.Inbox,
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
			if session.drain(&core.inbox, &core.store) {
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
		visibility_changed = proc(data: rawptr, visible: bool) {
			core := (^Core)(data)
			metal.set_visible(&core.painter, visible)
			if visible {
				metal.set_appearance(&core.painter, .Dark if platform.dark_appearance() else .Light)
				width, _, _ := platform.window_size()
				retained.set_width(&core.store, f32(width))
			}
			retained.set_visible(&core.store, visible)
			popover.visibility_changed(&core.popover, visible)
		},
		display_tick = proc(data: rawptr) {
			metal.on_display_link(&(^Core)(data).painter)
		},
		mouse_pressed = proc(data: rawptr, x, y: f32) {
			core := (^Core)(data)
			if msg, ok := input.click(&core.store, x, y); ok {
				popover.input(&core.popover, msg)
			}
		},
	})
}

// paint draws the next frame of the retained store into the popover, if it is open.
paint :: proc(core: ^Core) {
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
			if session.is_widget_message(e) {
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
