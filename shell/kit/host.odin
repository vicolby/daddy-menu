package kit

import "core:encoding/endian"
import abi "../abi"
import "../tokens"

// Host_State is a state the shell draws for a widget when it has no tree of the widget's own to show.
// The core's error card is not one: the core sends it as the widget's tree.
Host_State :: enum u8 {
	// Loading is a widget the core listed whose first tree has not arrived. It is the only time the shell has no tree.
	Loading,
	// Stopped_Responding is a widget whose running instance the core cut off.
	Stopped_Responding,
}

// HOST_STATE_NAMES is the name the reference images of each host state carry.
@(rodata)
HOST_STATE_NAMES := [Host_State]string {
	.Loading            = "host-loading",
	.Stopped_Responding = "host-stopped",
}

// STOPPED_RESPONDING is what a widget cut off says, and LOADING what a widget waiting for its first tree says.
STOPPED_RESPONDING :: "Stopped responding"
LOADING :: "Loading" + tokens.ELLIPSIS

// host_tree encodes the tree of a host state: a card titled by the widget, saying what is going on.
// The tree is an ordinary view tree, so it is laid out and drawn like any other, and the first real tree replaces it.
// The result is the caller's.
host_tree :: proc(state: Host_State, title: string, allocator := context.allocator) -> []byte {
	out := make([dynamic]byte, allocator)
	put_u16(&out, abi.ABI_MAJOR)
	put_u16(&out, abi.ABI_MINOR)
	put_u32(&out, 2)

	child_kind: abi.Node_Kind
	child_text: string
	child_state: u32
	switch state {
	case .Loading:
		child_kind, child_text = .Text, LOADING
	case .Stopped_Responding:
		child_kind, child_text, child_state = .Status, STOPPED_RESPONDING, u32(abi.Status_State.Unavailable)
	}
	child_hash := mix(mix(mix(SEED, u64(child_kind)), hash_text(child_text)), u64(child_state))
	root_hash := mix(mix(mix(SEED, u64(abi.Node_Kind.Card)), hash_text(title)), child_hash)

	put_node(&out, 1, .Card, abi.ROOT_PARENT, root_hash, title, nil)
	put_node(&out, 2, child_kind, 0, child_hash, child_text, child_kind == .Status ? &child_state : nil)
	return out[:]
}

@(private)
SEED :: u64(14695981039346656037)

@(private)
mix :: proc(h, v: u64) -> u64 {
	return (h ~ v) * 1099511628211
}

@(private)
hash_text :: proc(text: string) -> u64 {
	h := mix(SEED, u64(len(text)))
	for b in transmute([]byte)text {
		h = mix(h, u64(b))
	}
	return h
}

@(private)
put_node :: proc(out: ^[dynamic]byte, key: u64, kind: abi.Node_Kind, parent: u32, hash: u64, text: string, state: ^u32) {
	put_u64(out, key)
	append(out, u8(kind))
	put_u32(out, parent)
	put_u64(out, hash)
	count := 0
	if text != "" {
		count += 1
	}
	if state != nil {
		count += 1
	}
	put_u16(out, u16(count))
	if text != "" {
		put_u16(out, u16(abi.Prop_Id.Text))
		append(out, u8(abi.Prop_Type.String))
		put_u32(out, u32(len(text)))
		append(out, ..transmute([]byte)text)
	}
	if state != nil {
		put_u16(out, u16(abi.Prop_Id.State))
		append(out, u8(abi.Prop_Type.U32))
		put_u32(out, state^)
	}
}

@(private)
put_u16 :: proc(out: ^[dynamic]byte, v: u16) {
	b: [2]byte
	endian.put_u16(b[:], .Little, v)
	append(out, ..b[:])
}

@(private)
put_u32 :: proc(out: ^[dynamic]byte, v: u32) {
	b: [4]byte
	endian.put_u32(b[:], .Little, v)
	append(out, ..b[:])
}

@(private)
put_u64 :: proc(out: ^[dynamic]byte, v: u64) {
	b: [8]byte
	endian.put_u64(b[:], .Little, v)
	append(out, ..b[:])
}
