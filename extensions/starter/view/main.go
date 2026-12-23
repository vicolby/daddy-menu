// Command view is the starter widget's view module: one card that explains how to ask for a widget.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

func init() { widget.Render(Render) }

// Render describes the starter card.
func Render() view.Node {
	return view.Card("Ask for a widget",
		view.Text("Describe the widget you want in plain English."),
		view.Text("The agent builds it in your workspace, and you can keep it or undo it."),
	)
}
