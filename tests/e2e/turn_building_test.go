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

func TestTurnFinishesBeforeTheWatcherBuildsTheWidget(t *testing.T) {
	r := startTurnRig(t)
	r.run(t, "copy "+r.broken+" "+filepath.Join(r.workspace, "fresh"))
	waitBar(t, r.d, "phase=pending")
	waitFreshWidget(t, r.d, "fresh", "Couldn't build this widget yet", true)
	joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n")
	for _, word := range []string{"Build failed", "undefinedName", "main.go"} {
		if strings.Contains(joined, word) {
			t.Fatalf("raw diagnostic after immediate completion: %s", joined)
		}
	}
	pressServerWidget(t, r.d, "fresh", "Show details")
	waitFreshWidget(t, r.d, "fresh", "undefinedName", true)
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
 widget.OnMessage(func(m widget.Message) { message = m.Err })
}
//go:wasmexport render
func render(ptr, n uint32) uint64 {
 out, _ = view.Finish(view.Card("Fresh", view.Text(message)))
 return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

func TestTurnServerBuildFailureNeverLeaksThroughTheView(t *testing.T) {
	r := startTurnRig(t)
	staged := stageExtension(t, "fresh", turnServerErrorView)
	writeSource(t, filepath.Join(staged, "server", "main.go"), brokenWatched)
	r.run(t, "copy "+staged+" "+filepath.Join(r.workspace, "fresh")+" ; wait "+r.path("end"))
	waitFreshWidget(t, r.d, "fresh", "Building", false)
	touchFile(t, r.path("end"))
	waitBar(t, r.d, "phase=pending")
	waitFreshWidget(t, r.d, "fresh", "Couldn't build this widget yet", true)
	joined := strings.Join(treeStrings(t, r.d, "fresh"), "\n")
	for _, word := range []string{"Build failed", "undefinedName", "main.go"} {
		if strings.Contains(joined, word) {
			t.Fatalf("server diagnostic escaped through Message.Err: %s", joined)
		}
	}
	pressServerWidget(t, r.d, "fresh", "Show details")
	waitFreshWidget(t, r.d, "fresh", "undefinedName", true)
}

func TestTurnWaitsForLaunchBeforeEditingWidget(t *testing.T) {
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

func TestCoreDisconnectCancelsTheFinalTurnRebuild(t *testing.T) {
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
	t.Log("Issue 70: edited widgets show Building during a turn, including errors rendered from Message.Err")
	for _, cross := range []bool{false, true} {
		name := "self"
		if cross {
			name = "cross-extension"
		}
		t.Run(name, func(t *testing.T) {
			waitBuild, releaseBuild, _ := holdFirstWatchedServerBuild(t)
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
			d := startComposerIn(t, home)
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
