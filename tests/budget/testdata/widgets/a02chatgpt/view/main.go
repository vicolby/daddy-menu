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
	return view.Card("ChatGPT usage",
		view.Column(view.Text("5-hour limit: 9% · resets 18:20"), view.Progress(0.09)).Key("h"),
		view.Column(view.Text("Weekly limit: 64% · resets Fri"), view.Progress(0.64)).Key("w"),
		view.IconButton(abi.IconRefresh, "Refresh ChatGPT usage", 1, nil).Key("refresh"),
	).Time("15:41")
}
