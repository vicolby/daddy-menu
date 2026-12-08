// Package retained is the shell's retained tree store: the last encoded view tree per widget.
// While a window is visible it diffs each new tree against what was last painted by key and hash, lays out the
// dirty subtrees when safe, otherwise the whole widget, and produces a draw list for the damaged region.
// While none is visible it only stores trees.
//
// The interface is put, get, the widget list, set_host_state, set_core_state, remove, the dirty-region query, and frame. It hides
// decoding, key and hash diffing, subtree layout, and damage computation. Widgets stack in one column in the order of
// the last widget list, the built-in column rule; a widget the list does not name follows the listed ones, ordered by id.
// A widget the list names before its first tree arrives holds the loading tree from the kit, so the column never has a
// blank where a widget is. set_host_state shows a host state until that widget's next tree.
// A column taller than the window scrolls with scroll_by, under the region above it, which stays in place.
// set_core_state shows a banner above the column while the core is restarting or down, and every widget keeps its last tree
// under it. The store outlives the wire, so a restarted core's launch render replaces trees in place: its widget list
// drops what the new core no longer has, and the banner clears once every listed widget has a launch result.
// A field of a widget takes the keyboard on a click and edits through lineedit, and a select opens a list of its options;
// both send their value to the widget as an input message, and neither runs a timer. See fields.odin.
// A store is used from one thread.
package retained

import "core:slice"
import "core:strings"
import abi "../abi"
import "../draw"
import "../images"
import "../kit"
import "../layout"

// Counters are what the store has done, for tests. They only grow.
Counters :: struct {
	puts:            int,
	// unchanged puts decoded successfully with the root hash the widget already had; they schedule no frame.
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
	// bytes is the tree that is laid out and painted, and view its decoding.
	bytes:  []byte,
	view:   abi.Tree,
	// source is the tree as the core sent it while bytes is that tree with a mark added, and nil while they are the same.
	source: []byte,
}

// Top is a region the shell owns above the column of widgets, as the header is. It is drawn by its owner, not from a
// view tree, so it takes no widget id and no hit goes to a widget from inside it. data is the owner's, and the store
// asks for the region's height and its ops each time it paints.
Top :: struct {
	data:   rawptr,
	// height is how tall the region is at the store's width. The column of widgets starts below it.
	height: proc(data: rawptr, width: f32) -> f32,
	// emit appends the region's ops, drawn at the top left of the window, width points wide.
	emit:   proc(data: rawptr, width: f32, list: ^draw.Draw_List),
}

// Entry is one widget. latest is the newest tree when pending; otherwise base is.
// base is the tree last painted and base_layout its layout, valid while painted.
@(private)
Entry :: struct {
	id:             string,
	armed, pressed: Maybe(u64),
	latest:      Held,
	pending:     bool,
	base:        Held,
	has_base:    bool,
	painted:     bool,
	// host is set while the widget's tree is one the shell made for a host state, not one the core sent.
	host:        Maybe(kit.Host_State),
	base_layout: layout.Tree,
	// y is the top of the widget in the column as last painted; next_* are the prepared next frame.
	y:           f32,
	next_y:      f32,
	next_layout: layout.Tree,
	next_ready:  bool,
	damage:      [dynamic]layout.Rect,

	launch_pending: bool,
	fields:         [dynamic]^Field_Edit,
}

// Core_State is the store's displayed state, which can lag the supervisor's connected wire until launch completes.
Core_State :: enum {
	Connected,
	Restarting,
	Down,
}

// BANNER is the id of the entry that holds the core banner. No widget has it, since an extension id is never empty.
@(private)
BANNER :: ""

