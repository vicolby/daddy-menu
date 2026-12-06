package abi

import (
	"encoding/binary"
	"math"
	"unicode/utf8"
)

// Tree is a decoded view tree. Bytes props alias the decoded input.
type Tree struct {
	Major uint16
	Minor uint16
	Nodes []Node
}

// Node is one decoded node. Nodes[0] is the root, and its Hash identifies the whole tree.
type Node struct {
	Key    uint64
	Kind   NodeKind
	Parent uint32
	Hash   uint64
	Props  []Prop
}

// Prop is one decoded known prop. Type says which value field is set.
type Prop struct {
	ID    PropID
	Type  PropType
	U32   uint32
	F32   float32
	Str   string
	Bytes []byte
}

// DecodeError is why a tree was refused.
// Major is the input's major when Kind is DecodeUnknownMajor.
type DecodeError struct {
	Kind  DecodeErrorKind
	Major uint16
}

func (e *DecodeError) Error() string {
	return "abi: invalid view tree: " + e.Kind.String()
}

// String is the kind's schema name.
func (k DecodeErrorKind) String() string {
	for _, e := range errorDefs {
		if e.Value == uint64(k) {
			return e.Name
		}
	}
	return "Unknown"
}

// Decode bounds-checks data and returns its tree, or a *DecodeError.
func Decode(data []byte) (Tree, error) {
	var tree Tree
	if len(data) < treeHeaderSize {
		return tree, fail(DecodeTruncated)
	}
	major := binary.LittleEndian.Uint16(data[treeOffMajor:])
	if major != ABIMajor {
		return tree, &DecodeError{Kind: DecodeUnknownMajor, Major: major}
	}
	minor := binary.LittleEndian.Uint16(data[treeOffMinor:])
	nodeCount := binary.LittleEndian.Uint32(data[treeOffNodeCount:])
	if nodeCount == 0 {
		return tree, fail(DecodeEmptyTree)
	}
	// Refuse before allocating, so a forged count costs nothing.
	if uint64(nodeCount)*nodeHeaderSize > uint64(len(data)-treeHeaderSize) {
		return tree, fail(DecodeTruncated)
	}
	nodes := make([]Node, nodeCount)
	off := treeHeaderSize
	for i := range nodes {
		if len(data)-off < nodeHeaderSize {
			return tree, fail(DecodeTruncated)
		}
		head := data[off:]
		n := &nodes[i]
		n.Key = binary.LittleEndian.Uint64(head[nodeOffKey:])
		n.Kind = NodeKind(head[nodeOffKind])
		n.Parent = binary.LittleEndian.Uint32(head[nodeOffParent:])
		n.Hash = binary.LittleEndian.Uint64(head[nodeOffHash:])
		propCount := binary.LittleEndian.Uint16(head[nodeOffPropCount:])
		off += nodeHeaderSize

		def, ok := kindDef(n.Kind)
		if !ok {
			return tree, fail(DecodeUnknownKind)
		}
		if !validParent(nodes, i) || (n.Kind == KindIconButton && (i == 0 || nodes[n.Parent].Kind != KindCard)) || !validTablePlacement(nodes, i) {
			return tree, fail(DecodeBadParent)
		}
		var seen uint64
		for p := uint16(0); p < propCount; p++ {
			prop, known, next, err := decodeProp(data, off, &seen)
			if err != nil {
				return tree, err
			}
			off = next
			if known {
				n.Props = append(n.Props, prop)
			}
		}
		if n.Kind == KindIconButton && seen&propBit(PropIcon) == 0 {
			return tree, fail(DecodeInvalidIcon)
		}
		if n.Kind != KindCard && seen&propBit(PropTime) != 0 {
			return tree, fail(DecodeInvalidTime)
		}
		if n.Kind == KindImage && !validImageBox(n.Props) {
			return tree, fail(DecodeInvalidImage)
		}
		if def.Interactive && (seen&propBit(PropHandler) == 0 || seen&propBit(PropPayload) == 0) {
			return tree, fail(DecodeMissingInteractiveProp)
		}
	}
	if off != len(data) {
		return tree, fail(DecodeTrailingBytes)
	}
	keys := make(map[uint64]struct{}, len(nodes))
	hasIcon := make([]bool, len(nodes))
	for i := range nodes {
		if _, dup := keys[nodes[i].Key]; dup {
			return tree, fail(DecodeDuplicateKey)
		}
		keys[nodes[i].Key] = struct{}{}
		if nodes[i].Kind == KindIconButton {
			hasIcon[nodes[i].Parent] = true
		}
	}
	for i, n := range nodes {
		for _, p := range n.Props {
			if p.ID == PropTime && !hasIcon[i] {
				return tree, fail(DecodeInvalidTime)
			}
		}
	}
	tree.Major, tree.Minor, tree.Nodes = major, minor, nodes
	return tree, nil
}

