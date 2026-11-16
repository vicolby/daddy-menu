package e2e_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
)

// Input and visibility that reach the core while its launch render is still going are kept in wire order and delivered
// once it is done, not dropped: the starter builds alongside the counter, so the counter's first tree can arrive before
// the registry is ready.
func TestInputBeforeTheLaunchRenderIsDoneIsStillDelivered(t *testing.T) {
	bin := buildCore(t, "")
	home := shortTemp(t)
	installFixture(t, home, "counter")
	_, _, client, _ := startStartupCore(t, bin, home)

	got := make(chan wire.WidgetTree, 16)
	go func() {
		defer close(got)
		for {
			msg, err := client.Receive()
			if err != nil {
				return
			}
			if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "counter" {
				got <- tree
			}
		}
	}()

	first, ok := <-got
	if !ok {
		t.Fatal("no counter tree")
	}
	if !bytes.Contains(first.Tree, []byte("count=0")) {
		t.Fatalf("first counter tree is not a fresh count: %q", first.Tree)
	}
	if err := client.Send(wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(wire.Input{ExtensionID: "counter", Handler: 1, Payload: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(hangGuard)
	for {
		select {
		case tree, ok := <-got:
			if !ok {
				t.Fatal("wire closed before the press was drawn")
			}
			if bytes.Contains(tree.Tree, []byte("count=1")) && bytes.Contains(tree.Tree, []byte("shown=")) {
				return
			}
		case <-deadline:
			t.Fatal("the early press never reached the counter")
		}
	}
}
