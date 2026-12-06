// Code generated, do not edit.

package abi

import "core:encoding/endian"
import "core:slice"
import "core:unicode/utf8"

// BYTE_ORDER is the view tree byte order.
@(private)
BYTE_ORDER :: endian.Byte_Order.Little

ABI_MAJOR :: u16(1)
ABI_MINOR :: u16(3)

// ROOT_PARENT is the parent index of the root node.
ROOT_PARENT :: u32(4294967295)

TREE_HEADER_SIZE :: 8
NODE_HEADER_SIZE :: 23
PROP_HEADER_SIZE :: 3

Node_Kind :: enum u8 {
	Box = 1,
	Row = 2,
	Column = 3,
	Text = 4,
	Card = 5,
	Badge = 6,
	Button = 7,
	Progress = 8,
	Status = 9,
	Icon_Button = 10,
	Table = 11,
	Table_Row = 12,
	Image = 13,
	Field = 14,
	Select = 15,
}

Prop_Type :: enum u8 {
	U32 = 1,
	F32 = 2,
	String = 3,
	Bytes = 4,
}

Prop_Id :: enum u16 {
	Text = 1,
	Value = 2,
	State = 3,
	Handler = 4,
	Payload = 5,
	Icon = 6,
	Time = 7,
	Columns = 8,
	Header = 9,
	Image = 10,
	Fit = 11,
	Mask = 12,
	Width = 13,
	Height = 14,
	Placeholder = 15,
	Secret = 16,
	Options = 17,
}

Status_State :: enum u32 {
	Ok = 1,
	Unavailable = 2,
	Sign_In_Required = 3,
	Stale = 4,
}

Icon :: enum u32 {
	Refresh = 1,
}

Column_Align :: enum u8 {
	Start = 1,
	Center = 2,
	End = 3,
}

Column_Overflow :: enum u8 {
	Wrap = 1,
	Truncate = 2,
}

Column_Width :: enum u8 {
	Flex = 1,
	Fixed = 2,
}

// COLUMN_SIZE is the byte size of one column in a Columns prop.
COLUMN_SIZE :: 7

// Column is one column of a table, as column_at reads it.
// width is a weight above zero for .Flex and a width in points above zero for .Fixed.
Column :: struct {
	align:      Column_Align,
	overflow:   Column_Overflow,
	width_kind: Column_Width,
	width:      f32,
}

// DEFAULT_COLUMN is the column a table gives every column its Columns prop does not describe.
DEFAULT_COLUMN :: Column {
	align      = .Start,
	overflow   = .Wrap,
	width_kind = .Flex,
	width      = 1,
}

// column_at is column index of a Columns prop's bytes, or DEFAULT_COLUMN beyond them.
// The bytes are a decoded prop's, so each column is valid.
column_at :: proc(columns: []byte, index: int) -> Column {
	if index < 0 || (index + 1) * COLUMN_SIZE > len(columns) {
		return DEFAULT_COLUMN
	}
	b := columns[index * COLUMN_SIZE:][:COLUMN_SIZE]
	bits, _ := endian.get_u32(b[3:7], BYTE_ORDER)
	return Column{align = Column_Align(b[0]), overflow = Column_Overflow(b[1]), width_kind = Column_Width(b[2]), width = transmute(f32)bits}
}

Image_Fit :: enum u32 {
	Contain = 1,
	Cover = 2,
	Fill = 3,
}

Image_Mask :: enum u32 {
	None = 1,
	Rounded = 2,
	Circle = 3,
}

// IMAGE_MAX_BYTES is the most encoded bytes one image carries, and IMAGE_MAX_SIDE the longest side of its box in points.
IMAGE_MAX_BYTES :: 131072
IMAGE_MAX_SIDE :: 256

// Prop_Value is one decoded value. Strings and bytes alias the decoded input.
Prop_Value :: union {
	u32,
	f32,
	string,
	[]byte,
}

// Prop is one decoded known prop.
Prop :: struct {
	id:    Prop_Id,
	value: Prop_Value,
}

// Node is one decoded node. Read its props with node_props.
Node :: struct {
	key:        u64,
	kind:       Node_Kind,
	parent:     u32,
	hash:       u64,
	first_prop: int,
	prop_count: int,
}

