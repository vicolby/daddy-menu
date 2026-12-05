package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte
var presses int

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(
		view.Card("",
			view.Progress(0.7),
			view.Text(fmt.Sprintf("Updated presses=%d", presses)),
			view.IconButton(abi.IconRefresh, "Refresh", 1, []byte("r")),
		),
		view.Row(
			view.Card("", view.IconButton(abi.IconRefresh, "Refresh", 1, []byte("r"))),
			view.Text("A deliberately long neighboring flow row squeezes the empty card to its minimum width without clipping its refresh icon."),
		),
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
	if ev.Kind == view.EventPress && ev.Handler == 1 && string(ev.Payload) == "r" {
		presses++
	}
	return pack([]byte{0})
}
