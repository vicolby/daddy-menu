// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Todo",
		view.Row(view.Text("Measure native views footprint"), view.Button("Done", 1, []byte("1"))).Key("1"),
		view.Row(view.Text("Write the report"), view.Button("Done", 1, []byte("2"))).Key("2"),
		view.Row(view.Text("Купить молоко"), view.Button("Done", 1, []byte("3"))).Key("3"),
		view.Row(view.Field("", "New task", 2, nil), view.Button("Add", 3, nil)).Key("add"),
	)
}
