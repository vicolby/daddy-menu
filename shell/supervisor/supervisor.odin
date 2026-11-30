// Package supervisor keeps one core running behind one wire.
// The rest of the shell sees a connected wire or a typed down or restarting state, and never a process, a socket path, a backoff timer, or a handshake.
package supervisor

import "core:fmt"
import "core:io"
import "core:sync"
import "core:time"
import "../hostcounters"
import wire "../wire"

BACKOFF_INITIAL :: 250 * time.Millisecond
BACKOFF_CAP :: 30 * time.Second
// STABLE_AFTER is how long a core must stay connected for its next crash to count as a first one.
STABLE_AFTER :: 60 * time.Second
CONNECT_TIMEOUT :: 5 * time.Second
CONNECT_RETRY :: 5 * time.Millisecond
HANDSHAKE_TIMEOUT :: 5 * time.Second
// SHUTDOWN_GRACE is how long shutdown lets the core leave after the wire closes before it stops it.
SHUTDOWN_GRACE :: 2 * time.Second
SHUTDOWN_POLL :: 20 * time.Millisecond

// Clock is time as a dependency.
Clock :: struct {
	data:  rawptr,
	now:   proc(data: rawptr) -> time.Duration,
	sleep: proc(data: rawptr, d: time.Duration),
}

// Spawner is process spawning as a dependency.
// exited reports without blocking and reaps the process when it has.
// stop ends and reaps the process, and does nothing to one already reaped.
Spawner :: struct {
	data:   rawptr,
	spawn:  proc(data: rawptr, socket_path: string) -> (pid: int, ok: bool),
	exited: proc(data: rawptr, pid: int) -> bool,
	stop:   proc(data: rawptr, pid: int),
}

// Sockets is the wire's transport as a dependency.
// A read that passes a set timeout fails. A timeout of zero clears it.
Sockets :: struct {
	data:             rawptr,
	dial:             proc(data: rawptr, socket_path: string) -> (conn: io.Stream, ok: bool),
	set_read_timeout: proc(data: rawptr, conn: io.Stream, timeout: time.Duration),
}

Version :: struct {
	major: u16,
	minor: u16,
}

State_Kind :: enum {
	Starting,
	Connected,
	Restarting,
	Down,
}

// State is what the supervisor can truthfully say about the core.
// Connected carries version and pid.
// Restarting carries attempt, delay, and reason.
// Down is terminal and carries reason. It is reported when a restart would wait the backoff cap, and when the core is refused.
// reason is valid until the next call to next.
State :: struct {
	kind:    State_Kind,
	version: Version,
	pid:     int,
	attempt: int,
	delay:   time.Duration,
	reason:  string,
}

// Event is a message from the core or a change of state.
Event :: union {
	wire.Message,
	State,
}

// Supervisor is driven by one thread calling next.
// send may be called from any other thread: lock orders it against the wire opening and closing.
Supervisor :: struct {
	lock:            sync.Mutex,
	clock:           Clock,
	spawner:         Spawner,
	sockets:         Sockets,
	socket_path:     string,
	state:           State,
	conn:            io.Stream,
	pid:             int,
	// connected_at is when the wire last opened, so a crash after a long run starts the backoff over.
	connected_at:    time.Duration,
	backoff_initial: time.Duration,
	backoff_cap:     time.Duration,
	// stopped is set by shutdown, after which no core is spawned or restarted.
	stopped:         bool,
	reason_buf:      [256]byte,
}

init :: proc(s: ^Supervisor, clock: Clock, spawner: Spawner, sockets: Sockets, socket_path: string) {
	s^ = Supervisor {
		clock           = clock,
		spawner         = spawner,
		sockets         = sockets,
		socket_path     = socket_path,
		backoff_initial = BACKOFF_INITIAL,
		backoff_cap     = BACKOFF_CAP,
	}
}

// set_backoff replaces the first delay and the cap, for a development build that must reach the cap quickly.
// Call it before the first next.
set_backoff :: proc(s: ^Supervisor, initial, cap: time.Duration) {
	s.backoff_initial = initial
	s.backoff_cap = cap
}

