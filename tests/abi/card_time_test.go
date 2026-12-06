package abi_test

import (
	"errors"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func timeOf(t *testing.T, root view.Node) (string, abi.Tree) {
	t.Helper()
	tree, err := abi.Decode(finish(t, root))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range tree.Nodes[0].Props {
		if p.ID == abi.PropTime {
			return p.Str, tree
		}
	}
	return "", tree
}

// A card's update time is a prop of the card itself, so it takes no node and no room in the card's flow.
func TestCardCarriesItsTimeAsAProp(t *testing.T) {
	got, tree := timeOf(t, view.Card("Usage", view.Text("body")).Time("10:16"))
	if got != "10:16" {
		t.Fatalf("time %q", got)
	}
	if len(tree.Nodes) != 2 {
		t.Fatalf("the time added nodes: %d", len(tree.Nodes))
	}
	if tree.Minor != abi.ABIMinor || abi.ABIMinor != 2 {
		t.Fatalf("minor %d, want 2", tree.Minor)
	}
}

func TestCardTimeChangesTheCardHashAndSurvivesTheIconButton(t *testing.T) {
	plain := finish(t, view.Card("Usage"))
	timed := finish(t, view.Card("Usage").Time("10:16"))
	later := finish(t, view.Card("Usage").Time("10:17"))
	a, _ := abi.Decode(plain)
	b, _ := abi.Decode(timed)
	c, _ := abi.Decode(later)
	if a.Nodes[0].Hash == b.Nodes[0].Hash || b.Nodes[0].Hash == c.Nodes[0].Hash {
		t.Fatal("the time is not part of the card hash")
	}
	// The refresh button keeps its place and contract beside the time.
	got, tree := timeOf(t, view.Card("Usage", view.Button("Refresh", 3, []byte("p"))).Time("10:16"))
	if got != "10:16" || tree.Nodes[1].Kind != abi.KindIconButton {
		t.Fatalf("time %q, child kind %v", got, tree.Nodes[1].Kind)
	}
}

func TestOnlyACardTakesATime(t *testing.T) {
	for name, n := range map[string]view.Node{
		"text":   view.Text("x").Time("10:16"),
		"column": view.Column().Time("10:16"),
	} {
		if _, err := view.Finish(n); !errors.Is(err, view.ErrInvalidTime) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := view.Finish(view.Card("Usage").Time("a\xffb")); err != nil {
		t.Fatalf("invalid UTF-8 is the decoder's to refuse, like other text: %v", err)
	}
}

func TestDecoderRefusesATimeOnAnyOtherNode(t *testing.T) {
	if got := outcome(malformedFixtures()["invalid_time-other_node"]); got != "error invalid_time 0\n" {
		t.Fatalf("got %q", got)
	}
}

func TestEmptyTimeIsNotWritten(t *testing.T) {
	got, tree := timeOf(t, view.Card("Usage").Time(""))
	plain, _ := abi.Decode(finish(t, view.Card("Usage")))
	if got != "" || tree.Nodes[0].Hash != plain.Nodes[0].Hash {
		t.Fatalf("an empty time changed the card: %q", got)
	}
}
