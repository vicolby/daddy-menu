package abi_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func encode(t *testing.T, root view.Node) []byte {
	t.Helper()
	tree, err := view.Finish(root)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestAppendRootChildAddsTheSubtreeAsTheRootsLastChild(t *testing.T) {
	base := encode(t, view.Card("Weather", view.Text("sunny"), view.Row(view.Badge("a"), view.Badge("b"))))
	sub := encode(t, view.Column(view.Status(abi.StateUnavailable, "Build failed: boom"), view.Text("detail")))

	got, err := abi.AppendRootChild(base, sub)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := abi.Decode(base)
	after, err := abi.Decode(got)
	if err != nil {
		t.Fatalf("the grafted tree must decode: %v", err)
	}
	if len(after.Nodes) != len(before.Nodes)+3 {
		t.Fatalf("got %d nodes, want %d", len(after.Nodes), len(before.Nodes)+3)
	}
	for i, n := range before.Nodes[1:] {
		a := after.Nodes[i+1]
		if a.Key != n.Key || a.Hash != n.Hash || a.Parent != n.Parent || a.Kind != n.Kind {
			t.Fatalf("node %d of the original changed: %+v vs %+v", i+1, a, n)
		}
	}
	grafted := after.Nodes[len(before.Nodes):]
	if grafted[0].Kind != abi.KindColumn || grafted[0].Parent != 0 {
		t.Fatalf("subtree root %+v is not a child of the root", grafted[0])
	}
	if grafted[1].Kind != abi.KindStatus || grafted[1].Parent != uint32(len(before.Nodes)) {
		t.Fatalf("subtree child %+v kept its place under the subtree root", grafted[1])
	}
	if grafted[2].Kind != abi.KindText || grafted[2].Parent != uint32(len(before.Nodes)) {
		t.Fatalf("subtree child %+v kept its place under the subtree root", grafted[2])
	}
	if after.Nodes[0].Hash == before.Nodes[0].Hash {
		t.Fatal("the root hash must change when a child is added, or the shell would keep the old tree")
	}
}

func TestAppendRootChildIsDeterministicAndDistinguishesSubtrees(t *testing.T) {
	base := encode(t, view.Card("Weather", view.Text("sunny")))
	a := encode(t, view.Status(abi.StateUnavailable, "one"))
	b := encode(t, view.Status(abi.StateUnavailable, "two"))
	one, err := abi.AppendRootChild(base, a)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := abi.AppendRootChild(base, a)
	other, _ := abi.AppendRootChild(base, b)
	d1, _ := abi.Decode(one)
	d2, _ := abi.Decode(again)
	d3, _ := abi.Decode(other)
	if d1.Nodes[0].Hash != d2.Nodes[0].Hash {
		t.Fatal("the same graft must hash the same")
	}
	if d1.Nodes[0].Hash == d3.Nodes[0].Hash {
		t.Fatal("different subtrees must hash differently")
	}
}

func TestAppendRootChildRefusesInvalidInput(t *testing.T) {
	good := encode(t, view.Text("x"))
	if _, err := abi.AppendRootChild([]byte{1, 2}, good); err == nil {
		t.Fatal("an undecodable tree was accepted")
	}
	if _, err := abi.AppendRootChild(good, []byte{1, 2}); err == nil {
		t.Fatal("an undecodable subtree was accepted")
	}
}

func TestAppendRootChildRefusesAKeyCollision(t *testing.T) {
	base := encode(t, view.Card("x", view.Text("a")))
	sub := encode(t, view.Text("s"))
	once, err := abi.AppendRootChild(base, sub)
	if err != nil {
		t.Fatal(err)
	}
	// Grafting the same subtree twice would reuse its keys.
	if _, err := abi.AppendRootChild(once, sub); !errors.Is(err, abi.ErrKeyCollision) {
		t.Fatalf("got %v, want ErrKeyCollision", err)
	}
}

func TestAppendRootChildKeepsEveryLeafAndItsNoticeVisible(t *testing.T) {
	for _, leaf := range []view.Node{view.Text("value"), view.Badge("value"), view.Button("value", 9, []byte("payload")), view.Progress(0.5), view.Status(abi.StateOK, "value")} {
		base := encode(t, leaf)
		before, _ := abi.Decode(base)
		got, err := abi.AppendRootChild(base, encode(t, view.Status(abi.StateUnavailable, "Build failed")))
		if err != nil {
			t.Fatal(err)
		}
		after, err := abi.Decode(got)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Nodes) != 3 || after.Nodes[0].Kind != abi.KindColumn || after.Nodes[1].Parent != 0 || after.Nodes[2].Parent != 0 {
			t.Fatalf("leaf and notice must be siblings in a visible container: %+v", after.Nodes)
		}
		old := after.Nodes[1]
		if old.Key != before.Nodes[0].Key || old.Hash != before.Nodes[0].Hash || old.Kind != before.Nodes[0].Kind {
			t.Fatalf("original leaf changed: %+v", old)
		}
		if !reflect.DeepEqual(old.Props, before.Nodes[0].Props) {
			t.Fatalf("original leaf props changed: %+v", old.Props)
		}
	}
}

func TestAppendRootChildKeepsARowIntactAboveItsNotice(t *testing.T) {
	base := encode(t, view.Row(view.Text("value"), view.Button("Run", 9, []byte("payload"))))
	before, _ := abi.Decode(base)
	got, err := abi.AppendRootChild(base, encode(t, view.Status(abi.StateUnavailable, "Build failed: main.go:3:15: undefined: undefinedName")))
	if err != nil {
		t.Fatal(err)
	}
	after, err := abi.Decode(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Nodes) != 5 || after.Nodes[0].Kind != abi.KindColumn || after.Nodes[1].Parent != 0 || after.Nodes[4].Parent != 0 {
		t.Fatalf("the row and notice must be vertical siblings: %+v", after.Nodes)
	}
	for i, old := range before.Nodes {
		want := old
		want.Parent = 0
		if i > 0 {
			want.Parent = old.Parent + 1
		}
		if !reflect.DeepEqual(after.Nodes[i+1], want) {
			t.Fatalf("original row node changed: %+v, want %+v", after.Nodes[i+1], want)
		}
	}
}
