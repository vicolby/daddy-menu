// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Settings",
		view.Field("Ada", "Name", 1, []byte("n")),
		view.Select("Auto", []string{"Light", "Dark", "Auto"}, 2, []byte("t")),
		view.Row(view.Text("Notifications"), view.Badge("On")),
		view.Button("Save", 3, nil),
	)
}
