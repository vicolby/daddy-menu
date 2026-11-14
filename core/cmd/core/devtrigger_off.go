//go:build !devtrigger

package main

import (
	"context"
	"io"

	"github.com/vicolby/daddy-menu/core/registry"
)

// devTrigger is the release build's no-op: the registry talks straight to out and nothing listens for a trigger.
// The development trigger lives in devtrigger_on.go, behind the devtrigger build tag.
func devTrigger(_ context.Context, out registry.Sender, _ io.Writer) (registry.Sender, func(*registry.Registry)) {
	return out, func(*registry.Registry) {}
}
