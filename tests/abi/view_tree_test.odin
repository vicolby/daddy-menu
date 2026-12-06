package abi_test

import "core:fmt"
import "core:mem"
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
	{"card_time", #load("testdata/valid/card_time.bin"), #load("testdata/valid/card_time.dump", string)},
	{"field", #load("testdata/valid/field.bin"), #load("testdata/valid/field.dump", string)},
	{"icon_button", #load("testdata/valid/icon_button.bin"), #load("testdata/valid/icon_button.dump", string)},
	{"image", #load("testdata/valid/image.bin"), #load("testdata/valid/image.dump", string)},
	{"root_only", #load("testdata/valid/root_only.bin"), #load("testdata/valid/root_only.dump", string)},
	{"select", #load("testdata/valid/select.bin"), #load("testdata/valid/select.dump", string)},
	{"table", #load("testdata/valid/table.bin"), #load("testdata/valid/table.dump", string)},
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
	testing.expect(t, abi.ABI_MINOR == 3)
	testing.expect(t, abi.ROOT_PARENT == 0xFFFFFFFF)
	testing.expect(t, abi.TREE_HEADER_SIZE == 8)
	testing.expect(t, abi.NODE_HEADER_SIZE == 23)
	testing.expect(t, abi.PROP_HEADER_SIZE == 3)
	testing.expect(t, u8(abi.Node_Kind.Box) == 1)
	testing.expect(t, u8(abi.Node_Kind.Button) == 7)
	testing.expect(t, u8(abi.Node_Kind.Status) == 9)
	testing.expect(t, u8(abi.Node_Kind.Icon_Button) == 10)
	testing.expect(t, u8(abi.Node_Kind.Table) == 11)
	testing.expect(t, u8(abi.Node_Kind.Table_Row) == 12)
	testing.expect(t, u8(abi.Node_Kind.Image) == 13)
	testing.expect(t, u8(abi.Node_Kind.Field) == 14)
	testing.expect(t, u8(abi.Node_Kind.Select) == 15)
	testing.expect(t, u16(abi.Prop_Id.Columns) == 8)
	testing.expect(t, u16(abi.Prop_Id.Header) == 9)
	testing.expect(t, abi.COLUMN_SIZE == 7)
	testing.expect(t, u8(abi.Column_Align.Start) == 1 && u8(abi.Column_Align.End) == 3)
	testing.expect(t, u8(abi.Column_Overflow.Wrap) == 1 && u8(abi.Column_Overflow.Truncate) == 2)
	testing.expect(t, u8(abi.Column_Width.Flex) == 1 && u8(abi.Column_Width.Fixed) == 2)
	testing.expect(t, u16(abi.Prop_Id.Icon) == 6)
	testing.expect(t, u16(abi.Prop_Id.Time) == 7)
	testing.expect(t, u16(abi.Prop_Id.Image) == 10)
	testing.expect(t, u16(abi.Prop_Id.Fit) == 11)
	testing.expect(t, u16(abi.Prop_Id.Mask) == 12)
	testing.expect(t, u16(abi.Prop_Id.Width) == 13)
	testing.expect(t, u16(abi.Prop_Id.Height) == 14)
	testing.expect(t, u32(abi.Image_Fit.Contain) == 1 && u32(abi.Image_Fit.Cover) == 2 && u32(abi.Image_Fit.Fill) == 3)
	testing.expect(t, u32(abi.Image_Mask.None) == 1 && u32(abi.Image_Mask.Rounded) == 2 && u32(abi.Image_Mask.Circle) == 3)
	testing.expect(t, abi.IMAGE_MAX_BYTES == 128 * 1024 && abi.IMAGE_MAX_SIDE == 256)
	testing.expect(t, u16(abi.Prop_Id.Placeholder) == 15)
	testing.expect(t, u16(abi.Prop_Id.Secret) == 16)
	testing.expect(t, u16(abi.Prop_Id.Options) == 17)
	testing.expect(t, u32(abi.Icon.Refresh) == 1)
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

// An image carries at most IMAGE_MAX_BYTES, and the generated decoder counts the bytes, not the node.
@(test)
image_bytes_over_the_cap_are_refused :: proc(t: ^testing.T) {
	for extra in 0 ..= 1 {
		data := make([dynamic]byte)
		defer delete(data)
		append(&data, 1, 0, 2, 0, 1, 0, 0, 0)
		append(&data, 1, 0, 0, 0, 0, 0, 0, 0, u8(abi.Node_Kind.Image), 255, 255, 255, 255, 2, 0, 0, 0, 0, 0, 0, 0, 3, 0)
		append(&data, u8(abi.Prop_Id.Image), 0, u8(abi.Prop_Type.Bytes))
		n := abi.IMAGE_MAX_BYTES + extra
		append(&data, u8(n), u8(n >> 8), u8(n >> 16), 0)
		resize(&data, len(data) + n)
		for id in ([?]abi.Prop_Id{.Width, .Height}) {
			append(&data, u8(id), 0, u8(abi.Prop_Type.U32), 8, 0, 0, 0)
		}
		// The prop count above says 3: the bytes, the width, and the height.
		tree, err := abi.decode(data[:])
		defer abi.destroy(tree)
		testing.expectf(t, err.kind == (abi.Decode_Error_Kind.None if extra == 0 else .Invalid_Image), "%d extra: %v", extra, err)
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
	data: []byte
	for fixture in valid_fixtures {
		if fixture.name == "widget" {
			data = fixture.data
			break
		}
	}
	tree, err := abi.decode(data)
	defer abi.destroy(tree)
	if !testing.expect(t, err.kind == .None) {
		return
	}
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

// no_props is a root without props.
no_props := []byte {
	1, 0, 0, 0, 1, 0, 0, 0,
	1, 0, 0, 0, 0, 0, 0, 0, 1, 255, 255, 255, 255, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0,
}

// sparse_props has fewer props than nodes, so the prop array ends up smaller than it started.
sparse_props := []byte {
	1, 0, 0, 0, 2, 0, 0, 0,
	1, 0, 0, 0, 0, 0, 0, 0, 1, 255, 255, 255, 255, 2, 0, 0, 0, 0, 0, 0, 0, 1, 0,
	1, 0, 3, 1, 0, 0, 0, 'a',
	2, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0,
}

// Size_Checked records each live block, so a free or resize naming the wrong size is caught.
Size_Checked :: struct {
	backing:     mem.Allocator,
	live:        map[rawptr]int,
	wrong_sizes: int,
	fail_resize: bool,
}

size_checked_proc :: proc(data: rawptr, mode: mem.Allocator_Mode, size, alignment: int, old_memory: rawptr, old_size: int, loc := #caller_location) -> ([]byte, mem.Allocator_Error) {
	c := (^Size_Checked)(data)
	resize := mode == .Resize || mode == .Resize_Non_Zeroed
	if c.fail_resize && resize {
		return nil, .Out_Of_Memory
	}
	if (resize || mode == .Free) && old_memory != nil {
		if c.live[old_memory] != old_size {
			c.wrong_sizes += 1
		}
		delete_key(&c.live, old_memory)
	}
	out, err := c.backing.procedure(c.backing.data, mode, size, alignment, old_memory, old_size, loc)
	if err == nil && (resize || mode == .Alloc || mode == .Alloc_Non_Zeroed) {
		c.live[raw_data(out)] = size
	}
	return out, err
}

size_checked_make :: proc() -> Size_Checked {
	return Size_Checked{backing = context.allocator, live = make(map[rawptr]int)}
}

size_checked_allocator :: proc(c: ^Size_Checked) -> mem.Allocator {
	return mem.Allocator{procedure = size_checked_proc, data = c}
}

@(test)
frees_name_the_allocated_size :: proc(t: ^testing.T) {
	checked := size_checked_make()
	defer delete(checked.live)
	allocator := size_checked_allocator(&checked)

	check :: proc(t: ^testing.T, checked: ^Size_Checked, allocator: mem.Allocator, name: string, data: []byte) {
		tree, _ := abi.decode(data, allocator)
		abi.destroy(tree, allocator)
		testing.expectf(t, checked.wrong_sizes == 0, "%s: %d frees named the wrong size", name, checked.wrong_sizes)
		testing.expectf(t, len(checked.live) == 0, "%s: %d blocks leaked", name, len(checked.live))
		checked.wrong_sizes = 0
		clear(&checked.live)
	}
	check(t, &checked, allocator, "no_props", no_props)
	check(t, &checked, allocator, "sparse_props", sparse_props)
	for fixture in valid_fixtures {
		check(t, &checked, allocator, fixture.name, fixture.data)
	}
	for fixture in malformed_fixtures {
		check(t, &checked, allocator, fixture.name, fixture.data)
	}
}

@(test)
failed_shrink_is_out_of_memory :: proc(t: ^testing.T) {
	checked := size_checked_make()
	defer delete(checked.live)
	checked.fail_resize = true
	allocator := size_checked_allocator(&checked)

	tree, err := abi.decode(sparse_props, allocator)
	testing.expect(t, err.kind == .Out_Of_Memory)
	testing.expect(t, len(tree.nodes) == 0)
	testing.expect(t, len(tree.props) == 0)
	testing.expect(t, checked.wrong_sizes == 0)
	testing.expect(t, len(checked.live) == 0)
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

@(test)
options_list_reads_back :: proc(t: ^testing.T) {
	// count 3, then "a", "b", "h\xc3\xa9llo".
	list := []byte{3, 0, 0, 0, 1, 0, 0, 0, 'a', 1, 0, 0, 0, 'b', 6, 0, 0, 0, 'h', 0xc3, 0xa9, 'l', 'l', 'o'}
	testing.expect(t, abi.valid_options(list))
	testing.expect_value(t, abi.option_count(list), 3)
	for want, i in ([]string{"a", "b", "h\u00e9llo"}) {
		got, ok := abi.option_at(list, i)
		testing.expect(t, ok)
		testing.expect_value(t, got, want)
	}
	_, past := abi.option_at(list, 3)
	testing.expect(t, !past)
	_, before := abi.option_at(list, -1)
	testing.expect(t, !before)
	testing.expect(t, abi.valid_options([]byte{0, 0, 0, 0}))
	testing.expect_value(t, abi.option_count([]byte{0, 0, 0, 0}), 0)
}

@(test)
malformed_options_are_refused :: proc(t: ^testing.T) {
	for list in ([][]byte{{}, {1, 0}, {1, 0, 0, 0}, {2, 0, 0, 0, 1, 0, 0, 0, 'a'}, {1, 0, 0, 0, 9, 0, 0, 0, 'a'}, {1, 0, 0, 0, 1, 0, 0, 0, 0xff}, {0, 0, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff}}) {
		testing.expectf(t, !abi.valid_options(list), "%v", list)
	}
}
