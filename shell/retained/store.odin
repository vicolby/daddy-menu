// Package retained is the shell's retained tree store: the last view tree per widget, as it came over the wire.
// While a window is visible it diffs each new tree against what was last painted by key and hash, lays out only the
// dirty subtrees, and produces a draw list for the damaged region. While none is visible it only stores trees.
//
// The interface is put, get, the dirty-region query, and frame. It hides decoding, key and hash diffing, subtree
// layout, and damage computation. Widgets stack in one column ordered by id, the built-in column rule.
// A store is used from one thread.
package retained

import "core:slice"
import "core:strings"
import abi "../abi"
import "../layout"

// Counters are what the store has done, for tests and the development-only stats view. They only grow.
Counters :: struct {
	puts:            int,
	// unchanged puts carried the root hash the widget already had and cost nothing else.
	unchanged:       int,
	// rejected puts failed to decode and left the widget's tree as it was.
	rejected:        int,
	full_layouts:    int,
	subtree_layouts: int,
	nodes_laid_out:  int,
	// frames counts frames that had damage to paint.
	frames:          int,
	ops:             int,
}

// Held is one decoded tree and the bytes it aliases, which the store owns.
@(private)
Held :: struct {
	bytes: []byte,
	view:  abi.Tree,
}

// Entry is one widget. latest is the newest tree when pending; otherwise base is.
// base is the tree last painted and base_layout its layout, valid while painted.
@(private)
Entry :: struct {
	id:          string,
	latest:      Held,
	pending:     bool,
	base:        Held,
	has_base:    bool,
	painted:     bool,
	base_layout: layout.Tree,
	// y is the top of the widget in the column as last painted; next_* are the prepared next frame.
	y:           f32,
	next_y:      f32,
	next_layout: layout.Tree,
	next_ready:  bool,
	damage:      [dynamic]layout.Rect,
}

Store :: struct {
	m:          layout.Measurer,
	width:      f32,
	visible:    bool,
	counters:   Counters,
	entries:    map[string]^Entry,
	// order is entries sorted by id.
	order:      [dynamic]^Entry,
	// force_full repaints everything in the next frame, as when a window comes back.
	force_full: bool,
	prepared:   bool,
	damage:     [dynamic]layout.Rect,
}

init :: proc(s: ^Store, m: layout.Measurer, width: f32) {
	s^ = Store {
		m     = m,
		width = sane_width(width),
	}
}

destroy :: proc(s: ^Store) {
	for e in s.order {
		drop_next(e)
		release(&e.latest)
		release(&e.base)
		layout.destroy(e.base_layout)
		delete(e.damage)
		delete(e.id)
		free(e)
	}
	delete(s.order)
	delete(s.entries)
	delete(s.damage)
	s^ = {}
}

@(private)
release :: proc(h: ^Held) {
	abi.destroy(h.view)
	delete(h.bytes)
	h^ = {}
}

@(private)
drop_next :: proc(e: ^Entry) {
	if e.next_ready {
		layout.destroy(e.next_layout)
		e.next_layout = {}
		e.next_ready = false
	}
	clear(&e.damage)
}

@(private)
invalidate :: proc(s: ^Store) {
	for e in s.order {
		drop_next(e)
	}
	clear(&s.damage)
	s.prepared = false
}

Put_Result :: enum {
	// Stored: the tree is the widget's newest.
	Stored,
	// Unchanged: the root hash is the one the widget already has, so nothing was stored.
	Unchanged,
	// Rejected: the bytes are not a valid view tree, so the widget keeps the tree it had.
	Rejected,
}

// put stores data as widget's newest tree. data is copied.
put :: proc(s: ^Store, widget: string, data: []byte) -> (result: Put_Result, err: abi.Decode_Error) {
	s.counters.puts += 1
	owned := slice.clone(data)
	view, decode_err := abi.decode(owned)
	if decode_err.kind != .None {
		delete(owned)
		s.counters.rejected += 1
		return .Rejected, decode_err
	}
	e, found := s.entries[widget]
	if found && root_hash(current(e)^) == view.nodes[0].hash {
		abi.destroy(view)
		delete(owned)
		s.counters.unchanged += 1
		return .Unchanged, {}
	}
	if !found {
		e = new(Entry)
		e.id = strings.clone(widget)
		s.entries[e.id] = e
		at, _ := slice.binary_search_by(s.order[:], e.id, proc(e: ^Entry, id: string) -> slice.Ordering {
			return slice.Ordering(strings.compare(e.id, id))
		})
		inject_at(&s.order, at, e)
	}
	if e.pending {
		release(&e.latest)
	}
	e.latest = Held {
		bytes = owned,
		view  = view,
	}
	e.pending = true
	invalidate(s)
	return .Stored, {}
}

// current is the newest tree the widget has: the pending one, else the painted one.
@(private)
current :: proc(e: ^Entry) -> ^Held {
	return &e.latest if e.pending else &e.base
}

@(private)
root_hash :: proc(h: Held) -> u64 {
	if len(h.view.nodes) == 0 {
		return 0
	}
	return h.view.nodes[0].hash
}

// get returns the widget's newest tree as it came over the wire. The bytes are valid until the next put for the widget.
get :: proc(s: ^Store, widget: string) -> (bytes: []byte, ok: bool) {
	e := s.entries[widget] or_return
	return current(e).bytes, true
}

// widgets returns every widget id in column order. The slice is the caller's; the ids are the store's.
widgets :: proc(s: ^Store, allocator := context.allocator) -> []string {
	out := make([]string, len(s.order), allocator)
	for e, i in s.order {
		out[i] = e.id
	}
	return out
}

Summary :: struct {
	nodes:     int,
	root_hash: u64,
	bytes:     int,
	// pending is a tree that has not been painted yet.
	pending:   bool,
	// painted is whether any tree of the widget has been painted at the current width.
	painted:   bool,
}

summary :: proc(s: ^Store, widget: string) -> (out: Summary, ok: bool) {
	e := s.entries[widget] or_return
	h := current(e)
	return Summary{nodes = len(h.view.nodes), root_hash = root_hash(h^), bytes = len(h.bytes), pending = e.pending, painted = e.painted}, true
}

// set_visible tells the store whether any window is visible. A window coming back is painted in full from the
// retained trees, because nothing says what the window server kept.
set_visible :: proc(s: ^Store, visible: bool) {
	if s.visible == visible {
		return
	}
	s.visible = visible
	s.force_full = visible
	invalidate(s)
}

// set_width sets the width every widget is laid out in. A new width lays every widget out again in the next frame.
set_width :: proc(s: ^Store, width: f32) {
	next := sane_width(width)
	if s.width == next {
		return
	}
	s.width = next
	for e in s.order {
		e.painted = false
		layout.destroy(e.base_layout)
		e.base_layout = {}
	}
	s.force_full = true
	invalidate(s)
}

// has_pending reports whether a frame would have anything to do.
has_pending :: proc(s: ^Store) -> bool {
	if !s.visible {
		return false
	}
	if s.force_full {
		return len(s.order) > 0
	}
	for e in s.order {
		if e.pending || !e.painted {
			return true
		}
	}
	return false
}

// sane_width is width, or zero when it is negative or not finite, as layout treats it.
@(private)
sane_width :: proc(width: f32) -> f32 {
	return width if width > 0 && width < max(f32) else 0
}
