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
	return view.Card("Services",
		view.Status(abi.StateOK, "api.example.com \u2014 healthy, p95 120 ms"),
		view.Status(abi.StateStale, "worker queue \u2014 last check 5 min ago"),
		view.Status(abi.StateUnavailable, "db replica \u2014 unreachable"),
		view.Status(abi.StateSignInRequired, "Grafana \u2014 sign in required"),
	)
}
