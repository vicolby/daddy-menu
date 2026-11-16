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
	hit := retained.hit_test(store, x, y) or_return
	handler := hit.handler.? or_return
	return wire.Input{extension_id = hit.widget, handler = handler, payload = hit.payload}, true
}
