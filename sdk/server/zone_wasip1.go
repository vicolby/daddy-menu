//go:build wasip1

package server

import (
	"time"
	"unsafe"
)

//go:wasmimport dm_server zone
func hostZone(ptr, capacity uint32) uint32

// init makes the host's local time zone time.Local, which WASI leaves UTC, so a server action reads local times.
func init() {
	n := hostZone(0, 0)
	if n == 0 {
		return
	}
	data := make([]byte, n)
	if hostZone(uint32(uintptr(unsafe.Pointer(&data[0]))), n) != n {
		return
	}
	if loc, err := time.LoadLocationFromTZData("Local", data); err == nil {
		time.Local = loc
	}
}
