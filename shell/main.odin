// The shell, headless so far: it keeps a core running and reports what happens to it.
package main

import "core:fmt"
import "core:os"
import "core:path/filepath"
import "supervisor"
import wire "wire"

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
	s: supervisor.Supervisor
	supervisor.init(&s, supervisor.real_clock(), supervisor.real_spawner(&process), supervisor.real_sockets(), socket)

	for {
		switch e in supervisor.next(&s) {
		case wire.Message:
			fmt.eprintfln("shell: ignoring unexpected %v", e)
		case supervisor.State:
			report(e)
			if e.kind == .Down {
				_ = os.remove(socket)
				_ = os.remove(dir)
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
