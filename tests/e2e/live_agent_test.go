package e2e_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
)

// liveAgentEnv opts in to the live agent run, which spends the signed-in Claude Code CLI's real model usage.
const liveAgentEnv = "DADDY_MENU_TEST_LIVE_AGENT"

// liveTurnGuard bounds one real agent turn, which builds and verifies a widget.
const liveTurnGuard = 15 * time.Minute

// livePumpGuard bounds each wire wait after the turn: the built widget, undo, and its removal.
const livePumpGuard = 2 * time.Minute

// This test drives the real core with the real, signed-in Claude Code CLI: a plain-English request for a widget backed by a
// server action, made in a workspace that holds no widget, must build and appear with the server's answer, and Undo must
// remove it again. The agent has no starter to copy: it reads the SDK where the instructions say it is.
// Run it with DADDY_MENU_TEST_LIVE_AGENT=1 and -timeout 25m on a machine where `claude` is signed in.
func TestARealAgentBuildsAServerBackedWidgetAndUndoRemovesIt(t *testing.T) {
	t.Parallel()
	if os.Getenv(liveAgentEnv) == "" {
		t.Skipf("set %s=1 to run the real Claude Code CLI", liveAgentEnv)
	}
	budget := hangGuard() + liveTurnGuard + 3*livePumpGuard
	if deadline, ok := t.Deadline(); ok {
		if left := time.Until(deadline); left < budget {
			t.Fatalf("the test deadline is %s away, sooner than the %s this run may wait; pass -timeout 25m", left, budget)
		}
	}
	const (
		widget = "greeting"
		answer = "hello from the live server action"
	)
	// The CLI finds its login through the real home directory, so the core runs as a source build with the real home and
	// keeps its state in the checkout's gitignored .daddy-menu, which the test removes when it ends.
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, ".daddy-menu")
	if _, err := os.Stat(state); err == nil {
		t.Skipf("%s already exists; remove it to run the live agent test", state)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	bin := filepath.Join(root, "build", "livecore")
	t.Cleanup(func() { os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/vicolby/daddy-menu/core/cmd/core").CombinedOutput(); err != nil {
		t.Fatalf("build core: %v\n%s", err, out)
	}
	home, _ := os.UserHomeDir()
	_, l, client, _ := startStartupCore(t, bin, home)

	var logMu sync.Mutex
	var coreLog []string
	go func() {
		for line := range l.lines {
			logMu.Lock()
			coreLog = append(coreLog, line)
			logMu.Unlock()
		}
	}()
	t.Cleanup(func() {
		if t.Failed() {
			logMu.Lock()
			defer logMu.Unlock()
			t.Log("core log:\n" + strings.Join(coreLog, "\n"))
		}
	})

	messages := make(chan any, 256)
	go func() {
		defer close(messages)
		for {
			msg, err := client.Receive()
			if err != nil {
				return
			}
			messages <- msg
		}
	}()
	type observed struct {
		listed  bool
		widgets []string
		trees   map[string][]byte
		removed map[string]bool
	}
	ui := observed{trees: map[string][]byte{}, removed: map[string]bool{}}
	// pump applies messages until stop says to end, and returns the message that stopped it.
	pump := func(guard time.Duration, stop func(any) bool) any {
		t.Helper()
		deadline := time.After(guard)
		// What an earlier pump already saw may satisfy the condition, so ask before waiting for another message.
		if stop(nil) {
			return nil
		}
		for {
			select {
			case msg, ok := <-messages:
				if !ok {
					t.Fatal("the core closed the wire")
				}
				switch m := msg.(type) {
				case wire.WidgetList:
					ui.listed = true
					ui.widgets = ui.widgets[:0]
					for _, w := range m.Widgets {
						ui.widgets = append(ui.widgets, w.ExtensionID)
					}
				case wire.WidgetTree:
					ui.trees[m.ExtensionID] = m.Tree
				case wire.WidgetRemoved:
					ui.removed[m.ExtensionID] = true
					delete(ui.trees, m.ExtensionID)
				case wire.TurnStatus:
					t.Logf("turn status %d: %s", m.State, m.Detail)
				}
				if stop(msg) {
					return msg
				}
			case <-deadline:
				t.Fatalf("timed out; widgets %v, %s tree %q", ui.widgets, widget, ui.trees[widget])
				return nil
			}
		}
	}

	pump(hangGuard(), func(any) bool { return ui.listed })
	if len(ui.widgets) != 0 {
		t.Fatalf("a fresh workspace launched with widgets %v, want none", ui.widgets)
	}
	if err := client.Send(wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}

	request := "Add a widget named " + widget + ". It is a card titled Hello with one line of text that shows the answer of a server action named greet. " +
		"The server action greet returns exactly the text \"" + answer + "\", and the widget asks for it whenever it is shown. " +
		"Until the answer arrives, the text says it is loading."
	if err := client.Send(wire.TurnSubmit{Text: request}); err != nil {
		t.Fatal(err)
	}
	msg := pump(liveTurnGuard, func(m any) bool { _, ok := m.(wire.TurnResult); return ok })
	result := msg.(wire.TurnResult)
	t.Logf("turn result: %+v", result)
	if result.Outcome != wire.OutcomeChanged || !result.CanUndo {
		t.Fatalf("the turn did not change the workspace and leave it undoable: %+v", result)
	}
	var created bool
	for _, c := range result.Changes {
		created = created || c.Surface == wire.SurfaceExtension && c.Name == widget && c.Kind == wire.ChangeCreated
	}
	if !created {
		t.Fatalf("the diff on disk does not report the new %s extension: %+v", widget, result.Changes)
	}

	// The widget builds, appears, and shows what its server action answered.
	pump(livePumpGuard, func(any) bool {
		return slices.Contains(ui.widgets, widget) && bytes.Contains(ui.trees[widget], []byte(answer))
	})
	workspace := statedir.Workspace(state)
	for _, module := range []string{"view", "server"} {
		if _, err := os.Stat(filepath.Join(workspace, widget, module, "main.go")); err != nil {
			t.Errorf("the agent did not write the %s module: %v", module, err)
		}
	}

	if err := client.Send(wire.Undo{}); err != nil {
		t.Fatal(err)
	}
	undone := pump(livePumpGuard, func(m any) bool { _, ok := m.(wire.ChangeActionResult); return ok }).(wire.ChangeActionResult)
	if !undone.Ok {
		t.Fatalf("undo failed: %+v", undone)
	}
	pump(livePumpGuard, func(any) bool { return ui.removed[widget] && !slices.Contains(ui.widgets, widget) })
	if _, err := os.Stat(filepath.Join(workspace, widget)); !os.IsNotExist(err) {
		t.Fatalf("undo left the extension on disk: %v", err)
	}
	if len(ui.widgets) != 0 {
		t.Fatalf("undo left widgets %v in a workspace that had none", ui.widgets)
	}
}
