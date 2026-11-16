// Command view is the live-run fixture for input: a counter that counts presses and shown events.
// Add (handler 1) counts a press and keeps its payload, and Hang (handler 2) never returns, so the core cuts it off.
package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out   []byte
	count int
	shown int
	last  string
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Counter",
		view.Text(fmt.Sprintf("count=%d shown=%d last=%s", count, shown, last)),
		view.Button("Add", 1, []byte("x")),
		view.Button("Hang", 2, nil),
	))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	ev, ok := view.DecodeEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	if !ok {
		panic("bad event")
	}
	switch {
	case ev.Kind == view.EventShown:
		shown++
	case ev.Handler == 1:
		count++
		last = string(ev.Payload)
	case ev.Handler == 2:
		for {
		}
	}
	return pack([]byte{0})
}