Store :: struct {
	m:          layout.Measurer,
	// pictures decodes the bitmaps of image nodes. It is the caller's and nil until set_images, and an image node
	// without one draws as a placeholder.
	pictures:   ^images.Cache,
	core:       Core_State,
	width:      f32,
	// height is the window's, which the column scrolls in, and zero for a window as tall as the column.
	height:     f32,
	// scroll is how far the column is moved up under the region above it, at most scroll_max, which the last prepared
	// frame measured. scroll_painted is the scroll last painted.
	scroll:         f32,
	scroll_max:     f32,
	scroll_painted: f32,
	visible:    bool,
	pointer_x, pointer_y: f32,
	counters:   Counters,
	entries:    map[string]^Entry,
	// order is entries in column order: those the widget list names, in its order, then the rest by id.
	order:      [dynamic]^Entry,
	// listed is each id of the widget list and its position.
	listed:     map[string]int,
	// marks is the label of the badge each widget carries because its change is not decided yet. A mark outlives the
	// widget's tree, so a widget whose tree has not come yet is marked when it does.
	marks:      map[string]string,
	// reveal is the widget every prepared frame keeps in view, because it gained a mark, until the user scrolls or
	// another widget gains one, and empty for none.
	reveal:     string,
	// vacated is where removed widgets were painted, which the next frame clears.
	vacated:    [dynamic]layout.Rect,
	// force_full repaints everything in the next frame, as when a window comes back.
	force_full: bool,
	prepared:   bool,
	damage:     [dynamic]layout.Rect,

	awaiting_launch_list: bool,

	// top is the region above the column. top_dirty is that its content changed since it was painted, top_painted_h its
	// height as last painted, and top_drawn that it was painted at all.
	top:           Top,
	top_dirty:     bool,
	top_painted_h: f32,
	top_next_h:    f32,
	top_drawn:     bool,

	// sender takes the messages an edit of a field makes. focus is the field that has the keyboard, and menu the select
	// whose options are open, each nil for none. options is scratch for the frame being built.
	sender:        Sender,
	focus:         ^Field_Edit,
	menu:          ^Open_Menu,
	options:       [dynamic]string,
}

init :: proc(s: ^Store, m: layout.Measurer, width: f32) {
	s^ = Store {
		m     = m,
		width = sane_length(width),
	}
}

