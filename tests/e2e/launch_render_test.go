package e2e_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Exercise production startup, including seeding, real TinyGo builds, and transport.
func TestCoreLaunchRendersAllWidgetsWithoutInputAndResendsOnRestart(t *testing.T) {
	bin := startupCoreBinary(t)
	home := shortTemp(t)
	coldModuleCache(home)
	workspace := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
	defaults, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(workspace, defaults); err != nil {
		t.Fatal(err)
	}
	for id, source := range map[string]string{
		"alpha":  strings.ReplaceAll(string(defaults.Files["starter/view/main.go"]), "Ask for a widget", "Alpha ready"),
		"zulu":   strings.ReplaceAll(string(defaults.Files["starter/view/main.go"]), "Ask for a widget", "Zulu ready"),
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
		dir := filepath.Join(workspace, id)
		if err := os.MkdirAll(filepath.Join(dir, "view"), 0o755); err != nil {
			t.Fatal(err)
		}
		mod := strings.Replace(string(defaults.Files["starter/go.mod"]), "module starter", "module "+id, 1)
		for name, content := range map[string]string{"go.mod": mod, "view/main.go": source} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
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
		wantIDs := []string{"alpha", "badoutput", "broken", "initfail", "starter", "zulu"}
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
			want := map[string]string{"alpha": "Alpha ready", "zulu": "Zulu ready", "starter": "Ask for a widget", "broken": "undefinedName", "initfail": "Could not start", "badoutput": "Render failed"}[widget.ExtensionID]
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
