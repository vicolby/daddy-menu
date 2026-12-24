// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Pomodoro",
		view.Text("Focus · 24:13 left"),
		view.Progress(0.19),
		view.Row(view.Button("Pause", 1, nil), view.Button("Reset", 2, nil), view.Button("Skip", 3, nil)),
	)
}
