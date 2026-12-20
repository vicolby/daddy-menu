package e2e_test

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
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
	deadline := time.Now().Add(hangGuard())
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
	waitComposer(t, r.d, `state=idle`)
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
	t.Parallel()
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
	t.Parallel()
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

func TestAViewOnlyFailureAtTurnEndKeepsTheOldWidget(t *testing.T) {
	t.Parallel()
	t.Log("Build-swap contract: a broken view edit retains working content after the turn, with readable expandable diagnostics")
	home, scratch := shortTemp(t), shortTemp(t)
	installServerProbe(t, home, "fresh", readyWidget, "")
	d := startComposerIn(t, home)
	waitFreshWidget(t, d, "fresh", "fresh widget ready", false)
	r := turnRig{d: d}
	broken := stageExtension(t, "fresh", brokenWatched)
	end := filepath.Join(scratch, "end")
	r.run(t, "copy "+broken+" "+filepath.Join(workspaceOf(home), "fresh")+" ; wait "+end)
	waitFreshWidget(t, d, "fresh", "Building", false)
	touchFile(t, end)
	waitBar(t, d, "phase=pending")
	waitFinalBuildFailure(t, d, "fresh")
	if card := strings.Join(treeStrings(t, d, "fresh"), "\n"); !strings.Contains(card, "fresh widget ready") {
		t.Fatalf("view-only failure discarded the working widget: %s", card)
	}
	pressServerWidget(t, d, "fresh", "Show details")
	waitFreshWidget(t, d, "fresh", "undefinedName", true)
	if card := strings.Join(treeStrings(t, d, "fresh"), "\n"); !strings.Contains(card, "fresh widget ready") {
		t.Fatalf("opening details discarded the working widget: %s", card)
	}
}

