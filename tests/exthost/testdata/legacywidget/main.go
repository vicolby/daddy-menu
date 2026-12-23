// Command legacywidget is a view module written before sdk/render existed: it imports widget for its handlers and
// declares its own render export. Importing widget must not export render, or this module stops building.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var (
	out     []byte
	presses int
)

func init() {
	widget.OnEvent(func(_ *widget.Context, ev view.Event) {
		if ev.Kind == view.EventPress {
			presses++
		}
	})
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Legacy", view.Text("legacy widget"), view.Button("Press", 1, nil)))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
