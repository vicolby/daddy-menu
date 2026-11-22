package abi

import (
	"encoding/binary"
	"errors"
)

// ErrKeyCollision is a graft whose rekeyed nodes reuse a key already in the tree.
var ErrKeyCollision = errors.New("abi: grafted node key collides with the tree")

// AppendRootChild returns tree with sub's nodes added as the root's last child.
// A leaf root is wrapped in a Column so both the leaf and sub remain visible.
// It works on the encoded bytes, preserving every prop, including props this version does not know.
// The root hash is derived from its old value and
// the subtree's, so it differs from tree's and is the same for the same inputs.
// The subtree's keys are derived from the root's key and its own, so grafting the same subtree twice is refused with
// ErrKeyCollision. A tree or subtree that does not decode is refused with its *DecodeError.
func AppendRootChild(tree, sub []byte) ([]byte, error) {
	t, err := Decode(tree)
	if err != nil {
		return nil, err
	}
	s, err := Decode(sub)
	if err != nil {
		return nil, err
	}
	switch t.Nodes[0].Kind {
	case KindBox, KindRow, KindColumn, KindCard:
	default:
		offsets, err := nodeOffsets(tree, len(t.Nodes))
		if err != nil {
			return nil, err
		}
		taken := make(map[uint64]bool, len(t.Nodes))
		for _, n := range t.Nodes {
			taken[n.Key] = true
		}
		key := mix(t.Nodes[0].Key, 0)
		for taken[key] {
			key++
		}
		wrapped := make([]byte, treeHeaderSize+nodeHeaderSize, len(tree)+nodeHeaderSize)
		copy(wrapped, tree[:treeHeaderSize])
		binary.LittleEndian.PutUint32(wrapped[treeOffNodeCount:], uint32(len(t.Nodes)+1))
		head := wrapped[treeHeaderSize:]
		binary.LittleEndian.PutUint64(head[nodeOffKey:], key)
		head[nodeOffKind] = byte(KindColumn)
		binary.LittleEndian.PutUint32(head[nodeOffParent:], RootParent)
		binary.LittleEndian.PutUint64(head[nodeOffHash:], mix(t.Nodes[0].Hash, 0))
		wrapped = append(wrapped, tree[treeHeaderSize:]...)
		for i, off := range offsets {
			parent := uint32(0)
			if i > 0 {
				parent = t.Nodes[i].Parent + 1
			}
			binary.LittleEndian.PutUint32(wrapped[off+nodeHeaderSize+nodeOffParent:], parent)
		}
		return AppendRootChild(wrapped, sub)
	}
	offsets, err := nodeOffsets(sub, len(s.Nodes))
	if err != nil {
		return nil, err
	}
	taken := make(map[uint64]struct{}, len(t.Nodes)+len(s.Nodes))
	for _, n := range t.Nodes {
		taken[n.Key] = struct{}{}
	}
	base := uint32(len(t.Nodes))
	out := make([]byte, 0, len(tree)+len(sub))
	out = append(out, tree...)
	binary.LittleEndian.PutUint32(out[treeOffNodeCount:], base+uint32(len(s.Nodes)))
	binary.LittleEndian.PutUint64(out[treeHeaderSize+nodeOffHash:], mix(t.Nodes[0].Hash, s.Nodes[0].Hash))
	for i, n := range s.Nodes {
		key := mix(t.Nodes[0].Key, n.Key)
		if _, dup := taken[key]; dup {
			return nil, ErrKeyCollision
		}
		taken[key] = struct{}{}
		parent := uint32(0)
		if i > 0 {
			parent = base + n.Parent
		}
		end := len(sub)
		if i+1 < len(offsets) {
			end = offsets[i+1]
		}
		node := append([]byte(nil), sub[offsets[i]:end]...)
		binary.LittleEndian.PutUint64(node[nodeOffKey:], key)
		binary.LittleEndian.PutUint32(node[nodeOffParent:], parent)
		out = append(out, node...)
	}
	if _, err := Decode(out); err != nil {
		return nil, err
	}
	return out, nil
}

// nodeOffsets returns where each of the count nodes of the already decoded tree starts.
func nodeOffsets(data []byte, count int) ([]int, error) {
	offsets := make([]int, count)
	off := treeHeaderSize
	for i := range offsets {
		offsets[i] = off
		props := binary.LittleEndian.Uint16(data[off+nodeOffPropCount:])
		off += nodeHeaderSize
		var seen uint64
		for p := uint16(0); p < props; p++ {
			_, _, next, err := decodeProp(data, off, &seen)
			if err != nil {
				return nil, err
			}
			off = next
		}
	}
	return offsets, nil
}

// mix combines two 64-bit values into one that differs from both, with the avalanche the tree hashes use.
func mix(a, b uint64) uint64 {
	v := a*0x9e3779b97f4a7c15 ^ (b + 0x7f4a7c15f39cc060)
	v ^= v >> 33
	v *= 0xff51afd7ed558ccd
	v ^= v >> 33
	v *= 0xc4ceb9fe1a85ec53
	v ^= v >> 33
	return v
}
