package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"time"
)

var _ = abi.ABIMajor

func init() { time.Sleep(time.Hour) }
func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