destroy :: proc(s: ^Store) {
	drop_focus(s)
	close_menu(s)
	delete(s.options)
	for e in s.order {
		destroy_fields(e)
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
	for id in s.listed {
		delete(id)
	}
	delete(s.listed)
	for id, label in s.marks {
		delete(id)
		delete(label)
	}
	delete(s.marks)
	delete(s.reveal)
	delete(s.vacated)
	delete(s.damage)
	s^ = {}
}

@(private)
release :: proc(h: ^Held) {
	abi.destroy(h.view)
	delete(h.bytes)
	delete(h.source)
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
// A widget showing a host state shows this tree from now on.
put :: proc(s: ^Store, widget: string, data: []byte) -> (result: Put_Result, err: abi.Decode_Error) {
	s.counters.puts += 1
	return install(s, widget, data, nil)
}

// install is put, for a tree from the core or one the shell made for a host state.
@(private)
install :: proc(s: ^Store, widget: string, data: []byte, host: Maybe(kit.Host_State)) -> (result: Put_Result, err: abi.Decode_Error) {
	owned := slice.clone(data)
	view, decode_err := abi.decode(owned)
	if decode_err.kind != .None {
		delete(owned)
		s.counters.rejected += 1
		return .Rejected, decode_err
	}
	// A widget whose change is not decided is drawn with its mark, from the tree the core sent. The core's own bytes stay
	// the source, so clearing the mark brings that tree back.
	source: []byte
	if label, marked := s.marks[widget]; marked {
		if bytes, ok := kit.marked_tree(view, label); ok {
			if with_mark, mark_err := abi.decode(bytes); mark_err.kind == .None {
				abi.destroy(view)
				source, owned, view = owned, bytes, with_mark
			} else {
				delete(bytes)
			}
		}
	}
	e, found := s.entries[widget]
	if found && root_hash(current(e)^) == view.nodes[0].hash {
		e.host = host
		abi.destroy(view)
		delete(owned)
		delete(source)
		s.counters.unchanged += 1
		return .Unchanged, {}
	}
	if !found {
		e = new(Entry)
		e.id = strings.clone(widget)
		s.entries[e.id] = e
		append(&s.order, e)
		sort_order(s)
	}
	if s.menu != nil && s.menu.widget == widget {
		close_menu(s)
	}
	if e.armed != nil && !button_unchanged(e, view) {
		if e.pressed != nil {
			s.force_full = true
		}
		e.armed, e.pressed = nil, nil
	}
	if e.pending {
		release(&e.latest)
	}
	e.latest = Held {
		bytes  = owned,
		view   = view,
		source = source,
	}
	e.host = host
	e.pending = true
	sync_fields(s, e, view)
	invalidate(s)
	return .Stored, {}
}

// set_list gives the column the order of ids, which replaces the previous list whole. A widget it names that has no
// tree yet shows the loading state until its first tree arrives, and a widget it no longer names that never had one is
// dropped. A widget with a tree that it does not name stays, after the listed ones, until remove, unless prune is set:
// then the list is a new core's whole set, and every widget it does not name is dropped.
set_list :: proc(s: ^Store, ids: []string, prune := false) {
	for id in s.listed {
		delete(id)
	}
	clear(&s.listed)
	for id, i in ids {
		if id not_in s.listed {
			s.listed[strings.clone(id)] = i
		}
	}
	order := slice.clone(s.order[:])
	defer delete(order)
	for e in order {
		if _, named := s.listed[e.id]; !named && e.id != BANNER && (prune || e.host == kit.Host_State.Loading) {
			remove(s, e.id)
		}
	}
	for id in ids {
		if id not_in s.entries {
			tree := kit.host_tree(.Loading, id)
			_, _ = install(s, id, tree, kit.Host_State.Loading)
			delete(tree)
		}
	}
	if prune && s.awaiting_launch_list {
		for e in s.order {
			e.launch_pending = e.id in s.listed
		}
		s.awaiting_launch_list = false
	}
	if prune {
		_ = finish_launch(s)
	}
	sort_order(s)
	s.force_full = true
	invalidate(s)
}

// set_host_state makes widget show state, in place of whatever tree it has, until its next tree. It reports whether the
// widget exists.
set_host_state :: proc(s: ^Store, widget: string, state: kit.Host_State) -> bool {
	if widget not_in s.entries {
		return false
	}
	tree := kit.host_tree(state, widget)
	defer delete(tree)
	_, _ = install(s, widget, tree, state)
	return true
}

// set_core_state tells the store what the supervisor says of the core, and reports whether that changed what it holds.
// Restarting and down put a banner above the widgets, and connected takes it away. reason says why the core is down.
set_core_state :: proc(s: ^Store, state: Core_State, reason := "") -> bool {
	if state != .Connected {
		for e in s.order {
			e.armed, e.pressed = nil, nil
		}
		end_input(s)
		for e in s.order {
			destroy_fields(e)
		}
	}
	s.core = state
	s.awaiting_launch_list = state != .Connected
	for e in s.order {
		e.launch_pending = false
	}
	switch state {
	case .Connected:
		return remove(s, BANNER)
	case .Restarting:
		return banner(s, .Restarting, "")
	case .Down:
		return banner(s, .Down, reason)
	}
	return false
}

launch_result :: proc(s: ^Store, widget: string) -> bool {
	e := s.entries[widget] or_return
	if !e.launch_pending {
		return false
	}
	e.launch_pending = false
	return finish_launch(s)
}

@(private)
finish_launch :: proc(s: ^Store) -> bool {
	if s.core == .Connected || s.awaiting_launch_list {
		return false
	}
	for e in s.order {
		if e.launch_pending {
			return false
		}
	}
	return set_core_state(s, .Connected)
}

@(private)
banner :: proc(s: ^Store, kind: kit.Core_Banner, reason: string) -> bool {
	tree := kit.banner_tree(kind, reason)
	defer delete(tree)
	result, _ := install(s, BANNER, tree, nil)
	return result == .Stored
}

// core_state is the last state set_core_state was given.
core_state :: proc(s: ^Store) -> Core_State {
	return s.core
}

// remove drops widget and its tree, and clears where it was painted in the next frame.
remove :: proc(s: ^Store, widget: string) -> bool {
	e := s.entries[widget] or_return
	if (s.focus != nil && s.focus.widget == widget) || (s.menu != nil && s.menu.widget == widget) {
		end_input(s)
	}
	if e.has_base {
		vacated := e.base_layout.nodes[0].rect
		vacated.y += e.y
		append(&s.vacated, vacated)
	}
	delete_key(&s.entries, widget)
	for other, i in s.order {
		if other == e {
			ordered_remove(&s.order, i)
			break
		}
	}
	destroy_fields(e)
	drop_next(e)
	release(&e.latest)
	release(&e.base)
	layout.destroy(e.base_layout)
	delete(e.damage)
	delete(e.id)
	free(e)
	invalidate(s)
	return true
}

// sort_order puts the entries in column order.
@(private)
sort_order :: proc(s: ^Store) {
	for i in 1 ..< len(s.order) {
		for j := i; j > 0 && before(s, s.order[j], s.order[j - 1]); j -= 1 {
			s.order[j], s.order[j - 1] = s.order[j - 1], s.order[j]
		}
	}
}

// before is whether a is above b in the column.
@(private)
before :: proc(s: ^Store, a, b: ^Entry) -> bool {
	if a.id == BANNER || b.id == BANNER {
		return a.id == BANNER && b.id != BANNER
	}
	rank_a, listed_a := s.listed[a.id]
	rank_b, listed_b := s.listed[b.id]
	switch {
	case listed_a && listed_b:
		return rank_a < rank_b
	case listed_a != listed_b:
		return listed_a
	}
	return strings.compare(a.id, b.id) < 0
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

// get returns the widget's newest tree as supplied to put. The bytes are valid until the next put for the widget.
get :: proc(s: ^Store, widget: string) -> (bytes: []byte, ok: bool) {
	e := s.entries[widget] or_return
	h := current(e)
	return source_of(h^), true
}

// source_of is the tree the core sent for h, without a mark.
@(private)
source_of :: proc(h: Held) -> []byte {
	return h.source if h.source != nil else h.bytes
}

// Mark is a badge a widget carries until its change is decided.
Mark :: struct {
	widget: string,
	label:  string,
}

// set_marks gives each widget in marks a badge saying its label, and takes the badge off every widget it does not name,
// and reports whether any widget's badge changed. marks replaces the previous ones whole, and its strings are copied.
// A widget's tree is drawn with its mark added, whether the tree is the core's or a host state's, and it is the core's tree
// that get returns. A mark for a widget that has no tree yet waits for its first one.
// The topmost widget that gains a mark is scrolled into view in the next frame the window shows, so the change the user
// is asked to keep or undo is in sight, and it stays in view as trees arrive and change until the user scrolls or another
// widget gains a mark. Losing its mark does not let it go, since Undo restores the widget the user was looking at. A
// mark that stays leaves the column where the user scrolled it.
set_marks :: proc(s: ^Store, marks: []Mark) -> (changed: bool) {
	next := make(map[string]string, context.temp_allocator)
	for m in marks {
		next[m.widget] = m.label
	}
	touched := make([dynamic]string, context.temp_allocator)
	for widget, label in s.marks {
		if now, kept := next[widget]; !kept || now != label {
			// The old marks are freed below, so the widget id is copied to outlive them.
			append(&touched, strings.clone(widget, context.temp_allocator))
		}
	}
	for widget, label in next {
		if before, had := s.marks[widget]; !had || before != label {
			append(&touched, widget)
		}
	}
	if len(touched) == 0 {
		return false
	}
	reveal, reveal_at := "", max(int)
	for widget, label in next {
		if before, had := s.marks[widget]; had && before == label {
			continue
		}
		// A widget without a tree yet counts as below every widget that has one.
		at := len(s.order)
		for e, i in s.order {
			if e.id == widget {
				at = i
				break
			}
		}
		if at < reveal_at || (at == reveal_at && widget < reveal) {
			reveal, reveal_at = widget, at
		}
	}
	if reveal != "" {
		delete(s.reveal)
		s.reveal = strings.clone(reveal)
	}
	for widget, label in s.marks {
		delete(widget)
		delete(label)
	}
	clear(&s.marks)
	for widget, label in next {
		s.marks[strings.clone(widget)] = strings.clone(label)
	}
	for widget in touched {
		e, found := s.entries[widget]
		if !found {
			continue
		}
		// Putting the core's own tree back through install is what adds or drops the mark, and it is the same path a
		// tree from the core takes, so the diff, the layout and the damage are the ones a changed tree gets.
		h := current(e)
		source := slice.clone(source_of(h^))
		_, _ = install(s, widget, source, e.host)
		delete(source)
	}
	return true
}

// widgets returns every widget id in column order, without the core banner. The slice is the caller's; the ids are the
// store's.
widgets :: proc(s: ^Store, allocator := context.allocator) -> []string {
	out := make([dynamic]string, 0, len(s.order), allocator)
	for e in s.order {
		if e.id != BANNER {
			append(&out, e.id)
		}
	}
	return out[:]
}

Summary :: struct {
	nodes:     int,
	root_hash: u64,
	bytes:     int,
	// pending is a tree that has not been painted yet.
	pending:   bool,
	// painted is whether any tree of the widget has been painted at the current width.
	painted:   bool,
	// host is the host state the widget shows, when its tree is the shell's own.
	host:      Maybe(kit.Host_State),
}

summary :: proc(s: ^Store, widget: string) -> (out: Summary, ok: bool) {
	e := s.entries[widget] or_return
	h := current(e)
	return Summary{nodes = len(h.view.nodes), root_hash = root_hash(h^), bytes = len(h.bytes), pending = e.pending, painted = e.painted, host = e.host}, true
}

// repaint asks the next frame to paint every widget in full.
// An incremental frame leaves pixels outside its damage untouched, so it omits nodes that are still showing.
repaint :: proc(s: ^Store) {
	s.force_full = true
	invalidate(s)
}

// set_visible tells the store whether any window is visible. A window coming back is painted in full from the
// retained trees, because nothing says what the window server kept.
set_visible :: proc(s: ^Store, visible: bool) {
	if s.visible == visible {
		return
	}
	if !visible {
		for e in s.order {
			e.armed, e.pressed = nil, nil
		}
	}
	s.visible = visible
	if !visible {
		end_input(s)
	}
	s.force_full = visible
	invalidate(s)
}

// set_images gives the store the cache that decodes the bitmaps of image nodes, which the caller keeps until the store is
// destroyed, or nil for none, so every image is a placeholder. Set it before the first frame: the store begins a cache
// frame with each of its own, so the bitmaps a draw list holds stay valid until the next one.
set_images :: proc(s: ^Store, pictures: ^images.Cache) {
	s.pictures = pictures
}

// set_width sets the width every widget is laid out in. A new width lays every widget out again in the next frame.
set_width :: proc(s: ^Store, width: f32) {
	next := sane_length(width)
	if s.width == next {
		return
	}
	close_menu(s)
	s.width = next
	for e in s.order {
		e.painted = false
	}
	s.force_full = true
	invalidate(s)
}

// set_height sets the height of the window the column of widgets scrolls in. Zero is a window as tall as the column,
// which then never scrolls.
set_height :: proc(s: ^Store, height: f32) {
	next := sane_length(height)
	if s.height == next {
		return
	}
	close_menu(s)
	s.height = next
	s.force_full = true
	invalidate(s)
}

// scroll_by moves the column of widgets delta points further along, so a positive delta shows what is below. It moves
// only while a window is visible and only as far as the column reaches past the window's bottom edge, keeping an inset
// under the last widget. It closes an open list first and reports whether the column moved. Closing the list can leave
// damage when the column stays put, and that damage still needs a frame.
scroll_by :: proc(s: ^Store, delta: f32) -> bool {
	if !s.visible || delta != delta {
		return false
	}
	close_menu(s)
	// The user moves the column from what the window shows, so a marked widget no longer holds it.
	delete(s.reveal)
	s.reveal = ""
	prepare(s)
	next := clamp(s.scroll + delta, 0, s.scroll_max)
	if next == s.scroll {
		return false
	}
	s.scroll = next
	// Moving the column changes where widgets are, not their layouts, so only the placement is prepared again.
	clear(&s.damage)
	s.prepared = false
	return true
}

// set_top puts region above the column of widgets, in place of the one there. A zero Top has none. The next frame lays
// the column out below it and paints it.
set_top :: proc(s: ^Store, region: Top) {
	close_menu(s)
	s.top = region
	s.top_dirty = true
	invalidate(s)
}

// top_changed tells the store the region above the column draws differently, or has another height, so the next frame
// paints it, and the column under it too when its height changed.
top_changed :: proc(s: ^Store) {
	close_menu(s)
	s.top_dirty = true
	invalidate(s)
}

// in_top reports whether a point of the window is inside the region above the column.
in_top :: proc(s: ^Store, x, y: f32) -> bool {
	return s.top.height != nil && x >= 0 && x < s.width && y >= 0 && y < top_height(s)
}

@(private)
top_height :: proc(s: ^Store) -> f32 {
	if s.top.height == nil {
		return 0
	}
	return max(s.top.height(s.top.data, s.width), 0)
}

// has_pending reports whether a frame would have anything to do.
has_pending :: proc(s: ^Store) -> bool {
	if !s.visible {
		return false
	}
	if len(s.vacated) > 0 {
		return true
	}
	if s.force_full {
		return len(s.order) > 0 || s.top.emit != nil
	}
	if s.top_dirty || top_height(s) != s.top_painted_h || s.scroll != s.scroll_painted {
		return true
	}
	for e in s.order {
		if e.pending || !e.painted {
			return true
		}
	}
	return false
}

// sane_length is length, or zero when it is negative or not finite, as layout treats a width.
@(private)
sane_length :: proc(length: f32) -> f32 {
	return length if length > 0 && length < max(f32) else 0
}
