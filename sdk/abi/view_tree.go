package abi

// This file is the only statement of the view tree encoding.
//
//	tree = abi_major:u16 abi_minor:u16 node_count:u32 nodes:[node_count]node
//	node = key:u64 kind:u8 parent:u32 hash:u64 prop_count:u16 props:[prop_count]prop
//	prop = id:u16 type:u8 value
//
// All integers are little-endian. Nodes are in pre-order.
// A value is a u32, an f32, or a u32 byte length followed by UTF-8 (string) or opaque bytes.
//
// The SDK hashes each node's kind, props, authored-key identity, and ordered child
// hashes (which cover all descendants). Authored-key identity distinguishes an
// unkeyed node from a keyed node, including an empty key. A keyed identity includes
// the key's byte length and bytes. Prop and child counts delimit their sequences.
// Derived parent keys and child positions are excluded from the content hash.
// The shell compares hashes without recomputing them.
//
// The host ABI is versioned from day one: a tree from an unknown major is refused.
// Props with an id this version does not know are skipped when their value type is
// known, so a later minor can add them. Unknown value types are refused because
// their lengths cannot be determined.

// ABIMajor and ABIMinor are the view tree version this package speaks.
// Minor 1 added the icon button kind and the icon prop. Minor 2 added the time prop of a card.
const (
	ABIMajor uint16 = 1
	ABIMinor uint16 = 2
)

// RootParent is the parent index of the root node.
const RootParent uint32 = 0xFFFFFFFF

// Byte offsets of the fixed part of each record.
const (
	treeOffMajor     = 0
	treeOffMinor     = 2
	treeOffNodeCount = 4
	treeHeaderSize   = 8

	nodeOffKey       = 0
	nodeOffKind      = 8
	nodeOffParent    = 9
	nodeOffHash      = 13
	nodeOffPropCount = 21
	nodeHeaderSize   = 23

	propOffID      = 0
	propOffType    = 2
	propHeaderSize = 3
)

// NodeKind is the type of one node.
type NodeKind uint8

// The v1 node kinds. Zero is never a kind.
const (
	KindBox NodeKind = iota + 1
	KindRow
	KindColumn
	KindText
	KindCard
	KindBadge
	KindButton
	KindProgress
	KindStatus
	// KindIconButton is a button drawn as an icon. Its text is the accessible label and is never drawn.
	// It requires a KindCard parent and PropIcon set to IconRefresh; other parents or icons are rejected.
	KindIconButton
)

// PropType is the type of one prop value.
type PropType uint8

// The prop value types. Zero is never a type.
const (
	TypeU32 PropType = iota + 1
	TypeF32
	TypeString
	TypeBytes
)

// PropID names one prop.
type PropID uint16

// The v1 props. Zero is never an id.
const (
	PropText PropID = iota + 1
	PropValue
	PropState
	PropHandler
	PropPayload
	// PropIcon is the Icon an icon button draws.
	PropIcon
	// PropTime is a card's update time, a short text such as "10:16" that the host draws in the card's top right header band.
	// It requires a KindCard with a direct KindIconButton child; any other node with it is rejected.
	PropTime
)

// StatusState is the state a status node reports.
type StatusState uint32

// The v1 status states. Zero is never a state.
const (
	StateOK StatusState = iota + 1
	StateUnavailable
	StateSignInRequired
	StateStale
)

// Icon is the picture an icon button draws.
type Icon uint32

// The icons. Zero is never an icon.
const (
	// IconRefresh is the clockwise arrow for a refresh action.
	IconRefresh Icon = iota + 1
)

// DecodeErrorKind is why a tree was refused.
type DecodeErrorKind uint8

// The decode errors. Zero is never an error.
const (
	// DecodeTruncated is a length or count that runs past the input.
	DecodeTruncated DecodeErrorKind = iota + 1
	// DecodeUnknownMajor is an ABI major this version does not speak.
	DecodeUnknownMajor
	// DecodeEmptyTree is a tree with no root node.
	DecodeEmptyTree
	// DecodeBadParent is an invalid pre-order parent or an icon button without a KindCard parent.
	DecodeBadParent
	// DecodeUnknownKind is a node kind this version does not know.
	DecodeUnknownKind
	// DecodeUnknownPropType is a value type whose length cannot be known, so the rest is unreadable.
	DecodeUnknownPropType
	// DecodePropTypeMismatch is a known prop carrying the wrong value type.
	DecodePropTypeMismatch
	// DecodeDuplicateProp is a known prop set twice on one node.
	DecodeDuplicateProp
	// DecodeInvalidText is a known string prop that is not valid UTF-8.
	DecodeInvalidText
	// DecodeMissingInteractiveProp is an interactive node without its handler or payload.
	DecodeMissingInteractiveProp
	// DecodeTrailingBytes is input left over after the last node.
	DecodeTrailingBytes
	// DecodeDuplicateKey is a key used by two nodes in one tree.
	DecodeDuplicateKey
	// DecodeInvalidIcon is a missing icon on an icon button or any PropIcon value other than IconRefresh.
	DecodeInvalidIcon
	// DecodeInvalidTime is a PropTime on a node that is not a KindCard with a direct KindIconButton child.
	DecodeInvalidTime
)

// Scalar is a fixed-size field type.
type Scalar uint8

// The fixed-size field types.
const (
	U8 Scalar = iota + 1
	U16
	U32
	U64
)