// shutdown ends the core for good, for a shell that is quitting. It closes the wire, which the core takes as the shell
// leaving, waits up to SHUTDOWN_GRACE for it to go, then stops it if it has not. It is safe to call from any thread, and
// after it next only reports Down: nothing is spawned or restarted again.
shutdown :: proc(s: ^Supervisor) {
	sync.guard(&s.lock)
	s.stopped = true
	if s.conn.procedure != nil {
		io.close(s.conn)
		s.conn = {}
	}
	if s.pid != 0 {
		waited: time.Duration
		for !s.spawner.exited(s.spawner.data, s.pid) && waited < SHUTDOWN_GRACE {
			s.clock.sleep(s.clock.data, SHUTDOWN_POLL)
			waited += SHUTDOWN_POLL
		}
		if waited >= SHUTDOWN_GRACE {
			s.spawner.stop(s.spawner.data, s.pid)
		}
		s.pid = 0
	}
	s.state = State {
		kind   = .Down,
		reason = "the shell is quitting",
	}
}

// next blocks until the next message or change of state and returns it.
// It starts the core on the first call, waits out each backoff, and restarts the core when the wire drops.
// Once it returns a Down state it keeps returning that state and does nothing else.
next :: proc(s: ^Supervisor) -> Event {
	if stopped(s) {
		return State{kind = .Down, reason = "the shell is quitting"}
	}
	switch s.state.kind {
	case .Starting:
		return start(s)
	case .Restarting:
		s.clock.sleep(s.clock.data, s.state.delay)
		if stopped(s) {
			return State{kind = .Down, reason = "the shell is quitting"}
		}
		return start(s)
	case .Connected:
		msg, err := wire.read(s.conn)
		if err.kind == .None {
			hostcounters.wire_received()
			return msg
		}
		return restart(s, "wire to the core closed" if err.kind == .Closed else "core sent a bad frame")
	case .Down:
	}
	return s.state
}

// send writes one typed message to the core. It is safe to call from any thread.
// With no connected wire it reports .Closed.
send :: proc(s: ^Supervisor, msg: wire.Message) -> wire.Error {
	sync.guard(&s.lock)
	if s.state.kind != .Connected {
		return wire.Error{kind = .Closed}
	}
	err := wire.write(s.conn, msg)
	if err.kind == .None {
		hostcounters.wire_sent()
	}
	return err
}

@(private)
Dial_Outcome :: enum {
	Connected,
	Exited,
	Timed_Out,
}

@(private)
stopped :: proc(s: ^Supervisor) -> bool {
	sync.guard(&s.lock)
	return s.stopped
}

// adopt records pid as the running core, or stops it and reports false when a shutdown has begun.
@(private)
adopt :: proc(s: ^Supervisor, pid: int) -> bool {
	sync.guard(&s.lock)
	if s.stopped {
		s.spawner.stop(s.spawner.data, pid)
		return false
	}
	s.pid = pid
	return true
}

@(private)
start :: proc(s: ^Supervisor) -> State {
	pid, spawned := s.spawner.spawn(s.spawner.data, s.socket_path)
	if !spawned {
		return restart(s, "could not spawn the core")
	}
	// A shutdown that came while the core was spawning must not leave it running.
	if !adopt(s, pid) {
		return State{kind = .Down, reason = "the shell is quitting"}
	}

	switch dial(s) {
	case .Connected:
	case .Exited:
		return restart(s, "core exited before listening")
	case .Timed_Out:
		return restart(s, "core did not start listening")
	}

	s.sockets.set_read_timeout(s.sockets.data, s.conn, HANDSHAKE_TIMEOUT)
	local := wire.Hello {
		protocol_major = wire.PROTOCOL_MAJOR,
		protocol_minor = wire.PROTOCOL_MINOR,
		role           = wire.ROLE_SHELL,
	}
	if err := wire.write(s.conn, local); err.kind != .None {
		return restart(s, "core closed the wire during the handshake")
	}
	msg, err := wire.read(s.conn)
	if err.kind != .None {
		return restart(s, "core did not finish the handshake")
	}
	peer, is_hello := msg.(wire.Hello)
	if !is_hello {
		return restart(s, "core sent a frame other than hello")
	}
	version, refusal := negotiate(local, peer, s.reason_buf[:])
	if refusal != "" {
		sync.guard(&s.lock)
		release(s)
		s.state = State {
			kind   = .Down,
			reason = refusal,
		}
		return s.state
	}
	s.sockets.set_read_timeout(s.sockets.data, s.conn, 0)

	sync.guard(&s.lock)
	s.state = State {
		kind    = .Connected,
		version = version,
		pid     = s.pid,
		attempt = s.state.attempt,
	}
	s.connected_at = s.clock.now(s.clock.data)
	return s.state
}

