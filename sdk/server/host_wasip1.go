//go:build wasip1

package server

import (
	"time"
	"unsafe"
)

//go:wasmimport dm_server log
func hostLog(ptr, n uint32)

//go:wasmimport dm_server clock
func hostClock() uint64

// Log writes line to the extension log.
func Log(line string) {
	if line == "" {
		return
	}
	hostLog(uint32(uintptr(unsafe.Pointer(unsafe.StringData(line)))), uint32(len(line)))
}

// Now is the host's wall clock.
func Now() time.Time { return time.Unix(0, int64(hostClock())) }

var out []byte

//go:wasmexport action
func exportAction(ptr, n uint32) uint64 {
	out = run(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmimport dm_server exec
func hostExec(ptr, n uint32) uint32

//go:wasmimport dm_server fs
func hostFS(ptr, n uint32) uint32

//go:wasmimport dm_server take
func hostTake(ptr, n uint32)

// hostCall sends req to the host function and takes the response it holds.
func hostCall(fn hostFunc, req []byte) ([]byte, error) {
	var ptr uint32
	if len(req) > 0 {
		ptr = uint32(uintptr(unsafe.Pointer(&req[0])))
	}
	var n uint32
	switch fn {
	case callExec:
		n = hostExec(ptr, uint32(len(req)))
	default:
		n = hostFS(ptr, uint32(len(req)))
	}
	resp := make([]byte, n)
	hostTake(uint32(uintptr(unsafe.Pointer(&resp[0]))), n)
	return resp, nil
}
