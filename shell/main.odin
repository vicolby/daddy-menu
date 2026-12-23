// The shell: a menu bar app that keeps a core running and tells it when the popover opens and closes.
package main

import "base:runtime"
import "core:fmt"
import "core:os"
import "core:path/filepath"
import "core:thread"
import CA "vendor:darwin/QuartzCore"
import "app"
import "atlas"
import "hostcounters"
import "layout"
import "metal"
import "platform"
import "popover"
import "retained"
import "session"
import "supervisor"
import wire "wire"

// Shell is the shell process: the popover and what it shows, the supervisor that keeps a core running, and the Metal
// painter and text engine the popover is drawn with.
Shell :: struct {
	app:        app.App,
	supervisor: supervisor.Supervisor,
	// text outlives every painter: the atlas it holds is what lets the popover reopen without rasterizing a glyph.
	text:       atlas.Text,
	text_ready: bool,
	painter:    metal.Painter,
	fallback:   layout.Fixed_Measurer,
	scale:      f32,
	// notify, when set, is called from the supervise thread after a widget message or core state change is pushed to the
	// inbox.
	notify:     proc(shell: ^Shell),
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
	shell := Shell {
		socket = socket,
		dir    = dir,
	}
	supervisor.init(&shell.supervisor, supervisor.real_clock(), supervisor.real_spawner(&process), supervisor.real_sockets(), socket)
	link := popover.Link {
		data = &shell.supervisor,
		send = proc(data: rawptr, msg: wire.Message) -> bool {
			return supervisor.send((^supervisor.Supervisor)(data), msg).kind == .None
		},
	}

	when TEST_DRIVER {
		set_test_backoff(&shell.supervisor)
		if len(os.args) == 2 && os.args[1] == "--test-driver" {
			run_test_driver(&shell, link)
		}
	}

	window := popover.Window {
		data = &shell,
		show = proc(_: rawptr) {platform.show()},
		hide = proc(_: rawptr) {platform.hide()},
		size = proc(_: rawptr) -> (width, height, scale: f64) {
			return platform.window_size()
		},
		request_frame = proc(data: rawptr) {
			paint((^Shell)(data))
		},
	}
	shell.notify = proc(shell: ^Shell) {
		platform.post(shell, proc(data: rawptr) {
			shell := (^Shell)(data)
			if app.drain(&shell.app) {
				paint(shell)
			}
		})
	}
	app.init(&shell.app, window, link, app.Host {
		data = &shell,
		quit = proc(data: rawptr) {
			quit((^Shell)(data))
		},
		pasteboard_text = proc(_: rawptr, allocator: runtime.Allocator) -> string {
			return platform.pasteboard_text(allocator)
		},
		set_pasteboard_text = proc(_: rawptr, text: string) {
			platform.set_pasteboard_text(text)
		},
	})
	thread.create_and_start_with_poly_data(&shell, supervise)
	platform.run({
		data = &shell,
		ready = proc(data: rawptr) {
			shell := (^Shell)(data)
			width, height, scale := platform.window_size()
			shell.scale = f32(scale)
			shell.text_ready = atlas.text_init(&shell.text)
			if !shell.text_ready {
				fmt.eprintln("shell: no system font, the popover will paint no text")
			}
			measurer := layout.fixed_measurer(&shell.fallback)
			shell.fallback = {advance = 7, metrics = {ascent = 10, descent = 3}}
			if shell.text_ready {
				measurer = layout.core_text_measurer(&shell.text.shaper.styles)
			}
			app.start(&shell.app, measurer, f32(width))
			if !metal.init(&shell.painter, f32(width), f32(height), f32(scale), &shell.text if shell.text_ready else nil) {
				fmt.eprintln("shell: no Metal device, the popover will not paint")
				return
			}
			layer := CA.MetalLayer.layer()
			platform.attach_layer((^platform.Object)(layer))
			metal.attach(&shell.painter, layer, {
				start = proc(_: rawptr) {platform.start_display_link()},
				stop = proc(_: rawptr) {platform.stop_display_link()},
			})
		},
		tray_clicked = proc(data: rawptr) {
			popover.tray_clicked(&(^Shell)(data).app.popover)
		},
		quit = proc(data: rawptr) {
			quit((^Shell)(data))
		},
		visibility_changed = proc(data: rawptr, visible: bool) {
			shell := (^Shell)(data)
			metal.set_visible(&shell.painter, visible)
			width, height: f64
			if visible {
				metal.set_appearance(&shell.painter, .Dark if platform.dark_appearance() else .Light)
				width, height, _ = platform.window_size()
			}
			app.visibility_changed(&shell.app, visible, width, height)
		},
		display_tick = proc(data: rawptr) {
			metal.on_display_link(&(^Shell)(data).painter)
		},
		mouse_pressed = proc(data: rawptr, x, y: f32) {
			app.mouse_pressed(&(^Shell)(data).app, x, y)
		},
		mouse_dragged = proc(data: rawptr, x, y: f32) {
			app.mouse_dragged(&(^Shell)(data).app, x, y)
		},
		mouse_released = proc(data: rawptr, x, y: f32) {
			app.mouse_released(&(^Shell)(data).app, x, y)
		},
		scrolled = proc(data: rawptr, x, y, delta: f32) {
			_ = app.scrolled(&(^Shell)(data).app, x, y, delta)
		},
		text = app.text_client(&shell.app),
	})
}

// quit asks to end the shell and the core. The status item's Quit and Cmd+Q in the focused popover both come here.
quit :: proc(shell: ^Shell) {
	if !app.request_quit(&shell.app) {
		fmt.eprintln("shell: quit refused while a turn or a change is unresolved")
		return
	}
	stop(shell)
	os.exit(0)
}

// stop ends the core for good, with the wire closed first so it leaves on its own, and removes the socket it listened on.
stop :: proc(shell: ^Shell) {
	supervisor.shutdown(&shell.supervisor)
	_ = os.remove(shell.socket)
	_ = os.remove(shell.dir)
}

// paint draws the next frame of the retained store into the popover, if it is open.
paint :: proc(shell: ^Shell) {
	hostcounters.frame_requested()
	if shell.painter.attached {
		_ = retained.paint(&shell.app.store, metal.painter(&shell.painter), shell.scale)
	}
}

// supervise runs on its own thread, blocked on the wire, and hands what the core says and the supervisor's state to the
// main thread. When the core is down for good the thread ends and the popover says so: the shell stays, because a
// blank or missing popover would not tell anyone how to recover.
supervise :: proc(shell: ^Shell) {
	for {
		switch e in supervisor.next(&shell.supervisor) {
		case wire.Message:
			if session.is_core_message(e) {
				session.push(&shell.app.inbox, e)
				if shell.notify != nil {
					shell.notify(shell)
				}
				continue
			}
			fmt.eprintfln("shell: ignoring unexpected %v", e)
			wire.destroy(e)
		case supervisor.State:
			report(e)
			#partial switch e.kind {
			case .Connected:
				popover.connected(&shell.app.popover)
			case .Restarting:
				session.push_core_change(&shell.app.inbox, .Restarting, e.reason)
				if shell.notify != nil {
					shell.notify(shell)
				}
			case .Down:
				session.push_core_change(&shell.app.inbox, .Down, e.reason)
				_ = os.remove(shell.socket)
				_ = os.remove(shell.dir)
				if shell.notify != nil {
					shell.notify(shell)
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
