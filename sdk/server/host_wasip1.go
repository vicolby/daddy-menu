//go:build wasip1

package server

import (
	"errors"
	"runtime"
	"time"
	"unsafe"
)

//go:wasmimport dm_server log
func hostLog(ptr, n uint32)

//go:wasmimport dm_server clock
func hostClock() uint64

//go:wasmimport dm_server http
func hostHTTP(reqPtr, reqLen, bufPtr, bufCap uint32) uint32

// Log writes line to the extension log.
func Log(line string) {
	if line == "" {
		return
	}
	hostLog(uint32(uintptr(unsafe.Pointer(unsafe.StringData(line)))), uint32(len(line)))
}

// Now is the host's wall clock.
func Now() time.Time { return time.Unix(0, int64(hostClock())) }

func pointer(b []byte) uint32 { return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(b)))) }

// roundTrip is one http import call. A response longer than the first buffer is kept by the host and collected by a
// second call with no request.
func roundTrip(req []byte) ([]byte, error) {
	buf := make([]byte, 16<<10)
	n := hostHTTP(pointer(req), uint32(len(req)), pointer(buf), uint32(len(buf)))
	if int(n) > len(buf) {
		buf = make([]byte, n)
		n = hostHTTP(0, 0, pointer(buf), uint32(len(buf)))
	}
	runtime.KeepAlive(req)
	runtime.KeepAlive(buf)
	if n == 0 || int(n) > len(buf) {
		return nil, errors.New("server: http: the host gave no response")
	}
	return buf[:n], nil
}

var out []byte

//go:wasmexport action
func exportAction(ptr, n uint32) uint64 {
	out = run(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
