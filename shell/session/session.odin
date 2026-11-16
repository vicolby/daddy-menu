// Package session carries the core's widget messages, and the supervisor's state, to the retained store.
// The supervisor delivers them on its own thread and the store lives on the thread that paints, so an Inbox is the
// handoff: the supervisor pushes, and the store's thread drains and applies. The shell and the test driver share it.
//
// The store outlives the wire. A core that is restarting or down puts a banner over the widgets, which keep their last
// trees, and a reconnect is a fresh launch render: the new core's widget list prunes the widgets it no longer has, its
// trees replace the old ones in place, and its first message clears the banner. There is no replay protocol.
package session

import "core:strings"
import "core:sync"
import "../retained"
import wire "../wire"

// Core_Change is the supervisor changing state. reason is the inbox's own copy.
Core_Change :: struct {
	state:  retained.Core_State,
	reason: string,
}

@(private)
Item :: union {
	wire.Message,
	Core_Change,
}

Inbox :: struct {
	lock:     sync.Mutex,
	pending:  [dynamic]Item,
	// received counts every widget message ever pushed, so a test can tell a frame drawn from what the shell already held
	// from one that needed the core.
	received: int,
}

destroy :: proc(i: ^Inbox) {
	for item in i.pending {
		discard(item)
	}
	delete(i.pending)
}

// push takes msg, which must be a widget message, from any thread.
push :: proc(i: ^Inbox, msg: wire.Message) {
	sync.guard(&i.lock)
	append(&i.pending, msg)
	i.received += 1
}

// push_core_change takes the supervisor's restarting or down state from any thread. reason is copied.
// A connected wire is not pushed: the banner stays until the new core's launch render arrives and apply clears it.
push_core_change :: proc(i: ^Inbox, state: retained.Core_State, reason: string) {
	sync.guard(&i.lock)
	append(&i.pending, Core_Change{state = state, reason = strings.clone(reason)})
}

@(private)
discard :: proc(item: Item) {
	switch v in item {
	case wire.Message:
		wire.destroy(v)
	case Core_Change:
		delete(v.reason)
	}
}

received :: proc(i: ^Inbox) -> int {
	sync.guard(&i.lock)
	return i.received
}

// is_widget_message is whether apply handles msg.
is_widget_message :: proc(msg: wire.Message) -> bool {
	#partial switch _ in msg {
	case wire.Widget_Tree, wire.Widget_Removed, wire.Widget_List, wire.Widget_Stopped:
		return true
	}
	return false
}

// drain applies every pushed message to the store, on the store's thread, and reports whether any changed what it holds.
drain :: proc(i: ^Inbox, s: ^retained.Store) -> (changed: bool) {
	batch: [dynamic]Item
	defer delete(batch)
	{
		sync.guard(&i.lock)
		batch, i.pending = i.pending, batch
	}
	for item in batch {
		switch v in item {
		case wire.Message:
			changed |= apply(s, v)
		case Core_Change:
			changed |= retained.set_core_state(s, v.state, v.reason)
		}
		discard(item)
	}
	return
}

// apply is one widget message's effect on the store, and whether it changed anything.
// A tree the store rejects is dropped and the widget keeps what it had.
// Any message from the core means it is connected and sending its launch render, so a banner is cleared by it, and its
// widget list, which opens the launch render, is the whole set of widgets there are.
apply :: proc(s: ^retained.Store, msg: wire.Message) -> bool {
	reconnected := retained.core_state(s) != .Connected
	changed := apply_message(s, msg, prune = reconnected)
	if reconnected {
		changed |= retained.set_core_state(s, .Connected)
	}
	return changed
}

@(private)
apply_message :: proc(s: ^retained.Store, msg: wire.Message, prune: bool) -> bool {
	#partial switch m in msg {
	case wire.Widget_List:
		ids := make([]string, len(m.widgets), context.temp_allocator)
		for w, n in m.widgets {
			ids[n] = w.extension_id
		}
		retained.set_list(s, ids, prune)
		return true
	case wire.Widget_Tree:
		result, _ := retained.put(s, m.extension_id, m.tree)
		return result == .Stored
	case wire.Widget_Removed:
		return retained.remove(s, m.extension_id)
	case wire.Widget_Stopped:
		return retained.set_host_state(s, m.extension_id, .Stopped_Responding)
	}
	return false
}
