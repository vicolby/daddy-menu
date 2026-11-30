package supervisor

import "core:c"
import "core:io"
import "core:os"
import "core:strings"
import "core:sys/posix"
import "core:time"

// real_clock is the monotonic clock.
real_clock :: proc() -> Clock {
	return Clock {
		now = proc(_: rawptr) -> time.Duration {
			return time.tick_diff(time.Tick{}, time.tick_now())
		},
		sleep = proc(_: rawptr, d: time.Duration) {
			time.sleep(d)
		},
	}
}

// Process_Spawner holds the one core process a Spawner runs.
Process_Spawner :: struct {
	helper:   string,
	process:  os.Process,
	running:  bool,
	lifetime: ^os.File,
}

// real_spawner runs helper, which inherits this process's stderr so both processes log to one place.
real_spawner :: proc(p: ^Process_Spawner) -> Spawner {
	return Spawner {
		data = p,
		spawn = proc(data: rawptr, socket_path: string) -> (pid: int, ok: bool) {
			p := (^Process_Spawner)(data)
			// A core that was killed leaves its socket behind.
			_ = os.remove(socket_path)
			read, write, pipe_err := os.pipe()
			if pipe_err != nil {
				return 0, false
			}
			defer os.close(read)
			process, err := os.process_start({
				command = {p.helper, "--socket", socket_path, "--shell-lifetime-stdin"},
				stdin   = read,
				stdout  = os.stdout,
				stderr  = os.stderr,
			})
			if err != nil {
				os.close(write)
				return 0, false
			}
			p.process = process
			p.running = true
			p.lifetime = write
			return process.pid, true
		},
		exited = proc(data: rawptr, _: int) -> bool {
			p := (^Process_Spawner)(data)
			if !p.running {
				return true
			}
			return reap(p, {.NOHANG})
		},
		stop = proc(data: rawptr, _: int) {
			p := (^Process_Spawner)(data)
			if !p.running {
				return
			}
			_ = os.process_kill(p.process)
			_ = reap(p, {})
		},
	}
}

// waitpid without UNTRACED reports termination only. A stopped core is still alive and must reach shutdown's kill.
// The pinned os.process_wait uses waitid, which can trap on a stopped child on macOS.
@(private)
reap :: proc(p: ^Process_Spawner, flags: posix.Wait_Flags) -> bool {
	status: c.int
	for {
		pid := posix.waitpid(posix.pid_t(p.process.pid), &status, flags)
		if pid == 0 {
			return false
		}
		if pid == -1 {
			if posix.errno() == .EINTR {
				continue
			}
			if posix.errno() != .ECHILD {
				return false
			}
		}
		p.running = false
		os.close(p.lifetime)
		p.lifetime = nil
		return true
	}
}

@(private = "file")
SO_NOSIGPIPE :: posix.Sock_Option(0x1022)

// real_sockets dials Unix domain sockets.
real_sockets :: proc() -> Sockets {
	return Sockets{dial = dial_unix, set_read_timeout = set_read_timeout}
}

@(private = "file")
dial_unix :: proc(_: rawptr, socket_path: string) -> (conn: io.Stream, ok: bool) {
	addr: posix.sockaddr_un
	if len(socket_path) >= len(addr.sun_path) {
		return
	}
	addr.sun_family = .UNIX
	copy(addr.sun_path[:], socket_path)
	addr.sun_len = size_of(addr)

	fd := posix.socket(.UNIX, .STREAM)
	if fd == -1 {
		return
	}
	// A child must not inherit the wire, or the far end would not see this process die.
	posix.fcntl(fd, .SETFD, posix.FD_CLOEXEC)
	// A write to a dead core is an error here, not a signal.
	enabled: c.int = 1
	posix.setsockopt(fd, posix.SOL_SOCKET, SO_NOSIGPIPE, &enabled, size_of(enabled))
	if posix.connect(fd, (^posix.sockaddr)(&addr), size_of(addr)) != .OK {
		posix.close(fd)
		return
	}
	return io.Stream{procedure = fd_stream, data = rawptr(uintptr(fd))}, true
}

@(private = "file")
set_read_timeout :: proc(_: rawptr, conn: io.Stream, timeout: time.Duration) {
	fd := posix.FD(uintptr(conn.data))
	tv := posix.timeval {
		tv_sec  = posix.time_t(timeout / time.Second),
		tv_usec = posix.suseconds_t((timeout % time.Second) / time.Microsecond),
	}
	posix.setsockopt(fd, posix.SOL_SOCKET, .RCVTIMEO, &tv, size_of(tv))
}

@(private = "file")
fd_stream :: proc(
	stream_data: rawptr,
	mode: io.Stream_Mode,
	p: []byte,
	_: i64,
	_: io.Seek_From,
) -> (
	n: i64,
	err: io.Error,
) {
	fd := posix.FD(uintptr(stream_data))
	#partial switch mode {
	case .Read:
		for {
			got := posix.recv(fd, raw_data(p), len(p), {})
			if got == -1 && posix.errno() == .EINTR {
				continue
			}
			if got <= 0 {
				return 0, .EOF if got == 0 else .Unknown
			}
			return i64(got), nil
		}
	case .Write:
		for {
			sent := posix.send(fd, raw_data(p), len(p), {})
			if sent == -1 && posix.errno() == .EINTR {
				continue
			}
			if sent < 0 {
				return 0, .Unknown
			}
			return i64(sent), nil
		}
	case .Close:
		posix.close(fd)
		return 0, nil
	case .Query:
		return io.query_utility({.Read, .Write, .Close, .Query})
	}
	return 0, .Unsupported
}

// socket_dir makes the private directory that holds the socket.
// The directory is what keeps other users away from the core.
socket_dir :: proc(allocator := context.allocator) -> (dir: string, ok: bool) {
	base := os.get_env("TMPDIR", context.temp_allocator)
	if base == "" {
		base = "/tmp"
	}
	template, err := strings.concatenate({strings.trim_right(base, "/"), "/dm-XXXXXX\x00"}, allocator)
	if err != nil {
		return
	}
	if posix.mkdtemp(raw_data(template)) == nil {
		delete(template, allocator)
		return
	}
	return template[:len(template) - 1], true
}
