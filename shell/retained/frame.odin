package retained

import "core:math"
import abi "../abi"
import "../draw"
import "../images"
import "../kit"
import "../layout"
import "../tokens"

// MAX_DAMAGE_RECTS is how many damage rects a frame keeps before it paints their bounding box instead.
@(private)
MAX_DAMAGE_RECTS :: 16

// dirty_region returns logical damage in window coordinates, before frame aligns it to backing pixels, doing the
// diff and layout it needs. It is empty while no window is visible. The slice is valid until the next call into the store.
dirty_region :: proc(s: ^Store) -> []layout.Rect {
	prepare(s)
	return s.damage[:]
}

// frame builds the draw list for the damage, makes what it describes the painted state, and reports whether there is
// anything to paint. While no window is visible it does nothing, so trees received then wait for the window.
// list is cleared first. A painter clears damage to the window background before it paints the ops.
// scale must be positive and finite and match the painter's backing pixels per point. Damage rounds outward to that
// pixel grid before ops are selected, so unchanged neighbors contributing to the rounded region are included.
frame :: proc(s: ^Store, list: ^draw.Draw_List, scale: f32 = 1) -> bool {
	draw.clear(list)
	if !s.visible {
		return false
	}
	assert(scale > 0 && scale < max(f32))
	if s.pictures != nil {
		// What the last frame's painter read may be evicted now, and what this frame reads stays until the next.
		images.begin_frame(s.pictures)
	}
	prepare(s)
	for r in s.damage {
		x0 := math.floor(r.x * scale) / scale
		y0 := math.floor(r.y * scale) / scale
		x1 := math.ceil((r.x + r.w) * scale) / scale
		y1 := math.ceil((r.y + r.h) * scale) / scale
		append(&list.damage, layout.Rect{x0, y0, x1 - x0, y1 - y0})
	}
	merge_damage(&list.damage)
	if len(list.damage) > 0 {
		if s.top.emit != nil && touches(layout.Rect{0, 0, s.width, s.top_next_h}, list.damage[:]) {
			s.top.emit(s.top.data, s.width, list)
		}
		column, bounded := column_rect(s, s.top_next_h)
		for e in s.order {
			emit_entry(s, e, list.damage[:], list, column if bounded else nil)
		}
		if menu, _, open := menu_view(s); open && touches(menu.rect, list.damage[:]) {
			kit.emit_menu(s.m, menu, list)
		}
		if edge, shown := scroll_edge(s, s.top_next_h); shown && touches(edge, list.damage[:]) {
			append(&list.ops, draw.Quad{rect = edge, fill = .Card_Border, clip = column})
		}
		s.counters.frames += 1
		s.counters.ops += len(list.ops)
	}
	commit(s)
	return len(list.damage) > 0
}

// paint is frame followed by handing a non-empty draw list to painter.
paint :: proc(s: ^Store, painter: draw.Painter, scale: f32 = 1) -> bool {
	list: draw.Draw_List
	defer draw.destroy(&list)
	if !frame(s, &list, scale) {
		return false
	}
	painter.paint(painter.data, list)
	return true
}

