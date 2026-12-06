// Command view is the live-run fixture for the table: a card with a header row and two rows, a truncating name column,
// a fixed column aligned to its end, and a flexible column aligned to its center that holds a badge and a status.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Plans",
		view.Table(
			[]view.TableColumn{view.Flex(2).Truncate(), view.Fixed(56).AlignEnd(), view.Flex(1).AlignCenter()},
			view.TableHeader(view.Text("Plan"), view.Text("Seats"), view.Text("State")),
			view.TableRow(
				view.Text("A team workspace plan with a very long descriptive name that cannot fit"),
				view.Text("12"),
				view.Badge("Active"),
			),
			view.TableRow(view.Text("Solo"), view.Text("1"), view.Status(abi.StateStale, "Stale")),
		),
	))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

//lint:ignore U1000 Called through the TinyGo Wasm export, not by native Go code.
//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	return pack([]byte{0})
}