// dial waits for the spawned core to listen. The retry is only ever running during a start.
@(private)
dial :: proc(s: ^Supervisor) -> Dial_Outcome {
	deadline := s.clock.now(s.clock.data) + CONNECT_TIMEOUT
	for {
		conn, ok := s.sockets.dial(s.sockets.data, s.socket_path)
		if ok {
			s.conn = conn
			return .Connected
		}
		if s.spawner.exited(s.spawner.data, s.pid) {
			return .Exited
		}
		if s.clock.now(s.clock.data) >= deadline {
			return .Timed_Out
		}
		s.clock.sleep(s.clock.data, CONNECT_RETRY)
	}
}

// negotiate is the shell's side of the handshake, matching wire.Negotiate in the core.
@(private)
negotiate :: proc(local, peer: wire.Hello, buf: []byte) -> (version: Version, refusal: string) {
	if peer.role != wire.ROLE_CORE {
		refusal = fmt.bprintf(buf, "shell sent a hello with unexpected role %d", peer.role)
		return
	}
	if local.protocol_major != peer.protocol_major {
		refusal = fmt.bprintf(
			buf,
			"protocol mismatch: shell speaks %d.%d, core speaks %d.%d",
			local.protocol_major,
			local.protocol_minor,
			peer.protocol_major,
			peer.protocol_minor,
		)
		return
	}
	version = Version {
		major = local.protocol_major,
		minor = min(local.protocol_minor, peer.protocol_minor),
	}
	return
}

// restart ends whatever is left of the current core and schedules the next one.
// A restart that would wait the backoff cap is Down instead: the core has failed too many times in a row to be worth
// another try, and the state says so.
@(private)
restart :: proc(s: ^Supervisor, reason: string) -> State {
	sync.guard(&s.lock)
	if s.stopped {
		release(s)
		return State{kind = .Down, reason = "the shell is quitting"}
	}
	was_stable := s.state.kind == .Connected && s.clock.now(s.clock.data) - s.connected_at >= STABLE_AFTER
	release(s)
	attempt := 1 if was_stable else s.state.attempt + 1
	delay := backoff(attempt, s.backoff_initial, s.backoff_cap)
	if delay >= s.backoff_cap {
		s.state = State {
			kind    = .Down,
			attempt = attempt,
			reason  = fmt.bprintf(s.reason_buf[:], "the core stopped %d times in a row: %s", attempt, reason),
		}
		return s.state
	}
	s.state = State {
		kind    = .Restarting,
		attempt = attempt,
		delay   = delay,
		reason  = reason,
	}
	return s.state
}

// release must hold lock, so that send never writes to a closed wire.
@(private)
release :: proc(s: ^Supervisor) {
	if s.conn.procedure != nil {
		io.close(s.conn)
		s.conn = {}
	}
	if s.pid != 0 {
		s.spawner.stop(s.spawner.data, s.pid)
		s.pid = 0
	}
}

@(private)
backoff :: proc(attempt: int, initial, cap: time.Duration) -> time.Duration {
	delay := initial
	for _ in 1 ..< attempt {
		delay *= 2
		if delay >= cap {
			return cap
		}
	}
	return min(delay, cap)
}