// Size is the width of the scalar in bytes.
func (s Scalar) Size() int {
	switch s {
	case U8:
		return 1
	case U16:
		return 2
	case U32:
		return 4
	case U64:
		return 8
	}
	return 0
}

// Field is one fixed-size field of a record.
type Field struct {
	Name   string
	Type   Scalar
	Offset int
}

// Record is the fixed part of one encoded structure.
type Record struct {
	Size   int
	Fields []Field
}

// KindDef states one node kind.
// An interactive kind must carry PropHandler and PropPayload.
type KindDef struct {
	Name        string
	Value       NodeKind
	Interactive bool
}

// PropDef states one known prop and its only legal value type.
type PropDef struct {
	Name string
	ID   PropID
	Type PropType
}

// Member is one named value of an enumeration.
type Member struct {
	Name  string
	Value uint64
}

// Schema is the view tree encoding as data, for the generator.
type Schema struct {
	Major      uint16
	Minor      uint16
	RootParent uint32
	Tree       Record
	Node       Record
	Prop       Record
	Kinds      []KindDef
	PropTypes  []Member
	Props      []PropDef
	States     []Member
	Icons      []Member
	Errors     []Member
}

var kindDefs = []KindDef{
	{Name: "Box", Value: KindBox},
	{Name: "Row", Value: KindRow},
	{Name: "Column", Value: KindColumn},
	{Name: "Text", Value: KindText},
	{Name: "Card", Value: KindCard},
	{Name: "Badge", Value: KindBadge},
	{Name: "Button", Value: KindButton, Interactive: true},
	{Name: "Progress", Value: KindProgress},
	{Name: "Status", Value: KindStatus},
	{Name: "IconButton", Value: KindIconButton, Interactive: true},
}

var propDefs = []PropDef{
	{Name: "Text", ID: PropText, Type: TypeString},
	{Name: "Value", ID: PropValue, Type: TypeF32},
	{Name: "State", ID: PropState, Type: TypeU32},
	{Name: "Handler", ID: PropHandler, Type: TypeU32},
	{Name: "Payload", ID: PropPayload, Type: TypeBytes},
	{Name: "Icon", ID: PropIcon, Type: TypeU32},
	{Name: "Time", ID: PropTime, Type: TypeString},
}

var errorDefs = []Member{
	{Name: "Truncated", Value: uint64(DecodeTruncated)},
	{Name: "UnknownMajor", Value: uint64(DecodeUnknownMajor)},
	{Name: "EmptyTree", Value: uint64(DecodeEmptyTree)},
	{Name: "BadParent", Value: uint64(DecodeBadParent)},
	{Name: "UnknownKind", Value: uint64(DecodeUnknownKind)},
	{Name: "UnknownPropType", Value: uint64(DecodeUnknownPropType)},
	{Name: "PropTypeMismatch", Value: uint64(DecodePropTypeMismatch)},
	{Name: "DuplicateProp", Value: uint64(DecodeDuplicateProp)},
	{Name: "InvalidText", Value: uint64(DecodeInvalidText)},
	{Name: "MissingInteractiveProp", Value: uint64(DecodeMissingInteractiveProp)},
	{Name: "TrailingBytes", Value: uint64(DecodeTrailingBytes)},
	{Name: "DuplicateKey", Value: uint64(DecodeDuplicateKey)},
	{Name: "InvalidIcon", Value: uint64(DecodeInvalidIcon)},
	{Name: "InvalidTime", Value: uint64(DecodeInvalidTime)},
}

// ViewTreeSchema is the view tree encoding the generator and the Go codec share.
func ViewTreeSchema() Schema {
	return Schema{
		Major:      ABIMajor,
		Minor:      ABIMinor,
		RootParent: RootParent,
		Tree: Record{Size: treeHeaderSize, Fields: []Field{
			{Name: "AbiMajor", Type: U16, Offset: treeOffMajor},
			{Name: "AbiMinor", Type: U16, Offset: treeOffMinor},
			{Name: "NodeCount", Type: U32, Offset: treeOffNodeCount},
		}},
		Node: Record{Size: nodeHeaderSize, Fields: []Field{
			{Name: "Key", Type: U64, Offset: nodeOffKey},
			{Name: "Kind", Type: U8, Offset: nodeOffKind},
			{Name: "Parent", Type: U32, Offset: nodeOffParent},
			{Name: "Hash", Type: U64, Offset: nodeOffHash},
			{Name: "PropCount", Type: U16, Offset: nodeOffPropCount},
		}},
		Prop: Record{Size: propHeaderSize, Fields: []Field{
			{Name: "Id", Type: U16, Offset: propOffID},
			{Name: "ValueType", Type: U8, Offset: propOffType},
		}},
		Kinds: kindDefs,
		PropTypes: []Member{
			{Name: "U32", Value: uint64(TypeU32)},
			{Name: "F32", Value: uint64(TypeF32)},
			{Name: "String", Value: uint64(TypeString)},
			{Name: "Bytes", Value: uint64(TypeBytes)},
		},
		Props: propDefs,
		States: []Member{
			{Name: "Ok", Value: uint64(StateOK)},
			{Name: "Unavailable", Value: uint64(StateUnavailable)},
			{Name: "SignInRequired", Value: uint64(StateSignInRequired)},
			{Name: "Stale", Value: uint64(StateStale)},
		},
		Icons: []Member{
			{Name: "Refresh", Value: uint64(IconRefresh)},
		},
		Errors: errorDefs,
	}
}
