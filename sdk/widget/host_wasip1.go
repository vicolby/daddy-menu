//go:build wasip1

package widget

import "unsafe"

//go:wasmimport dm_view invoke
func hostInvoke(extPtr, extLen, actPtr, actLen, inPtr, inLen uint32) uint32

func invoke(extension, action string, input []byte) uint32 {
	return hostInvoke(strPtr(extension), uint32(len(extension)), strPtr(action), uint32(len(action)), bytesPtr(input), uint32(len(input)))
}

func strPtr(s string) uint32 {
	if len(s) == 0 {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(unsafe.StringData(s))))
}

func bytesPtr(b []byte) uint32 {
	if len(b) == 0 {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(&b[0])))
}

// The exports are literals because wasmexport takes no constant; the host's ABI names are in sdk/abi.

//go:wasmexport render
func exportRender(ptr, n uint32) uint64 {
	out = renderTree()
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport on_event
func exportOnEvent(ptr, n uint32) uint64 {
	handleEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	return 0
}

//go:wasmexport on_message
func exportOnMessage(ptr, n uint32) uint64 {
	handleMessage(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	return 0
}
