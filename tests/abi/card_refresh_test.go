package abi_test

import (
	"bytes"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// The requested replacement applies to a card's Refresh action and preserves its
// event contract. Other actions and buttons outside cards keep their text form.
func TestCardPresentsExistingRefreshActionAsIcon(t *testing.T) {
	refresh := view.Button("Refresh", 27, []byte("usage-source")).Key("refresh")
	children := []view.Node{refresh, view.Button("Details", 28, nil)}
	card := view.Card("Usage", children...)
	for _, tc := range []struct {
		name  string
		root  view.Node
		index int
		kind  abi.NodeKind
	}{
		{"card", card, 1, abi.KindIconButton},
		{"outside card", view.Column(refresh), 1, abi.KindButton},
		{"reused children", view.Column(children...), 1, abi.KindButton},
		{"nested in card", view.Card("Usage", view.Column(refresh)), 2, abi.KindButton},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := view.Finish(tc.root)
			if err != nil {
				t.Fatal(err)
			}
			tree, err := abi.Decode(encoded)
			if err != nil {
				t.Fatal(err)
			}
			node := tree.Nodes[tc.index]
			if node.Kind != tc.kind {
				t.Fatalf("action kind %v, want %v", node.Kind, tc.kind)
			}
			if tc.name != "card" {
				return
			}
			var label string
			var handler, icon uint32
			var payload []byte
			for _, prop := range node.Props {
				switch prop.ID {
				case abi.PropText:
					label = prop.Str
				case abi.PropHandler:
					handler = prop.U32
				case abi.PropPayload:
					payload = prop.Bytes
				case abi.PropIcon:
					icon = prop.U32
				}
			}
			if label != "Refresh" || handler != 27 || !bytes.Equal(payload, []byte("usage-source")) || abi.Icon(icon) != abi.IconRefresh {
				t.Fatalf("changed action: label=%q handler=%d payload=%q icon=%d", label, handler, payload, icon)
			}
			if tree.Nodes[2].Kind != abi.KindButton {
				t.Fatal("the Details action lost its text button")
			}
		})
	}
}