// prepare lays out every widget that needs it and computes the damage, once per change.
@(private)
prepare :: proc(s: ^Store) {
	if s.prepared || !s.visible {
		return
	}
	s.prepared = true
	clear(&s.damage)
	top := top_height(s)
	s.top_next_h = top
	column, bounded := column_rect(s, top)
	// The column's damage is cut to the window under the region above it, so a widget scrolled out of view paints nothing.
	add_damage :: proc(s: ^Store, r, column: layout.Rect, bounded: bool) {
		append(&s.damage, intersect(r, column) if bounded else r)
	}
	for r in s.vacated {
		add_damage(s, r, column, bounded)
	}
	if s.top.emit != nil || s.top_drawn {
		if s.force_full || s.top_dirty || top != s.top_painted_h {
			append(&s.damage, layout.Rect{0, 0, s.width, max(top, s.top_painted_h)})
		}
	}
	// How far the column can scroll depends on its height, so every widget is laid out before any is placed.
	extent: f32
	reveal_y, reveal_h: f32
	revealing := false
	for e, i in s.order {
		prepare_entry(s, e)
		if s.reveal != "" && e.id == s.reveal {
			reveal_y, reveal_h, revealing = extent, layout_of(e).nodes[0].rect.h, true
		}
		extent += layout_of(e).nodes[0].rect.h
		if i < len(s.order) - 1 {
			extent += tokens.GAP
		}
	}
	s.scroll_max = max(top + extent + tokens.POPOVER_INSET - s.height, 0) if s.height > 0 && len(s.order) > 0 else 0
	// A widget that gained a mark comes into view with the least movement, its top first when it is taller than the
	// window, and keeps the inset the column ends with under it. It stays in view as trees change until the user scrolls.
	if revealing {
		shown := s.height - top - tokens.POPOVER_INSET
		if reveal_y < s.scroll {
			s.scroll = reveal_y
		} else if reveal_y + reveal_h > s.scroll + shown {
			s.scroll = min(reveal_y, reveal_y + reveal_h - shown)
		}
	}
	s.scroll = clamp(s.scroll, 0, s.scroll_max)
	// The hairline at the column's top shows only while the column is scrolled, so a scroll or a move of the column's
	// top repaints its strip, where it was and where it goes.
	if bounded && (s.force_full || s.scroll != s.scroll_painted || top != s.top_painted_h) {
		add_damage(s, layout.Rect{0, top, s.width, tokens.SCROLL_EDGE}, column, bounded)
		add_damage(s, layout.Rect{0, s.top_painted_h, s.width, tokens.SCROLL_EDGE}, column, bounded)
	}
	y := top - s.scroll
	for e, i in s.order {
		h := layout_of(e).nodes[0].rect.h
		e.next_y = y
		if s.menu != nil && s.menu.widget == e.id {
			nodes := layout_of(e).nodes
			at, found := node_index(current(e).view, s.menu.key)
			next_anchor: layout.Rect
			placed := !e.pending && found && at < len(nodes)
			if placed {
				next_anchor = nodes[at].rect
				next_anchor.y += e.next_y
			}
			if menu, anchor, open := menu_view(s); open && (!placed || next_anchor != anchor) {
				add_damage(s, menu.rect, column, bounded)
				add_damage(s, anchor, column, bounded)
				drop_menu(s)
			} else if !placed {
				drop_menu(s)
			}
		}
		pressed_changed := false
		if key, armed := e.armed.?; armed {
			pressed: Maybe(u64)
			if in_column(s, top, s.pointer_y) {
				if at, hit := node_at(layout_of(e), e.next_y, s.pointer_x, s.pointer_y); hit && current(e).view.nodes[at].key == key {
					pressed = key
				}
			}
			pressed_changed = e.pressed != pressed
			e.pressed = pressed
		}
		old_h := e.base_layout.nodes[0].rect.h if e.has_base else 0
		if s.force_full || !e.painted || e.next_y != e.y || h != old_h || pressed_changed {
			if e.has_base {
				old_rect := e.base_layout.nodes[0].rect
				old_rect.y += e.y
				add_damage(s, old_rect, column, bounded)
			}
			next_rect := layout_of(e).nodes[0].rect
			next_rect.y += e.next_y
			add_damage(s, next_rect, column, bounded)
		} else {
			for r in e.damage {
				add_damage(s, layout.Rect{r.x, r.y + e.next_y, r.w, r.h}, column, bounded)
			}
		}
		y += h
		if i < len(s.order) - 1 {
			y += tokens.GAP
		}
	}
	merge_damage(&s.damage)
}

// column_rect is the part of the window the column of widgets shows in, under a top region top points tall. It is
// unbounded, and false, while the store has no window height.
@(private)
column_rect :: proc(s: ^Store, top: f32) -> (rect: layout.Rect, bounded: bool) {
	if s.height <= 0 {
		return
	}
	return layout.Rect{0, top, s.width, max(s.height - top, 0)}, true
}

