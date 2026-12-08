package e2e_test

import (
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func formState(t *testing.T, raw []byte) string {
	t.Helper()
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind != abi.KindText {
			continue
		}
		for _, p := range n.Props {
			if p.ID == abi.PropText {
				return p.Str
			}
		}
	}
	t.Fatal("no text in the form tree")
	return ""
}

// Input the shell sends for a field edit and a select choice reaches the widget as an input or change event that
// carries the value, and the widget's next tree shows it. A press keeps arriving as a press.
func TestFieldEditAndSelectChoiceReachTheWidgetWithTheirValue(t *testing.T) {
	t.Parallel()
	bin := buildCore(t, "devtrigger")
	home := shortTemp(t)
	installFixture(t, home, "form")
	_, _, client, _ := startStartupCore(t, bin, home)
	if err := client.Send(wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}
	next := func(want string) {
		t.Helper()
		for {
			m, ok := startupReceive(t, client).(wire.WidgetTree)
			if !ok || m.ExtensionID != "form" {
				continue
			}
			if got := formState(t, m.Tree); strings.Contains(got, want) {
				return
			}
		}
	}
	next("name=Ada city= theme=Light events=0")
	steps := []struct {
		in   wire.Input
		want string
	}{
		{wire.Input{ExtensionID: "form", Handler: 1, Payload: []byte("n"), Action: wire.InputText, Value: []byte("Grace")}, "name=Grace city= theme=Light events=1 last=3:n"},
		{wire.Input{ExtensionID: "form", Handler: 2, Payload: []byte("c"), Action: wire.InputText, Value: []byte("Manila")}, "city=Manila theme=Light events=2 last=3:c"},
		{wire.Input{ExtensionID: "form", Handler: 3, Payload: []byte("s"), Action: wire.InputChoice, Value: []byte("Dark")}, "theme=Dark events=3 last=4:s"},
	}
	for _, s := range steps {
		if err := client.Send(s.in); err != nil {
			t.Fatal(err)
		}
		next(s.want)
	}
}
