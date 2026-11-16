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

// Core_Banner is what the shell says above every widget during core recovery or downtime. The widgets under it keep
// their last real trees.
Core_Banner :: enum u8 {
	Restarting,
	Down,
}

// CORE_BANNER_NAMES is the name the reference images of each banner carry.
@(rodata)
CORE_BANNER_NAMES := [Core_Banner]string {
	.Restarting = "core-restarting",
	.Down       = "core-down",
}

CORE_RESTARTING :: "Core restarting"
CORE_RESTARTING_DETAIL :: "Showing each widget's last render"
CORE_DOWN :: "Core is down"
// RECOVERY is how a person brings a down core back. The supervisor has stopped trying, so only a new shell does.
RECOVERY :: "Quit Daddy Menu and open it again to start the core"

// banner_tree encodes the banner of a core state: a card titled by the state. A restarting core gets one status line. A
// down core gets the recovery text, then reason, why the supervisor gave up, as text lines that wrap, since a status
// line would cut the recovery text short. The result is the caller's.
banner_tree :: proc(banner: Core_Banner, reason: string, allocator := context.allocator) -> []byte {
	Line :: struct {
		kind:  abi.Node_Kind,
		text:  string,
		state: u32,
	}
	title: string
	lines: [2]Line
	count := 0
	switch banner {
	case .Restarting:
		title = CORE_RESTARTING
		lines[0] = {.Status, CORE_RESTARTING_DETAIL, u32(abi.Status_State.Stale)}
		count = 1
	case .Down:
		title = CORE_DOWN
		lines[0] = {.Text, RECOVERY, 0}
		count = 1
		if reason != "" {
			lines[1] = {.Text, reason, 0}
			count = 2
		}
	}
	out := make([dynamic]byte, allocator)
	put_u16(&out, abi.ABI_MAJOR)
	put_u16(&out, abi.ABI_MINOR)
	put_u32(&out, u32(1 + count))

	root_hash := mix(mix(SEED, u64(abi.Node_Kind.Card)), hash_text(title))
	hashes: [2]u64
	for line, i in lines[:count] {
		hashes[i] = mix(mix(mix(SEED, u64(line.kind)), hash_text(line.text)), u64(line.state))
		root_hash = mix(root_hash, hashes[i])
	}
	put_node(&out, 1, .Card, abi.ROOT_PARENT, root_hash, title, nil)
	for &line, i in lines[:count] {
		put_node(&out, u64(i + 2), line.kind, 0, hashes[i], line.text, line.kind == .Status ? &line.state : nil)
	}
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
