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
