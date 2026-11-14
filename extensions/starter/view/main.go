// Command view is the starter widget's view module: one card that explains how to ask for a widget.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

// Render describes the starter card.
func Render() view.Node {
	return view.Card("Ask for a widget",
		view.Text("Open the composer and describe the widget you want in plain English."),
		view.Text("The agent builds it in your workspace, and you can keep it or undo it."),
	)
}

var out []byte

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(Render())
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