// scroll_edge is the hairline across the window at the top of the column under a top region top points tall, and
// whether it shows: only while the column is scrolled, so a widget is cut under the region.
@(private)
scroll_edge :: proc(s: ^Store, top: f32) -> (edge: layout.Rect, shown: bool) {
	_, bounded := column_rect(s, top)
	return layout.Rect{0, top, s.width, tokens.SCROLL_EDGE}, bounded && s.scroll > 0
}

// in_column is whether a window y is where the column shows, under a top region top points tall.
@(private)
in_column :: proc(s: ^Store, top, y: f32) -> bool {
	return y >= top && (s.height <= 0 || y < s.height)
}

@(private)
layout_of :: proc(e: ^Entry) -> layout.Tree {
	return e.next_layout if e.next_ready else e.base_layout
}

// prepare_entry gives e its next layout, and its damage in its own coordinates, when it changed.
@(private)
prepare_entry :: proc(s: ^Store, e: ^Entry) {
	if e.next_ready || (e.painted && !e.pending) {
		return
	}
	clear(&e.damage)
	view := current(e).view
	if !(e.painted && e.pending) {
		full_layout(s, e, view)
		append(&e.damage, e.next_layout.nodes[0].rect)
		return
	}
	d := diff_trees(e.base.view, view)
	defer diff_destroy(&d)
	if next, ok := splice_layout(s, e, &d); ok {
		e.next_layout, e.next_ready = next, true
	} else {
		full_layout(s, e, view)
	}
	damage_of(e, &d)
}

// full_layout lays the whole tree out in the widget column, which is inset from the window edge like the composer and
// the Keep/Undo bar. A splice keeps that inset because it places subtrees by the rects of this layout.
@(private)
full_layout :: proc(s: ^Store, e: ^Entry, view: abi.Tree) {
	next, err := layout.layout(view, max(s.width - 2 * tokens.POPOVER_INSET, 0), s.m)
	if err != nil {
		panic("retained: out of memory laying out a tree")
	}
	for &node in next.nodes {
		node.rect.x += tokens.POPOVER_INSET
	}
	for &run in next.runs {
		run.x += tokens.POPOVER_INSET
	}
	e.next_layout, e.next_ready = next, true
	s.counters.full_layouts += 1
	s.counters.nodes_laid_out += len(view.nodes)
}

// can_splice is whether a dirty root's new layout can replace its old one without moving anything else.
// A box, column, or card gives its children their width, so a subtree that keeps its height moves nothing, unless an
// ancestor is a row, which shares its width by what its children ask for.
// Table descendants also require the enclosing table's column alignment, overflow, and header context.
@(private)
can_splice :: proc(d: ^Diff, old, new: abi.Tree, root: int) -> bool {
	if root == 0 {
		return false
	}
	o, found := d.old[new.nodes[root].key]
	if !found || o != root || subtree_end(old, o) != subtree_end(new, root) {
		return false
	}
	if old.nodes[o].kind == .Image || new.nodes[root].kind == .Image {
		return false
	}
	for p := new.nodes[root].parent; p != abi.ROOT_PARENT; p = new.nodes[p].parent {
		if new.nodes[p].kind == .Row || new.nodes[p].kind == .Table {
			return false
		}
	}
	return true
}