// Tree is a read-only view of decoded input. It is valid while the input is.
// nodes[0] is the root, and its hash identifies the whole tree.
Tree :: struct {
	major: u16,
	minor: u16,
	nodes: []Node,
	props: []Prop,
}

// Decode_Error_Kind is why a tree was refused.
// .Out_Of_Memory is the allocator failing, and says nothing about the input.
Decode_Error_Kind :: enum {
	None,
	Truncated = 1,
	Unknown_Major = 2,
	Empty_Tree = 3,
	Bad_Parent = 4,
	Unknown_Kind = 5,
	Unknown_Prop_Type = 6,
	Prop_Type_Mismatch = 7,
	Duplicate_Prop = 8,
	Invalid_Text = 9,
	Missing_Interactive_Prop = 10,
	Trailing_Bytes = 11,
	Duplicate_Key = 12,
	Invalid_Icon = 13,
	Invalid_Time = 14,
	Invalid_Table = 15,
	Invalid_Image = 16,
	Invalid_Secret = 17,
	Invalid_Options = 18,
	Out_Of_Memory,
}

// Decode_Error is the result of decoding one tree.
// On .Unknown_Major, major is the major from the input.
Decode_Error :: struct {
	kind:  Decode_Error_Kind,
	major: u16,
}

// node_props returns the known props of node, a node of tree.
node_props :: proc(tree: Tree, node: Node) -> []Prop {
	return tree.props[node.first_prop:][:node.prop_count]
}

// destroy frees a decoded tree. allocator is the one given to decode.
destroy :: proc(tree: Tree, allocator := context.allocator) {
	delete(tree.nodes, allocator)
	delete(tree.props, allocator)
}

// decode bounds-checks data and returns its tree.
// Every byte of data is untrusted. On error the returned tree is empty and owns nothing.
decode :: proc(data: []byte, allocator := context.allocator) -> (tree: Tree, err: Decode_Error) {
	if len(data) < TREE_HEADER_SIZE {
		err.kind = .Truncated
		return
	}
	abi_major, _ := endian.get_u16(data[0:2], BYTE_ORDER)
	abi_minor, _ := endian.get_u16(data[2:4], BYTE_ORDER)
	node_count, _ := endian.get_u32(data[4:8], BYTE_ORDER)
	if abi_major != ABI_MAJOR {
		err.kind = .Unknown_Major
		err.major = abi_major
		return
	}
	if node_count == 0 {
		err.kind = .Empty_Tree
		return
	}
	// Refuse before allocating, so a forged count costs nothing.
	if u64(node_count) * NODE_HEADER_SIZE > u64(len(data) - TREE_HEADER_SIZE) {
		err.kind = .Truncated
		return
	}

	nodes, nodes_err := make([]Node, int(node_count), allocator)
	if nodes_err != nil {
		err.kind = .Out_Of_Memory
		return
	}
	defer if err.kind != .None {
		delete(nodes, allocator)
	}
	props, props_err := make([dynamic]Prop, 0, int(node_count), allocator)
	if props_err != nil {
		err.kind = .Out_Of_Memory
		return
	}
	defer if err.kind != .None {
		delete(props)
	}

	off := TREE_HEADER_SIZE
	for i in 0 ..< len(nodes) {
		if len(data) - off < NODE_HEADER_SIZE {
			err.kind = .Truncated
			return
		}
		head := data[off:][:NODE_HEADER_SIZE]
		key, _ := endian.get_u64(head[0:8], BYTE_ORDER)
		kind := head[8]
		parent, _ := endian.get_u32(head[9:13], BYTE_ORDER)
		hash, _ := endian.get_u64(head[13:21], BYTE_ORDER)
		prop_count, _ := endian.get_u16(head[21:23], BYTE_ORDER)
		off += NODE_HEADER_SIZE

		known_kind, interactive := kind_info(kind)
		if !known_kind {
			err.kind = .Unknown_Kind
			return
		}
		if !valid_parent(nodes[:i], parent) || (kind == u8(Node_Kind.Icon_Button) && (i == 0 || nodes[parent].kind != .Card)) || !valid_table_placement(nodes[:i], Node_Kind(kind), parent) {
			err.kind = .Bad_Parent
			return
		}

		first_prop := len(props)
		seen: u64
		for _ in 0 ..< int(prop_count) {
			prop, known, next, prop_err := decode_prop(data, off, &seen)
			if prop_err != .None {
				err.kind = prop_err
				return
			}
			off = next
			if known {
				if _, append_err := append(&props, prop); append_err != nil {
					err.kind = .Out_Of_Memory
					return
				}
			}
		}
		if kind == u8(Node_Kind.Icon_Button) && seen & prop_bit(.Icon) == 0 {
			err.kind = .Invalid_Icon
			return
		}
		if kind != u8(Node_Kind.Card) && seen & prop_bit(.Time) != 0 {
			err.kind = .Invalid_Time
			return
		}
		if kind == u8(Node_Kind.Image) && !valid_image_box(props[first_prop:]) {
			err.kind = .Invalid_Image
			return
		}
		if interactive && (seen & prop_bit(.Handler) == 0 || seen & prop_bit(.Payload) == 0) {
			err.kind = .Missing_Interactive_Prop
			return
		}

		nodes[i] = Node {
			key        = key,
			kind       = Node_Kind(kind),
			parent     = parent,
			hash       = hash,
			first_prop = first_prop,
			prop_count = len(props) - first_prop,
		}
	}
	if off != len(data) {
		err.kind = .Trailing_Bytes
		return
	}
	err.kind = check_unique_keys(nodes, allocator)
	if err.kind != .None {
		return
	}
	has_icon, icon_err := make([]bool, len(nodes), allocator)
	if icon_err != nil {
		err.kind = .Out_Of_Memory
		return
	}
	defer delete(has_icon, allocator)
	for node in nodes {
		if node.kind == .Icon_Button {
			has_icon[node.parent] = true
		}
	}
	for node, i in nodes {
		for prop in props[node.first_prop:][:node.prop_count] {
			if prop.id == .Time && !has_icon[i] {
				err.kind = .Invalid_Time
				return
			}
		}
	}
	// The slice in tree loses the capacity, so destroy can only free an exact fit.
	if _, shrink_err := shrink(&props); shrink_err != nil {
		err.kind = .Out_Of_Memory
		return
	}

	tree = Tree {
		major = abi_major,
		minor = abi_minor,
		nodes = nodes,
		props = props[:],
	}
	return
}

