// The shell: a menu bar app that keeps a core running and tells it when the popover opens and closes.
package main

import "core:fmt"
import "core:os"
import "core:path/filepath"
import "core:thread"
import CA "vendor:darwin/QuartzCore"
import "atlas"
import "metal"
import "platform"
import "popover"
import "supervisor"
import wire "wire"

Core :: struct {
	supervisor: supervisor.Supervisor,
	popover:    popover.Popover,
	// text outlives every painter: the atlas it holds is what lets the popover reopen without rasterizing a glyph.
	text:       atlas.Text,
	text_ready: bool,
	painter:    metal.Painter,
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
		send = proc(data: rawptr, msg: wire.Message) {
			_ = supervisor.send((^supervisor.Supervisor)(data), msg)
		},
	}

	when TEST_DRIVER {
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
		request_frame = proc(_: rawptr) {platform.request_frame()},
	}
	popover.init(&core.popover, window, link)
	thread.create_and_start_with_poly_data(&core, supervise)
	platform.run({
		data = &core,
		ready = proc(data: rawptr) {
			core := (^Core)(data)
			width, height, scale := platform.window_size()
			core.text_ready = atlas.text_init(&core.text)
			if !core.text_ready {
				fmt.eprintln("shell: no system font, the popover will paint no text")
			}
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
			popover.visibility_changed(&core.popover, visible)
		},
		display_tick = proc(data: rawptr) {
			metal.on_display_link(&(^Core)(data).painter)
		},
	})
}

// supervise runs on its own thread, blocked on the wire, and ends the process when the core is down for good.
supervise :: proc(core: ^Core) {
	for {
		switch e in supervisor.next(&core.supervisor) {
		case wire.Message:
			fmt.eprintfln("shell: ignoring unexpected %v", e)
			wire.destroy(e)
		case supervisor.State:
			report(e)
			#partial switch e.kind {
			case .Connected:
				popover.connected(&core.popover)
			case .Down:
				_ = os.remove(core.socket)
				_ = os.remove(core.dir)
				os.exit(1)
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
