// Package sdk carries the SDK's own source, which the core seeds into its state directory for extensions to build against.
package sdk

import "embed"

// Module is the SDK's module path, which every extension requires and replaces with the SDK's source directory.
const Module = "github.com/vicolby/daddy-menu/sdk"

// Source is this module as extensions build against it: go.mod and every package.
//
//go:embed *
var Source embed.FS
