package exthost

import (
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Entry points whose deadlines the table carries.
const (
	Instantiate    = "instantiate"
	Render         = "render"
	RenderSettings = "render_settings"
	OnEvent        = "on_event"
	OnMessage      = "on_message"
	Snapshot       = "snapshot"
	Restore        = "restore"
	// Action is a server module's named-action export.
	Action = abi.ActionExport
)

// Deadline is the time limit of one entry point.
type Deadline struct {
	// Soft is the time after which a finished call is reported as slow. Zero means none.
	Soft time.Duration
	// Hard is the time after which the call is cut off. It is always positive.
	Hard time.Duration
}

// DefaultMemoryPages caps an instance's linear memory at 16 MiB, in 64 KiB wasm pages.
const DefaultMemoryPages = 256

// DefaultDeadlines is the deadline table of ARCHITECTURE's extension limits for the entry points loaded so far.
// Instantiate stands for runtime init, package initializers, and init().
func DefaultDeadlines() map[string]Deadline {
	frame := Deadline{Soft: 2 * time.Millisecond, Hard: 50 * time.Millisecond}
	state := Deadline{Hard: 50 * time.Millisecond}
	return map[string]Deadline{
		Instantiate:    state,
		Render:         frame,
		RenderSettings: frame,
		OnEvent:        frame,
		OnMessage:      frame,
		Snapshot:       state,
		Restore:        state,
		Action:         {Hard: 20 * time.Second},
	}
}