const turnServerErrorView = `package main
import (
 "unsafe"
 "github.com/vicolby/daddy-menu/sdk/view"
 "github.com/vicolby/daddy-menu/sdk/widget"
)
func main() {}
var out []byte
var message string
func init() {
 widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
  if ev.Kind == view.EventShown { ctx.Invoke("fetch", nil) }
 })
 widget.OnMessage(func(m widget.Message) { message = "server reply: " + m.Err })
}
//go:wasmexport render
func render(ptr, n uint32) uint64 {
 out, _ = view.Finish(view.Card("Fresh", view.Text(message)))
 return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

func TestTurnServerBuildFailureNeverLeaksThroughTheView(t *testing.T) {
	t.Parallel()
	r := startTurnRig(t)
	staged := stageExtension(t, "fresh", turnServerErrorView)
	writeSource(t, filepath.Join(staged, "server", "main.go"), brokenWatched)
	r.run(t, "copy "+staged+" "+filepath.Join(r.workspace, "fresh")+" ; wait "+r.path("end"))
	waitFreshWidget(t, r.d, "fresh", "server reply: Building", false)
	touchFile(t, r.path("end"))
	waitBar(t, r.d, "phase=pending")
	waitFreshWidget(t, r.d, "fresh", "Couldn't build this widget yet", true)
	joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n")
	for _, word := range []string{"Build failed", "undefinedName", "main.go", "Building"} {
		if strings.Contains(joined, word) {
			t.Fatalf("server diagnostic escaped through Message.Err: %s", joined)
		}
	}
	pressServerWidget(t, r.d, "fresh", "Show details")
	waitFreshWidget(t, r.d, "fresh", "undefinedName", true)
}

func waitFinalBuildFailure(t *testing.T, d *driver, id string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		card := strings.Join(treeStrings(t, d, id), "\n")
		for _, word := range []string{"Build failed", "undefinedName", "main.go"} {
			if strings.Contains(card, word) {
				t.Fatalf("final error exposed %q: %s", word, card)
			}
		}
		if strings.Contains(card, "Couldn't build this widget yet") && strings.Contains(card, "Show details") {
			if strings.Contains(card, "Building") {
				t.Fatalf("final error retained Building: %s", card)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("final readable error never appeared: %q", treeStrings(t, d, id))
}

func TestTurnCompletionReconcilesBuildsBeforeTheirFirstFailure(t *testing.T) {
	t.Parallel()
	t.Log("Issue 70: pending view and server builds finish with readable errors, never raw diagnostics or leftover Building")
	for _, kind := range []string{"view", "server"} {
		for _, edited := range []bool{false, true} {
			name := kind + "/new"
			if edited {
				name = kind + "/edited"
			}
			t.Run(name, func(t *testing.T) {
				r := startTurnRig(t)
				if edited {
					r.run(t, "copy "+r.ready+" "+filepath.Join(r.workspace, "fresh"))
					waitBar(t, r.d, "phase=pending")
					waitFreshWidget(t, r.d, "fresh", "fresh widget ready", false)
					if got := r.d.do("press keep"); got != "ok sent" {
						t.Fatalf("keep: %s", got)
					}
					waitBar(t, r.d, "phase=closed")
				}
				staged := r.broken
				if kind == "server" {
					staged = stageExtension(t, "fresh", turnServerErrorView)
					writeSource(t, filepath.Join(staged, "server/main.go"), brokenWatched)
				}
				r.run(t, "copy "+staged+" "+filepath.Join(r.workspace, "fresh"))
				waitBar(t, r.d, "phase=pending")
				waitFinalBuildFailure(t, r.d, "fresh")
				card := strings.Join(treeStrings(t, r.d, "fresh"), "\n")
				for _, word := range []string{"Build failed", "undefinedName", "main.go", "Building"} {
					if strings.Contains(card, word) {
						t.Fatalf("turn completion left %q in %s: %s", word, name, card)
					}
				}
				pressServerWidget(t, r.d, "fresh", "Show details")
				waitFreshWidget(t, r.d, "fresh", "undefinedName", true)
			})
		}
	}
}

func TestTurnCompletionReconcilesAnInFlightBuild(t *testing.T) {
	t.Parallel()
	t.Log("Issue 70: ending before compilation fails still gives readable expandable error")
	wait, release, _, buildEnv := holdFirstWatchedServerBuild(t)
	home, scratch := shortTemp(t), shortTemp(t)
	coldModuleCache(home)
	installServerProbe(t, home, "probe", readyWidget, serverProbeServer)
	d := startComposerIn(t, home, buildEnv...)
	staged := stageExtension(t, "probe", readyWidget)
	writeSource(t, filepath.Join(staged, "server/main.go"), brokenWatched)
	end, exited := filepath.Join(scratch, "end"), filepath.Join(scratch, "exited")
	r := turnRig{d: d}
	r.run(t, "copy "+staged+" "+filepath.Join(workspaceOf(home), "probe")+" ; wait "+end+" ; signal "+exited)
	wait()
	touchFile(t, end)
	waitFile(t, exited)
	time.Sleep(100 * time.Millisecond)
	release()
	waitBar(t, d, "phase=pending")
	waitFinalBuildFailure(t, d, "probe")
	card := strings.Join(treeStrings(t, d, "probe"), "\n")
	if strings.Contains(card, "Building") || strings.Contains(card, "Build failed") {
		t.Fatalf("in-flight build leaked transient or raw error: %s", card)
	}
	pressServerWidget(t, d, "probe", "Show details")
	waitFreshWidget(t, d, "probe", "undefinedName", true)
}

func TestTurnCompletionSettlesAPreexistingNoticeMaskedByAnEvent(t *testing.T) {
	t.Parallel()
	t.Log("Global turn masking must settle notices re-presented by user input, even without another build")
	home, scratch := shortTemp(t), shortTemp(t)
	dir := installServerProbe(t, home, "probe", probeView("", "", "", ""), serverProbeServer)
	d := startComposerIn(t, home)
	writeSource(t, filepath.Join(dir, "server/main.go"), brokenWatched)
	waitFreshWidget(t, d, "probe", "Build failed", true)
	end, started := filepath.Join(scratch, "end"), filepath.Join(scratch, "started")
	r := turnRig{d: d}
	r.run(t, "signal "+started+" ; wait "+end)
	waitFile(t, started)
	pressServerWidget(t, d, "probe", "Ping")
	waitFreshWidget(t, d, "probe", "Building", true)
	waitDrawn(t, d, "Building")
	if card := strings.Join(treeStrings(t, d, "probe"), "\n"); strings.Contains(card, "Build failed") {
		t.Fatalf("masked notice retained raw diagnostics: %s", card)
	}
	touchFile(t, end)
	waitComposer(t, d, "state=idle")
	waitFinalBuildFailure(t, d, "probe")
}

func TestTurnCompletionClearsTransientResultsWhenTheViewCannotBeRebuilt(t *testing.T) {
	t.Parallel()
	t.Log("Issue 70: a final view failure cannot preserve a transient server Building result")
	for _, state := range []string{"server-still-broken", "server-repaired"} {
		t.Run(state, func(t *testing.T) {
			r := startTurnRig(t)
			staged := stageExtension(t, "fresh", turnServerErrorView)
			writeSource(t, filepath.Join(staged, "server/main.go"), brokenWatched)
			last := r.broken
			if state == "server-repaired" {
				last = stageExtension(t, "fresh", brokenWatched)
				writeSource(t, filepath.Join(last, "server/main.go"), serverProbeServer)
			}
			r.run(t, "copy "+staged+" "+filepath.Join(r.workspace, "fresh")+
				" ; wait "+r.path("break-view")+" ; copy "+last+" "+filepath.Join(r.workspace, "fresh"))
			waitFreshWidget(t, r.d, "fresh", "server reply: Building", false)
			touchFile(t, r.path("break-view"))
			waitBar(t, r.d, "phase=pending")
			waitFinalBuildFailure(t, r.d, "fresh")
		})
	}
}

func TestTurnCompletionKeepsViewsWithoutTransientServerReplies(t *testing.T) {
	t.Parallel()
	t.Log("Build-swap contract: server notices cannot retire working views that received only successful replies")
	for _, state := range []string{"server-still-broken", "server-repaired"} {
		t.Run(state, func(t *testing.T) {
			home, scratch := shortTemp(t), shortTemp(t)
			source := probeView("", `ctx.Invoke("echo", []byte("press"))`, "", "")
			dir := installServerProbe(t, home, "probe", source, serverProbeServer)
			d := startComposerIn(t, home)
			waitFreshWidget(t, d, "probe", "probe clicks=0 msgs=", false)
			pressServerWidget(t, d, "probe", "Run")
			waitFreshWidget(t, d, "probe", "1:ok:echo:press", false)
			broken := stageExtension(t, "probe", brokenWatched)
			writeSource(t, filepath.Join(broken, "server/main.go"), brokenWatched)
			healthy := filepath.Join(scratch, "healthy-server")
			writeSource(t, filepath.Join(healthy, "main.go"), serverProbeServer)
			breakView, written, end := filepath.Join(scratch, "break-view"), filepath.Join(scratch, "view-written"), filepath.Join(scratch, "end")
			script := "copy " + filepath.Join(broken, "server") + " " + filepath.Join(dir, "server") +
				" ; wait " + breakView + " ; copy " + filepath.Join(broken, "view") + " " + filepath.Join(dir, "view") +
				" ; signal " + written + " ; wait " + end
			if state == "server-repaired" {
				script += " ; copy " + healthy + " " + filepath.Join(dir, "server")
			}
			r := turnRig{d: d}
			r.run(t, script)
			waitFreshWidget(t, d, "probe", "Building", false)
			pressServerWidget(t, d, "probe", "Run")
			waitFreshWidget(t, d, "probe", "2:ok:echo:press", false)
			pressServerWidget(t, d, "probe", "Ping")
			waitFreshWidget(t, d, "probe", "probe clicks=1", false)
			touchFile(t, breakView)
			waitFile(t, written)
			touchFile(t, end)
			waitBar(t, d, "phase=pending")
			waitFinalBuildFailure(t, d, "probe")
			card := strings.Join(treeStrings(t, d, "probe"), "\n")
			if !strings.Contains(card, "probe clicks=1") || !strings.Contains(card, "2:ok:echo:press") {
				t.Fatalf("server notice retired a view without a transient reply: %s", card)
			}
			pressServerWidget(t, d, "probe", "Ping")
			waitFreshWidget(t, d, "probe", "probe clicks=2", true)
			pressServerWidget(t, d, "probe", "Show details")
			waitFreshWidget(t, d, "probe", "undefinedName", true)
		})
	}
}

func TestRemovedTargetBuildFailureNeverReachesPendingCallers(t *testing.T) {
	t.Parallel()
	t.Log("Issue 70: removal answers pending cross-extension calls with a removal error, never stale compiler diagnostics")
	for _, source := range []string{brokenWatched, serverProbeServer} {
		name := "broken"
		if source == serverProbeServer {
			name = "healthy"
		}
		t.Run(name, func(t *testing.T) {
			wait, release, _, buildEnv := holdFirstWatchedServerBuild(t)
			home, scratch := shortTemp(t), shortTemp(t)
			coldModuleCache(home)
			installServerProbe(t, home, "probe", readyWidget, source)
			caller := probeView("", `ctx.InvokeExtension("probe", "echo", nil); ctx.InvokeExtension("probe", "echo", nil); ctx.InvokeExtension("probe", "echo", nil)`, "", "")
			installServerProbe(t, home, "fresh", caller, serverProbeServer)
			d := startComposerIn(t, home, buildEnv...)
			waitFreshWidget(t, d, "fresh", "probe clicks=0 msgs=", false)
			remove, end, started := filepath.Join(scratch, "remove"), filepath.Join(scratch, "end"), filepath.Join(scratch, "started")
			r := turnRig{d: d}
			r.run(t, "signal "+started+" ; wait "+remove+" ; remove "+filepath.Join(workspaceOf(home), "probe")+" ; wait "+end)
			waitFile(t, started)
			pressServerWidget(t, d, "fresh", "Run")
			wait()
			touchFile(t, remove)
			deadline := time.Now().Add(hangGuard())
			for len(treeStrings(t, d, "probe")) != 0 {
				if time.Now().After(deadline) {
					t.Fatal("target was not removed while its compiler was held")
				}
				time.Sleep(10 * time.Millisecond)
			}
			release()
			waitFreshWidget(t, d, "fresh", `3:err:extension "probe" was removed`, false)
			card := strings.Join(treeStrings(t, d, "fresh"), "\n")
			if strings.Count(card, `extension "probe" was removed`) != 3 || strings.Contains(card, "ok:") {
				t.Fatalf("wrong outcomes for pending calls to a removed target: %s", card)
			}
			touchFile(t, end)
			waitBar(t, d, "phase=pending")
		})
	}
}

func TestObsoleteServerFailureAfterTurnCompletionRetriesTheCurrentServer(t *testing.T) {
	t.Parallel()
	t.Log("Server generation contract: an obsolete compiler failure cannot answer a caller after turn completion")
	wait, release, _, buildEnv := holdFirstWatchedServerBuild(t)
	home, scratch := shortTemp(t), shortTemp(t)
	coldModuleCache(home)
	installServerProbe(t, home, "probe", readyWidget, brokenWatched)
	caller := probeView("", `ctx.InvokeExtension("probe", "echo", []byte("press"))`, "", "")
	installServerProbe(t, home, "fresh", caller, serverProbeServer)
	d := startComposerIn(t, home, buildEnv...)
	waitFreshWidget(t, d, "fresh", "probe clicks=0 msgs=", false)
	fix, end := filepath.Join(scratch, "fix"), filepath.Join(scratch, "end")
	staged := stageExtension(t, "probe", strings.ReplaceAll(readyWidget, "fresh widget ready", "replacement ready"))
	writeSource(t, filepath.Join(staged, "server/main.go"), serverProbeServer)
	r := turnRig{d: d}
	r.run(t, "wait "+fix+" ; copy "+staged+" "+filepath.Join(workspaceOf(home), "probe")+" ; wait "+end)
	pressServerWidget(t, d, "fresh", "Run")
	wait()
	touchFile(t, fix)
	waitFreshWidget(t, d, "probe", "replacement ready", false)
	touchFile(t, end)
	waitBar(t, d, "phase=pending")
	release()
	waitFreshWidget(t, d, "fresh", "1:ok:echo:press", false)
}

func TestTurnWaitsForLaunchBeforeEditingWidget(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	coldModuleCache(home)
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	gate := shortTemp(t)
	started, release := filepath.Join(gate, "started"), filepath.Join(gate, "release")
	script := `#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */starter/view)
   touch "$DM_TURN_GATE/started"
   while [ ! -f "$DM_TURN_GATE/release" ]; do sleep 0.01; done
   ;;
 esac
