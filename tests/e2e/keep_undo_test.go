package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
)

// These tests are the core loop of the product, end to end: the person asks in the composer, the fake agent writes a new
// extension, the watcher builds it, the widget appears in the popover, and the Keep/Undo bar reports what is on disk and
// takes it back or keeps it. They run the real shell, core, change session, watcher, builder and Wasm host, and read the
// bar, the composer, the retained trees and the disk, never the agent. The only thing scripted is the agent's words.

// clockView is the extension the fake agent writes: a card whose text no other widget has.
const clockView = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Clock", view.Text("clock says hello")))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

// notKeptNew is what a widget the open change session created says on its card until Keep or Undo.
const notKeptNew = "New - not kept yet"

// clockText is what the clock widget shows once the shell holds its tree.
const clockText = "clock says hello"

// stageExtension writes an extension of the given id where the fake agent can copy it from, and returns that directory.
// The agent's script is typed into the composer as one line, so a whole extension is one "copy" line.
func stageExtension(t *testing.T, id, view string) string {
	t.Helper()
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(shortTemp(t), id)
	writeSource(t, filepath.Join(dir, "go.mod"), strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module "+id, 1))
	writeSource(t, filepath.Join(dir, "view", "main.go"), view)
	return dir
}

// workspaceOf is the extension workspace of a dev app run with the given HOME.
func workspaceOf(home string) string {
	return statedir.Workspace(filepath.Join(home, ".daddy-menu"))
}

// barLine is the Keep/Undo bar's one line.
func barLine(d *driver) string {
	d.t.Helper()
	return d.query("changebar")[0]
}

// waitBar polls until the bar's line contains every part of want.
func waitBar(t *testing.T, d *driver, want ...string) string {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	line := ""
	for time.Now().Before(deadline) {
		line = barLine(d)
		ok := true
		for _, part := range want {
			ok = ok && strings.Contains(line, part)
		}
		if ok {
			return line
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the bar shows %q, want it to contain %q", line, want)
	return ""
}

// waitNoWidget polls until the shell no longer retains a tree for id.
func waitNoWidget(t *testing.T, d *driver, id string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if !hasWidget(d, id) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the shell still holds a tree for %s", id)
}

// ask types a request into the composer and submits it.
func ask(t *testing.T, d *driver, script string) {
	t.Helper()
	if reply := d.do("type " + script); reply != "ok" {
		t.Fatalf("type: %q", reply)
	}
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
}

// fullFrame asks for a repaint of everything and returns the frame that drew it. The draw list only holds what the last frame
// damaged, so a check of what the popover shows has to repaint first. A full repaint damages from the popover's top edge.
func fullFrame(t *testing.T, d *driver) string {
	t.Helper()
	if reply := d.do("redraw"); reply != "ok" {
		t.Fatalf("redraw: %q", reply)
	}
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if frame := drawn(d); strings.HasPrefix(frame, "damage 0 0 ") {
			return frame
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no full frame after a redraw:\n%s", drawn(d))
	return ""
}

// requireDrawn fails unless a full frame draws every text.
func requireDrawn(t *testing.T, d *driver, texts ...string) {
	t.Helper()
	frame := fullFrame(t, d)
	for _, text := range texts {
		if !strings.Contains(frame, `"`+text+`"`) {
			t.Fatalf("%q is not drawn:\n%s", text, frame)
		}
	}
}

// requireNotDrawn fails if a full frame draws any text.
func requireNotDrawn(t *testing.T, d *driver, texts ...string) {
	t.Helper()
	frame := fullFrame(t, d)
	for _, text := range texts {
		if strings.Contains(frame, `"`+text+`"`) {
			t.Fatalf("%q is still drawn:\n%s", text, frame)
		}
	}
}

func requireExists(t *testing.T, path string, want bool) {
	t.Helper()
	if _, err := os.Stat(path); (err == nil) != want {
		t.Fatalf("%s exists=%t, want %t (%v)", path, err == nil, want, err)
	}
}

// askForTheClock runs a turn in which the fake agent writes the clock extension, and waits until the widget is in the popover
// and the bar names it. It returns the bar's line.
func askForTheClock(t *testing.T, d *driver, script string) string {
	t.Helper()
	staged := stageExtension(t, "clock", clockView)
	ask(t, d, "copy "+staged+" clock"+script)
	waitWidget(t, d, "clock", "clock ", clockText)
	return waitBar(t, d, "phase=pending", "Created Clock (clock)")
}

func TestAskingForAWidgetShowsItAndTheBarReportsItCreatedAndUndoRemovesBoth(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	clock := filepath.Join(workspaceOf(home), "clock")
	requireExists(t, clock, false)

	line := askForTheClock(t, d, "")

	// The bar names what is on disk, offers both buttons, and is drawn with them. The widget is in the popover.
	if !strings.Contains(line, "tone=changed keep=enabled undo=enabled") || !strings.HasSuffix(line, `rows="Changed on disk | Created Clock (clock) | Keep or Undo to ask again or quit."`) {
		t.Fatalf("the turn created the clock but the bar says %q", line)
	}
	requireExists(t, filepath.Join(clock, "view", "main.go"), true)
	// The widget is named by its title with the directory name beside it, says it is not kept yet, and the bar says
	// nothing is saved until Keep.
	requireDrawn(t, d, "Changed on disk", "Created Clock", "clock", "Keep or Undo to ask again or quit.", "Keep", "Undo", clockText, notKeptNew)
	// The composer leaves the outcome to the bar: no second status and no row for it.
	waitComposer(t, d, `state=idle tone=none status=""`)

	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatalf("press undo: %q", reply)
	}
	line = waitBar(t, d, "phase=closed")
	if !strings.Contains(line, "keep=hidden undo=hidden") || !strings.HasSuffix(line, `rows="Removed Clock (clock)"`) {
		t.Fatalf("undo went through but the bar says %q", line)
	}

	// The files are gone, and so is the widget, which the watcher removed and the shell dropped.
	requireExists(t, clock, false)
	waitNoWidget(t, d, "clock")
	requireDrawn(t, d, "Removed Clock")
	requireNotDrawn(t, d, clockText, "Created Clock", "Keep", notKeptNew, "Keep or Undo to ask again or quit.")
	// Nothing stale is left in the composer.
	waitComposer(t, d, `tone=none status=""`)
	// Undo leaves no user widgets, so onboarding returns.
	waitForStarter(t, d)
	requireDrawn(t, d, "Ask for a widget")
}

func TestKeepLeavesTheFilesAndTheWidgetAndTheBarSaysSo(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	clock := filepath.Join(workspaceOf(home), "clock")

	askForTheClock(t, d, "")
	if reply := d.do("press keep"); reply != "ok sent" {
		t.Fatalf("press keep: %q", reply)
	}
	line := waitBar(t, d, "phase=closed")
	if !strings.Contains(line, "keep=hidden undo=hidden") || !strings.HasSuffix(line, `rows="Kept new Clock (clock)"`) {
		t.Fatalf("keep went through but the bar says %q", line)
	}
	requireExists(t, filepath.Join(clock, "view", "main.go"), true)
	// The widget stays and is no longer marked: it is the user's now.
	requireDrawn(t, d, "Kept new Clock", clockText)
	requireNotDrawn(t, d, notKeptNew, "Keep or Undo to ask again or quit.")
	waitComposer(t, d, `state=idle tone=none status=""`)
	// Nothing is left to undo, and the bar offers no button for it.
	if reply := d.do("press undo"); !strings.HasPrefix(reply, "error: ") {
		t.Fatalf("press undo after keep: %q", reply)
	}
	// The next turn is accepted, so the decision was complete, and its bar starts clean.
	ask(t, d, "text just looking")
	waitComposer(t, d, `tone=nothing`)
	if line := barLine(d); !strings.HasPrefix(line, "phase=none tone=none keep=hidden undo=hidden height=0 ") {
		t.Fatalf("a new turn started but the bar says %q", line)
	}
}

func TestATurnThatChangedNothingLeavesNoBarAndTheComposerSaysSo(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	ask(t, d, "text Looked around and found nothing to do")
	waitComposer(t, d, `tone=nothing status="Changed nothing"`)
	line := barLine(d)
	if !strings.HasPrefix(line, "phase=none tone=none keep=hidden undo=hidden height=0 ") || !strings.HasSuffix(line, `rows=""`) {
		t.Fatalf("the turn changed nothing but the bar says %q", line)
	}
	requireDrawn(t, d, "Changed nothing")
	requireNotDrawn(t, d, "Keep", "Undo")
	for _, button := range []string{"keep", "undo"} {
		if reply := d.do("press " + button); !strings.HasPrefix(reply, "error: ") {
			t.Fatalf("press %s with nothing to decide: %q", button, reply)
		}
	}
}

func TestAFailedTurnShowsTheFailureAndItsPartialChangeAndUndoTakesItBack(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	clock := filepath.Join(workspaceOf(home), "clock")

	// askForTheClock returns the first pending bar, which can predate the failure and still say tone=changed. The failure
	// lands later, so the assertion waits for the bar to say it instead of reading whatever line came first.
	askForTheClock(t, d, " ; fail the model fell over")
	waitComposer(t, d, `tone=failed status="Failed: the model fell over"`)
	line := waitBar(t, d, "phase=pending", "tone=failed", "Partial changes on disk")
	// The bar shows the partial change beside the failure, with both buttons: the failure takes nothing away.
	if !strings.Contains(line, "tone=failed keep=enabled undo=enabled") || !strings.HasSuffix(line, `rows="Partial changes on disk | Created Clock (clock) | Keep or Undo to ask again or quit."`) {
		t.Fatalf("the turn failed after writing the clock but the bar says %q", line)
	}
	requireDrawn(t, d, "Partial changes on disk", "Created Clock", "Keep", "Undo", clockText)

	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatalf("press undo: %q", reply)
	}
	waitBar(t, d, "phase=closed", `rows="Removed Clock (clock)"`)
	requireExists(t, clock, false)
	waitNoWidget(t, d, "clock")
	waitComposer(t, d, `tone=none status=""`)
}

// trackedWorkspace starts a dev app whose turns run in the tracked-source change session, in a workspace that is a clean git
// work tree with one commit. It returns the app, the workspace, and the commit.
func trackedWorkspace(t *testing.T) (d *driver, workspace, base string) {
	t.Helper()
	home := shortTemp(t)
	workspace = workspaceOf(home)
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	git(t, workspace, "init", "-q")
	git(t, workspace, "add", "-A")
	git(t, workspace, "commit", "-q", "-m", "workspace")
	base = strings.TrimSpace(git(t, workspace, "rev-parse", "HEAD"))

	_, l, d := startDriverIn(t, home, fakeAgentEnv+"="+fakeAgent(t), "DM_DEV_CHANGE_SESSION=git")
	// The shell writes "connected" and the core writes the session line from different processes, so either can be
	// read first. waitFor only sees lines that arrive after it starts, so a line already read while waiting for the
	// other would be missed.
	l.waitForAll(
		`core: dev change session: running turns in the tracked-source \(git\) change session`,
		`shell: connected to core pid=\d+, negotiated protocol 1\.0`,
		`^core: popover visible=false$`,
	)
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover: %q", reply)
	}
	return d, workspace, base
}

// git runs git in dir with a fixed identity and returns its output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestTheTrackedSourcePathRefusesUndoOnceHeadMovedAndAllowsItAgainWhenHeadIsBack(t *testing.T) {
	t.Parallel()
	d, workspace, base := trackedWorkspace(t)
	clock := filepath.Join(workspace, "clock")

	askForTheClock(t, d, "")
	requireExists(t, filepath.Join(clock, "view", "main.go"), true)

	// Someone commits in the repository while the turn waits to be decided. Undo would reset past their commit.
	git(t, workspace, "commit", "-q", "--allow-empty", "-m", "someone else's commit")
	moved := strings.TrimSpace(git(t, workspace, "rev-parse", "HEAD"))
	if moved == base {
		t.Fatal("the test commit did not move HEAD")
	}
	for _, button := range []struct{ press, label string }{{"undo", "Undo"}, {"keep", "Keep"}} {
		if reply := d.do("press " + button.press); reply != "ok sent" {
			t.Fatalf("press %s: %q", button.press, reply)
		}
		line := waitBar(t, d, "phase=pending", "keep=enabled undo=enabled", "failed:", "HEAD moved")
		// The refusal is shown beside the changes, which are still on disk and still undoable.
		if !strings.Contains(line, button.label+" failed: ") || !strings.Contains(line, "Created Clock (clock)") {
			t.Fatalf("%s was refused but the bar says %q", button.press, line)
		}
		requireExists(t, filepath.Join(clock, "view", "main.go"), true)
		if head := strings.TrimSpace(git(t, workspace, "rev-parse", "HEAD")); head != moved {
			t.Fatalf("a refused %s moved HEAD to %s, want %s", button.press, head, moved)
		}
	}
	requireDrawn(t, d, "Undo", "Created Clock", clockText, notKeptNew)

	// With HEAD back where the turn began, the same Undo goes through.
	git(t, workspace, "reset", "-q", "--soft", base)
	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatalf("press undo: %q", reply)
	}
	waitBar(t, d, "phase=closed", `rows="Removed Clock (clock)"`)
	requireExists(t, clock, false)
	waitNoWidget(t, d, "clock")
}

