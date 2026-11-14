package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
)

var _ = abi.ABIMajor
var retain [][]byte

func init() {
	for {
		retain = append(retain, make([]byte, 1<<20))
	}
}
func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
