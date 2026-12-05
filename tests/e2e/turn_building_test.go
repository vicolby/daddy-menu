package e2e_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// These tests run a turn with the scripted fake agent that writes a widget into the workspace while the popover is
// open, and read what the shell retains and draws for it, before, during, and after the turn.

const readyWidget = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Fresh", view.Text("fresh widget ready")))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

// buildErrorWords are what a half-written widget's toolchain output and the post-turn card are made of.
var buildErrorWords = []string{"Build failed", "undefinedName", "no Go files", "main.go", "Couldn't build"}

// treeStrings returns every string the shell retains for the widget, or nil without a tree.
func treeStrings(t *testing.T, d *driver, id string) []string {
	t.Helper()
	if head := d.do("tree-bytes " + id); strings.HasPrefix(head, "error: ") {
		return nil
	} else if head != "ok 1" {
		t.Fatalf("tree-bytes answered %q", head)
	}
	d.replies.Scan()
	raw, err := hex.DecodeString(d.replies.Text())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range tree.Nodes {
		for _, p := range n.Props {
			if p.Type == abi.TypeString {
				out = append(out, p.Str)
			}
		}
	}
	return out
}

// waitFreshWidget polls until the widget's retained tree has a string containing want, failing at once if the tree or
// the drawing shows build error words while it waits, unless allowed is set.
func waitFreshWidget(t *testing.T, d *driver, id, want string, allowed bool) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	for time.Now().Before(deadline) {
		got := treeStrings(t, d, id)
		joined := strings.Join(got, "\n")
		if !allowed {
			list := drawn(d)
			for _, word := range buildErrorWords {
				if strings.Contains(joined, word) || strings.Contains(list, word) {
					t.Fatalf("%q shown for %s while its turn is still running:\n%s\n%s", word, id, joined, list)
				}
			}
		}
		if strings.Contains(joined, want) {
			t.Logf("shell retained %s: %q", id, got)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never showed %q, it shows %q", id, want, treeStrings(t, d, id))
}

// turnRig is a popover over a core that runs turns with the fake agent, and the paths a script needs.
type turnRig struct {
	d         *driver
	scratch   string
	workspace string
	// broken and ready are staged copies of the same extension, "fresh".
	broken, ready string
}

func startTurnRig(t *testing.T) turnRig {
	t.Helper()
	home := shortTemp(t)
	scratch := shortTemp(t)
	r := turnRig{scratch: scratch, workspace: workspaceOf(home), broken: stageExtension(t, "fresh", brokenWatched), ready: stageExtension(t, "fresh", readyWidget)}
	r.d = startComposerIn(t, home)
	return r
}

// run submits the script as a turn.
func (r turnRig) run(t *testing.T, script string) {
	t.Helper()
	if reply := r.d.do("type " + script); reply != "ok" {
		t.Fatalf("type: %q", reply)
	}
	waitComposer(t, r.d, `state=idle tone=none`)
	if reply := r.d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
}

func (r turnRig) path(name string) string { return filepath.Join(r.scratch, name) }

func touchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAWidgetBrokenThenFixedWithinATurnNeverShowsAnError(t *testing.T) {
	r := startTurnRig(t)
	ws := r.workspace
	r.run(t, "copy "+r.broken+" "+filepath.Join(ws, "fresh")+
		" ; signal "+r.path("broken-written")+" ; wait "+r.path("fix")+
		" ; copy "+r.ready+" "+filepath.Join(ws, "fresh")+
		" ; signal "+r.path("fixed-written")+" ; wait "+r.path("end"))
	waitFile(t, r.path("broken-written"))

	// The half-written widget is a neutral card, not the toolchain's words.
	waitFreshWidget(t, r.d, "fresh", "Building", false)
	list := waitDrawn(t, r.d, "Building")
	for _, word := range buildErrorWords {
		if strings.Contains(list, word) {
			t.Fatalf("the building card draws %q:\n%s", word, list)
		}
	}

	touchFile(t, r.path("fix"))
	waitFile(t, r.path("fixed-written"))
	waitFreshWidget(t, r.d, "fresh", "fresh widget ready", false)

	touchFile(t, r.path("end"))
	waitComposer(t, r.d, `state=idle`)
	waitFreshWidget(t, r.d, "fresh", "fresh widget ready", false)
}

func TestAWidgetStillBrokenWhenTheTurnEndsShowsAReadableErrorWithExpandableDetail(t *testing.T) {
	r := startTurnRig(t)
	r.run(t, "copy "+r.broken+" "+filepath.Join(r.workspace, "fresh")+
		" ; signal "+r.path("broken-written")+" ; wait "+r.path("end"))
	waitFile(t, r.path("broken-written"))
	waitFreshWidget(t, r.d, "fresh", "Building", false)

	touchFile(t, r.path("end"))
	waitComposer(t, r.d, `state=idle`)

	// The turn ended with the build still failing: the card says so in plain words and keeps the toolchain's words
	// behind a button.
	waitFreshWidget(t, r.d, "fresh", "Couldn't build this widget yet", true)
	if joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n"); strings.Contains(joined, "undefinedName") || strings.Contains(joined, "Build failed") {
		t.Fatalf("the failed card shows raw toolchain text:\n%s", joined)
	}
	waitDrawn(t, r.d, "Couldn't build this widget yet")
	waitDrawn(t, r.d, "Show details")

	pressServerWidget(t, r.d, "fresh", "Show details")
	waitFreshWidget(t, r.d, "fresh", "undefinedName", true)
	joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n")
	if !strings.Contains(joined, "Hide details") || strings.Contains(joined, r.workspace) {
		t.Fatalf("the opened detail is %q", joined)
	}
	waitDrawn(t, r.d, "Hide details")

	pressServerWidget(t, r.d, "fresh", "Hide details")
	waitFreshWidget(t, r.d, "fresh", "Show details", true)
	if joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n"); strings.Contains(joined, "undefinedName") {
		t.Fatalf("the detail stayed open:\n%s", joined)
	}
}