fi
exec "$DM_REAL_TINYGO" "$@"
`
	writeSource(t, filepath.Join(gate, "tinygo"), script)
	if err := os.Chmod(filepath.Join(gate, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, logs, client, _ := startStartupCore(t, buildCore(t, "devtrigger"), home,
		fakeAgentEnv+"="+fakeAgent(t), "PATH="+gate+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DM_REAL_TINYGO="+tinygo, "DM_TURN_GATE="+gate)
	t.Cleanup(func() { touchFile(t, release) })
	waitFile(t, started)
	staged := stageExtension(t, "fresh", brokenWatched)
	agentStarted := filepath.Join(gate, "agent-started")
	if err := client.Send(wire.TurnSubmit{Text: "signal " + agentStarted + " ; copy " + staged + " " + filepath.Join(workspaceOf(home), "fresh")}); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(wire.Visibility{Visible: false}); err != nil {
		t.Fatal(err)
	}
	logs.waitFor(`^core: popover visible=false$`)
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(agentStarted); !os.IsNotExist(err) {
		t.Fatalf("agent edited during launch: %v", err)
	}
	touchFile(t, release)
	for {
		msg := startupReceive(t, client)
		if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "fresh" {
			decoded, err := abi.Decode(tree.Tree)
			if err != nil {
				t.Fatal(err)
			}
			for _, node := range decoded.Nodes {
				for _, prop := range node.Props {
					if prop.Type == abi.TypeString && (strings.Contains(prop.Str, "Build failed") || strings.Contains(prop.Str, "undefinedName")) {
						t.Fatalf("startup turn leaked diagnostic: %s", prop.Str)
					}
				}
			}
		}
		if _, ok := msg.(wire.TurnResult); ok {
			break
		}
	}
	waitFile(t, agentStarted)
}

func TestStopDuringLaunchCompletesBeforeTheLaunchBuild(t *testing.T) {
	t.Parallel()
	t.Log("Stop contract: a canceled pre-start turn unlocks the composer before launch compilation is released and never starts its agent")
	home, gate := shortTemp(t), shortTemp(t)
	coldModuleCache(home)
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */starter/view)
   touch "$DM_TURN_GATE/started"
   while [ ! -f "$DM_TURN_GATE/release" ]; do sleep 0.01; done
   ;;
 esac
fi
exec "$DM_REAL_TINYGO" "$@"
`
	writeSource(t, filepath.Join(gate, "tinygo"), script)
	if err := os.Chmod(filepath.Join(gate, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, logs, d := startDriverIn(t, home, fakeAgentEnv+"="+fakeAgent(t),
		"PATH="+gate+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DM_REAL_TINYGO="+tinygo, "DM_TURN_GATE="+gate)
	release := filepath.Join(gate, "release")
	t.Cleanup(func() { touchFile(t, release) })
	logs.waitFor(`shell: connected to core`)
	logs.waitFor(`^core: popover visible=false$`)
	waitFile(t, filepath.Join(gate, "started"))
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover: %s", reply)
	}
	agentStarted := filepath.Join(gate, "agent-started")
	r := turnRig{d: d}
	for i := 0; i < 2; i++ {
		if reply := d.do("key select-all"); reply != "ok" {
			t.Fatalf("select request: %s", reply)
		}
		r.run(t, "signal "+agentStarted+" ; write LATE.md should-not-exist")
		waitComposer(t, d, "state=sending")
		if reply := d.do("press stop"); reply != "ok sent" {
			t.Fatalf("Stop: %s", reply)
		}
		deadline := time.Now().Add(5 * time.Second)
		line := composerLine(d)
		for !strings.Contains(line, "state=idle tone=stopped") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			line = composerLine(d)
		}
		if !strings.Contains(line, "state=idle tone=stopped") {
			t.Fatalf("Stop waited for the blocked launch build: %s", line)
		}
		if _, err := os.Stat(agentStarted); !os.IsNotExist(err) {
			t.Fatalf("canceled pre-start turn started its agent: %v", err)
		}
	}
	touchFile(t, release)
	waitForStarter(t, d)
	if _, err := os.Stat(filepath.Join(workspaceOf(home), "LATE.md")); !os.IsNotExist(err) {
		t.Fatalf("canceled agent edited after readiness: %v", err)
	}
	laterStarted := filepath.Join(gate, "later-started")
	if reply := d.do("key select-all"); reply != "ok" {
		t.Fatalf("select request: %s", reply)
	}
	r.run(t, "signal "+laterStarted)
	waitFile(t, laterStarted)
	waitComposer(t, d, "state=idle tone=nothing")
	if _, err := os.Stat(agentStarted); !os.IsNotExist(err) {
		t.Fatalf("canceled agent resumed after launch: %v", err)
	}
}

