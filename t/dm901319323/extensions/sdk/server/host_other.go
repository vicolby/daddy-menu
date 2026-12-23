//go:build !wasip1

package server

import (
	"errors"
	"time"
)

// Log has no host outside a Wasm module and does nothing.
func Log(line string) {}

// Now is the local clock outside a Wasm module.
func Now() time.Time { return time.Now() }

func roundTrip([]byte) ([]byte, error) { return nil, ErrNoHost }

// hostCall has no host outside a Wasm module, so Exec, ReadFile, and WriteFile fail there.
func hostCall(hostFunc, []byte) ([]byte, error) {
	return nil, errors.New("server: process and filesystem calls need the host, which only a Wasm module has")
}