// splice_layout lays out only the dirty subtrees and carries every other node over from the painted layout.
// It reports false when that would be wrong, and the caller lays the whole tree out.
@(private)
splice_layout :: proc(s: ^Store, e: ^Entry, d: ^Diff) -> (out: layout.Tree, ok: bool) {
	old, new := e.base.view, e.latest.view
	base := e.base_layout
	if len(old.nodes) != len(new.nodes) || len(base.nodes) != len(new.nodes) {
		return
	}
	if base.nodes[0].rect.w > max(s.width - 2 * tokens.POPOVER_INSET, 0) {
		return
	}
	n := len(new.nodes)
	subs := make([]layout.Tree, len(d.dirty))
	defer {
		for sub in subs {
			layout.destroy(sub)
		}
		delete(subs)
	}
	owner := make([]int, n)
	defer delete(owner)
	for i in 0 ..< n {
		owner[i] = -1
	}
	for root, k in d.dirty {
		if !can_splice(d, old, new, root) || base.nodes[root].rect.w <= 0 {
			return
		}
		end := subtree_end(new, root)
		view := sub_view(new, root, end)
		sub, err := layout.layout(view, base.nodes[root].rect.w, s.m)
		delete(view.nodes)
		if err != nil {
			panic("retained: out of memory laying out a subtree")
		}
		s.counters.subtree_layouts += 1
		s.counters.nodes_laid_out += len(sub.nodes)
		subs[k] = sub
		if sub.nodes[0].rect.w != base.nodes[root].rect.w || sub.nodes[0].rect.h != base.nodes[root].rect.h {
			return
		}
		for i in root ..< end {
			owner[i] = k
		}
	}

	nodes := make([]layout.Node, n)
	runs := make([dynamic]layout.Text_Run, 0, len(base.runs))
	defer if !ok {
		delete(nodes)
		delete(runs)
	}
	for i in 0 ..< n {
		nodes[i] = base.nodes[i]
		nodes[i].first_run = len(runs)
		if owner[i] >= 0 {
			root := d.dirty[owner[i]]
			sub := subs[owner[i]]
			sn := sub.nodes[i - root]
			origin := base.nodes[root].rect
			nodes[i].rect = {sn.rect.x + origin.x, sn.rect.y + origin.y, sn.rect.w, sn.rect.h}
			nodes[i].run_count = sn.run_count
			nodes[i].lead = sn.lead
			for run in sub.runs[sn.first_run:][:sn.run_count] {
				moved := run
				moved.node = i
				moved.x += origin.x
				moved.y += origin.y
				moved.baseline += origin.y
				append(&runs, moved)
			}
			continue
		}
		for run in base.runs[base.nodes[i].first_run:][:base.nodes[i].run_count] {
			moved := run
			moved.text = rebase_text(old, run, new, i) or_return
			append(&runs, moved)
		}
	}
	if _, err := shrink(&runs); err != nil {
		return
	}
	return layout.Tree{nodes = nodes, runs = runs[:]}, true
}

// rebase_text finds in the new tree the text a run of node i showed in the old one. A clean node has the same text, at
// another address, so the run keeps its place in the node's text.
// Host-owned runs follow layout.Text_Run's lifetime contract and need no rebasing.
@(private)
rebase_text :: proc(old: abi.Tree, run: layout.Text_Run, new: abi.Tree, i: int) -> (out: string, ok: bool) {
	text := run.text
	if text == "" || run.style == .Icon {
		return text, true
	}
	// A card's time is its own prop, set in the label style; every other run is set from the node's text.
	id := abi.Prop_Id.Text
	if old.nodes[i].kind == .Card && run.style == .Label {
		id = .Time
	}
	was, now := text_of(old, i, id), text_of(new, i, id)
	offset := int(uintptr(raw_data(text)) - uintptr(raw_data(was)))
	if offset < 0 || offset + len(text) > len(now) {
		return
	}
	return now[offset:][:len(text)], true
}

@(private)
text_of :: proc(tree: abi.Tree, i: int, id := abi.Prop_Id.Text) -> string {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if prop.id == id {
			if text, ok := prop.value.(string); ok {
				return text
			}
		}
	}
	return ""
}

// sub_view is the subtree of tree[root:end] as a tree of its own. It shares props with tree; the caller frees nodes.
@(private)
sub_view :: proc(tree: abi.Tree, root, end: int) -> abi.Tree {
	nodes := make([]abi.Node, end - root)
	for &node, k in nodes {
		node = tree.nodes[root + k]
		node.parent = abi.ROOT_PARENT if k == 0 else node.parent - u32(root)
	}
	return abi.Tree{major = tree.major, minor = tree.minor, nodes = nodes, props = tree.props}
}

