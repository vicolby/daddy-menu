// Command invoker is a view module that calls the invoke import from the export its input names.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

func main() {}

//go:wasmimport dm_view invoke
func invoke(extPtr, extLen, actPtr, actLen, inPtr, inLen uint32) uint32

var out []byte

func ask(ext, action, input string) uint32 {
	return invoke(str(ext), uint32(len(ext)), str(action), uint32(len(action)), str(input), uint32(len(input)))
}

func str(s string) uint32 {
	if s == "" {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(unsafe.StringData(s))))
}

func pack(b []byte) uint64 {
	out = b
	if len(b) == 0 {
		return 0
	}
	return uint64(uintptr(unsafe.Pointer(&b[0])))<<32 | uint64(len(b))
}

var _ = abi.ABIMajor

// on_event invokes twice and returns the two ids, so a test sees what the guest was told.
//
//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	first := ask("", "echo", "one")
	second := ask("other", "slow", "two")
	return pack([]byte{byte(first), byte(second)})
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	ask("", "echo", "from render")
	return 0
}

//go:wasmexport on_message
func onMessage(ptr, n uint32) uint64 {
	ask("", "echo", "from on_message")
	return 0
}

//go:wasmexport snapshot
func snapshot(ptr, n uint32) uint64 {
	ask("", "echo", "from snapshot")
	return 0
}
