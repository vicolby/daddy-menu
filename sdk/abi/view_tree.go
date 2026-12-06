package abi

import (
	"encoding/binary"
	"math"
)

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
// Minor 1 added the icon button kind and the icon prop.
// Minor 2 added the time prop of a card, the table and table row kinds and the columns and header props, and the image kind with the image, fit, mask, width, and height props.
// Minor 3 added the field and select kinds and the placeholder, secret, and options props.
const (
	ABIMajor uint16 = 1
	ABIMinor uint16 = 3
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
	// KindTable is a table: its children are KindTableRow nodes, and PropColumns describes its columns.
	// A table needs no column prop; every column then wraps its text, starts it at the left, and shares spare width equally.
	KindTable
	// KindTableRow is one row of a table. It requires a KindTable parent. Each child is one cell, and a cell is
	// a text, badge, status, progress, box, row, or column node. Every descendant of a cell must also be one of these kinds.
	// The table counts cells from the left; a row with fewer cells than columns leaves the rest empty.
	// PropHeader set to 1 makes the row a header row.
	KindTableRow
	// KindImage is a bitmap the shell decodes from PropImage and draws in a PropWidth by PropHeight box. Its text is
	// the accessible label and is never drawn. PropImage must hold at least one byte; an image with no bytes is
	// rejected. Bytes that are present and do not decode as PNG or JPEG draw a placeholder, not an error.
	KindImage
	// KindField is a single-line text input the shell owns. PropText is its value and PropPlaceholder is shown while it is empty.
	// PropSecret set to 1 masks the display. The user's edits reach the widget as EventInput events carrying the whole value.
	KindField
	// KindSelect is a choice among the strings of PropOptions, with PropText as the current choice.
	// A choice reaches the widget as an EventChange event carrying the chosen option.
	KindSelect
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
	// PropColumns is a table's column list: ColumnSize bytes per column, from the left, in the form AppendColumn writes.
	// Extra columns use the defaults documented on KindTable.
	PropColumns
	// PropHeader is 1 on a table row that is a header row and 0 on one that is not.
	PropHeader
	// PropImage is the encoded PNG or JPEG bytes of an image, from one byte to ImageMaxBytes. An image without it is rejected.
	PropImage
	// PropFit is the ImageFit of an image. An image without it is FitContain.
	PropFit
	// PropMask is the ImageMask of an image. An image without it is MaskNone.
	PropMask
	// PropWidth and PropHeight are the size of an image's box in points, each from 1 to ImageMaxSide.
	// The box shrinks, keeping its proportions, to the width its parent has.
	PropWidth
	PropHeight
	// PropPlaceholder is the string a field shows while its value is empty.
	PropPlaceholder
	// PropSecret is 1 on a field whose value the shell masks, and 0 otherwise.
	PropSecret
	// PropOptions is a select's choices, as an options list: count:u32 then count of (len:u32 UTF-8).
	PropOptions
)

