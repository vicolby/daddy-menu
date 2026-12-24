// Package extensions carries the managed defaults the core seeds into the extension workspace: the agent instructions.
// The workspace ships no extension, and the SDK, which the sdk module carries, is seeded beside the workspace.
package extensions

import "embed"

// Defaults holds the workspace agent instructions at its workspace path.
// The instructions name the SDK directory with placeholders that the core fills in when it seeds them.
//
//go:embed AGENTS.md
var Defaults embed.FS
