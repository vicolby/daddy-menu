# The host is two processes: an Odin shell and a Go core

The host runs as a native Odin shell that draws and a Go core that runs the embedded agent, change sessions, and every extension, joined by one wire, rather than as one Go library linked into the shell.
A crash in extension hosting, agent handling, or a host function must not take the popover with it, and keeping secrets in a process that never draws preserves the boundary baby-menu drew between its main and renderer processes.
Each language is picked for its side: Odin for predictable frame times and direct platform graphics interop, Go for subprocesses, JSON-RPC, HTTP, git, and a pure-Go Wasm runtime.

## Consequences

The shell keeps the last view tree per widget, so a core restart shows the last real render plus an explicit restarting state instead of a blank popover.
The host ABI and the view tree encoding are defined once in Go, and a generator emits the shell's encode and decode, so the two languages cannot drift.
The wire envelope is host-internal, so it is defined once in the core wire schema rather than in `sdk/abi`, and that schema goes through the same generator.
