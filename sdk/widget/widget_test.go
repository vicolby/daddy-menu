package widget

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func TestStoredEventValueSurvivesBufferReuse(t *testing.T) {
	var stored []byte
	OnEvent(func(_ *Context, ev view.Event) {
		stored = ev.Value
	})
	t.Cleanup(func() { OnEvent(nil) })

	for _, ev := range []abi.Event{
		{Kind: abi.EventInput, Handler: 1, Payload: []byte("n"), Value: []byte("Ada!")},
		{Kind: abi.EventChange, Handler: 3, Payload: []byte("s"), Value: []byte("Dark")},
	} {
		input := abi.EncodeEvent(ev)
		handleEvent(input)
		for i := range input {
			input[i] = 0xFF
		}
		if string(stored) != string(ev.Value) {
			t.Fatalf("kind %d: render read %q, want %q", ev.Kind, stored, ev.Value)
		}
	}
}

func TestRenderEncodesTheRegisteredTree(t *testing.T) {
	root := func() view.Node { return view.Card("Hi", view.Text("body")) }
	Render(root)
	t.Cleanup(func() { Render(nil) })

	want, err := view.Finish(root())
	if err != nil {
		t.Fatal(err)
	}
	if got := renderTree(); !bytes.Equal(got, want) {
		t.Fatalf("render encoded %x, want %x", got, want)
	}
}

func TestRenderPanicsWithAReason(t *testing.T) {
	for name, root := range map[string]func() view.Node{
		"unset":   nil,
		"invalid": func() view.Node { return view.Node{} },
	} {
		t.Run(name, func(t *testing.T) {
			Render(root)
			t.Cleanup(func() { Render(nil) })
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "widget:") {
					t.Fatalf("render panicked with %v, want a widget: reason", r)
				}
			}()
			renderTree()
		})
	}
}
