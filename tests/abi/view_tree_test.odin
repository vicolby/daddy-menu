package abi_test

import "core:fmt"
import "core:strings"
import "core:testing"
import abi "../../shell/abi"

Valid_Fixture :: struct {
	name: string,
	data: []byte,
	dump: string,
}

// valid_fixtures is sorted by name, the order the mutation digest walks.
valid_fixtures := [?]Valid_Fixture {
	{"root_only", #load("testdata/valid/root_only.bin"), #load("testdata/valid/root_only.dump", string)},
	{"unknown_minor", #load("testdata/valid/unknown_minor.bin"), #load("testdata/valid/unknown_minor.dump", string)},
	{"widget", #load("testdata/valid/widget.bin"), #load("testdata/valid/widget.dump", string)},
}

malformed_fixtures := #load_directory("testdata/malformed")
mutations_sum := #load("testdata/mutations.sum", string)

dump :: proc(tree: abi.Tree) -> string {
	b := strings.builder_make()
	fmt.sbprintf(&b, "tree major=%d minor=%d nodes=%d\n", tree.major, tree.minor, len(tree.nodes))
	for node in tree.nodes {
		props := abi.node_props(tree, node)
		fmt.sbprintf(&b, "node key=%016x kind=%d parent=%08x hash=%016x props=%d\n", node.key, u8(node.kind), node.parent, node.hash, len(props))
		for prop in props {
			switch v in prop.value {
			case u32:
				fmt.sbprintf(&b, "prop id=%d type=%d value=%08x", u16(prop.id), u8(abi.Prop_Type.U32), v)
			case f32:
				fmt.sbprintf(&b, "prop id=%d type=%d value=%08x", u16(prop.id), u8(abi.Prop_Type.F32), transmute(u32)v)
			case string:
				fmt.sbprintf(&b, "prop id=%d type=%d value=", u16(prop.id), u8(abi.Prop_Type.String))
				for c in transmute([]byte)v {
					fmt.sbprintf(&b, "%02x", c)
				}
			case []byte:
				fmt.sbprintf(&b, "prop id=%d type=%d value=", u16(prop.id), u8(abi.Prop_Type.Bytes))
				for c in v {
					fmt.sbprintf(&b, "%02x", c)
				}
			}
			strings.write_byte(&b, '\n')
		}
	}
	return strings.to_string(b)
}

error_name :: proc(kind: abi.Decode_Error_Kind) -> string {
	name := fmt.aprintf("%v", kind)
	defer delete(name)
	return strings.to_lower(name)
}

outcome :: proc(data: []byte) -> string {
	tree, err := abi.decode(data)
	if err.kind == .None {
		defer abi.destroy(tree)
		return dump(tree)
	}
	name := error_name(err.kind)
	defer delete(name)
	return fmt.aprintf("error %s %d\n", name, err.major)
}

@(test)
schema_pins :: proc(t: ^testing.T) {
	testing.expect(t, abi.ABI_MAJOR == 1)
	testing.expect(t, abi.ABI_MINOR == 0)
	testing.expect(t, abi.ROOT_PARENT == 0xFFFFFFFF)
	testing.expect(t, abi.TREE_HEADER_SIZE == 8)
	testing.expect(t, abi.NODE_HEADER_SIZE == 23)
	testing.expect(t, abi.PROP_HEADER_SIZE == 3)
	testing.expect(t, u8(abi.Node_Kind.Box) == 1)
	testing.expect(t, u8(abi.Node_Kind.Button) == 7)
	testing.expect(t, u8(abi.Node_Kind.Status) == 9)
	testing.expect(t, u16(abi.Prop_Id.Handler) == 4)
	testing.expect(t, u32(abi.Status_State.Stale) == 4)
}

@(test)
golden_valid :: proc(t: ^testing.T) {
	for fixture in valid_fixtures {
		tree, err := abi.decode(fixture.data)
		defer abi.destroy(tree)
		testing.expectf(t, err.kind == .None, "%s: %v", fixture.name, err)
		got := dump(tree)
		defer delete(got)
		testing.expectf(t, got == fixture.dump, "%s:\n%s\n%s", fixture.name, got, fixture.dump)
	}
}

@(test)
golden_malformed :: proc(t: ^testing.T) {
	testing.expect(t, len(malformed_fixtures) > 0)
	for fixture in malformed_fixtures {
		want, _, _ := strings.partition(fixture.name, "-")
		tree, err := abi.decode(fixture.data)
		defer abi.destroy(tree)
		testing.expectf(t, err.kind != .None, "%s: decoded", fixture.name)
		got := error_name(err.kind)
		defer delete(got)
		testing.expectf(t, got == want, "%s: got %s", fixture.name, got)
	}
}

@(test)
unknown_major_carries_major :: proc(t: ^testing.T) {
	data := []byte{7, 0, 0, 0, 1, 0, 0, 0}
	tree, err := abi.decode(data)
	defer abi.destroy(tree)
	testing.expect(t, err.kind == .Unknown_Major)
	testing.expect(t, err.major == 7)
}

@(test)
failed_decode_is_empty :: proc(t: ^testing.T) {
	// A root that decodes, then a second node with a bad parent.
	data := []byte {
		1, 0, 0, 0, 2, 0, 0, 0,
		1, 0, 0, 0, 0, 0, 0, 0, 1, 255, 255, 255, 255, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		2, 0, 0, 0, 0, 0, 0, 0, 1, 9, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	tree, err := abi.decode(data)
	defer abi.destroy(tree)
	testing.expect(t, err.kind == .Bad_Parent)
	testing.expect(t, len(tree.nodes) == 0)
	testing.expect(t, len(tree.props) == 0)
}

@(test)
props_are_per_node :: proc(t: ^testing.T) {
	tree, err := abi.decode(valid_fixtures[2].data)
	defer abi.destroy(tree)
	testing.expect(t, err.kind == .None)
	root := tree.nodes[0]
	testing.expect(t, root.kind == .Card)
	testing.expect(t, root.parent == abi.ROOT_PARENT)
	props := abi.node_props(tree, root)
	testing.expect(t, len(props) == 1)
	testing.expect(t, props[0].id == .Text)
	text, ok := props[0].value.(string)
	testing.expect(t, ok)
	testing.expect(t, text == "Usage")
}

// mutations matches TestMutations in view_tree_test.go.
@(test)
mutations :: proc(t: ^testing.T) {
	digest := u64(14695981039346656037)
	add :: proc(digest: ^u64, s: string) {
		for i in 0 ..< len(s) {
			digest^ = (digest^ ~ u64(s[i])) * 1099511628211
		}
	}
	for fixture in valid_fixtures {
		for i in 0 ..< len(fixture.data) {
			got := outcome(fixture.data[:i])
			defer delete(got)
			add(&digest, got)
		}
		mutated := make([]byte, len(fixture.data))
		defer delete(mutated)
		for i in 0 ..< len(fixture.data) {
			for mask in ([]byte{0x01, 0x80, 0xFF}) {
				copy(mutated, fixture.data)
				mutated[i] ~= mask
				got := outcome(mutated)
				defer delete(got)
				add(&digest, got)
			}
		}
	}
	got := fmt.aprintf("%016x\n", digest)
	defer delete(got)
	testing.expectf(t, got == mutations_sum, "digest %s, fixture %s", got, mutations_sum)
}
