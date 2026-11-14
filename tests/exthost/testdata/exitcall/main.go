package main

import (
	"os"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

var _ = abi.ABIMajor

func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	os.Exit(int(n))
	return 0
}