// damage_of sets e's damage from the old and new layouts: the topmost nodes that are new, have dirty content, or moved.
// A removed node's parent has a different child list, so the parent is dirty and its old rect covers the node.
@(private)
damage_of :: proc(e: ^Entry, d: ^Diff) {
	new := e.latest.view
	next, base := e.next_layout, e.base_layout
	n := len(new.nodes)
	covered := make([]bool, n)
	defer delete(covered)
	dirty := make([]bool, n)
	defer delete(dirty)
	for i in d.dirty {
		dirty[i] = true
	}
	for i in 0 ..< n {
		if i > 0 && covered[new.nodes[i].parent] {
			covered[i] = true
			continue
		}
		rect := next.nodes[i].rect
		o, found := d.old[new.nodes[i].key]
		if found && !dirty[i] && base.nodes[o].rect == rect {
			continue
		}
		covered[i] = true
		if found {
			rect = union_rect(rect, base.nodes[o].rect)
		}
		append(&e.damage, rect)
	}
}

@(private)
union_rect :: proc(a, b: layout.Rect) -> layout.Rect {
	x0, y0 := min(a.x, b.x), min(a.y, b.y)
	x1, y1 := max(a.x + a.w, b.x + b.w), max(a.y + a.h, b.y + b.h)
	return {x0, y0, x1 - x0, y1 - y0}
}

// intersect is the part of a inside b, empty when they do not overlap.
@(private)
intersect :: proc(a, b: layout.Rect) -> layout.Rect {
	x0, y0 := max(a.x, b.x), max(a.y, b.y)
	x1, y1 := min(a.x + a.w, b.x + b.w), min(a.y + a.h, b.y + b.h)
	return {x0, y0, max(x1 - x0, 0), max(y1 - y0, 0)}
}

@(private)
contains_rect :: proc(outer, inner: layout.Rect) -> bool {
	return outer.x <= inner.x && outer.y <= inner.y && outer.x + outer.w >= inner.x + inner.w && outer.y + outer.h >= inner.y + inner.h
}

@(private)
overlaps :: proc(a, b: layout.Rect) -> bool {
	return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
}

// merge_damage drops empty rects and rects inside another, and past MAX_DAMAGE_RECTS keeps only the bounding box.
@(private)
merge_damage :: proc(rects: ^[dynamic]layout.Rect) {
	kept := 0
	for r in rects {
		if r.w <= 0 || r.h <= 0 {
			continue
		}
		rects[kept] = r
		kept += 1
	}
	resize(rects, kept)
	if kept > MAX_DAMAGE_RECTS {
		all := rects[0]
		for r in rects[1:] {
			all = union_rect(all, r)
		}
		clear(rects)
		append(rects, all)
		return
	}
	kept = 0
	for r, i in rects {
		inside := false
		for q, j in rects {
			if i != j && contains_rect(q, r) && (q != r || j < i) {
				inside = true
				break
			}
		}
		if !inside {
			rects[kept] = r
			kept += 1
		}
	}
	resize(rects, kept)
}

// commit makes the prepared frame the painted state.
@(private)
commit :: proc(s: ^Store) {
	for e in s.order {
		if e.next_ready {
			layout.destroy(e.base_layout)
			e.base_layout, e.next_layout, e.next_ready = e.next_layout, {}, false
		}
		if e.pending {
			release(&e.base)
			e.base, e.latest, e.pending = e.latest, {}, false
		}
		if len(e.base.view.nodes) > 0 && len(e.base_layout.nodes) > 0 {
			e.has_base, e.painted = true, true
		}
		e.y = e.next_y
		clear(&e.damage)
	}
	s.top_painted_h = s.top_next_h
	s.scroll_painted = s.scroll
	s.top_drawn = s.top.emit != nil
	s.top_dirty = false
	s.force_full = false
	s.prepared = false
	clear(&s.damage)
	clear(&s.vacated)
}