// decode_prop reads the prop at off and returns the offset after it.
// known is false for a prop this version skips.
@(private)
decode_prop :: proc(data: []byte, start: int, seen: ^u64) -> (prop: Prop, known: bool, next: int, err: Decode_Error_Kind) {
	off := start
	if len(data) - off < PROP_HEADER_SIZE {
		err = .Truncated
		return
	}
	head := data[off:][:PROP_HEADER_SIZE]
	id, _ := endian.get_u16(head[0:2], BYTE_ORDER)
	value_type := head[2]
	off += PROP_HEADER_SIZE

	value: []byte
	switch value_type {
	case u8(Prop_Type.U32), u8(Prop_Type.F32):
		if len(data) - off < 4 {
			err = .Truncated
			return
		}
		value = data[off:][:4]
		off += 4
	case u8(Prop_Type.String), u8(Prop_Type.Bytes):
		if len(data) - off < 4 {
			err = .Truncated
			return
		}
		value_len, _ := endian.get_u32(data[off:][:4], BYTE_ORDER)
		off += 4
		if u64(value_len) > u64(len(data) - off) {
			err = .Truncated
			return
		}
		value = data[off:][:int(value_len)]
		off += int(value_len)
	case:
		err = .Unknown_Prop_Type
		return
	}

	want_type, known_id := prop_info(id)
	if !known_id {
		next = off
		return
	}
	if u8(want_type) != value_type {
		err = .Prop_Type_Mismatch
		return
	}
	bit := prop_bit(Prop_Id(id))
	if seen^ & bit != 0 {
		err = .Duplicate_Prop
		return
	}
	seen^ |= bit

	switch want_type {
	case .U32:
		v, _ := endian.get_u32(value, BYTE_ORDER)
		if id == u16(Prop_Id.Icon) && v != u32(Icon.Refresh) {
			err = .Invalid_Icon
			return
		}
		if id == u16(Prop_Id.Header) && v > 1 {
			err = .Invalid_Table
			return
		}
		if (id == u16(Prop_Id.Fit) && !valid_fit(v)) || (id == u16(Prop_Id.Mask) && !valid_mask(v)) {
			err = .Invalid_Image
			return
		}
		if id == u16(Prop_Id.Secret) && v > 1 {
			err = .Invalid_Secret
			return
		}
		prop.value = v
	case .F32:
		v, _ := endian.get_u32(value, BYTE_ORDER)
		prop.value = transmute(f32)v
	case .String:
		text := string(value)
		if !utf8.valid_string(text) {
			err = .Invalid_Text
			return
		}
		prop.value = text
	case .Bytes:
		if id == u16(Prop_Id.Columns) && !valid_columns(value) {
			err = .Invalid_Table
			return
		}
		if id == u16(Prop_Id.Image) && len(value) > IMAGE_MAX_BYTES {
			err = .Invalid_Image
			return
		}
		if id == u16(Prop_Id.Options) && !valid_options(value) {
			err = .Invalid_Options
			return
		}
		prop.value = value
	}
	prop.id = Prop_Id(id)
	known = true
	next = off
	return
}

