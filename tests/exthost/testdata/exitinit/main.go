package main

import (
	"os"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

var _ = abi.ABIMajor

func init() { os.Exit(0) }
func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
