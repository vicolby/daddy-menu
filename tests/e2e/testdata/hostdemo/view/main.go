// Command view is the live-run fixture for the loading and stopped-responding host states.
// It renders one card the first time, then spins on every later render until the core cuts the instance off.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte
var renders int

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	renders++
	for renders > 1 {
	}
	tree, err := view.Finish(view.Card("Host state demo",
		view.Text("This widget renders once, then stops responding on its next render."),
	))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