// decodeProp reads the prop at off and returns the offset after it.
// known is false for a prop this version skips.
func decodeProp(data []byte, off int, seen *uint64) (prop Prop, known bool, next int, err error) {
	if len(data)-off < propHeaderSize {
		return prop, false, 0, fail(DecodeTruncated)
	}
	prop.ID = PropID(binary.LittleEndian.Uint16(data[off+propOffID:]))
	prop.Type = PropType(data[off+propOffType])
	off += propHeaderSize

	var value []byte
	switch prop.Type {
	case TypeU32, TypeF32:
		if len(data)-off < 4 {
			return prop, false, 0, fail(DecodeTruncated)
		}
		value = data[off : off+4]
		off += 4
	case TypeString, TypeBytes:
		if len(data)-off < 4 {
			return prop, false, 0, fail(DecodeTruncated)
		}
		n := binary.LittleEndian.Uint32(data[off:])
		off += 4
		if uint64(n) > uint64(len(data)-off) {
			return prop, false, 0, fail(DecodeTruncated)
		}
		value = data[off : off+int(n)]
		off += int(n)
	default:
		return prop, false, 0, fail(DecodeUnknownPropType)
	}

	def, ok := propDef(prop.ID)
	if !ok {
		return prop, false, off, nil
	}
	if def.Type != prop.Type {
		return prop, false, 0, fail(DecodePropTypeMismatch)
	}
	if *seen&propBit(prop.ID) != 0 {
		return prop, false, 0, fail(DecodeDuplicateProp)
	}
	*seen |= propBit(prop.ID)

	switch prop.Type {
	case TypeU32:
		prop.U32 = binary.LittleEndian.Uint32(value)
		if prop.ID == PropIcon && Icon(prop.U32) != IconRefresh {
			return prop, false, 0, fail(DecodeInvalidIcon)
		}
		if prop.ID == PropHeader && prop.U32 > 1 {
			return prop, false, 0, fail(DecodeInvalidTable)
		}
		if (prop.ID == PropFit && (prop.U32 < uint32(FitContain) || prop.U32 > uint32(FitFill))) ||
			(prop.ID == PropMask && (prop.U32 < uint32(MaskNone) || prop.U32 > uint32(MaskCircle))) {
			return prop, false, 0, fail(DecodeInvalidImage)
		}
		if prop.ID == PropSecret && prop.U32 > 1 {
			return prop, false, 0, fail(DecodeInvalidSecret)
		}
	case TypeF32:
		prop.F32 = math.Float32frombits(binary.LittleEndian.Uint32(value))
	case TypeString:
		if !utf8.Valid(value) {
			return prop, false, 0, fail(DecodeInvalidText)
		}
		prop.Str = string(value)
	case TypeBytes:
		if prop.ID == PropColumns && !ValidColumns(value) {
			return prop, false, 0, fail(DecodeInvalidTable)
		}
		if prop.ID == PropImage && len(value) > ImageMaxBytes {
			return prop, false, 0, fail(DecodeInvalidImage)
		}
		if prop.ID == PropOptions {
			if _, ok := DecodeOptions(value); !ok {
				return prop, false, 0, fail(DecodeInvalidOptions)
			}
		}
		prop.Bytes = value
	}
	return prop, true, off, nil
}

// validImageBox reports whether props give an image a box of 1 to ImageMaxSide points on each side and at least one
// encoded byte. A missing picture and an empty one are the same refusal.
func validImageBox(props []Prop) bool {
	var width, height uint32
	bytes := -1
	for _, p := range props {
		switch p.ID {
		case PropWidth:
			width = p.U32
		case PropHeight:
			height = p.U32
		case PropImage:
			bytes = len(p.Bytes)
		}
	}
	return bytes >= 1 && width >= 1 && width <= ImageMaxSide && height >= 1 && height <= ImageMaxSide
}

// validParent reports whether nodes[i] extends the pre-order walk of nodes[:i].
// Its parent must be the previous node or one of that node's ancestors.
func validParent(nodes []Node, i int) bool {
	parent := nodes[i].Parent
	if i == 0 {
		return parent == RootParent
	}
	if parent >= uint32(i) {
		return false
	}
	cursor := uint32(i - 1)
	for cursor > parent {
		cursor = nodes[cursor].Parent
	}
	return cursor == parent
}

// validTablePlacement checks the placement contract documented on KindTable and KindTableRow.
// nodes[i]'s parent is already known to precede it.
func validTablePlacement(nodes []Node, i int) bool {
	kind := nodes[i].Kind
	var parent NodeKind // zero for the root, which is never a kind
	if i > 0 {
		parent = nodes[nodes[i].Parent].Kind
	}
	if (kind == KindTableRow) != (parent == KindTable) {
		return false
	}
	for cursor := nodes[i].Parent; cursor != RootParent; cursor = nodes[cursor].Parent {
		if nodes[cursor].Kind == KindTableRow {
			switch kind {
			case KindText, KindBadge, KindStatus, KindProgress, KindBox, KindRow, KindColumn:
				return true
			default:
				return false
			}
		}
	}
	return true
}

func kindDef(kind NodeKind) (KindDef, bool) {
	for _, def := range kindDefs {
		if def.Value == kind {
			return def, true
		}
	}
	return KindDef{}, false
}

func propDef(id PropID) (PropDef, bool) {
	for _, def := range propDefs {
		if def.ID == id {
			return def, true
		}
	}
	return PropDef{}, false
}

func propBit(id PropID) uint64 { return 1 << id }

func fail(kind DecodeErrorKind) error { return &DecodeError{Kind: kind} }

// EncodeOptions returns options as a PropOptions value: count:u32 then each option as len:u32 and its UTF-8.
func EncodeOptions(options []string) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(len(options)))
	for _, o := range options {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(o)))
		buf = append(buf, o...)
	}
	return buf
}

// DecodeOptions bounds-checks a PropOptions value and returns its strings, or false for a list that is short,
// has trailing bytes, or holds an entry that is not valid UTF-8.
func DecodeOptions(data []byte) ([]string, bool) {
	if len(data) < 4 {
		return nil, false
	}
	count := binary.LittleEndian.Uint32(data)
	data = data[4:]
	// Every entry takes at least its length, so a forged count costs nothing.
	if uint64(count)*4 > uint64(len(data)) {
		return nil, false
	}
	options := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		if len(data) < 4 {
			return nil, false
		}
		n := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if uint64(n) > uint64(len(data)) || !utf8.Valid(data[:n]) {
			return nil, false
		}
		options = append(options, string(data[:n]))
		data = data[n:]
	}
	return options, len(data) == 0
}
