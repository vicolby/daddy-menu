package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out    []byte
	count  int
	shown  int
	last   string
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(
		view.Text(fmt.Sprintf("count=%d shown=%d last=%s", count, shown, last)),
		view.Button("Add", 1, []byte("p"))))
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
	switch {
	case ev.Kind == view.EventShown:
		shown++
	case ev.Handler == 1:
		count++
		last = string(ev.Payload)
	case ev.Handler == 2:
		for {
		}
	}
	return pack([]byte{0})
}