func TestCoreDisconnectCancelsTheFinalTurnRebuild(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	gate := shortTemp(t)
	script := `#!/bin/sh
if [ "$1" = build ] && [ -f "$DM_TURN_GATE/armed" ]; then
 case "$PWD" in
  */fresh/view)
   printf '%s' "$$" > "$DM_TURN_GATE/compiler-pid"
   mv "$DM_TURN_GATE/compiler-pid" "$DM_TURN_GATE/compiler"
   exec sleep 300
   ;;
 esac
fi
exec "$DM_REAL_TINYGO" "$@"
`
	writeSource(t, filepath.Join(gate, "tinygo"), script)
	if err := os.Chmod(filepath.Join(gate, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd, logs, client, _ := startStartupCore(t, buildCore(t, "devtrigger"), home,
		fakeAgentEnv+"="+fakeAgent(t), "PATH="+gate+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DM_REAL_TINYGO="+tinygo, "DM_TURN_GATE="+gate)
	for {
		msg := startupReceive(t, client)
		if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "starter" {
			break
		}
	}
	staged := stageExtension(t, "fresh", brokenWatched)
	end := filepath.Join(gate, "end")
	if err := client.Send(wire.TurnSubmit{Text: "copy " + staged + " " + filepath.Join(workspaceOf(home), "fresh") + " ; wait " + end}); err != nil {
		t.Fatal(err)
	}
	for {
		msg := startupReceive(t, client)
		if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "fresh" {
			break
		}
	}
	touchFile(t, filepath.Join(gate, "armed"))
	touchFile(t, end)
	compiler := filepath.Join(gate, "compiler")
	waitFile(t, compiler)
	data, err := os.ReadFile(compiler)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-pid, syscall.SIGKILL) })
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	logs.waitEnd(5 * time.Second)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("core failed on disconnect: %v", err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("compiler outlived core: %v", err)
	}
}

