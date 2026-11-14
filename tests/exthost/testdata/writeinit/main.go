package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/tests/exthost/testdata/output"
)

var _ = abi.ABIMajor

func init() { output.Burst(1) }
func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