// valid_image_box reports whether props give an image a box of 1 to IMAGE_MAX_SIDE points on each side and at least one
// encoded byte. A missing picture and an empty one are the same refusal.
@(private)
valid_image_box :: proc(props: []Prop) -> bool {
	width, height: u32
	bytes := -1
	for prop in props {
		#partial switch prop.id {
		case .Width:
			width, _ = prop.value.(u32)
		case .Height:
			height, _ = prop.value.(u32)
		case .Image:
			if data, ok := prop.value.([]byte); ok {
				bytes = len(data)
			}
		}
	}
	return bytes >= 1 && width >= 1 && width <= IMAGE_MAX_SIDE && height >= 1 && height <= IMAGE_MAX_SIDE
}

@(private)
valid_fit :: proc(v: u32) -> bool {
	switch Image_Fit(v) {
	case .Contain:
		return true
	case .Cover:
		return true
	case .Fill:
		return true
	}
	return false
}

@(private)
valid_mask :: proc(v: u32) -> bool {
	switch Image_Mask(v) {
	case .None:
		return true
	case .Rounded:
		return true
	case .Circle:
		return true
	}
	return false
}

// valid_options reports whether data is a well-formed options list: a u32 count, then that many entries of a u32 length
// and that many bytes of UTF-8, with nothing left over.
valid_options :: proc(data: []byte) -> bool {
	count, ok := options_count_header(data)
	if !ok {
		return false
	}
	off := 4
	for _ in 0 ..< count {
		_, next, entry_ok := option_entry(data, off)
		if !entry_ok {
			return false
		}
		off = next
	}
	return off == len(data)
}

// option_count is the number of options in a well-formed options list.
option_count :: proc(data: []byte) -> int {
	count, _ := options_count_header(data)
	return count
}

// option_at is option index of a well-formed options list. It scans from the start, so a short list is what it is for.
option_at :: proc(data: []byte, index: int) -> (option: string, ok: bool) {
	count, header_ok := options_count_header(data)
	if !header_ok || index < 0 || index >= count {
		return
	}
	off := 4
	for i in 0 ..< count {
		entry, next, entry_ok := option_entry(data, off)
		if !entry_ok {
			return
		}
		if i == index {
			return entry, true
		}
		off = next
	}
	return
}

@(private)
options_count_header :: proc(data: []byte) -> (count: int, ok: bool) {
	n, got := endian.get_u32(data, BYTE_ORDER)
	// Every entry takes at least its length, so a forged count is refused before any scan.
	if !got || u64(n) * 4 > u64(len(data) - 4) {
		return
	}
	return int(n), true
}

@(private)
option_entry :: proc(data: []byte, off: int) -> (option: string, next: int, ok: bool) {
	if len(data) - off < 4 {
		return
	}
	n, _ := endian.get_u32(data[off:], BYTE_ORDER)
	if u64(n) > u64(len(data) - off - 4) {
		return
	}
	option = string(data[off + 4:][:int(n)])
	if !utf8.valid_string(option) {
		return
	}
	return option, off + 4 + int(n), true
}

// valid_parent reports whether a node after prior extends their pre-order walk.
// Its parent must be the previous node or one of that node's ancestors.
@(private)
valid_parent :: proc(prior: []Node, parent: u32) -> bool {
	if len(prior) == 0 {
		return parent == ROOT_PARENT
	}
	if u64(parent) >= u64(len(prior)) {
		return false
	}
	cursor := u32(len(prior) - 1)
	for cursor > parent {
		cursor = prior[cursor].parent
	}
	return cursor == parent
}

