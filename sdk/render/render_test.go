package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func TestSetEncodesTheRegisteredTree(t *testing.T) {
	Set(func() view.Node { return view.Card("Hi", view.Text("body")) })
	t.Cleanup(func() { Set(nil) })

	got, err := abi.Decode(tree())
	if err != nil {
		t.Fatal(err)
	}
	type node struct {
		kind   abi.NodeKind
		parent uint32
		text   string
	}
	want := []node{{abi.KindCard, abi.RootParent, "Hi"}, {abi.KindText, 0, "body"}}
	if len(got.Nodes) != len(want) {
		t.Fatalf("render encoded %d nodes, want %d", len(got.Nodes), len(want))
	}
	for i, n := range got.Nodes {
		var text string
		for _, p := range n.Props {
			if p.ID == abi.PropText {
				text = p.Str
			}
		}
		if g := (node{n.Kind, n.Parent, text}); g != want[i] {
			t.Fatalf("node %d is %+v, want %+v", i, g, want[i])
		}
	}
}

func TestRenderPanicsWithAReason(t *testing.T) {
	for name, root := range map[string]func() view.Node{
		"unset":   nil,
		"invalid": func() view.Node { return view.Node{} },
	} {
		t.Run(name, func(t *testing.T) {
			Set(root)
			t.Cleanup(func() { Set(nil) })
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "render:") {
					t.Fatalf("render panicked with %v, want a render: reason", r)
				}
			}()
			tree()
		})
	}
}
