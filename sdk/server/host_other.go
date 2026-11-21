//go:build !wasip1

package server

import "time"

// Log has no host outside a Wasm module and does nothing.
func Log(line string) {}

// Now is the local clock outside a Wasm module.
func Now() time.Time { return time.Now() }

func roundTrip([]byte) ([]byte, error) { return nil, ErrNoHost }
