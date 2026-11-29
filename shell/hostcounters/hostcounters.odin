// Package hostcounters is what the shell counts about itself for the development test driver and the budget test: frames
// asked for, wire messages in and out, and the process's own wakeups and resident size.
//
// The counters are plain integers bumped where the work happens, so counting costs nothing while the shell is idle, and
// they only grow. A test reads two snapshots and compares them, so a number is read from the product rather than
// estimated. Which code increments which counter is not part of the interface. Frames painted are the painters' own
// count, which the driver reports beside these.
package hostcounters

import "core:sys/posix"
import "core:sync"

foreign import libsystem "system:System"

// Rusage_Info_V4 is the kernel's `struct rusage_info_v4`, of which only the fields named here are read.
@(private)
Rusage_Info_V4 :: struct {
	uuid:           [16]u8,
	user_time:      u64,
	system_time:    u64,
	pkg_idle_wkups: u64,
	// interrupt_wkups is how many times the process was woken from idle.
	interrupt_wkups: u64,
	pageins:        u64,
	wired_size:     u64,
	resident_size:  u64,
	rest:           [28]u64,
}
#assert(size_of(Rusage_Info_V4) == 296)

@(private)
RUSAGE_INFO_V4 :: 4

@(default_calling_convention = "c")
foreign libsystem {
	proc_pid_rusage :: proc(pid: i32, flavor: i32, buffer: rawptr) -> i32 ---
}

@(private)
frames_requested_count: int
@(private)
wire_sent_count: int
@(private)
wire_received_count: int

// frame_requested counts one request for a frame to be painted.
frame_requested :: proc() {
	sync.atomic_add(&frames_requested_count, 1)
}

// wire_sent counts one message written to the core.
wire_sent :: proc() {
	sync.atomic_add(&wire_sent_count, 1)
}

// wire_received counts one message read from the core.
wire_received :: proc() {
	sync.atomic_add(&wire_received_count, 1)
}

// Snapshot is every counter at one moment.
Snapshot :: struct {
	frames_requested: int,
	wire_sent:        int,
	wire_received:    int,
	// wakeups is how many times the operating system woke the process from idle.
	wakeups:          u64,
	// rss is the resident size of the process in bytes.
	rss:              u64,
}

// read returns the counters now. The wakeups and resident size are zero if the kernel will not say.
read :: proc() -> Snapshot {
	wakeups, rss := process(i32(posix.getpid()))
	return Snapshot {
		frames_requested = sync.atomic_load(&frames_requested_count),
		wire_sent = sync.atomic_load(&wire_sent_count),
		wire_received = sync.atomic_load(&wire_received_count),
		wakeups = wakeups,
		rss = rss,
	}
}

// process returns the wakeups and resident size the kernel has accounted to pid.
process :: proc(pid: i32) -> (wakeups, rss: u64) {
	info: Rusage_Info_V4
	if proc_pid_rusage(pid, RUSAGE_INFO_V4, &info) != 0 {
		return 0, 0
	}
	return info.interrupt_wkups, info.resident_size
}
