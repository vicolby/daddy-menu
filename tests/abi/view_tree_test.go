package abi_test

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/codecgen"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

var update = flag.Bool("update", false, "rewrite the golden fixtures")

// The numbers below restate the encoding by hand, so a schema edit that moves one fails here.
const (
	kindBox    = 1
	kindText   = 4
	kindButton = 7

	kindIconButton = 10
	kindTable      = 11
	kindTableRow   = 12
	kindImage      = 13

	typeU32    = 1
	typeF32    = 2
	typeString = 3
	typeBytes  = 4

	propText    = 1
	propValue   = 2
	propState   = 3
	propHandler = 4
	propPayload = 5
	propIcon    = 6
	propTime    = 7
	propColumns = 8
	propHeader  = 9
	propImage   = 10
	propFit     = 11
	propMask    = 12
	propWidth   = 13
	propHeight  = 14

	propUnknown = 999
	noParent    = 0xFFFFFFFF
)

type rawProp struct {
	id  uint16
	typ uint8
	val []byte
}

type rawNode struct {
	key    uint64
	kind   uint8
	parent uint32
	hash   uint64
	props  []rawProp
}

func rawTree(major, minor uint16, nodes ...rawNode) []byte {
	buf := rawHeader(major, minor, uint32(len(nodes)))
	for _, n := range nodes {
		buf = binary.LittleEndian.AppendUint64(buf, n.key)
		buf = append(buf, n.kind)
		buf = binary.LittleEndian.AppendUint32(buf, n.parent)
		buf = binary.LittleEndian.AppendUint64(buf, n.hash)
		buf = binary.LittleEndian.AppendUint16(buf, uint16(len(n.props)))
		for _, p := range n.props {
			buf = binary.LittleEndian.AppendUint16(buf, p.id)
			buf = append(buf, p.typ)
			buf = append(buf, p.val...)
		}
	}
	return buf
}

func rawHeader(major, minor uint16, nodeCount uint32) []byte {
	buf := binary.LittleEndian.AppendUint16(nil, major)
	buf = binary.LittleEndian.AppendUint16(buf, minor)
	return binary.LittleEndian.AppendUint32(buf, nodeCount)
}

