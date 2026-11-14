// Command serverimport is a view module that reaches for the network, which no view import table has.
package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

func main() {}

//go:wasmimport dm_server http
func http(ptr unsafe.Pointer, n uint32) uint32

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	var b [1]byte
	return uint64(http(unsafe.Pointer(&b[0]), 1))
}

var _ = abi.ABIMajor
