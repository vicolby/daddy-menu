package supervisor_test

import "core:bytes"
import "core:fmt"
import "core:io"
import "base:intrinsics"
import "core:testing"
import "core:thread"
import "core:time"
import "../../shell/supervisor"
import wire "../../shell/wire"

// Fake is a clock, spawner, and socket layer that never waits.
Fake :: struct {
	now:              time.Duration,
	sleeps:           [dynamic]time.Duration,
	spawns:           int,
	spawn_fails:      bool,
	exits_on_start:   bool,
	// exits_on_close is a core that ends once the shell closes the wire, as the real core does.
	exits_on_close:   bool,
	dials:            int,
	dial_fails:       bool,
	shutdown_on_dial: ^supervisor.Supervisor,
	stops:            [dynamic]int,
	timeouts:         [dynamic]time.Duration,
	// Each connection reads its script and then EOF.
	script:           []byte,
	conn:             Conn,
}

Conn :: struct {
	r:                bytes.Reader,
	closed:           int,
	writes:           bytes.Buffer,
	shutdown_on_read: ^supervisor.Supervisor,
}

fake_clock :: proc(f: ^Fake) -> supervisor.Clock {
	return {
		data = f,
		now = proc(data: rawptr) -> time.Duration {
			return (^Fake)(data).now
		},
		sleep = proc(data: rawptr, d: time.Duration) {
			f := (^Fake)(data)
			append(&f.sleeps, d)
			f.now += d
		},
	}
}

fake_spawner :: proc(f: ^Fake) -> supervisor.Spawner {
	return {
		data = f,
		spawn = proc(data: rawptr, socket_path: string) -> (int, bool) {
			f := (^Fake)(data)
			if f.spawn_fails {
				return 0, false
			}
			f.spawns += 1
			return 1000 + f.spawns, true
		},
		exited = proc(data: rawptr, pid: int) -> bool {
			f := (^Fake)(data)
			return f.exits_on_start || (f.exits_on_close && f.conn.closed > 0)
		},
		stop = proc(data: rawptr, pid: int) {
			append(&(^Fake)(data).stops, pid)
		},
	}
}

conn_proc :: proc(data: rawptr, mode: io.Stream_Mode, p: []byte, _: i64, _: io.Seek_From) -> (n: i64, err: io.Error) {
	c := (^Conn)(data)
	#partial switch mode {
	case .Read:
		if c.shutdown_on_read != nil {
			supervisor.shutdown(c.shutdown_on_read)
			c.shutdown_on_read = nil
		}
		got, read_err := bytes.reader_read(&c.r, p)
		return i64(got), read_err
	case .Write:
		got, write_err := bytes.buffer_write(&c.writes, p)
		return i64(got), write_err
	case .Close:
		c.closed += 1
		return 0, nil
	case .Query:
		return io.query_utility({.Read, .Write, .Close, .Query})
	}
	return 0, .Unsupported
}

fake_sockets :: proc(f: ^Fake) -> supervisor.Sockets {
	return {
		data = f,
		dial = proc(data: rawptr, socket_path: string) -> (io.Stream, bool) {
			f := (^Fake)(data)
			f.dials += 1
			if f.shutdown_on_dial != nil {
				supervisor.shutdown(f.shutdown_on_dial)
				f.shutdown_on_dial = nil
			}
			if f.dial_fails {
				return {}, false
			}
			bytes.reader_init(&f.conn.r, f.script)
			return io.Stream{procedure = conn_proc, data = &f.conn}, true
		},
		set_read_timeout = proc(data: rawptr, conn: io.Stream, timeout: time.Duration) {
			append(&(^Fake)(data).timeouts, timeout)
		},
	}
}

setup :: proc(f: ^Fake, s: ^supervisor.Supervisor) {
	supervisor.init(s, fake_clock(f), fake_spawner(f), fake_sockets(f), "/fake/core.sock")
}

destroy :: proc(f: ^Fake) {
	delete(f.sleeps)
	delete(f.stops)
	delete(f.timeouts)
	bytes.buffer_destroy(&f.conn.writes)
	delete(f.script)
}

script :: proc(msgs: ..wire.Message) -> []byte {
	buf: bytes.Buffer
	defer bytes.buffer_destroy(&buf)
	for msg in msgs {
		wire.write(bytes.buffer_to_stream(&buf), msg)
	}
	src := bytes.buffer_to_bytes(&buf)
	out := make([]byte, len(src))
	copy(out, src)
	return out
}

