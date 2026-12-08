// Command view is the live-run fixture for the field and select nodes: a card with a name field (handler 1), a city
// text field (handler 2) and a theme select (handler 3). Each handler keeps the event value for the render that
// follows, which is the path extensions/AGENTS.md requires, and the card shows what was kept.
package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var (
	out      []byte
	nameVal  = []byte("Ada")
	cityVal  []byte
	themeVal = []byte("Light")
	events   int
	last     string
	// churn holds the last buffer render allocated so the guest allocator cannot drop that write.
	churn []byte
)

func init() {
	widget.OnEvent(func(_ *widget.Context, ev view.Event) {
		switch {
		case ev.Kind == view.EventInput && ev.Handler == 1:
			nameVal = ev.Value
		case ev.Kind == view.EventInput && ev.Handler == 2:
			cityVal = ev.Value
		case ev.Kind == view.EventChange && ev.Handler == 3:
			themeVal = ev.Value
		default:
			return
		}
		events++
		last = fmt.Sprintf("%d:%s", ev.Kind, ev.Payload)
	})
}

// reuseGuestHeap writes over fresh allocations the size of a freed host buffer. A value kept by aliasing that buffer
// then reads back as 'A's. A copy made before on_event returned still holds the text the user typed.
func reuseGuestHeap() {
	for n := 1; n <= 512; n++ {
		b := make([]byte, n)
		for i := range b {
			b[i] = 'A'
		}
		churn = b
	}
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	reuseGuestHeap()
	name, city, theme := string(nameVal), string(cityVal), string(themeVal)
	tree, err := view.Finish(view.Card("Form",
		view.Text(fmt.Sprintf("name=%s city=%s theme=%s events=%d last=%s", name, city, theme, events, last)),
		view.Field(name, "Name", 1, []byte("n")),
		view.Field(city, "City", 2, []byte("c")),
		view.Select(theme, []string{"Light", "Dark", "Auto"}, 3, []byte("s")),
	))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
