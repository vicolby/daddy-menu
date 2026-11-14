package main

import "github.com/vicolby/daddy-menu/sdk/abi"

var _ = abi.ABIMajor

func main() {}
func init() {
	for {
	}
}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }

//go:wasmexport render_settings
func renderSettings(ptr, n uint32) uint64 { return 0 }

//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 { return 0 }

//go:wasmexport on_message
func onMessage(ptr, n uint32) uint64 { return 0 }

//go:wasmexport snapshot
func snapshot(ptr, n uint32) uint64 { return 0 }

//go:wasmexport restore
func restore(ptr, n uint32) uint64 { return 0 }

//go:wasmexport wrong_params
func wrongParams(ptr uint64, n uint32) uint64 { return 0 }

//go:wasmexport wrong_result
func wrongResult(ptr, n uint32) uint32 { return 8 }

//go:wasmexport wrong_void
func wrongVoid() {}