core_hello :: proc(major := wire.PROTOCOL_MAJOR, minor := wire.PROTOCOL_MINOR) -> wire.Message {
	return wire.Hello{protocol_major = major, protocol_minor = minor, role = wire.ROLE_CORE}
}

next_state :: proc(t: ^testing.T, s: ^supervisor.Supervisor, loc := #caller_location) -> supervisor.State {
	state, ok := supervisor.next(s).(supervisor.State)
	testing.expect(t, ok, "expected a state", loc = loc)
	return state
}

@(test)
connects_and_sends_the_shell_hello :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello(minor = wire.PROTOCOL_MINOR))
	s: supervisor.Supervisor
	setup(&f, &s)

	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Connected)
	testing.expect_value(t, state.version, supervisor.Version{wire.PROTOCOL_MAJOR, wire.PROTOCOL_MINOR})
	testing.expect_value(t, state.pid, 1001)

	sent, err := wire.read(bytes.buffer_to_stream(&f.conn.writes))
	testing.expect_value(t, err.kind, wire.Error_Kind.None)
	hello, is_hello := sent.(wire.Hello)
	testing.expect(t, is_hello)
	testing.expect_value(t, hello.role, wire.ROLE_SHELL)
	testing.expect_value(t, hello.protocol_major, wire.PROTOCOL_MAJOR)

	testing.expect_value(t, len(f.timeouts), 2)
	testing.expect_value(t, f.timeouts[0], supervisor.HANDSHAKE_TIMEOUT)
	testing.expect_value(t, f.timeouts[1], time.Duration(0))
}

@(test)
negotiates_the_lower_minor :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello(minor = wire.PROTOCOL_MINOR + 4))
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.version.minor, wire.PROTOCOL_MINOR)
}

@(test)
delivers_messages_from_the_core :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello(), core_hello(minor = 9))
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)
	msg, is_msg := supervisor.next(&s).(wire.Message)
	testing.expect(t, is_msg)
	hello, is_hello := msg.(wire.Hello)
	testing.expect(t, is_hello)
	testing.expect_value(t, hello.protocol_minor, u16(9))
}

@(test)
backoff_doubles_to_the_cap_and_reports_each_restart :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)

	MS :: time.Millisecond
	want := [?]time.Duration{250 * MS, 500 * MS, 1000 * MS, 2000 * MS, 4000 * MS, 8000 * MS, 16000 * MS}
	testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	for delay, i in want {
		state := next_state(t, &s)
		testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
		testing.expect_value(t, state.attempt, i + 1)
		testing.expect_value(t, state.delay, delay)
		testing.expect_value(t, state.reason, "wire to the core closed")
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
		testing.expect_value(t, f.sleeps[i], delay)
		testing.expect_value(t, f.stops[i], 1001 + i)
		testing.expect_value(t, f.spawns, i + 2)
	}
}

@(test)
reaching_the_backoff_cap_is_down_and_never_retried :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)

	// Seven restarts wait 250ms up to 16s; the eighth would wait the 30s cap.
	testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	for _ in 0 ..< 7 {
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Restarting)
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	}
	spawns, sleeps := f.spawns, len(f.sleeps)
	down := next_state(t, &s)
	testing.expect_value(t, down.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, down.attempt, 8)
	testing.expect_value(t, down.reason, "the core stopped 8 times in a row: wire to the core closed")
	testing.expect_value(t, len(f.stops), 8)

	again := next_state(t, &s)
	testing.expect_value(t, again.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, again.reason, down.reason)
	testing.expect_value(t, f.spawns, spawns)
	testing.expect_value(t, len(f.sleeps), sleeps)
	testing.expect_value(t, supervisor.send(&s, core_hello()).kind, wire.Error_Kind.Closed)
}

@(test)
a_core_that_ran_a_while_starts_the_backoff_over :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)

	testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	for _ in 0 ..< 5 {
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Restarting)
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	}
	f.now += supervisor.STABLE_AFTER
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
	testing.expect_value(t, state.attempt, 1)
	testing.expect_value(t, state.delay, supervisor.BACKOFF_INITIAL)
}

@(test)
set_backoff_moves_the_first_delay_and_the_cap :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)
	supervisor.set_backoff(&s, 10 * time.Millisecond, 40 * time.Millisecond)

	testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	for delay in ([?]time.Duration{10, 20}) {
		state := next_state(t, &s)
		testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
		testing.expect_value(t, state.delay, delay * time.Millisecond)
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Connected)
	}
	testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Down)
}

