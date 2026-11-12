// Command view is the starter widget's view module: one card that explains how to ask for a widget.
package main

import "github.com/vicolby/daddy-menu/sdk/view"

func main() {}

// Render describes the starter card.
func Render() view.Node {
	return view.Card("Ask for a widget",
		view.Text("Open the composer and describe the widget you want in plain English."),
		view.Text("The agent builds it in your workspace, and you can keep it or undo it."),
	)
}
