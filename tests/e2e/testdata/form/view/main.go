// Command view is the live-run fixture for the field and select nodes: a card with a name field (handler 1), a secret
// token field (handler 2) and a theme select (handler 3). Each handler records the value its input or change event
// carried, and the card shows what was recorded, so a test reads what the widget received.
package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out    []byte
	name   = "Ada"
	token  string
	theme  = "Light"
	events int
	last   string
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Form",
		view.Text(fmt.Sprintf("name=%s token=%s theme=%s events=%d last=%s", name, token, theme, events, last)),
		view.Field(name, "Name", 1, []byte("n")),
		view.SecretField(token, "Token", 2, []byte("t")),
		view.Select(theme, []string{"Light", "Dark", "Auto"}, 3, []byte("s")),
	))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	ev, ok := view.DecodeEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	if !ok {
		panic("bad event")
	}
	switch {
	case ev.Kind == view.EventInput && ev.Handler == 1:
		name = string(ev.Value)
	case ev.Kind == view.EventInput && ev.Handler == 2:
		token = string(ev.Value)
	case ev.Kind == view.EventChange && ev.Handler == 3:
		theme = string(ev.Value)
	default:
		return pack([]byte{0})
	}
	events++
	last = fmt.Sprintf("%d:%s", ev.Kind, ev.Payload)
	return pack([]byte{0})
}