@(test)
a_major_mismatch_is_down_and_never_retried :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello(major = wire.PROTOCOL_MAJOR + 1, minor = 2))
	s: supervisor.Supervisor
	setup(&f, &s)

	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Down)
	want := fmt.tprintf("protocol mismatch: shell speaks 1.0, core speaks %d.2", wire.PROTOCOL_MAJOR + 1)
	testing.expect_value(t, state.reason, want)
	testing.expect_value(t, f.conn.closed, 1)
	testing.expect_value(t, len(f.stops), 1)

	again := next_state(t, &s)
	testing.expect_value(t, again.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, again.reason, want)
	testing.expect_value(t, f.spawns, 1)
	testing.expect_value(t, len(f.sleeps), 0)
}

@(test)
a_wrong_role_is_down :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(wire.Hello{protocol_major = wire.PROTOCOL_MAJOR, role = wire.ROLE_SHELL})
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, state.reason, "shell sent a hello with unexpected role 1")
}

@(test)
a_failed_spawn_backs_off :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.spawn_fails = true
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
	testing.expect_value(t, state.reason, "could not spawn the core")
	testing.expect_value(t, f.dials, 0)
	testing.expect_value(t, len(f.stops), 0)
	state = next_state(t, &s)
	testing.expect_value(t, state.attempt, 2)
	testing.expect_value(t, f.sleeps[0], supervisor.BACKOFF_INITIAL)
}

@(test)
a_core_that_exits_before_listening_restarts :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.dial_fails = true
	f.exits_on_start = true
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
	testing.expect_value(t, state.reason, "core exited before listening")
	testing.expect_value(t, f.dials, 1)
	testing.expect_value(t, len(f.sleeps), 0)
}

@(test)
a_core_that_never_listens_is_stopped :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.dial_fails = true
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.reason, "core did not start listening")
	testing.expect_value(t, f.now, supervisor.CONNECT_TIMEOUT)
	testing.expect_value(t, f.stops[0], 1001)
	for sleep in f.sleeps {
		testing.expect_value(t, sleep, supervisor.CONNECT_RETRY)
	}
}

@(test)
a_silent_handshake_restarts :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = make([]byte, 0)
	s: supervisor.Supervisor
	setup(&f, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
	testing.expect_value(t, state.reason, "core did not finish the handshake")
	testing.expect_value(t, f.conn.closed, 1)
}

@(test)
a_bad_frame_restarts :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	hello := script(core_hello())
	defer delete(hello)
	buf := make([]byte, len(hello) + 6)
	copy(buf, hello)
	// length 2, kind 999.
	copy(buf[len(hello):], []byte{2, 0, 0, 0, 0xe7, 0x03})
	f.script = buf
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)
	testing.expect_value(t, state.reason, "core sent a bad frame")
}

@(test)
send_reports_closed_without_a_wire :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)

	testing.expect_value(t, supervisor.send(&s, core_hello()).kind, wire.Error_Kind.Closed)
	next_state(t, &s)
	testing.expect_value(t, supervisor.send(&s, core_hello()).kind, wire.Error_Kind.None)
	next_state(t, &s)
	testing.expect_value(t, supervisor.send(&s, core_hello()).kind, wire.Error_Kind.Closed)
}

@(test)
shutdown_closes_the_wire_and_waits_for_the_core_to_leave :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	f.exits_on_close = true
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)

	supervisor.shutdown(&s)
	testing.expect_value(t, f.conn.closed, 1)
	// A core that left on its own needs no kill.
	testing.expect_value(t, len(f.stops), 0)
	testing.expect_value(t, supervisor.send(&s, core_hello()).kind, wire.Error_Kind.Closed)
}

@(test)
shutdown_stops_a_core_that_does_not_leave :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)

	supervisor.shutdown(&s)
	testing.expect_value(t, f.conn.closed, 1)
	testing.expect_value(t, len(f.stops), 1)
	testing.expect_value(t, f.stops[0], 1001)
	testing.expect(t, f.now >= supervisor.SHUTDOWN_GRACE, "the core was given its grace period first")
}

@(test)
a_delayed_poll_does_not_extend_the_shutdown_grace :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	clock := fake_clock(&f)
	clock.sleep = proc(data: rawptr, d: time.Duration) {
		f := (^Fake)(data)
		append(&f.sleeps, d)
		// Model a background app whose wakeup is delayed by the OS.
		f.now += time.Second
	}
	s: supervisor.Supervisor
	supervisor.init(&s, clock, fake_spawner(&f), fake_sockets(&f), "/fake/core.sock")
	next_state(t, &s)
	supervisor.shutdown(&s)
	testing.expect_value(t, f.now, 2 * time.Second)
	testing.expect_value(t, len(f.stops), 1)
}

