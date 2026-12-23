package abi_test

import (
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// A button's label is only its text: a card's refresh icon is asked for with view.IconButton, never by an English label.
func TestButtonLabeledRefreshStaysATextButton(t *testing.T) {
	refresh := view.Button("Refresh", 27, []byte("usage-source")).Key("refresh")
	for name, root := range map[string]view.Node{
		"card":         view.Card("Usage", refresh),
		"outside card": view.Column(refresh),
	} {
		t.Run(name, func(t *testing.T) {
			tree := decode(t, finish(t, root))
			node := tree.Nodes[1]
			if node.Kind != abi.KindButton {
				t.Fatalf("kind %v, want a text button", node.Kind)
			}
			for _, p := range node.Props {
				if p.ID == abi.PropIcon {
					t.Fatalf("a text button carries icon %d", p.U32)
				}
			}
		})
	}
	if _, err := view.Finish(view.Card("Usage", refresh).Time("10:16")); err == nil {
		t.Fatal("a text button labeled Refresh satisfied a card time")
	}
}
