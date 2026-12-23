//go:build !wasip1

package widget

// invoke has no host outside a Wasm module, so a native build compiles but cannot run a widget.
func invoke(extension, action string, input []byte) uint32 {
	panic("widget: invoke needs the daddy-menu host")
}
