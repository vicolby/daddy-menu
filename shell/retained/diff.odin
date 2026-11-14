package retained

import "core:slice"
import abi "../abi"

// Links is a tree's child lists, which the flat encoding leaves implicit.
@(private)
Links :: struct {
	first_child:  []int,
	next_sibling: []int,
}

@(private)
links_make :: proc(tree: abi.Tree) -> Links {
	n := len(tree.nodes)
	l := Links {
		first_child  = make([]int, n),
		next_sibling = make([]int, n),
	}
	last := make([]int, n)
	defer delete(last)
	for i in 0 ..< n {
		l.first_child[i], l.next_sibling[i], last[i] = -1, -1, -1
	}
	for i in 1 ..< n {
		parent := int(tree.nodes[i].parent)
		if last[parent] < 0 {
			l.first_child[parent] = i
		} else {
			l.next_sibling[last[parent]] = i
		}
		last[parent] = i
	}
	return l
}

@(private)
links_destroy :: proc(l: Links) {
	delete(l.first_child)
	delete(l.next_sibling)
}

// Diff is how a new tree differs from the one last painted.
// dirty holds the new tree's topmost nodes whose own content changed or that did not exist, ascending.
// Each is the root of a subtree to lay out and repaint. A node whose hash matches its counterpart by key is clean with
// everything below it, so a tree that changed in one leaf is walked down one path.
@(private)
Diff :: struct {
	dirty:    [dynamic]int,
	// old maps a key to the node index in the old tree.
	old:      map[u64]int,
	old_link: Links,
	new_link: Links,
}

@(private)
diff_destroy :: proc(d: ^Diff) {
	delete(d.dirty)
	delete(d.old)
	links_destroy(d.old_link)
	links_destroy(d.new_link)
	d^ = {}
}

@(private)
diff_trees :: proc(old, new: abi.Tree) -> (d: Diff) {
	d.old_link = links_make(old)
	d.new_link = links_make(new)
	d.old = make(map[u64]int, len(old.nodes))
	for node, i in old.nodes {
		d.old[node.key] = i
	}
	stack := make([dynamic]int, 0, 16)
	defer delete(stack)
	append(&stack, 0)
	for len(stack) > 0 {
		i := pop(&stack)
		o, found := d.old[new.nodes[i].key]
		if found && old.nodes[o].hash == new.nodes[i].hash {
			continue
		}
		if !found || !same_node(&d, old, o, new, i) {
			append(&d.dirty, i)
			continue
		}
		for c := d.new_link.first_child[i]; c >= 0; c = d.new_link.next_sibling[c] {
			append(&stack, c)
		}
	}
	slice.sort(d.dirty[:])
	return
}

// same_node is whether old's node o and new's node i are the same node to draw, ignoring their descendants' content:
// the same kind, props, parent, and ordered child keys.
@(private)
same_node :: proc(d: ^Diff, old: abi.Tree, o: int, new: abi.Tree, i: int) -> bool {
	on, nn := old.nodes[o], new.nodes[i]
	if on.kind != nn.kind || (on.parent == abi.ROOT_PARENT) != (nn.parent == abi.ROOT_PARENT) {
		return false
	}
	if nn.parent != abi.ROOT_PARENT && old.nodes[on.parent].key != new.nodes[nn.parent].key {
		return false
	}
	if !props_equal(abi.node_props(old, on), abi.node_props(new, nn)) {
		return false
	}
	a, b := d.old_link.first_child[o], d.new_link.first_child[i]
	for a >= 0 && b >= 0 {
		if old.nodes[a].key != new.nodes[b].key {
			return false
		}
		a, b = d.old_link.next_sibling[a], d.new_link.next_sibling[b]
	}
	return a < 0 && b < 0
}

@(private)
props_equal :: proc(a, b: []abi.Prop) -> bool {
	if len(a) != len(b) {
		return false
	}
	for p, i in a {
		q := b[i]
		if p.id != q.id {
			return false
		}
		switch x in p.value {
		case u32:
			y, ok := q.value.(u32)
			if !ok || x != y {
				return false
			}
		case f32:
			y, ok := q.value.(f32)
			// Bits, not ==, so a NaN is the same value as itself.
			if !ok || transmute(u32)x != transmute(u32)y {
				return false
			}
		case string:
			y, ok := q.value.(string)
			if !ok || x != y {
				return false
			}
		case []byte:
			y, ok := q.value.([]byte)
			if !ok || !slice.equal(x, y) {
				return false
			}
		}
	}
	return true
}

// subtree_end is one past the last node of the subtree rooted at i. The encoding is pre-order.
@(private)
subtree_end :: proc(tree: abi.Tree, i: int) -> int {
	j := i + 1
	for j < len(tree.nodes) && int(tree.nodes[j].parent) >= i {
		j += 1
	}
	return j
}
