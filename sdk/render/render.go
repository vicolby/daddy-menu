// Package render exports a view module's render entry point, so a widget writes no Wasm export of its own.
// A view module imports it and calls Set from init.
//
// It is a package of its own, and importing widget does not export render, so a widget written before it, which
// declares its own render export, keeps building.
package render

import "github.com/vicolby/daddy-menu/sdk/view"

var (
	root func() view.Node
	//lint:ignore U1000 Used only by the wasip1 export.
	out []byte
)

// Set sets the function that describes what the widget shows. Call it from init.
// The host calls it whenever the widget needs a frame, so it must be pure and cheap: read module variables and build a tree.
// A tree view.Finish refuses, or no Set at all, panics inside render, which the host handles as a cut-off.
func Set(f func() view.Node) { root = f }

//lint:ignore U1000 Used only by the wasip1 export.
func tree() []byte {
	if root == nil {
		panic("render: no tree set; call render.Set from init")
	}
	t, err := view.Finish(root())
	if err != nil {
		panic("render: " + err.Error())
	}
	return t
}
