// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Next meetings",
		view.Row(view.Badge("16:00"), view.Text("Design review: native views")).Key("1"),
		view.Row(view.Badge("17:30"), view.Text("1:1 with Sam")).Key("2"),
		view.Row(view.Badge("Tue"), view.Text("Planning \u2014 Q1 roadmap and hiring")).Key("3"),
		view.Row(view.Badge("Wed"), view.Text("Release 0.4 go/no-go")).Key("4"),
	)
}
