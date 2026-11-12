// Package sdk carries the SDK's own source, which the core seeds into the extension workspace.
package sdk

import "embed"

// Source is this module as extensions build against it: go.mod and every package.
//
//go:embed *
var Source embed.FS