// valid_table_placement checks the placement contract in sdk/abi/view_tree.go.
// parent is already known to be the previous node or one of its ancestors.
@(private)
valid_table_placement :: proc(prior: []Node, kind: Node_Kind, parent: u32) -> bool {
	parent_kind: Node_Kind
	if len(prior) > 0 {
		parent_kind = prior[parent].kind
	}
	if (kind == .Table_Row) != (parent_kind == .Table) {
		return false
	}
	for cursor := parent; cursor != ROOT_PARENT; cursor = prior[cursor].parent {
		if prior[cursor].kind == .Table_Row {
			#partial switch kind {
			case .Text, .Badge, .Status, .Progress, .Box, .Row, .Column:
				return true
			case:
				return false
			}
		}
	}
	return true
}

// valid_columns reports whether columns is a whole number of valid columns.
@(private)
valid_columns :: proc(columns: []byte) -> bool {
	if len(columns) % COLUMN_SIZE != 0 {
		return false
	}
	for i in 0 ..< len(columns) / COLUMN_SIZE {
		c := column_at(columns, i)
		// A width above zero and finite also refuses NaN, which fails every comparison.
		if !(c.width > 0 && c.width <= max(f32)) {
			return false
		}
		if c.align < .Start || c.align > .End || c.overflow < .Wrap || c.overflow > .Truncate || c.width_kind < .Flex || c.width_kind > .Fixed {
			return false
		}
	}
	return true
}

@(private)
check_unique_keys :: proc(nodes: []Node, allocator := context.allocator) -> Decode_Error_Kind {
	keys, keys_err := make([]u64, len(nodes), allocator)
	if keys_err != nil {
		return .Out_Of_Memory
	}
	defer delete(keys, allocator)
	for node, i in nodes {
		keys[i] = node.key
	}
	slice.sort(keys)
	for i in 1 ..< len(keys) {
		if keys[i] == keys[i - 1] {
			return .Duplicate_Key
		}
	}
	return .None
}

@(private)
kind_info :: proc(kind: u8) -> (known: bool, interactive: bool) {
	switch kind {
	case u8(Node_Kind.Box):
		return true, false
	case u8(Node_Kind.Row):
		return true, false
	case u8(Node_Kind.Column):
		return true, false
	case u8(Node_Kind.Text):
		return true, false
	case u8(Node_Kind.Card):
		return true, false
	case u8(Node_Kind.Badge):
		return true, false
	case u8(Node_Kind.Button):
		return true, true
	case u8(Node_Kind.Progress):
		return true, false
	case u8(Node_Kind.Status):
		return true, false
	case u8(Node_Kind.Icon_Button):
		return true, true
	case u8(Node_Kind.Table):
		return true, false
	case u8(Node_Kind.Table_Row):
		return true, false
	case u8(Node_Kind.Image):
		return true, false
	case u8(Node_Kind.Field):
		return true, true
	case u8(Node_Kind.Select):
		return true, true
	}
	return false, false
}

@(private)
prop_info :: proc(id: u16) -> (want: Prop_Type, known: bool) {
	switch id {
	case u16(Prop_Id.Text):
		return .String, true
	case u16(Prop_Id.Value):
		return .F32, true
	case u16(Prop_Id.State):
		return .U32, true
	case u16(Prop_Id.Handler):
		return .U32, true
	case u16(Prop_Id.Payload):
		return .Bytes, true
	case u16(Prop_Id.Icon):
		return .U32, true
	case u16(Prop_Id.Time):
		return .String, true
	case u16(Prop_Id.Columns):
		return .Bytes, true
	case u16(Prop_Id.Header):
		return .U32, true
	case u16(Prop_Id.Image):
		return .Bytes, true
	case u16(Prop_Id.Fit):
		return .U32, true
	case u16(Prop_Id.Mask):
		return .U32, true
	case u16(Prop_Id.Width):
		return .U32, true
	case u16(Prop_Id.Height):
		return .U32, true
	case u16(Prop_Id.Placeholder):
		return .String, true
	case u16(Prop_Id.Secret):
		return .U32, true
	case u16(Prop_Id.Options):
		return .Bytes, true
	}
	return
}

@(private)
prop_bit :: proc(id: Prop_Id) -> u64 {
	return u64(1) << u64(id)
}
