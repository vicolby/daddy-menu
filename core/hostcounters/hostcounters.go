// Package hostcounters is what the core counts about itself for the development test driver and the budget test: wire
// messages, calls into extension Wasm, and the process's own wakeups and resident size.
//
// The counters are plain integers bumped where the work happens, so counting costs nothing while the core is idle, and
// they only grow. A test reads two snapshots and compares them, so a number is read from the product rather than
// estimated. Which code increments which counter is not part of the interface.
package hostcounters

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync/atomic"
)

var (
	wireMessages atomic.Uint64
	wasmCalls    atomic.Uint64
)

// WireMessage counts one message sent to or received from the shell.
func WireMessage() { wireMessages.Add(1) }

// WasmCall counts one call into an extension module's export.
func WasmCall() { wasmCalls.Add(1) }

// Snapshot is every counter at one moment.
type Snapshot struct {
	// WireMessages is messages sent to the shell and received from it since the handshake.
	WireMessages uint64
	// WasmCalls is calls into extension exports, whichever module and whoever asked.
	WasmCalls uint64
	// Wakeups is how many times the operating system woke the process from idle.
	Wakeups uint64
	// RSS is the resident size of the process in bytes.
	RSS uint64
}

// Read returns the counters now.
func Read() Snapshot {
	wakeups, rss := process()
	return Snapshot{
		WireMessages: wireMessages.Load(),
		WasmCalls:    wasmCalls.Load(),
		Wakeups:      wakeups,
		RSS:          rss,
	}
}

// Lines is the snapshot as the counters socket answers it: one "name value" line each.
func (s Snapshot) Lines() string {
	return fmt.Sprintf("wire_messages %d\nwasm_calls %d\nwakeups %d\nrss_bytes %d\n", s.WireMessages, s.WasmCalls, s.Wakeups, s.RSS)
}

// Serve answers every connection to the Unix socket at path with the current snapshot and closes it, until ctx ends,
// which also removes the socket. It returns once the socket is bound, so a caller that announces itself afterward is
// never ahead of it. Nothing runs while no one is connected, which keeps the core idle.
func Serve(ctx context.Context, path string) error {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() {
		ln.Close()
		os.Remove(path)
	})
	go func() {
		defer stop()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(Read().Lines()))
			conn.Close()
		}
	}()
	return nil
}