func TestTurnServerFailureBeforeTheWatcherConsumesTheEdit(t *testing.T) {
	t.Parallel()
	t.Log("Issue 70: edited widgets show Building during a turn, including errors rendered from Message.Err")
	for _, cross := range []bool{false, true} {
		name := "self"
		if cross {
			name = "cross-extension"
		}
		t.Run(name, func(t *testing.T) {
			waitBuild, releaseBuild, _, buildEnv := holdFirstWatchedServerBuild(t)
			home, scratch := shortTemp(t), shortTemp(t)
			coldModuleCache(home)
			installServerProbe(t, home, "probe", readyWidget, serverProbeServer)
			invoke := `ctx.Invoke("echo", nil)`
			target := "fresh"
			if cross {
				target = "backend"
				invoke = `ctx.InvokeExtension("backend", "echo", nil)`
				installServerProbe(t, home, target, readyWidget, serverProbeServer)
			}
			callerView := probeView("", invoke+"; "+invoke+"; "+invoke, "", "")
			installServerProbe(t, home, "fresh", callerView, serverProbeServer)
			d := startComposerIn(t, home, buildEnv...)
			t.Cleanup(releaseBuild)
			waitFreshWidget(t, d, "fresh", "probe clicks=0 msgs=", false)
			brokenProbe := stageExtension(t, "probe", readyWidget)
			writeSource(t, filepath.Join(brokenProbe, "server/main.go"), brokenWatched)
			targetView := callerView
			if cross {
				targetView = readyWidget
			}
			brokenTarget := stageExtension(t, target, targetView)
			writeSource(t, filepath.Join(brokenTarget, "server/main.go"), brokenWatched)
			edit, written, end := filepath.Join(scratch, "edit"), filepath.Join(scratch, "written"), filepath.Join(scratch, "end")
			r := turnRig{d: d}
			r.run(t, "copy "+brokenProbe+" "+filepath.Join(workspaceOf(home), "probe")+
				" ; wait "+edit+" ; copy "+brokenTarget+" "+filepath.Join(workspaceOf(home), target)+
				" ; signal "+written+" ; wait "+end)
			waitBuild()
			touchFile(t, edit)
			waitFile(t, written)
			pressServerWidget(t, d, "fresh", "Run")
			waitFreshWidget(t, d, "fresh", "3:err:Building…", false)
			touchFile(t, end)
			releaseBuild()
			waitBar(t, d, "phase=pending")
			waitFreshWidget(t, d, target, "Couldn't build this widget yet", true)
			for _, id := range []string{"fresh", target} {
				card := strings.Join(treeStrings(t, d, id), "\n")
				for _, word := range []string{"Build failed", "undefinedName", "main.go"} {
					if strings.Contains(card, word) {
						t.Fatalf("pre-watcher invoke leaked %q in %s: %s", word, id, card)
					}
				}
			}
			pressServerWidget(t, d, target, "Show details")
			waitFreshWidget(t, d, target, "undefinedName", true)
		})
	}
}