// The image limits, which the shell and the SDK share.
const (
	// ImageMaxBytes is the most encoded bytes one image carries.
	ImageMaxBytes = 128 << 10
	// ImageMaxSide is the longest side of an image's box, in points.
	ImageMaxSide = 256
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

// ColumnAlign is where a table column places the content of its cells.
type ColumnAlign uint8

// The column alignments. Zero is never an alignment.
// Alignment applies to text, badge, and status cells. Other cells fill their column.
const (
	AlignStart ColumnAlign = iota + 1
	AlignCenter
	AlignEnd
)

// ColumnOverflow is what a table column does with a cell that is wider than the column.
type ColumnOverflow uint8

// The column overflow rules. Zero is never a rule.
const (
	// OverflowWrap breaks text and status labels over several lines.
	OverflowWrap ColumnOverflow = iota + 1
	// OverflowTruncate keeps the first line of text and status labels and ends it in an ellipsis.
	OverflowTruncate
)

// ColumnWidthKind is how a table column takes its width.
type ColumnWidthKind uint8

// The column width kinds. Zero is never a kind.
const (
	// WidthFlex shares the width left after fixed columns and column gaps in proportion to Column.Width.
	WidthFlex ColumnWidthKind = iota + 1
	// WidthFixed is Column.Width points, narrowed only when the table is narrower than its fixed columns together.
	WidthFixed
)

// ColumnSize is the number of bytes one column takes in PropColumns:
//
//	column = align:u8 overflow:u8 width_kind:u8 width:f32
const ColumnSize = 7

// Column is one decoded column of a table.
// Width is a weight above zero for WidthFlex and a width in points above zero for WidthFixed, and it is finite.
type Column struct {
	Align     ColumnAlign
	Overflow  ColumnOverflow
	WidthKind ColumnWidthKind
	Width     float32
}

// Valid reports whether c uses only known values and a finite width above zero.
func (c Column) Valid() bool {
	return c.Align >= AlignStart && c.Align <= AlignEnd &&
		c.Overflow >= OverflowWrap && c.Overflow <= OverflowTruncate &&
		c.WidthKind >= WidthFlex && c.WidthKind <= WidthFixed &&
		c.Width > 0 && c.Width <= math.MaxFloat32
}

// AppendColumn appends c in the form PropColumns holds.
func AppendColumn(dst []byte, c Column) []byte {
	dst = append(dst, byte(c.Align), byte(c.Overflow), byte(c.WidthKind))
	return binary.LittleEndian.AppendUint32(dst, math.Float32bits(c.Width))
}

// ValidColumns reports whether b is a whole number of valid columns.
func ValidColumns(b []byte) bool {
	if len(b)%ColumnSize != 0 {
		return false
	}
	for ; len(b) > 0; b = b[ColumnSize:] {
		if !decodeColumn(b).Valid() {
			return false
		}
	}
	return true
}

func decodeColumn(b []byte) Column {
	return Column{
		Align:     ColumnAlign(b[0]),
		Overflow:  ColumnOverflow(b[1]),
		WidthKind: ColumnWidthKind(b[2]),
		Width:     math.Float32frombits(binary.LittleEndian.Uint32(b[3:])),
	}
}

// ImageFit is how an image's bitmap fills its box.
type ImageFit uint32

// The image fits. Zero is never a fit.
const (
	// FitContain scales the bitmap, keeping its proportions, to the largest size that fits inside the box and centers it.
	FitContain ImageFit = iota + 1
	// FitCover scales the bitmap, keeping its proportions, to the smallest size that covers the box and crops the rest.
	FitCover
	// FitFill stretches the bitmap to the box.
	FitFill
)

// ImageMask is the shape an image's box is cut to.
type ImageMask uint32

// The image masks. Zero is never a mask.
const (
	// MaskNone leaves the box square.
	MaskNone ImageMask = iota + 1
	// MaskRounded rounds the box's corners by the host's image radius.
	MaskRounded
	// MaskCircle rounds the box's corners by half its shorter side, so a square box is a circle.
	MaskCircle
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
	// DecodeBadParent is an invalid pre-order parent, an icon button without a KindCard parent, a table row
	// without a KindTable parent, a child of a table that is not a table row, or a table cell or descendant that violates
	// KindTableRow's display-only restrictions.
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
	// DecodeInvalidTable is a PropColumns that is not a whole number of valid columns, or a PropHeader other than 0 or 1.
	DecodeInvalidTable
	// DecodeInvalidImage is an image without a PropWidth and PropHeight inside 1 to ImageMaxSide, with no PropImage
	// bytes or more than ImageMaxBytes of them, or any PropFit or PropMask value this version does not know.
	DecodeInvalidImage
	// DecodeInvalidSecret is a PropSecret other than 0 or 1.
	DecodeInvalidSecret
	// DecodeInvalidOptions is a PropOptions value that is not a well-formed options list of valid UTF-8 strings.
	DecodeInvalidOptions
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
	// ColumnSize is the byte size of one column in PropColumns.
	ColumnSize int
	Aligns     []Member
	Overflows  []Member
	WidthKinds []Member
	Fits       []Member
	Masks      []Member
	Errors     []Member
	// ImageMaxBytes and ImageMaxSide are the image limits the decoders enforce.
	ImageMaxBytes uint32
	ImageMaxSide  uint32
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
	{Name: "Table", Value: KindTable},
	{Name: "TableRow", Value: KindTableRow},
	{Name: "Image", Value: KindImage},
	{Name: "Field", Value: KindField, Interactive: true},
	{Name: "Select", Value: KindSelect, Interactive: true},
}

var propDefs = []PropDef{
	{Name: "Text", ID: PropText, Type: TypeString},
	{Name: "Value", ID: PropValue, Type: TypeF32},
	{Name: "State", ID: PropState, Type: TypeU32},
	{Name: "Handler", ID: PropHandler, Type: TypeU32},
	{Name: "Payload", ID: PropPayload, Type: TypeBytes},
	{Name: "Icon", ID: PropIcon, Type: TypeU32},
	{Name: "Time", ID: PropTime, Type: TypeString},
	{Name: "Columns", ID: PropColumns, Type: TypeBytes},
	{Name: "Header", ID: PropHeader, Type: TypeU32},
	{Name: "Image", ID: PropImage, Type: TypeBytes},
	{Name: "Fit", ID: PropFit, Type: TypeU32},
	{Name: "Mask", ID: PropMask, Type: TypeU32},
	{Name: "Width", ID: PropWidth, Type: TypeU32},
	{Name: "Height", ID: PropHeight, Type: TypeU32},
	{Name: "Placeholder", ID: PropPlaceholder, Type: TypeString},
	{Name: "Secret", ID: PropSecret, Type: TypeU32},
	{Name: "Options", ID: PropOptions, Type: TypeBytes},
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
	{Name: "InvalidTable", Value: uint64(DecodeInvalidTable)},
	{Name: "InvalidImage", Value: uint64(DecodeInvalidImage)},
	{Name: "InvalidSecret", Value: uint64(DecodeInvalidSecret)},
	{Name: "InvalidOptions", Value: uint64(DecodeInvalidOptions)},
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
		ColumnSize: ColumnSize,
		Aligns: []Member{
			{Name: "Start", Value: uint64(AlignStart)},
			{Name: "Center", Value: uint64(AlignCenter)},
			{Name: "End", Value: uint64(AlignEnd)},
		},
		Overflows: []Member{
			{Name: "Wrap", Value: uint64(OverflowWrap)},
			{Name: "Truncate", Value: uint64(OverflowTruncate)},
		},
		WidthKinds: []Member{
			{Name: "Flex", Value: uint64(WidthFlex)},
			{Name: "Fixed", Value: uint64(WidthFixed)},
		},
		Fits: []Member{
			{Name: "Contain", Value: uint64(FitContain)},
			{Name: "Cover", Value: uint64(FitCover)},
			{Name: "Fill", Value: uint64(FitFill)},
		},
		Masks: []Member{
			{Name: "None", Value: uint64(MaskNone)},
			{Name: "Rounded", Value: uint64(MaskRounded)},
			{Name: "Circle", Value: uint64(MaskCircle)},
		},
		Errors:        errorDefs,
		ImageMaxBytes: ImageMaxBytes,
		ImageMaxSide:  ImageMaxSide,
	}
}
