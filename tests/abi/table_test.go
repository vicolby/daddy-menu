package abi_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func TestTableEncodesColumnsAndHeader(t *testing.T) {
	data := finish(t, view.Table(
		[]view.TableColumn{view.Flex(2).Truncate(), view.Fixed(48).AlignEnd(), view.Flex(1).AlignCenter().Wrap()},
		view.TableHeader(view.Text("Plan"), view.Text("Seats"), view.Text("State")),
		view.TableRow(view.Text("Team"), view.Text("12"), view.Badge("Active")),
	))
	tree := decode(t, data)
	kinds := []abi.NodeKind{abi.KindTable, abi.KindTableRow, abi.KindText, abi.KindText, abi.KindText, abi.KindTableRow, abi.KindText, abi.KindText, abi.KindBadge}
	if len(tree.Nodes) != len(kinds) {
		t.Fatalf("%d nodes, want %d", len(tree.Nodes), len(kinds))
	}
	for i, want := range kinds {
		if tree.Nodes[i].Kind != want {
			t.Errorf("node %d is kind %d, want %d", i, tree.Nodes[i].Kind, want)
		}
	}

	var want []byte
	for _, c := range []abi.Column{
		{Align: abi.AlignStart, Overflow: abi.OverflowTruncate, WidthKind: abi.WidthFlex, Width: 2},
		{Align: abi.AlignEnd, Overflow: abi.OverflowWrap, WidthKind: abi.WidthFixed, Width: 48},
		{Align: abi.AlignCenter, Overflow: abi.OverflowWrap, WidthKind: abi.WidthFlex, Width: 1},
	} {
		want = abi.AppendColumn(want, c)
	}
	if props := tree.Nodes[0].Props; len(props) != 1 || props[0].ID != abi.PropColumns || !bytes.Equal(props[0].Bytes, want) {
		t.Errorf("table props %+v, want columns %x", props, want)
	}
	if props := tree.Nodes[1].Props; len(props) != 1 || props[0].ID != abi.PropHeader || props[0].U32 != 1 {
		t.Errorf("header row props %+v, want header 1", props)
	}
	if props := tree.Nodes[5].Props; len(props) != 0 {
		t.Errorf("plain row props %+v, want none", props)
	}
}

func TestTableWithoutColumnsCarriesNoColumnProp(t *testing.T) {
	tree := decode(t, finish(t, view.Table(nil, view.TableRow(view.Text("a")))))
	if len(tree.Nodes[0].Props) != 0 {
		t.Fatalf("props %+v", tree.Nodes[0].Props)
	}
}

func TestTableRowsAndCellsKeepTheirKeys(t *testing.T) {
	build := func(order ...string) []byte {
		var rows []view.Node
		for _, id := range order {
			rows = append(rows, view.TableRow(view.Text(id)).Key(id))
		}
		return finish(t, view.Table(nil, rows...))
	}
	a, b := decode(t, build("x", "y")), decode(t, build("y", "x"))
	keys := map[string]uint64{}
	for _, n := range a.Nodes {
		if n.Kind == abi.KindTableRow {
			keys[string(a.Nodes[indexAfter(a, n.Key)].Props[0].Str)] = n.Key
		}
	}
	for _, n := range b.Nodes {
		if n.Kind == abi.KindTableRow {
			if want := keys[b.Nodes[indexAfter(b, n.Key)].Props[0].Str]; n.Key != want {
				t.Errorf("a reordered row moved its key")
			}
		}
	}
}

// indexAfter is the index of the node right after the node with key, its first child.
func indexAfter(tree abi.Tree, key uint64) int {
	for i, n := range tree.Nodes {
		if n.Key == key {
			return i + 1
		}
	}
	return -1
}

func TestColumnValidity(t *testing.T) {
	ok := abi.Column{Align: abi.AlignCenter, Overflow: abi.OverflowTruncate, WidthKind: abi.WidthFixed, Width: 0.5}
	if !ok.Valid() || !abi.DefaultColumn.Valid() {
		t.Fatal("a column with known values and a positive width was refused")
	}
	for name, mutate := range map[string]func(*abi.Column){
		"align":     func(c *abi.Column) { c.Align = 0 },
		"overflow":  func(c *abi.Column) { c.Overflow = 3 },
		"kind":      func(c *abi.Column) { c.WidthKind = 0 },
		"zero":      func(c *abi.Column) { c.Width = 0 },
		"negative":  func(c *abi.Column) { c.Width = -1 },
		"nan":       func(c *abi.Column) { c.Width = float32(math.NaN()) },
		"infinite":  func(c *abi.Column) { c.Width = float32(math.Inf(1)) },
		"negzero":   func(c *abi.Column) { c.Width = float32(math.Copysign(0, -1)) },
		"neg_inf":   func(c *abi.Column) { c.Width = float32(math.Inf(-1)) },
		"max_align": func(c *abi.Column) { c.Align = 255 },
	} {
		c := ok
		mutate(&c)
		if c.Valid() {
			t.Errorf("%s: %+v accepted", name, c)
		}
	}
	if !abi.ValidColumns(nil) {
		t.Error("no columns is a valid column list")
	}
}
