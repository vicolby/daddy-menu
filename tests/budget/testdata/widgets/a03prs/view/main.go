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
	return view.Card("Pull requests",
		view.Table(
			[]view.TableColumn{view.Flex(2).Truncate(), view.Fixed(44).AlignEnd(), view.Flex(1).AlignCenter()},
			view.TableHeader(view.Text("Repository"), view.Text("PR"), view.Text("State")),
			view.TableRow(view.Text("vicolby/daddy-menu"), view.Text("#151"), view.Badge("Merged")),
			view.TableRow(view.Text("vicolby/daddy-menu"), view.Text("#152"), view.Badge("Review")),
			view.TableRow(view.Text("acme/backend-monorepo-with-long-name"), view.Text("#4821"), view.Status(abi.StateStale, "CI")),
			view.TableRow(view.Text("acme/web"), view.Text("#977"), view.Badge("Draft")),
		),
	)
}