func TestTheTrackedSourcePathRefusesATurnOnADirtyTreeAndRunsNoAgent(t *testing.T) {
	t.Parallel()
	d, workspace, _ := trackedWorkspace(t)
	scratch := shortTemp(t)
	ran := filepath.Join(scratch, "ran")
	if err := os.WriteFile(filepath.Join(workspace, "uncommitted.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	ask(t, d, "signal "+ran)
	line := waitComposer(t, d, `tone=not-started`)
	if !strings.Contains(line, "Not started: ") || !strings.Contains(line, "uncommitted.txt") {
		t.Fatalf("the tree was dirty but the composer says %q", line)
	}
	if line := barLine(d); !strings.HasPrefix(line, "phase=none ") {
		t.Fatalf("no turn began but the bar says %q", line)
	}
	requireExists(t, ran, false)
	requireExists(t, filepath.Join(workspace, "uncommitted.txt"), true)

	// With the tree clean again, the same request goes through.
	if err := os.Remove(filepath.Join(workspace, "uncommitted.txt")); err != nil {
		t.Fatal(err)
	}
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	waitFile(t, ran)
	waitComposer(t, d, `tone=nothing`)
}

// TestReleaseCoreHasNoTrackedSourceSwitch checks that a core built without the devtrigger tag ignores
// DM_DEV_CHANGE_SESSION and stays on the snapshot change session.
// A tracked-source session logs "dev change session" and gitsession.Begin refuses a dirty git work tree before the
// agent starts. This core must accept the turn and must not log that switch.
func TestReleaseCoreHasNoTrackedSourceSwitch(t *testing.T) {
	t.Parallel()
	bin := buildCore(t, "")
	home := shortTemp(t)
	cmd, l, client, _ := startStartupCore(t, bin, home, "DM_DEV_CHANGE_SESSION=git", "PATH="+shortTemp(t))
	for {
		if _, ok := startupReceive(t, client).(wire.WidgetList); ok {
			break
		}
	}
	workspace := workspaceOf(home)
	git(t, workspace, "init", "-q")
	git(t, workspace, "add", "-A")
	git(t, workspace, "commit", "-q", "-m", "workspace")
	if err := os.WriteFile(filepath.Join(workspace, "uncommitted.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if status := git(t, workspace, "status", "--porcelain"); !strings.Contains(status, "uncommitted.txt") {
		t.Fatalf("the work tree is not dirty: %q", status)
	}

	if err := client.Send(wire.TurnSubmit{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	var status wire.TurnStatus
	for {
		msg, ok := startupReceive(t, client).(wire.TurnStatus)
		if !ok {
			continue
		}
		status = msg
		break
	}
	if status.State == wire.TurnRefused {
		t.Fatalf("the release core refused the turn on a dirty git work tree the way a tracked-source session does: %s", status.Detail)
	}
	if status.State != wire.TurnAccepted {
		t.Fatalf("the release core's turn status is %+v, want accepted", status)
	}

	client.Close()
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	for _, line := range l.seen {
		if strings.Contains(line, "dev change session") {
			t.Fatalf("the release core switched to the tracked-source session: %s", line)
		}
	}
}

func TestAnEditWithTheSameTreeIsMarkedWhileTheAgentKeepsWorking(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	askForTheClock(t, d, "")
	if reply := d.do("press keep"); reply != "ok sent" {
		t.Fatal(reply)
	}
	waitBar(t, d, "phase=closed")
	requireNotDrawn(t, d, notKeptNew, "Edited - not kept yet")
	staged := stageExtension(t, "clock", clockView+"\n")
	scratch := shortTemp(t)
	ready, release := filepath.Join(scratch, "ready"), filepath.Join(scratch, "release")
	ask(t, d, "copy "+staged+" clock ; text Writing files ; signal "+ready+" ; wait "+release)
	waitFile(t, ready)
	waitComposer(t, d, `state=running tone=running status="Writing files"`)
	waitDrawn(t, d, "Edited - not kept yet")
	requireDrawn(t, d, "Edited - not kept yet", clockText)
	requireNotDrawn(t, d, notKeptNew)
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitBar(t, d, "phase=pending", "Updated Clock (clock)")
	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatal(reply)
	}
	waitBar(t, d, "phase=closed", "Reverted Clock (clock)")
	requireNotDrawn(t, d, "Edited - not kept yet")
	requireDrawn(t, d, clockText)
}

func TestKnownWidgetMarksSurviveHeadMovingBeforeTheTurnEnds(t *testing.T) {
	t.Parallel()
	d, workspace, base := trackedWorkspace(t)
	staged := stageExtension(t, "clock", clockView)
	scratch := shortTemp(t)
	ready, release := filepath.Join(scratch, "ready"), filepath.Join(scratch, "release")
	ask(t, d, "copy "+staged+" clock ; text Writing files ; signal "+ready+" ; wait "+release)
	waitFile(t, ready)
	waitWidget(t, d, "clock", "clock ", clockText)
	waitDrawn(t, d, notKeptNew)
	git(t, workspace, "commit", "-q", "--allow-empty", "-m", "another commit")
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitComposer(t, d, "state=idle tone=failed")
	waitBar(t, d, "phase=pending", "The changes could not be read")
	requireDrawn(t, d, notKeptNew, clockText)
	git(t, workspace, "reset", "-q", "--soft", base)
	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatal(reply)
	}
	waitBar(t, d, "phase=closed", "Undid the changes")
	waitNoWidget(t, d, "clock")
	requireNotDrawn(t, d, notKeptNew)
}

func TestTitlelessEditsUseTheSlugInTheChangeBar(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	askForTheClock(t, d, "")
	for _, view := range []string{strings.Replace(clockView, `view.Card("Clock",`, `view.Card("",`, 1), strings.Replace(clockView, `view.Card("Clock",`, `view.Column(`, 1)} {
		if reply := d.do("press keep"); reply != "ok sent" {
			t.Fatal(reply)
		}
		waitBar(t, d, "phase=closed")
		staged := stageExtension(t, "clock", view)
		ask(t, d, "copy "+staged+" clock")
		line := waitBar(t, d, "phase=pending", "Updated clock")
		if strings.Contains(line, "Updated Clock") || strings.Contains(line, "(clock)") {
			t.Fatalf("stale title: %s", line)
		}
		requireDrawn(t, d, "Updated clock")
	}
}