func u32Value(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func lenValue(s string) []byte { return append(u32Value(uint32(len(s))), s...) }

func strProp(id uint16, s string) rawProp {
	return rawProp{id: id, typ: typeString, val: lenValue(s)}
}

func root(props ...rawProp) rawNode {
	return rawNode{key: 1, kind: kindBox, parent: noParent, hash: 2, props: props}
}

func child(key uint64, parent uint32, props ...rawProp) rawNode {
	return rawNode{key: key, kind: kindBox, parent: parent, hash: key, props: props}
}

func tree(nodes ...rawNode) []byte { return rawTree(1, 0, nodes...) }

func button(props ...rawProp) rawNode {
	return rawNode{key: 2, kind: kindButton, parent: 0, hash: 3, props: props}
}

func widget() view.Node {
	return view.Card("Usage",
		view.Row(view.Text("Plan"), view.Badge("Pro")),
		view.Progress(0.75),
		view.Status(abi.StateStale, "2h ago"),
		view.Column(
			view.Box(view.Text("a")).Key("a"),
			view.Box(view.Text("b")).Key("b"),
		),
		view.Button("Refresh", 7, []byte{1, 2, 3}),
		view.Button("Empty", 8, nil),
		view.Text("héllo ✓"),
	)
}

func validFixtures(t *testing.T) map[string][]byte {
	t.Helper()
	return map[string][]byte{
		"root_only": finish(t, view.Box()),
		"widget":    finish(t, widget()),
		"icon_button": finish(t, view.Card("Usage",
			view.IconButton(abi.IconRefresh, "Refresh", 7, []byte{1, 2}),
			view.Progress(0.5),
		)),
		"card_time": finish(t, view.Card("Usage", view.Progress(0.5), view.IconButton(abi.IconRefresh, "Refresh", 7, nil)).Time("10:16")),
		"table": finish(t, view.Card("Plans",
			view.Table([]view.TableColumn{view.Flex(2).Truncate(), view.Fixed(48).AlignEnd(), view.Flex(1).AlignCenter()},
				view.TableHeader(view.Text("Plan"), view.Text("Seats"), view.Text("State")),
				view.TableRow(view.Text("Team"), view.Text("12"), view.Badge("Active")),
				view.TableRow(view.Text("Solo"), view.Box(view.Text("1")), view.Status(abi.StateStale, "2h ago")),
			),
			view.Table(nil, view.TableRow(view.Text("only"), view.Progress(0.5), view.Row(view.Text("x"), view.Badge("y")))),
		)),
		"image": finish(t, view.Column(
			view.Image("Logo", []byte{0x89, 'P', 'N', 'G'}, 32, 24, abi.FitCover, abi.MaskCircle),
			view.Image("Chart", []byte{1}, 256, 1, abi.FitFill, abi.MaskRounded),
		)),
		"field": finish(t, view.Column(
			view.Field("hello", "Name", 3, []byte{1}),
			view.SecretField("", "Token", 4, nil),
		)),
		"select": finish(t, view.Column(view.Select("b", []string{"a", "b", "héllo"}, 5, []byte{2}))),
		"unknown_minor": rawTree(1, 99,
			root(
				rawProp{id: propUnknown, typ: typeU32, val: u32Value(7)},
				rawProp{id: propUnknown + 1, typ: typeF32, val: u32Value(math.Float32bits(1.5))},
				rawProp{id: propUnknown + 2, typ: typeString, val: []byte{2, 0, 0, 0, 0xff, 0xfe}},
				rawProp{id: propUnknown + 3, typ: typeBytes, val: lenValue("xy")},
				strProp(propText, "kept"),
			),
		),
	}
}

// malformedFixtures names each case <error>-<case>, the error both decoders must report.
func malformedFixtures() map[string][]byte {
	cut := tree(root(strProp(propText, "hello")))
	withButton := func(props ...rawProp) []byte { return tree(root(), button(props...)) }
	handler := rawProp{id: propHandler, typ: typeU32, val: u32Value(1)}
	payload := rawProp{id: propPayload, typ: typeBytes, val: lenValue("p")}
	card := root()
	card.kind = 5
	withIcon := func(icon *uint32) []byte {
		props := []rawProp{strProp(propText, "Refresh"), handler, payload}
		if icon != nil {
			props = append(props, rawProp{id: propIcon, typ: typeU32, val: u32Value(*icon)})
		}
		return rawTree(1, 1, card, rawNode{key: 2, kind: kindIconButton, parent: 0, hash: 3, props: props})
	}
	zero, unknown := uint32(0), uint32(999)
	timedCard := card
	timedCard.props = []rawProp{strProp(propTime, "10:16")}
	emptyTimeCard := card
	emptyTimeCard.props = []rawProp{strProp(propTime, "")}
	nestedCard := child(2, 0)
	nestedCard.kind = 5
	icon := rawNode{key: 3, kind: kindIconButton, parent: 1, props: []rawProp{handler, payload, {id: propIcon, typ: typeU32, val: u32Value(1)}}}
	siblingTimedCard := timedCard
	siblingTimedCard.key, siblingTimedCard.parent = 4, 0
	column := func(align, overflow, width uint8, points float32) []byte {
		return abi.AppendColumn(nil, abi.Column{Align: abi.ColumnAlign(align), Overflow: abi.ColumnOverflow(overflow), WidthKind: abi.ColumnWidthKind(width), Width: points})
	}
	bytesProp := func(id uint16, b []byte) rawProp {
		return rawProp{id: id, typ: typeBytes, val: append(u32Value(uint32(len(b))), b...)}
	}
	table := func(props ...rawProp) rawNode {
		return rawNode{key: 2, kind: kindTable, parent: 0, hash: 2, props: props}
	}
	row := func(key uint64, parent uint32, props ...rawProp) rawNode {
		return rawNode{key: key, kind: kindTableRow, parent: parent, hash: key, props: props}
	}
	cell := func(kind uint8, key uint64, parent uint32) rawNode {
		return rawNode{key: key, kind: kind, parent: parent, hash: key}
	}
	withTable := func(nodes ...rawNode) []byte { return rawTree(1, 2, append([]rawNode{root()}, nodes...)...) }
	image := func(props ...rawProp) []byte {
		return rawTree(1, 2, root(), rawNode{key: 2, kind: kindImage, parent: 0, hash: 3, props: props})
	}
	size := func(w, h uint32) []rawProp {
		return []rawProp{{id: propWidth, typ: typeU32, val: u32Value(w)}, {id: propHeight, typ: typeU32, val: u32Value(h)}}
	}
	enum := func(id uint16, v uint32) rawProp { return rawProp{id: id, typ: typeU32, val: u32Value(v)} }
	withOptions := func(list []byte) []byte {
		props := []rawProp{handler, payload, {id: propOptions, typ: typeBytes, val: append(u32Value(uint32(len(list))), list...)}}
		return rawTree(1, 2, root(), rawNode{key: 2, kind: kindSelect, parent: 0, hash: 3, props: props})
	}
	withSecret := func(v uint32) []byte {
		props := []rawProp{handler, payload, {id: propSecret, typ: typeU32, val: u32Value(v)}}
		return rawTree(1, 2, root(), rawNode{key: 2, kind: kindField, parent: 0, hash: 3, props: props})
	}
	fixtures := map[string][]byte{
		"invalid_image-empty_bytes":        image(append(size(8, 8), rawProp{id: propImage, typ: typeBytes, val: lenValue("")})...),
		"invalid_image-no_bytes":           image(size(8, 8)...),
		"invalid_image-no_size":            image(),
		"invalid_image-no_height":          image(size(8, 8)[0]),
		"invalid_image-no_width":           image(size(8, 8)[1]),
		"invalid_image-zero_width":         image(size(0, 8)...),
		"invalid_image-zero_height":        image(size(8, 0)...),
		"invalid_image-wide":               image(size(257, 8)...),
		"invalid_image-tall":               image(size(8, 257)...),
		"invalid_image-fit_zero":           image(append(size(8, 8), enum(propFit, 0))...),
		"invalid_image-fit_high":           image(append(size(8, 8), enum(propFit, 4))...),
		"invalid_image-mask_zero":          image(append(size(8, 8), enum(propMask, 0))...),
		"invalid_image-mask_high":          image(append(size(8, 8), enum(propMask, 4))...),
		"invalid_image-fit_on_other_node":  tree(root(enum(propFit, 99))),
		"invalid_image-mask_on_other_node": tree(root(enum(propMask, 99))),
		"invalid_secret-two":               withSecret(2),
		"invalid_secret-high":              withSecret(0xFFFFFFFF),
		"invalid_options-no_count":         withOptions(nil),
		"invalid_options-entry_overrun":    withOptions([]byte{1, 0, 0, 0, 9, 0, 0, 0, 'a'}),
		"invalid_options-count_overrun":    withOptions([]byte{0xFF, 0xFF, 0xFF, 0xFF}),
		"invalid_options-bad_utf8":         withOptions([]byte{1, 0, 0, 0, 1, 0, 0, 0, 0xff}),
		"invalid_options-trailing":         withOptions([]byte{0, 0, 0, 0, 0}),
		"missing_interactive_prop-field":   rawTree(1, 2, root(), rawNode{key: 2, kind: kindField, parent: 0, hash: 3}),
		"missing_interactive_prop-select":  rawTree(1, 2, root(), rawNode{key: 2, kind: kindSelect, parent: 0, hash: 3, props: []rawProp{handler}}),
		"invalid_icon-zero":                withIcon(&zero),
		"invalid_icon-high":                withIcon(&unknown),
		"invalid_icon-missing":             withIcon(nil),
		"invalid_icon-other_node":          tree(root(rawProp{id: propIcon, typ: typeU32, val: u32Value(999)})),
		"invalid_time-other_node":          tree(root(strProp(propTime, "10:16"))),
		"invalid_time-no_icon":             tree(timedCard),
		"invalid_time-empty_without_icon":  tree(emptyTimeCard),
		"invalid_time-nested_icon":         tree(timedCard, nestedCard, icon),
		"invalid_time-sibling_icon":        tree(root(), nestedCard, icon, siblingTimedCard),
		"invalid_table-columns_length":     withTable(table(bytesProp(propColumns, column(1, 1, 1, 1)[:6]))),
		"invalid_table-columns_extra_byte": withTable(table(bytesProp(propColumns, append(column(1, 1, 1, 1), 0)))),
		"invalid_table-align_zero":         withTable(table(bytesProp(propColumns, column(0, 1, 1, 1)))),
		"invalid_table-align_high":         withTable(table(bytesProp(propColumns, column(4, 1, 1, 1)))),
		"invalid_table-overflow_zero":      withTable(table(bytesProp(propColumns, column(1, 0, 1, 1)))),
		"invalid_table-overflow_high":      withTable(table(bytesProp(propColumns, column(1, 3, 1, 1)))),
		"invalid_table-width_kind_zero":    withTable(table(bytesProp(propColumns, column(1, 1, 0, 1)))),
		"invalid_table-width_kind_high":    withTable(table(bytesProp(propColumns, column(1, 1, 3, 1)))),
		"invalid_table-width_zero":         withTable(table(bytesProp(propColumns, column(1, 1, 2, 0)))),
		"invalid_table-width_negative":     withTable(table(bytesProp(propColumns, column(1, 1, 2, -4)))),
		"invalid_table-width_nan":          withTable(table(bytesProp(propColumns, column(1, 1, 1, float32(math.NaN()))))),
		"invalid_table-width_inf":          withTable(table(bytesProp(propColumns, column(1, 1, 1, float32(math.Inf(1)))))),
		"invalid_table-second_column_bad":  withTable(table(bytesProp(propColumns, append(column(1, 1, 1, 1), column(1, 1, 1, 0)...)))),
		"invalid_table-header_two":         withTable(table(), row(3, 1, rawProp{id: propHeader, typ: typeU32, val: u32Value(2)})),
		"bad_parent-row_in_root":           withTable(row(3, 0)),
		"bad_parent-row_is_root":           rawTree(1, 2, rawNode{key: 1, kind: kindTableRow, parent: noParent}),
		"bad_parent-row_in_row":            withTable(table(), row(3, 1), row(4, 2)),
		"bad_parent-table_child_text":      withTable(table(), cell(kindText, 3, 1)),
		"bad_parent-table_child_table":     withTable(table(), cell(kindTable, 3, 1)),
		"bad_parent-cell_card":             withTable(table(), row(3, 1), cell(5, 4, 2)),
		"bad_parent-cell_table":            withTable(table(), row(3, 1), cell(kindTable, 4, 2)),
		"bad_parent-cell_row_of_table":     withTable(table(), row(3, 1), cell(kindTableRow, 4, 2)),
		"bad_parent-cell_button":           withTable(table(), row(3, 1), rawNode{key: 4, kind: kindButton, parent: 2, props: []rawProp{handler, payload}}),
		"truncated-empty":                  {},
		"truncated-short_header":           rawHeader(1, 0, 1)[:5],
		"truncated-node_header":            tree(root())[:12],
		"truncated-count_overrun":          rawHeader(1, 0, 0xFFFFFFFF),
		"truncated-node_missing":           tree(root(), root())[:8+23],
		"truncated-prop_header":            cut[:8+23+1],
		"truncated-prop_overrun":           tree(root(rawProp{id: propText, typ: typeString, val: u32Value(0xFFFFFFFF)})),
		"truncated-bytes_overrun":          tree(root(rawProp{id: propPayload, typ: typeBytes, val: u32Value(0xFFFFFFF0)})),
		"truncated-string_cut":             cut[:len(cut)-1],
		"truncated-u32_cut":                tree(root(rawProp{id: propState, typ: typeU32, val: []byte{1, 2}})),
		"truncated-f32_cut":                tree(root(rawProp{id: propValue, typ: typeF32})),
		"truncated-len_cut":                tree(root(rawProp{id: propText, typ: typeString, val: []byte{1}})),
		"truncated-prop_count":             append(tree(root())[:8+21], 0xFF, 0xFF),
		"unknown_major-two":                rawTree(2, 0, root()),
		"unknown_major-zero":               rawTree(0, 0, root()),
		"unknown_major-max":                rawHeader(0xFFFF, 0, 0),
		"empty_tree-no_nodes":              rawHeader(1, 0, 0),
		"bad_parent-icon_root":             rawTree(1, 1, rawNode{key: 1, kind: kindIconButton, parent: noParent, props: []rawProp{handler, payload, {id: propIcon, typ: typeU32, val: u32Value(1)}}}),
		"bad_parent-root_has_one":          tree(rawNode{key: 1, kind: kindBox, parent: 0}),
		"bad_parent-second_root":           tree(root(), child(2, noParent)),
		"bad_parent-forward":               tree(root(), child(2, 5)),
		"bad_parent-self":                  tree(root(), child(2, 1)),
		"bad_parent-not_preorder":          tree(root(), child(2, 0), child(3, 1), child(4, 0), child(5, 2)),
		"unknown_kind-zero":                tree(rawNode{key: 1, kind: 0, parent: noParent}),
		"unknown_kind-high":                tree(rawNode{key: 1, kind: 200, parent: noParent}),
		"unknown_prop_type-zero":           tree(root(rawProp{id: propText, typ: 0})),
		"unknown_prop_type-high":           tree(root(rawProp{id: propUnknown, typ: 9})),
		"prop_type_mismatch-text":          tree(root(rawProp{id: propText, typ: typeU32, val: u32Value(1)})),
		"prop_type_mismatch-value":         tree(root(rawProp{id: propValue, typ: typeU32, val: u32Value(1)})),
		"duplicate_prop-text":              tree(root(strProp(propText, "a"), strProp(propText, "b"))),
		"invalid_text-lone_byte":           tree(root(rawProp{id: propText, typ: typeString, val: []byte{1, 0, 0, 0, 0xff}})),
		"invalid_text-surrogate":           tree(root(rawProp{id: propText, typ: typeString, val: []byte{3, 0, 0, 0, 0xed, 0xa0, 0x80}})),
		"invalid_text-overlong":            tree(root(rawProp{id: propText, typ: typeString, val: []byte{2, 0, 0, 0, 0xc0, 0x80}})),
		"missing_interactive_prop-both":    withButton(),
		"missing_interactive_prop-payload": withButton(handler),
		"missing_interactive_prop-handler": withButton(payload),
		"trailing_bytes-one":               append(tree(root()), 0),
		"duplicate_key-siblings":           tree(root(), child(9, 0), child(9, 0)),
		"duplicate_key-root":               tree(root(), child(1, 0)),
	}
	for _, container := range []uint8{kindBox, 2, 3} {
		for _, kind := range []uint8{5, kindButton, kindIconButton, kindTable, kindTableRow} {
			props := []rawProp{handler, payload}
			if kind == kindIconButton {
				props = append(props, rawProp{id: propIcon, typ: typeU32, val: u32Value(1)})
			}
			fixtures[fmt.Sprintf("bad_parent-cell_container_%d_kind_%d", container, kind)] = withTable(
				table(), row(3, 1), cell(container, 4, 2), cell(kindBox, 5, 3),
				rawNode{key: 6, kind: kind, parent: 4, props: props},
			)
		}
	}
	for _, kind := range []uint8{1, 2, 3, 4, 6, 7, 8, 9, kindTable, kindTableRow} {
		parent := root(handler, payload)
		parent.kind = kind
		fixtures[fmt.Sprintf("bad_parent-icon_parent_%d", kind)] = rawTree(1, 1, parent, rawNode{
			key: 2, kind: kindIconButton, parent: 0,
			props: []rawProp{handler, payload, {id: propIcon, typ: typeU32, val: u32Value(1)}},
		})
	}
	return fixtures
}

func finish(t *testing.T, n view.Node) []byte {
	t.Helper()
	data, err := view.Finish(n)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decode(t *testing.T, data []byte) abi.Tree {
	t.Helper()
	tree, err := abi.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func dump(tree abi.Tree) string {
	var b strings.Builder
	fmt.Fprintf(&b, "tree major=%d minor=%d nodes=%d\n", tree.Major, tree.Minor, len(tree.Nodes))
	for _, n := range tree.Nodes {
		fmt.Fprintf(&b, "node key=%016x kind=%d parent=%08x hash=%016x props=%d\n", n.Key, n.Kind, n.Parent, n.Hash, len(n.Props))
		for _, p := range n.Props {
			fmt.Fprintf(&b, "prop id=%d type=%d value=", p.ID, p.Type)
			switch p.Type {
			case abi.TypeU32:
				fmt.Fprintf(&b, "%08x", p.U32)
			case abi.TypeF32:
				fmt.Fprintf(&b, "%08x", math.Float32bits(p.F32))
			case abi.TypeString:
				fmt.Fprintf(&b, "%x", p.Str)
			case abi.TypeBytes:
				fmt.Fprintf(&b, "%x", p.Bytes)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

var capital = regexp.MustCompile(`([a-z])([A-Z])`)

func errorName(kind abi.DecodeErrorKind) string {
	return strings.ToLower(capital.ReplaceAllString(kind.String(), "${1}_${2}"))
}

func outcome(data []byte) string {
	tree, err := abi.Decode(data)
	if err == nil {
		return dump(tree)
	}
	var de *abi.DecodeError
	if !errors.As(err, &de) {
		panic(err)
	}
	return fmt.Sprintf("error %s %d\n", errorName(de.Kind), de.Major)
}

func TestSchemaPins(t *testing.T) {
	s := abi.ViewTreeSchema()
	if s.Major != 1 || s.Minor != 3 || s.RootParent != noParent {
		t.Fatalf("version or sentinel: %+v", s)
	}
	if s.Tree.Size != 8 || s.Node.Size != 23 || s.Prop.Size != 3 {
		t.Fatalf("sizes %d %d %d", s.Tree.Size, s.Node.Size, s.Prop.Size)
	}
	var kinds []string
	for _, k := range s.Kinds {
		kinds = append(kinds, fmt.Sprintf("%s=%d/%v", k.Name, k.Value, k.Interactive))
	}
	want := "Box=1/false Row=2/false Column=3/false Text=4/false Card=5/false Badge=6/false Button=7/true Progress=8/false Status=9/false IconButton=10/true Table=11/false TableRow=12/false Image=13/false Field=14/true Select=15/true"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("kinds %s", got)
	}
}

func TestSchemaFieldsAreContiguous(t *testing.T) {
	s := abi.ViewTreeSchema()
	for _, r := range []abi.Record{s.Tree, s.Node, s.Prop} {
		off := 0
		for _, f := range r.Fields {
			if f.Offset != off {
				t.Fatalf("%s at %d, want %d", f.Name, f.Offset, off)
			}
			off += f.Type.Size()
		}
		if off != r.Size {
			t.Fatalf("size %d, fields end at %d", r.Size, off)
		}
	}
}

func TestEmitViewTreeRejectsBadSchema(t *testing.T) {
	bad := abi.ViewTreeSchema()
	bad.Props = append(bad.Props, abi.PropDef{Name: "TooHigh", ID: 64, Type: abi.TypeU32})
	if _, err := codecgen.EmitViewTree(bad); err == nil {
		t.Fatal("prop id outside the decoder's seen mask was accepted")
	}

	bad = abi.ViewTreeSchema()
	bad.Node.Size++
	if _, err := codecgen.EmitViewTree(bad); err == nil {
		t.Fatal("record size that disagrees with its fields was accepted")
	}
}

func TestGoldenValid(t *testing.T) {
	for name, data := range validFixtures(t) {
		t.Run(name, func(t *testing.T) {
			got := dump(decode(t, data))
			binPath := filepath.Join("testdata", "valid", name+".bin")
			dumpPath := filepath.Join("testdata", "valid", name+".dump")
			if *update {
				writeFixture(t, binPath, data)
				writeFixture(t, dumpPath, []byte(got))
			}
			if onDisk := readFixture(t, binPath); string(onDisk) != string(data) {
				t.Fatalf("builder output differs from fixture:\n%x\n%x", data, onDisk)
			}
			if onDisk := readFixture(t, dumpPath); string(onDisk) != got {
				t.Fatalf("decode differs from dump:\n%s\n%s", got, onDisk)
			}
		})
	}
}

func TestGoldenMalformed(t *testing.T) {
	fixtures := malformedFixtures()
	covered := map[string]bool{}
	for name, data := range fixtures {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "malformed", name+".bin")
			if *update {
				writeFixture(t, path, data)
			}
			if onDisk := readFixture(t, path); string(onDisk) != string(data) {
				t.Fatalf("fixture %x want %x", onDisk, data)
			}
			tree, err := abi.Decode(data)
			if err == nil {
				t.Fatalf("decoded %+v", tree)
			}
			var de *abi.DecodeError
			if !errors.As(err, &de) {
				t.Fatalf("untyped error %v", err)
			}
			want, _, _ := strings.Cut(name, "-")
			if got := errorName(de.Kind); got != want {
				t.Fatalf("got %s", got)
			}
		})
		kind, _, _ := strings.Cut(name, "-")
		covered[kind] = true
	}
	for _, e := range abi.ViewTreeSchema().Errors {
		if !covered[errorName(abi.DecodeErrorKind(e.Value))] {
			t.Errorf("no fixture for %s", e.Name)
		}
	}
	onDisk, err := os.ReadDir(filepath.Join("testdata", "malformed"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range onDisk {
		if _, ok := fixtures[strings.TrimSuffix(f.Name(), ".bin")]; !ok {
			t.Errorf("stale fixture %s", f.Name())
		}
	}
}

func TestUnknownMajorCarriesMajor(t *testing.T) {
	_, err := abi.Decode(rawTree(7, 0, root()))
	var de *abi.DecodeError
	if !errors.As(err, &de) || de.Kind != abi.DecodeUnknownMajor || de.Major != 7 {
		t.Fatalf("got %v", err)
	}
}

func TestUnknownMinorKeepsKnownPropsOnly(t *testing.T) {
	got := decode(t, validFixtures(t)["unknown_minor"])
	if got.Minor != 99 || len(got.Nodes) != 1 || len(got.Nodes[0].Props) != 1 {
		t.Fatalf("got %+v", got)
	}
	if p := got.Nodes[0].Props[0]; p.ID != abi.PropText || p.Str != "kept" {
		t.Fatalf("prop %+v", p)
	}
}

// TestMutations pins one digest over every truncation and byte flip of the valid fixtures.
// The Odin test computes the same digest, so the decoders must agree on inputs nobody wrote by hand.
func TestMutations(t *testing.T) {
	fixtures := validFixtures(t)
	names := make([]string, 0, len(fixtures))
	for name := range fixtures {
		names = append(names, name)
	}
	sort.Strings(names)
	digest := uint64(14695981039346656037)
	add := func(s string) {
		for i := 0; i < len(s); i++ {
			digest = (digest ^ uint64(s[i])) * 1099511628211
		}
	}
	for _, name := range names {
		data := fixtures[name]
		for i := range data {
			add(outcome(data[:i]))
		}
		for i := range data {
			for _, mask := range []byte{0x01, 0x80, 0xFF} {
				mutated := append([]byte{}, data...)
				mutated[i] ^= mask
				add(outcome(mutated))
			}
		}
	}
	got := fmt.Sprintf("%016x\n", digest)
	path := filepath.Join("testdata", "mutations.sum")
	if *update {
		writeFixture(t, path, []byte(got))
	}
	if onDisk := readFixture(t, path); string(onDisk) != got {
		t.Fatalf("digest %s, fixture %s", got, onDisk)
	}
}

func FuzzDecode(f *testing.F) {
	for _, data := range malformedFixtures() {
		f.Add(data)
	}
	f.Add(rawTree(1, 0, root(strProp(propText, "seed"))))
	f.Fuzz(func(t *testing.T, data []byte) {
		tree, err := abi.Decode(data)
		var de *abi.DecodeError
		if err != nil && !errors.As(err, &de) {
			t.Fatalf("untyped error %v", err)
		}
		if err == nil && len(tree.Nodes) == 0 {
			t.Fatal("decoded a tree with no root")
		}
	})
}

func TestIdenticalInputsIdenticalBytes(t *testing.T) {
	a, b := finish(t, widget()), finish(t, widget())
	if string(a) != string(b) {
		t.Fatal("two builds of one tree differ")
	}
	if decode(t, a).Nodes[0].Hash != decode(t, b).Nodes[0].Hash {
		t.Fatal("root hash differs")
	}
}

func pathTree(leaf string) view.Node {
	return view.Column(
		view.Row(view.Text("sibling"), view.Column(view.Text(leaf))),
		view.Row(view.Text("other"), view.Badge("untouched")),
	)
}

func TestLeafChangeChangesOnlyItsPath(t *testing.T) {
	a := decode(t, finish(t, pathTree("one")))
	b := decode(t, finish(t, pathTree("two")))
	if len(a.Nodes) != len(b.Nodes) {
		t.Fatalf("node counts %d %d", len(a.Nodes), len(b.Nodes))
	}
	const leaf = 4
	if a.Nodes[leaf].Kind != abi.KindText || a.Nodes[leaf].Props[0].Str != "one" {
		t.Fatalf("leaf is %+v", a.Nodes[leaf])
	}
	onPath := map[int]bool{}
	for i := uint32(leaf); i != abi.RootParent; i = a.Nodes[i].Parent {
		onPath[int(i)] = true
	}
	for i := range a.Nodes {
		if changed := a.Nodes[i].Hash != b.Nodes[i].Hash; changed != onPath[i] {
			t.Errorf("node %d: changed=%v, on path=%v", i, changed, onPath[i])
		}
		if a.Nodes[i].Key != b.Nodes[i].Key {
			t.Errorf("node %d: a content edit moved its key", i)
		}
	}
}

func TestHashCoversKindPropsAndChildren(t *testing.T) {
	rootHash := func(n view.Node) uint64 { return decode(t, finish(t, n)).Nodes[0].Hash }
	base := view.Row(view.Text("a"), view.Text("b"))
	for name, other := range map[string]view.Node{
		"kind":     view.Column(view.Text("a"), view.Text("b")),
		"order":    view.Row(view.Text("b"), view.Text("a")),
		"added":    view.Row(view.Text("a"), view.Text("b"), view.Text("c")),
		"removed":  view.Row(view.Text("a")),
		"reparent": view.Row(view.Box(view.Text("a")), view.Text("b")),
	} {
		if rootHash(base) == rootHash(other) {
			t.Errorf("%s: root hash unchanged", name)
		}
	}
	for name, pair := range map[string][2]view.Node{
		"handler":  {view.Button("x", 1, nil), view.Button("x", 2, nil)},
		"payload":  {view.Button("x", 1, []byte{1}), view.Button("x", 1, []byte{2})},
		"progress": {view.Progress(0.1), view.Progress(0.2)},
		"status":   {view.Status(abi.StateOK, "x"), view.Status(abi.StateStale, "x")},
		"boundary": {view.Row(view.Text("ab"), view.Text("c")), view.Row(view.Text("a"), view.Text("bc"))},
	} {
		if rootHash(pair[0]) == rootHash(pair[1]) {
			t.Errorf("%s: root hash unchanged", name)
		}
	}
}

func TestIdenticalSubtreesHashAlike(t *testing.T) {
	got := decode(t, finish(t, view.Row(view.Text("same"), view.Text("same"))))
	if got.Nodes[1].Hash != got.Nodes[2].Hash {
		t.Fatal("equal content hashed differently")
	}
	if got.Nodes[1].Key == got.Nodes[2].Key {
		t.Fatal("siblings share a key")
	}
}

func TestAuthoredKeyChangeChangesOnlyItsPath(t *testing.T) {
	for _, location := range []int{0, 3, 4} {
		for name, pair := range map[string][2]*string{
			"value":         {keyString("a"), keyString("b")},
			"keyed_empty":   {nil, keyString("")},
			"empty_value":   {keyString(""), keyString("a")},
			"embedded_zero": {keyString("a"), keyString("a\x00")},
		} {
			t.Run(fmt.Sprintf("node_%d/%s", location, name), func(t *testing.T) {
				build := func(key *string) view.Node {
					at := func(index int, n view.Node) view.Node {
						if index == location && key != nil {
							return n.Key(*key)
						}
						return n
					}
					return at(0, view.Column(
						at(1, view.Row(
							at(2, view.Text("sibling")),
							at(3, view.Column(at(4, view.Text("same")))),
						)),
						at(5, view.Text("other")),
					))
				}
				aBytes := finish(t, build(pair[0]))
				bBytes := finish(t, build(pair[1]))
				if string(bBytes) != string(finish(t, build(pair[1]))) {
					t.Fatal("identical authored trees produced different bytes")
				}
				a, b := decode(t, aBytes), decode(t, bBytes)
				onPath := map[uint32]bool{}
				for i := uint32(location); i != abi.RootParent; i = a.Nodes[i].Parent {
					onPath[i] = true
				}
				for i := range a.Nodes {
					if changed := a.Nodes[i].Hash != b.Nodes[i].Hash; changed != onPath[uint32(i)] {
						t.Errorf("node %d: changed=%v, on path=%v", i, changed, onPath[uint32(i)])
					}
				}
				if a.Nodes[location].Key == b.Nodes[location].Key {
					t.Fatal("authored identity change did not change key")
				}
			})
		}
	}
}

func keyString(s string) *string { return &s }

func TestDerivedKeysFollowPosition(t *testing.T) {
	a := decode(t, finish(t, view.Row(view.Text("x"), view.Text("y"))))
	b := decode(t, finish(t, view.Row(view.Text("edited"), view.Text("z"))))
	for i := range a.Nodes {
		if a.Nodes[i].Key != b.Nodes[i].Key {
			t.Errorf("node %d: key moved", i)
		}
	}
}

func TestAuthoredKeysSurviveReorder(t *testing.T) {
	item := func(id string) view.Node { return view.Text(id).Key(id) }
	a := decode(t, finish(t, view.Column(item("a"), item("b"))))
	b := decode(t, finish(t, view.Column(item("new"), item("b"), item("a"))))
	if a.Nodes[1].Key != b.Nodes[3].Key || a.Nodes[2].Key != b.Nodes[2].Key {
		t.Fatal("authored key depends on position")
	}
	if a.Nodes[1].Hash != b.Nodes[3].Hash || a.Nodes[2].Hash != b.Nodes[2].Hash {
		t.Fatal("authored subtree hash depends on position")
	}
}

func TestAuthoredKeysScopeToParent(t *testing.T) {
	got := decode(t, finish(t, view.Row(
		view.Box(view.Text("x").Key("id")),
		view.Box(view.Text("x").Key("id")),
	)))
	if got.Nodes[2].Key == got.Nodes[4].Key {
		t.Fatal("one authored key under two parents collided")
	}
}

func TestDuplicateAuthoredKeyIsAnError(t *testing.T) {
	_, err := view.Finish(view.Column(view.Text("a").Key("same"), view.Text("b").Key("same")))
	if !errors.Is(err, view.ErrDuplicateKey) {
		t.Fatalf("got %v", err)
	}
}

func TestZeroNodeIsAnError(t *testing.T) {
	if _, err := view.Finish(view.Node{}); !errors.Is(err, view.ErrInvalidNode) {
		t.Fatalf("root: %v", err)
	}
	if _, err := view.Finish(view.Row(view.Text("a"), view.Node{})); !errors.Is(err, view.ErrInvalidNode) {
		t.Fatalf("child: %v", err)
	}
}

func TestBuilderEdgeValuesDecode(t *testing.T) {
	got := decode(t, finish(t, view.Column(
		view.Text(""),
		view.Progress(float32(math.NaN())),
		view.Progress(float32(math.Inf(1))),
		view.Card(""),
	)))
	if got.Nodes[1].Props[0].Str != "" {
		t.Fatalf("empty text %q", got.Nodes[1].Props[0].Str)
	}
}

func TestButtonCarriesHandlerAndPayload(t *testing.T) {
	payload := []byte{9, 8}
	data := finish(t, view.Button("Go", 42, payload))
	payload[0] = 0
	n := decode(t, data).Nodes[0]
	if n.Kind != abi.KindButton || len(n.Props) != 3 {
		t.Fatalf("node %+v", n)
	}
	var handler uint32
	var got []byte
	for _, p := range n.Props {
		switch p.ID {
		case abi.PropHandler:
			handler = p.U32
		case abi.PropPayload:
			got = p.Bytes
		}
	}
	if handler != 42 || string(got) != "\x09\x08" {
		t.Fatalf("handler %d payload %x", handler, got)
	}
}

func TestBuilderCompilesUnderTinyGo(t *testing.T) {
	out := filepath.Join(t.TempDir(), "view.wasm")
	cmd := exec.Command("tinygo", "build", "-target=wasip1", "-no-debug", "-o", out, "./testdata/tinygo")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tinygo build: %v\n%s", err, output)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("empty module")
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIconButtonCarriesIconLabelHandlerAndPayload(t *testing.T) {
	payload := []byte{9, 8}
	data := finish(t, view.Card("Usage", view.IconButton(abi.IconRefresh, "Refresh usage", 42, payload)))
	payload[0] = 0
	n := decode(t, data).Nodes[1]
	if n.Kind != abi.KindIconButton || len(n.Props) != 4 {
		t.Fatalf("node %+v", n)
	}
	var label string
	var icon, handler uint32
	var got []byte
	for _, p := range n.Props {
		switch p.ID {
		case abi.PropText:
			label = p.Str
		case abi.PropIcon:
			icon = p.U32
		case abi.PropHandler:
			handler = p.U32
		case abi.PropPayload:
			got = p.Bytes
		}
	}
	if label != "Refresh usage" || abi.Icon(icon) != abi.IconRefresh || handler != 42 || string(got) != "\x09\x08" {
		t.Fatalf("label %q icon %d handler %d payload %x", label, icon, handler, got)
	}
}

func TestIconButtonWithoutHandlerOrPayloadIsRefused(t *testing.T) {
	icon := rawProp{id: propIcon, typ: typeU32, val: u32Value(1)}
	handler := rawProp{id: propHandler, typ: typeU32, val: u32Value(1)}
	for name, props := range map[string][]rawProp{
		"none":    {icon, strProp(propText, "Refresh")},
		"handler": {icon, strProp(propText, "Refresh"), handler},
	} {
		card := root()
		card.kind = 5
		data := rawTree(1, 1, card, rawNode{key: 2, kind: kindIconButton, parent: 0, hash: 3, props: props})
		_, err := abi.Decode(data)
		var de *abi.DecodeError
		if !errors.As(err, &de) || de.Kind != abi.DecodeMissingInteractiveProp {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestIconButtonRejectsUnknownOrMissingIcon(t *testing.T) {
	for _, name := range []string{"invalid_icon-zero", "invalid_icon-high", "invalid_icon-missing", "invalid_icon-other_node"} {
		t.Run(name, func(t *testing.T) {
			if got := outcome(malformedFixtures()[name]); got != "error invalid_icon 0\n" {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestIconButtonRequiresCardParent(t *testing.T) {
	icon := func() view.Node { return view.IconButton(abi.IconRefresh, "Refresh", 1, nil) }
	for name, n := range map[string]view.Node{
		"root":   icon(),
		"box":    view.Box(icon()),
		"row":    view.Row(icon()),
		"column": view.Column(icon()),
	} {
		t.Run(name, func(t *testing.T) {
			if got := outcome(finish(t, n)); got != "error bad_parent 0\n" {
				t.Fatalf("got %q", got)
			}
		})
	}
}
