// Package extensions carries the managed defaults the core seeds into the extension workspace,
// apart from the SDK, which the sdk module carries.
package extensions

import "embed"

// Defaults holds the workspace agent instructions and every shipped extension, at their workspace paths.
// The shipped extensions build here inside this module; the core gives each its own go.mod in the workspace.
//
//go:embed AGENTS.md starter
var Defaults embed.FS