// emit_entry appends the ops of every node of e that touches damage, cut to column when the column is bounded.
@(private)
emit_entry :: proc(s: ^Store, e: ^Entry, damage: []layout.Rect, list: ^draw.Draw_List, column: Maybe(layout.Rect)) {
	view := current(e).view
	tree := layout_of(e)
	for node, i in view.nodes {
		placed := tree.nodes[i]
		rect := layout.Rect{placed.rect.x, placed.rect.y + e.next_y, placed.rect.w, placed.rect.h}
		if !touches(rect, damage) {
			continue
		}
		button := kit.Button_State.Normal
		if node.kind == .Button || node.kind == .Icon_Button {
			if e.pressed == node.key {
				button = .Pressed
			}
		}
		if node.kind == .Select && s.menu != nil && s.menu.widget == e.id && s.menu.key == node.key {
			button = .Open
		}
		first := len(list.ops)
		if node.kind == .Field {
			emit_field(s, e, view, node, rect, list)
		}
		kit.emit(view, node, rect, placed.lead, list, button, kit.separated(view, i), s.pictures)
		clip := rect
		if c, bounded := column.?; bounded {
			clip = intersect(rect, c)
			// The kit draws a node only with quads, images, and glyph runs, and the runs below get the clip as they are added.
			for &op in list.ops[first:] {
				#partial switch &o in op {
				case draw.Quad:
					o.clip = intersect(o.clip.? or_else c, c)
				case draw.Image:
					o.clip = intersect(o.clip.? or_else c, c)
				case draw.Glyph_Run:
					o.clip = intersect(o.clip.? or_else c, c)
				}
			}
		}
		for run in tree.runs[placed.first_run:][:placed.run_count] {
			append(&list.ops, draw.Glyph_Run {
				text     = run.text,
				style    = run.style,
				ellipsis = run.ellipsis,
				x        = run.x,
				baseline = run.baseline + e.next_y,
				width    = run.width,
				fill     = kit.fill_of(node.kind, button, run.style),
				clip     = clip,
			})
		}
	}
}

@(private)
touches :: proc(rect: layout.Rect, damage: []layout.Rect) -> bool {
	for r in damage {
		if overlaps(rect, r) {
			return true
		}
	}
	return false
}

// Hit is the node under a point, or a node found by key.
Hit :: struct {
	widget:  string,
	key:     u64,
	kind:    abi.Node_Kind,
	rect:    layout.Rect,
	// handler and payload are set for a node that takes input.
	handler: Maybe(u32),
	payload: []byte,
}

// find returns the node with key in widget's painted tree.
find :: proc(s: ^Store, widget: string, key: u64) -> (hit: Hit, ok: bool) {
	e := s.entries[widget] or_return
	if !e.painted {
		return
	}
	for node, i in e.base.view.nodes {
		if node.key == key {
			return hit_of(e, i), true
		}
	}
	return
}

// hit_test returns the topmost painted node at a point of the window, where a later node in tree order is above an
// earlier one. A node that takes no space, or the part of one scrolled out of the column, is never hit.
hit_test :: proc(s: ^Store, x, y: f32) -> (hit: Hit, ok: bool) {
	if !in_column(s, s.top_painted_h, y) {
		return
	}
	for e in s.order {
		if !e.painted {
			continue
		}
		if i, found := node_at(e.base_layout, e.y, x, y); found {
			return hit_of(e, i), true
		}
	}
	return
}

@(private)
hit_of :: proc(e: ^Entry, i: int) -> Hit {
	node := e.base.view.nodes[i]
	hit := Hit {
		widget = e.id,
		key    = node.key,
		kind   = node.kind,
		rect   = e.base_layout.nodes[i].rect,
	}
	hit.rect.y += e.y
	for prop in abi.node_props(e.base.view, node) {
		#partial switch v in prop.value {
		case u32:
			if prop.id == .Handler {
				hit.handler = v
			}
		case []byte:
			if prop.id == .Payload {
				hit.payload = v
			}
		}
	}
	return hit
}

@(private)
node_at :: proc(tree: layout.Tree, offset, x, y: f32) -> (index: int, ok: bool) {
	for i := len(tree.nodes) - 1; i >= 0; i -= 1 {
		rect := tree.nodes[i].rect
		rect.y += offset
		if rect.w > 0 && rect.h > 0 && x >= rect.x && x < rect.x + rect.w && y >= rect.y && y < rect.y + rect.h {
			return i, true
		}
	}
	return
}
