// Package session carries the core's widget messages to the retained store.
// The supervisor delivers them on its own thread and the store lives on the thread that paints, so an Inbox is the
// handoff: the supervisor pushes, and the store's thread drains and applies. The shell and the test driver share it.
package session

import "core:sync"
import "../retained"
import wire "../wire"

Inbox :: struct {
	lock:     sync.Mutex,
	pending:  [dynamic]wire.Message,
	// received counts every widget message ever pushed, so a test can tell a frame drawn from what the shell already held
	// from one that needed the core.
	received: int,
}

destroy :: proc(i: ^Inbox) {
	for msg in i.pending {
		wire.destroy(msg)
	}
	delete(i.pending)
}

// push takes msg, which must be a widget message, from any thread.
push :: proc(i: ^Inbox, msg: wire.Message) {
	sync.guard(&i.lock)
	append(&i.pending, msg)
	i.received += 1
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
	batch: [dynamic]wire.Message
	defer delete(batch)
	{
		sync.guard(&i.lock)
		batch, i.pending = i.pending, batch
	}
	for msg in batch {
		changed |= apply(s, msg)
		wire.destroy(msg)
	}
	return
}

// apply is one widget message's effect on the store, and whether it changed anything.
// A tree the store rejects is dropped and the widget keeps what it had.
apply :: proc(s: ^retained.Store, msg: wire.Message) -> bool {
	#partial switch m in msg {
	case wire.Widget_List:
		ids := make([]string, len(m.widgets), context.temp_allocator)
		for w, n in m.widgets {
			ids[n] = w.extension_id
		}
		retained.set_list(s, ids)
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
