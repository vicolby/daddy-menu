// Command view is a well-behaved view module with a misbehaving export for each limit.
package main

import (
	"time"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

//export llvm.wasm.memory.size.i32
func memorySize(index int32) int32

//export llvm.wasm.memory.grow.i32
func memoryGrow(index, delta int32) int32

//go:wasmimport dm_view log
func log(ptr, n uint32)

func started() {
	b := []byte("started")
	log(uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)))
}

//go:wasmexport cleanup_deadline
func cleanupDeadline(ptr uint32) { time.Sleep(time.Hour) }

//go:wasmexport cleanup_slow
func cleanupSlow(ptr uint32) { time.Sleep(30 * time.Millisecond) }

//go:wasmexport cleanup_trap
func cleanupTrap(ptr uint32) { panic("cleanup") }

var (
	out     []byte
	retain  [][]byte
	counter byte
)

func pack(b []byte) uint64 {
	out = b
	if len(b) == 0 {
		return 0
	}
	return uint64(uintptr(unsafe.Pointer(&b[0])))<<32 | uint64(len(b))
}

func input(ptr, n uint32) []byte {
	if n == 0 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n)...)
}

// render returns a known tree.
//
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(
		view.Text("hello").Key("greeting"),
		view.Button("Go", 1, []byte{1}),
		view.Progress(0.5),
	))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

// on_event echoes its input behind a call counter, so tests see the order calls ran in.
//
//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	counter++
	return pack(append([]byte{counter}, input(ptr, n)...))
}

//go:wasmexport on_message
func onMessage(ptr, n uint32) uint64 {
	started()
	ms := input(ptr, n)[0]
	if ms == 255 {
		time.Sleep(time.Hour)
		return 0
	}
	end := time.Now().Add(time.Duration(ms) * time.Millisecond)
	for time.Now().Before(end) {
	}
	return 0
}

// render_settings never returns.
//
//go:wasmexport render_settings
func renderSettings(ptr, n uint32) uint64 {
	started()
	for {
	}
}

// snapshot panics.
//
//go:wasmexport snapshot
func snapshot(ptr, n uint32) uint64 {
	var m map[string]int
	m["trap"] = 1
	return 0
}

// restore allocates until memory runs out.
//
//go:wasmexport restore
func restore(ptr, n uint32) uint64 {
	if n > 0 {
		if memoryGrow(0, 128-memorySize(0)) < 0 {
			panic("grow to cap")
		}
		return pack([]byte{byte(memorySize(0))})
	}
	for {
		b := make([]byte, 1<<20)
		for i := range b {
			b[i] = 1
		}
		retain = append(retain, b)
	}
}
