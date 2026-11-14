// Command noabi records no ABI version.
package main

func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