@(test)
a_shut_down_supervisor_never_spawns_again :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)
	supervisor.shutdown(&s)

	// The thread blocked on the wire sees it close, and must not restart the core.
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, f.spawns, 1)
}

@(test)
shutdown_during_a_restart_wait_prevents_the_respawn :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	f.script = script(core_hello())
	s: supervisor.Supervisor
	setup(&f, &s)
	next_state(t, &s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Restarting)

	supervisor.shutdown(&s)
	state = next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, f.spawns, 1)
}

@(test)
shutdown_before_the_first_start_spawns_nothing :: proc(t: ^testing.T) {
	f: Fake
	defer destroy(&f)
	s: supervisor.Supervisor
	setup(&f, &s)
	supervisor.shutdown(&s)
	state := next_state(t, &s)
	testing.expect_value(t, state.kind, supervisor.State_Kind.Down)
	testing.expect_value(t, f.spawns, 0)
}

Concurrent_Start :: struct {
	s:          supervisor.Supervisor,
	hold_spawn: bool,
	entered:    bool,
	busy:       bool,
	overlapped: bool,
	running:    bool,
	result:     supervisor.State,
}

@(test)
shutdown_during_dial_or_handshake_never_publishes_a_connection :: proc(t: ^testing.T) {
	for during_dial in ([2]bool{true, false}) {
		f := Fake{exits_on_close = true}
		defer destroy(&f)
		f.script = script(core_hello())
		s: supervisor.Supervisor
		setup(&f, &s)
		if during_dial {
			f.shutdown_on_dial = &s
		} else {
			f.conn.shutdown_on_read = &s
		}
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Down)
		testing.expect_value(t, f.conn.closed, 1)
		testing.expect_value(t, next_state(t, &s).kind, supervisor.State_Kind.Down)
		testing.expect_value(t, f.spawns, 1)
	}
}

enter_lifecycle :: proc(f: ^Concurrent_Start, hold: bool) {
	if intrinsics.atomic_exchange(&f.busy, true) {
		intrinsics.atomic_store(&f.overlapped, true)
	}
	if hold && !intrinsics.atomic_exchange(&f.entered, true) {
		time.sleep(50 * time.Millisecond)
	}
}

@(test)
shutdown_serializes_startup_process_operations :: proc(t: ^testing.T) {
	for hold_spawn in ([2]bool{true, false}) {
		f := Concurrent_Start{hold_spawn = hold_spawn}
		clock := supervisor.real_clock()
		clock.sleep = proc(_: rawptr, _: time.Duration) {}
		supervisor.init(&f.s, clock, {
			data = &f,
			spawn = proc(data: rawptr, _: string) -> (int, bool) {
				f := (^Concurrent_Start)(data)
				enter_lifecycle(f, f.hold_spawn)
				defer intrinsics.atomic_store(&f.busy, false)
				intrinsics.atomic_store(&f.running, true)
				return 1001, true
			},
			exited = proc(data: rawptr, _: int) -> bool {
				f := (^Concurrent_Start)(data)
				enter_lifecycle(f, !f.hold_spawn)
				defer intrinsics.atomic_store(&f.busy, false)
				return !intrinsics.atomic_load(&f.running)
			},
			stop = proc(data: rawptr, _: int) {
				f := (^Concurrent_Start)(data)
				enter_lifecycle(f, false)
				defer intrinsics.atomic_store(&f.busy, false)
				intrinsics.atomic_store(&f.running, false)
			},
		}, {
			dial = proc(_: rawptr, _: string) -> (io.Stream, bool) {return {}, false},
		}, "/fake/core.sock")
		worker := thread.create_and_start_with_poly_data(&f, proc(f: ^Concurrent_Start) {
			f.result = supervisor.next(&f.s).(supervisor.State)
		})
		started := time.tick_now()
		for !intrinsics.atomic_load(&f.entered) && time.tick_since(started) < time.Second {
			time.sleep(time.Millisecond)
		}
		testing.expect(t, intrinsics.atomic_load(&f.entered))
		supervisor.shutdown(&f.s)
		testing.expect(t, !intrinsics.atomic_load(&f.busy), "shutdown returned during a lifecycle operation")
		thread.join(worker)
		thread.destroy(worker)
		testing.expect(t, !intrinsics.atomic_load(&f.overlapped), "process lifecycle operations overlapped")
		testing.expect(t, !intrinsics.atomic_load(&f.running), "shutdown left a core running")
		testing.expect_value(t, f.result.kind, supervisor.State_Kind.Down)
		testing.expect_value(t, next_state(t, &f.s).kind, supervisor.State_Kind.Down)
	}
}
