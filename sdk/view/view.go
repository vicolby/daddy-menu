// Package view builds the view tree a view module returns.
// A widget writes nested constructor calls and Finish returns the encoded tree.
package view

import (
	"encoding/binary"
	"errors"
	"math"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// ErrDuplicateKey reports two nodes in one tree with the same key.
var ErrDuplicateKey = errors.New("view: duplicate key")

// ErrInvalidTime reports a time set on a node that is not a Card with a direct icon button child.
var ErrInvalidTime = errors.New("view: a time requires a Card with a direct icon button child")

// ErrInvalidNode reports a zero Node, one no constructor made.
var ErrInvalidNode = errors.New("view: node has no kind")

// Node is one node and its children. Make one with a constructor.
type Node struct {
	kind      abi.NodeKind
	props     []byte
	propCount uint16
	children  []Node
	key       string
	keyed     bool
	cardIcon  abi.Icon
	time      string
}

// Key gives the node a key that stays with it when its siblings move.
// Use it on list items. It must be unique among the node's siblings.
func (n Node) Key(key string) Node {
	n.key, n.keyed = key, true
	return n
}

// Time sets a Card's update time, a short text such as "10:16", which the host draws in the secondary color at the
// card's top right, immediately left of the refresh icon, and never over the title. Write the time alone, with no
// "Updated" label: beside the refresh icon it needs none. An empty text sets nothing.
// For non-empty text, Finish returns ErrInvalidTime unless the node is a Card with a direct icon button child.
func (n Node) Time(text string) Node {
	n.time = text
	return n
}

// Box is a plain container.
func Box(children ...Node) Node { return Node{kind: abi.KindBox, children: children} }

// Row lays its children out horizontally.
func Row(children ...Node) Node { return Node{kind: abi.KindRow, children: children} }

// Column lays its children out vertically.
func Column(children ...Node) Node { return Node{kind: abi.KindColumn, children: children} }

// Text follows the shell's text-flow rules; see shell/layout/layout.odin.
func Text(text string) Node { return labeled(abi.KindText, text) }

// Card is a titled kit container. A direct Refresh button becomes the card's
// corner refresh icon, preserving its key, handler, and payload.
func Card(title string, children ...Node) Node {
	n := labeled(abi.KindCard, title)
	n.children = children
	copied := false
	for i, child := range children {
		if child.cardIcon == 0 {
			continue
		}
		if !copied {
			n.children = append([]Node(nil), children...)
			copied = true
		}
		child.kind = abi.KindIconButton
		child.props = appendU32(append([]byte(nil), child.props...), abi.PropIcon, uint32(child.cardIcon))
		child.propCount++
		n.children[i] = child
	}
	return n
}

// Badge is a short kit label.
func Badge(label string) Node { return labeled(abi.KindBadge, label) }

// Button is a kit button. Pressing it sends handler and payload to on_event.
// A button labeled "Refresh" directly inside a Card is drawn as its corner icon.
func Button(label string, handler uint32, payload []byte) Node {
	n := labeled(abi.KindButton, label)
	if label == "Refresh" {
		n.cardIcon = abi.IconRefresh
	}
	n.props = appendU32(n.props, abi.PropHandler, handler)
	n.props = appendBlob(n.props, abi.PropPayload, abi.TypeBytes, payload)
	n.propCount += 2
	return n
}

// IconButton is a kit button drawn as icon, with no visible label. Pressing it sends handler and payload to on_event.
// label names the action for assistive technology and is never drawn, so say what the press does, such as "Refresh".
// It must be directly inside a Card, where it sits at the card's top right corner in the secondary color and takes no room in the card's flow.
// Use abi.IconRefresh for a refresh action.
func IconButton(icon abi.Icon, label string, handler uint32, payload []byte) Node {
	n := labeled(abi.KindIconButton, label)
	n.props = appendU32(n.props, abi.PropIcon, uint32(icon))
	n.props = appendU32(n.props, abi.PropHandler, handler)
	n.props = appendBlob(n.props, abi.PropPayload, abi.TypeBytes, payload)
	n.propCount += 3
	return n
}

// Image is a bitmap in a width by height box of points, each from 1 to abi.ImageMaxSide. data is a PNG or JPEG of at
// most abi.ImageMaxBytes, and it must not be empty: an image with no bytes is an invalid tree. The shell decodes the
// bytes, and draws a placeholder in the box when those bytes do not decode or the decoded-image cache has no room.
// When there is no picture, use Status.
// label names the image for assistive technology and is never drawn, so say what it shows, such as "Acme logo".
// fit places the bitmap in the box and mask cuts the box's shape: abi.FitCover with abi.MaskCircle makes an avatar.
// The box shrinks, keeping its proportions, when its parent is narrower than width.
func Image(label string, data []byte, width, height uint32, fit abi.ImageFit, mask abi.ImageMask) Node {
	n := labeled(abi.KindImage, label)
	n.props = appendBlob(n.props, abi.PropImage, abi.TypeBytes, data)
	n.props = appendU32(n.props, abi.PropFit, uint32(fit))
	n.props = appendU32(n.props, abi.PropMask, uint32(mask))
	n.props = appendU32(n.props, abi.PropWidth, width)
	n.props = appendU32(n.props, abi.PropHeight, height)
	n.propCount += 5
	return n
}

// Field is a kit single-line text input. value is its text, which the widget owns: the shell keeps what the user types
// until the widget sends a different value, and every edit reaches on_event as an EventInput event whose Value is the
// whole text now. placeholder is shown while the text is empty. handler and payload are those of the event.
func Field(value, placeholder string, handler uint32, payload []byte) Node {
	return field(value, placeholder, false, handler, payload)
}

// SecretField is a Field that draws its text as bullets, for a token or password. The shell keeps no more of the text
// than the field shows, and the widget receives it only as events.
func SecretField(value, placeholder string, handler uint32, payload []byte) Node {
	return field(value, placeholder, true, handler, payload)
}

func field(value, placeholder string, secret bool, handler uint32, payload []byte) Node {
	n := labeled(abi.KindField, value)
	n.props = appendBlob(n.props, abi.PropPlaceholder, abi.TypeString, []byte(placeholder))
	n.propCount++
	if secret {
		n.props = appendU32(n.props, abi.PropSecret, 1)
		n.propCount++
	}
	n.props = appendU32(n.props, abi.PropHandler, handler)
	n.props = appendBlob(n.props, abi.PropPayload, abi.TypeBytes, payload)
	n.propCount += 2
	return n
}

// Select is a kit choice among options, with value the current one. Choosing an option sends an EventChange event whose
// Value is that option to on_event; the widget decides whether to adopt it by returning it as value next time.
// handler and payload are those of the event.
func Select(value string, options []string, handler uint32, payload []byte) Node {
	n := labeled(abi.KindSelect, value)
	n.props = appendBlob(n.props, abi.PropOptions, abi.TypeBytes, abi.EncodeOptions(options))
	n.props = appendU32(n.props, abi.PropHandler, handler)
	n.props = appendBlob(n.props, abi.PropPayload, abi.TypeBytes, payload)
	n.propCount += 3
	return n
}

// Progress is a kit progress bar. value is a fraction of the whole.
func Progress(value float32) Node {
	props := appendPropHeader(nil, abi.PropValue, abi.TypeF32)
	props = binary.LittleEndian.AppendUint32(props, math.Float32bits(value))
	return Node{kind: abi.KindProgress, props: props, propCount: 1}
}

// Status is a kit status line reporting state, described by label.
func Status(state abi.StatusState, label string) Node {
	n := labeled(abi.KindStatus, label)
	n.props = appendU32(n.props, abi.PropState, uint32(state))
	n.propCount++
	return n
}

// Finish encodes root and its descendants, with hashes and keys filled in.
// It returns ErrInvalidNode for a node without a kind, or ErrDuplicateKey for repeated keys.
// Text must be valid UTF-8 for the encoded tree to decode.
func Finish(root Node) ([]byte, error) {
	b := builder{keys: map[uint64]struct{}{}}
	b.buf = binary.LittleEndian.AppendUint16(b.buf, abi.ABIMajor)
	b.buf = binary.LittleEndian.AppendUint16(b.buf, abi.ABIMinor)
	countAt := len(b.buf)
	b.buf = binary.LittleEndian.AppendUint32(b.buf, 0)

	if _, err := b.emit(root, abi.RootParent, childKey(0, root, 0)); err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(b.buf[countAt:], b.count)
	return b.buf, nil
}

type builder struct {
	buf   []byte
	keys  map[uint64]struct{}
	count uint32
}

// emit writes n and its descendants in pre-order and returns n's hash.
func (b *builder) emit(n Node, parent uint32, nodeKey uint64) (uint64, error) {
	if n.kind == 0 {
		return 0, ErrInvalidNode
	}
	if n.time != "" {
		hasIcon := false
		for _, child := range n.children {
			if child.kind == abi.KindIconButton {
				hasIcon = true
				break
			}
		}
		if n.kind != abi.KindCard || !hasIcon {
			return 0, ErrInvalidTime
		}
		n.props = appendBlob(append([]byte(nil), n.props...), abi.PropTime, abi.TypeString, []byte(n.time))
		n.propCount++
	}
	if _, dup := b.keys[nodeKey]; dup {
		return 0, ErrDuplicateKey
	}
	b.keys[nodeKey] = struct{}{}

	index := b.count
	b.count++
	b.buf = binary.LittleEndian.AppendUint64(b.buf, nodeKey)
	b.buf = append(b.buf, byte(n.kind))
	b.buf = binary.LittleEndian.AppendUint32(b.buf, parent)
	hashAt := len(b.buf)
	b.buf = binary.LittleEndian.AppendUint64(b.buf, 0)
	b.buf = binary.LittleEndian.AppendUint16(b.buf, n.propCount)
	b.buf = append(b.buf, n.props...)

	// Self-delimiting props and explicit counts keep the hash input sequences unambiguous.
	h := newHash().byte(byte(n.kind)).uint64(uint64(n.propCount)).bytes(n.props).keyIdentity(n).uint64(uint64(len(n.children)))
	for i, c := range n.children {
		childHash, err := b.emit(c, index, childKey(nodeKey, c, uint32(i)))
		if err != nil {
			return 0, err
		}
		h = h.uint64(childHash)
	}
	sum := h.sum()
	binary.LittleEndian.PutUint64(b.buf[hashAt:], sum)
	return sum, nil
}

// The tags keep an authored key from colliding with a position.
const (
	tagPosition byte = 1
	tagAuthored byte = 2
)

// childKey derives n's key from its parent's key and its authored key, or else its position.
func childKey(parent uint64, n Node, position uint32) uint64 {
	h := newHash().uint64(parent).keyIdentity(n)
	if !n.keyed {
		h = h.uint64(uint64(position))
	}
	return h.sum()
}

// hash is FNV-1a over the input with a final avalanche, so a one-bit input change reaches every output bit.
// The shell only compares the result, so the function can change without an ABI break.
type hash uint64

func newHash() hash { return 14695981039346656037 }

func (h hash) byte(b byte) hash { return (h ^ hash(b)) * 1099511628211 }

func (h hash) bytes(p []byte) hash {
	for _, b := range p {
		h = h.byte(b)
	}
	return h
}

func (h hash) uint64(v uint64) hash {
	for i := 0; i < 8; i++ {
		h = h.byte(byte(v >> (8 * i)))
	}
	return h
}

func (h hash) keyIdentity(n Node) hash {
	if n.keyed {
		return h.byte(tagAuthored).uint64(uint64(len(n.key))).bytes([]byte(n.key))
	}
	return h.byte(tagPosition)
}

func (h hash) sum() uint64 {
	v := uint64(h)
	v ^= v >> 33
	v *= 0xff51afd7ed558ccd
	v ^= v >> 33
	v *= 0xc4ceb9fe1a85ec53
	v ^= v >> 33
	return v
}

func labeled(kind abi.NodeKind, label string) Node {
	return Node{kind: kind, props: appendBlob(nil, abi.PropText, abi.TypeString, []byte(label)), propCount: 1}
}

func appendU32(props []byte, id abi.PropID, v uint32) []byte {
	props = appendPropHeader(props, id, abi.TypeU32)
	return binary.LittleEndian.AppendUint32(props, v)
}

func appendBlob(props []byte, id abi.PropID, typ abi.PropType, v []byte) []byte {
	props = appendPropHeader(props, id, typ)
	props = binary.LittleEndian.AppendUint32(props, uint32(len(v)))
	return append(props, v...)
}

func appendPropHeader(props []byte, id abi.PropID, typ abi.PropType) []byte {
	props = binary.LittleEndian.AppendUint16(props, uint16(id))
	return append(props, byte(typ))
}

// Event is what on_event receives: its kind, for a press, input, or change the node's handler and payload, and for an
// input or change the text or option as Value.
type Event = abi.Event

// DecodeEvent decodes the input of an on_event call. It reports false for input it does not understand.
func DecodeEvent(input []byte) (Event, bool) { return abi.DecodeEvent(input) }

// The event kinds an on_event handler switches on.
const (
	EventShown = abi.EventShown
	EventPress = abi.EventPress
	// EventInput is an edit of a Field. Value is the field's whole text.
	EventInput = abi.EventInput
	// EventChange is a choice in a Select. Value is the chosen option.
	EventChange = abi.EventChange
)
