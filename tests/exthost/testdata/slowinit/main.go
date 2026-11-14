// Command slowinit hangs in init.
package main

import "github.com/vicolby/daddy-menu/sdk/abi"

var _ = abi.ABIMajor

func init() {
	for {
	}
}

func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
