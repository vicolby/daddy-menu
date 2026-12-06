// Command zoneview is a view module whose render formats the Unix epoch in its local time zone.
package main

import (
	"time"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	out = []byte(time.Unix(0, 0).Format("15:04 MST"))
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

var _ = view.Text
