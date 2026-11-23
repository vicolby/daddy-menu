package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text("hung")))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	ev, ok := view.DecodeEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	if !ok {
		panic("bad event")
	}
	if ev.Kind == view.EventShown {
		for {
		}
	}
	return pack([]byte{0})
}
