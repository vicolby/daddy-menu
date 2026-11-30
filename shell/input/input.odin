// Package input reduces a pointer interaction with the popover to the one generic message the core understands.
// It hides hit testing against the retained tree: the shell never learns what a widget's handler means, and sends the
// handler id and payload the node declared.
package input

import "../retained"
import wire "../wire"

// click is a click at a point in the popover, in window points from its top left.
// It reports the input for the topmost node there, or false when that node takes none. The payload aliases the store,
// so the message is valid until the store next changes.
click :: proc(store: ^retained.Store, x, y: f32) -> (msg: wire.Input, ok: bool) {
	retained.button_down(store, x, y)
	return retained.button_up(store, x, y)
}

// Pointer phases are shared by the native window and development driver.
down :: retained.button_down
move :: retained.button_move
up :: retained.button_up
cancel :: retained.button_cancel
