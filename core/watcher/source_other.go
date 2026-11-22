//go:build !darwin

package watcher

import "errors"

// newSource reports that file events are only implemented for macOS, the platform the product ships on.
func newSource(string) (source, error) {
	return nil, errors.New("watcher: file events are only supported on macOS")
}
