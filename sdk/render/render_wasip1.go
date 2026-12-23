//go:build wasip1

package render

import "unsafe"

// The export is a literal because wasmexport takes no constant; the host's ABI names are in sdk/abi.

//go:wasmexport render
func exportRender(ptr, n uint32) uint64 {
	out = tree()
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
