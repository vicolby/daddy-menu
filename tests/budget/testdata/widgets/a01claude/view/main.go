// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Claude usage",
		view.Column(view.Text("Session (5h): 42% · resets 17:00"), view.Progress(0.42)).Key("s"),
		view.Column(view.Text("Weekly (all models): 18% · resets Mon 09:00"), view.Progress(0.18)).Key("w"),
		view.Column(view.Text("Weekly (Opus): 71% · resets Mon 09:00"), view.Progress(0.71)).Key("o"),
		view.IconButton(abi.IconRefresh, "Refresh Claude usage", 1, nil).Key("refresh"),
	).Time("15:42")
}
