// Command unknownabi records an ABI major this core does not speak.
package main

func main() {}

//go:wasmexport dm_abi_9_0
func marker() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
