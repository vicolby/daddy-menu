// Command view is the live-run fixture for server process and filesystem calls: it asks its server to probe them when it is shown and
// renders the answer. The first render has no answer yet.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var (
	out    []byte
	answer = "waiting"
)

func init() {
	widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
		if ev.Kind == view.EventShown {
			ctx.Invoke("probe", nil)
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

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Server", view.Text("answer="+answer)))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
