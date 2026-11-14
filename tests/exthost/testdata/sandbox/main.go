// Command sandbox reports what a view module can reach through WASI.
package main

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

func main() {}

var out []byte

//go:wasmimport wasi_snapshot_preview1 fd_prestat_get
func fdPrestatGet(fd uint32, buf unsafe.Pointer) uint32

//go:wasmimport wasi_snapshot_preview1 sock_accept
func sockAccept(fd, flags uint32, newFD unsafe.Pointer) uint32

//go:wasmimport wasi_snapshot_preview1 random_get
func randomGet(buf unsafe.Pointer, n uint32) uint32

//go:wasmimport dm_view clock
func clock() uint64

// render reports one line per probe.
//
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	var report []string
	add := func(format string, a ...any) { report = append(report, fmt.Sprintf(format, a...)) }

	var prestat [8]byte
	add("prestat3=%d", fdPrestatGet(3, unsafe.Pointer(&prestat[0])))
	var newFD uint32
	add("sock_accept=%d", sockAccept(3, 0, unsafe.Pointer(&newFD)))
	_, err := os.Open("/etc/passwd")
	add("open=%v", err != nil)
	_, err = os.ReadDir(".")
	add("readdir=%v", err != nil)
	var random [16]byte
	add("random=%d", randomGet(unsafe.Pointer(&random[0]), uint32(len(random))))
	add("random_nonzero=%v", random != [16]byte{})
	add("random_bytes=%x", random)
	add("clock=%v", clock() > 0)
	add("env=%d", len(os.Environ()))
	os.Stderr.WriteString("to-stderr\n")
	os.Stdout.WriteString("to-stdout\n")

	out = []byte(strings.Join(report, "\n"))
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

var _ = abi.ABIMajor
