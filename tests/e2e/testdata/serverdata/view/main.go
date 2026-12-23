// Command view is the live-run fixture for server modules: it asks its server for a greeting when it is shown and
// renders the answer. The first render has no answer yet.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var answer = "waiting"

func init() {
	render.Set(draw)
	widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
		if ev.Kind == view.EventShown {
			ctx.Invoke("greet", []byte("popover"))
		}
	})
	widget.OnMessage(func(m widget.Message) {
		if m.Err != "" {
			answer = "error: " + m.Err
			return
		}
		answer = string(m.Output)
	})
}

func draw() view.Node {
	return view.Card("Server", view.Text("answer="+answer))
}
