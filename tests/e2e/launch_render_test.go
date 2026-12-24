package e2e_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Exercise production startup, including seeding, real TinyGo builds, and transport.
func TestCoreLaunchRendersAllWidgetsWithoutInputAndResendsOnRestart(t *testing.T) {
	t.Parallel()
	bin := startupCoreBinary(t)
	home := shortTemp(t)
	coldModuleCache(home)
	seedWorkspace(t, home)
	for id, source := range map[string]string{
		"alpha":  strings.ReplaceAll(helloSource, helloTitle, "Alpha ready"),
		"zulu":   strings.ReplaceAll(helloSource, helloTitle, "Zulu ready"),
		"broken": "package main\nfunc main() { undefinedName() }\n",
		"initfail": fmt.Sprintf(`package main
import "github.com/vicolby/daddy-menu/sdk/abi"
var _ = abi.ABIMajor
func main() {}
func init() { panic(%q) }
//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
`, home+"/private-location\x1b[31m init refused"),
		"badoutput": `package main
import "github.com/vicolby/daddy-menu/sdk/abi"
var _ = abi.ABIMajor
func main() {}
//go:wasmexport render
func render(ptr, n uint32) uint64 { return 0 }
`,
	} {
		writeExtension(t, home, id, map[string]string{"view/main.go": source})
	}

	first := map[string][]byte{}
	for launch := range 2 {
		cmd, l, client, _ := startStartupCore(t, bin, home)
		msg := startupReceive(t, client)
		list, ok := msg.(wire.WidgetList)
		if !ok {
			t.Fatalf("first launch message = %T, want widget list", msg)
		}
		var ids []string
		for _, entry := range list.Widgets {
			ids = append(ids, entry.ExtensionID)
		}
		wantIDs := []string{"alpha", "badoutput", "broken", "initfail", "zulu"}
		if !slices.Equal(ids, wantIDs) {
			t.Fatalf("widget list = %v, want %v", ids, wantIDs)
		}
		t.Logf("launch %d, before input: widget_list %v", launch+1, ids)
		seen := map[string]bool{}
		for range ids {
			msg := startupReceive(t, client)
			widget, ok := msg.(wire.WidgetTree)
			if !ok || seen[widget.ExtensionID] || !slices.Contains(ids, widget.ExtensionID) {
				t.Fatalf("unexpected launch tree: %v", msg)
			}
			seen[widget.ExtensionID] = true
			tree, err := abi.Decode(widget.Tree)
			if err != nil {
				t.Fatal(err)
			}
			if tree.Nodes[0].Kind != abi.KindCard {
				t.Fatalf("%s: root is not a card", widget.ExtensionID)
			}
			if slices.Contains([]string{"broken", "initfail", "badoutput"}, widget.ExtensionID) {
				if !slices.ContainsFunc(tree.Nodes, func(node abi.Node) bool {
					return node.Kind == abi.KindStatus && slices.ContainsFunc(node.Props, func(prop abi.Prop) bool {
						return prop.ID == abi.PropState && prop.U32 == uint32(abi.StateUnavailable)
					})
				}) {
					t.Fatalf("%s: error card has no unavailable status", widget.ExtensionID)
				}
			}
			var texts []string
			for _, node := range tree.Nodes {
				for _, prop := range node.Props {
					if prop.Type == abi.TypeString {
						texts = append(texts, prop.Str)
					}
				}
			}
			text := strings.Join(texts, "\n")
			want := map[string]string{"alpha": "Alpha ready", "zulu": "Zulu ready", "broken": "undefinedName", "initfail": "Could not start", "badoutput": "Render failed"}[widget.ExtensionID]
			if !strings.Contains(text, want) || strings.Contains(text, home) || strings.ContainsRune(text, '\x1b') {
				t.Fatalf("%s: unexpected or unsanitized tree text %q", widget.ExtensionID, text)
			}
			if launch == 0 {
				first[widget.ExtensionID] = bytes.Clone(widget.Tree)
			} else if !bytes.Equal(first[widget.ExtensionID], widget.Tree) {
				t.Fatalf("%s: tree differs after core restart", widget.ExtensionID)
			}
			t.Logf("launch %d, before input: widget_tree id=%s root=%x text=%q", launch+1, widget.ExtensionID, tree.Nodes[0].Hash, texts)
		}
		client.Close()
		l.waitEnd(5 * time.Second)
		if err := cmd.Wait(); err != nil {
			t.Fatalf("core exit: %v", err)
		}
	}
}
