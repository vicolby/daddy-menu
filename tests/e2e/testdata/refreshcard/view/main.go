// Command view is the live-run fixture for the icon button and the card time: a usage card in the shape of a real widget,
// with a status line, progress bars, an update time, and a refresh icon button. Refresh (handler 1) counts its presses,
// and the time moves one minute on every second press, so a press can be seen to change the body alone or the time too.
package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out     []byte
	presses int
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Claude usage",
		view.Status(abi.StateOK, fmt.Sprintf("presses=%d", presses)),
		view.Progress(0.4),
		view.Progress(0.7),
		view.IconButton(abi.IconRefresh, "Refresh", 1, []byte("r")),
	).Time(fmt.Sprintf("10:%02d", 16+presses/2)))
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
	if ev.Kind == view.EventPress && ev.Handler == 1 {
		presses++
	}
	return pack([]byte{0})
}
