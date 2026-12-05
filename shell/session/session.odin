// Package session carries the core's widget messages, and the supervisor's state, to the retained store.
// The supervisor delivers them on its own thread and the store lives on the thread that paints, so an Inbox is the
// handoff: the supervisor pushes, and the store's thread drains and applies. The shell and the test driver share it.
//
// The store outlives the wire. A core that is restarting or down puts a banner over the widgets, which keep their last
// trees, and a reconnect is a fresh launch render: the new core's widget list prunes the widgets it no longer has, its
// trees replace the old ones in place, and the banner clears once every listed widget has a launch result. There is no replay protocol.
package session

import "core:strings"
import "core:sync"
import "../changebar"
import "../composer"
import "../kit"
import "../popover"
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

request_quit :: proc(i: ^Inbox, s: ^retained.Store, c: ^composer.Composer, b: ^changebar.Bar, p: ^popover.Popover) -> bool {
	drain(i, s, c, b)
	if composer.state(c) != .Idle {
		composer.quit_refused(c)
	} else if changebar.phase(b) == .Pending || changebar.phase(b) == .Acting {
		changebar.quit_refused(b)
	} else {
		return true
	}
	popover.open(p)
	return false
}

// is_widget_message is whether apply handles msg.
is_widget_message :: proc(msg: wire.Message) -> bool {
	#partial switch _ in msg {
	case wire.Widget_Tree, wire.Widget_Removed, wire.Widget_List, wire.Widget_Stopped:
		return true
	}
	return false
}

// is_core_message is whether msg is one the shell takes from the core: a widget message, a turn's status or result, or
// the answer to a Keep or an Undo.
is_core_message :: proc(msg: wire.Message) -> bool {
	return is_widget_message(msg) || composer.is_turn_message(msg) || changebar.is_message(msg)
}

// drain applies every pushed message to the store, a turn's messages to the composer, and a turn's result and the
// answers to Keep and Undo to the Keep/Undo bar, on the store's thread, and reports whether any changed what any holds.
// A core that restarts or goes down ends the turn the composer was waiting on, since that turn's result will not come,
// and ends the bar's decision, since the core's change session went with it. Without a composer or a bar, their messages
// are dropped.
drain :: proc(i: ^Inbox, s: ^retained.Store, c: ^composer.Composer = nil, b: ^changebar.Bar = nil) -> (changed: bool) {
	batch: [dynamic]Item
	defer delete(batch)
	{
		sync.guard(&i.lock)
		batch, i.pending = i.pending, batch
	}
	for item in batch {
		switch v in item {
		case wire.Message:
			bar_message, turn_message := changebar.is_message(v), composer.is_turn_message(v)
			if turn_message && c != nil {
				changed |= composer.apply(c, v)
			}
			if bar_message && b != nil {
				changed |= changebar.apply(b, v)
			}
			if !bar_message && !turn_message {
				changed |= apply(s, v)
			}
		case Core_Change:
			changed |= retained.set_core_state(s, v.state, v.reason)
			if c != nil && v.state != .Connected && composer.state(c) != .Idle {
				composer.core_lost(c)
				changed = true
			}
			if b != nil && v.state != .Connected {
				changed |= changebar.core_lost(b)
			}
		}
		discard(item)
	}
	if b != nil {
		changed |= mark_widgets(s, b)
	}
	return
}

// mark_widgets makes the store's badges the open change session's: the widgets it created or changed say they are not kept
// yet, until the bar decides. The bar is the one place that knows the session, and nothing the core said about a widget
// carries the mark, so the marks follow the bar's phase and never what an extension rendered.
@(private)
mark_widgets :: proc(s: ^retained.Store, b: ^changebar.Bar) -> bool {
	widgets := changebar.widget_marks(b)
	marks := make([]retained.Mark, len(widgets), context.temp_allocator)
	for w, n in widgets {
		label := kit.NOT_KEPT_NEW if w.mark == .New else kit.NOT_KEPT_EDITED
		marks[n] = {widget = w.id, label = label}
	}
	return retained.set_marks(s, marks)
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
		retained.set_list(s, ids, prune = retained.core_state(s) != .Connected)
		return true
	case wire.Widget_Tree:
		result, _ := retained.put(s, m.extension_id, m.tree)
		if result == .Rejected {
			return false
		}
		completed := retained.launch_result(s, m.extension_id)
		return result == .Stored || completed
	case wire.Widget_Removed:
		completed := retained.launch_result(s, m.extension_id)
		removed := retained.remove(s, m.extension_id)
		return removed || completed
	case wire.Widget_Stopped:
		changed := retained.set_host_state(s, m.extension_id, .Stopped_Responding)
		completed := retained.launch_result(s, m.extension_id)
		return changed || completed
	}
	return false
}
