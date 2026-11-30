package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// fakeAgentEnv is the variable that names the scripted fake agent in a core built with the devtrigger tag.
const fakeAgentEnv = "DM_FAKE_AGENT"

var (
	fakeAgentOnce sync.Once
	fakeAgentPath string
	fakeAgentErr  error
)

// fakeAgent builds the scripted fake agent the turn runner's tests use, once for the run.
func fakeAgent(t *testing.T) string {
	t.Helper()
	fakeAgentOnce.Do(func() {
		binaries(t)
		fakeAgentPath = filepath.Join(buildDir, "fakeagent")
		build := exec.Command("go", "build", "-o", fakeAgentPath, "./../turn/testdata/fakeagent")
		if out, err := build.CombinedOutput(); err != nil {
			fakeAgentErr = &buildError{err: err, out: out}
		}
	})
	if fakeAgentErr != nil {
		t.Fatal(fakeAgentErr)
	}
	return fakeAgentPath
}

type buildError struct {
	err error
	out []byte
}

func (e *buildError) Error() string {
	return "build fakeagent: " + e.err.Error() + "\n" + string(e.out)
}

// composerLine is the composer query's one line.
func composerLine(d *driver) string {
	d.t.Helper()
	return d.query("composer")[0]
}

// waitComposer polls until the composer's line contains want.
func waitComposer(t *testing.T, d *driver, want string) string {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	line := ""
	for time.Now().Before(deadline) {
		if line = composerLine(d); strings.Contains(line, want) {
			return line
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the composer shows %q, want it to contain %q", line, want)
	return ""
}

// waitFile blocks until the fake agent has created path.
func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the fake agent never created %s", path)
}

// startComposer opens the popover of a shell whose core runs turns with the fake agent.
func startComposer(t *testing.T) *driver {
	t.Helper()
	return startComposerIn(t, shortTemp(t))
}

// startComposerIn is startComposer with the given HOME.
func startComposerIn(t *testing.T, home string) *driver {
	t.Helper()
	_, l, d := startDriverIn(t, home, fakeAgentEnv+"="+fakeAgent(t))
	l.waitFor(`shell: connected to core pid=\d+, negotiated protocol 1\.1`)
	l.waitFor(`^core: popover visible=false$`)
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover: %q", reply)
	}
	return d
}

func TestTheComposerSubmitsATurnAndShowsItRunAndChangeTheWorkspace(t *testing.T) {
	d := startComposer(t)
	scratch := shortTemp(t)
	started, release := filepath.Join(scratch, "started"), filepath.Join(scratch, "release")

	if reply := d.do("type signal " + started + " ; text Planning the change ; wait " + release + " ; write NOTES.md hello"); reply != "ok" {
		t.Fatalf("type: %q", reply)
	}
	waitComposer(t, d, `state=idle tone=none`)
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}

	// The agent is inside its turn: the core accepted it, so the composer is running and says what the agent reported.
	waitFile(t, started)
	line := waitComposer(t, d, `status="Planning the change"`)
	if !strings.Contains(line, "state=running tone=running") {
		t.Fatalf("a turn is running but the composer says %q", line)
	}
	if !strings.Contains(drawn(d), `"Planning the change"`) {
		t.Fatalf("the status text is not drawn:\n%s", drawn(d))
	}

	// Submits are disabled while the turn runs: nothing is sent, and the request cannot be edited.
	for _, command := range []string{"submit", "type another", "key delete-backward"} {
		if reply := d.do(command); reply != "ok ignored" {
			t.Fatalf("%s while a turn runs: %q", command, reply)
		}
	}
	if line := composerLine(d); !strings.Contains(line, "state=running") || strings.Contains(line, "another") {
		t.Fatalf("the composer changed under a running turn: %q", line)
	}

	// The turn ends: the outcome is what the change session found on disk, and the request is done.
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	line = waitComposer(t, d, `state=idle`)
	if !strings.Contains(line, `tone=changed status="Changed NOTES.md" text=""`) {
		t.Fatalf("the turn changed NOTES.md but the composer says %q", line)
	}
	if !strings.Contains(drawn(d), `"Changed NOTES.md"`) {
		t.Fatalf("the outcome is not drawn:\n%s", drawn(d))
	}
}

func TestTheComposerSaysSoWhenATurnChangedNothing(t *testing.T) {
	d := startComposer(t)
	d.do("type text Looked around and found nothing to do")
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	line := waitComposer(t, d, `tone=nothing`)
	if !strings.Contains(line, `state=idle tone=nothing status="Changed nothing" text="text Looked around and found nothing to do"`) {
		t.Fatalf("the turn changed nothing but the composer says %q", line)
	}
	if !strings.Contains(drawn(d), `"Changed nothing"`) {
		t.Fatalf("the outcome is not drawn:\n%s", drawn(d))
	}
	// The request stays, so it can be sent again.
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("a second submit after an outcome: %q", reply)
	}
	waitComposer(t, d, `tone=nothing`)
}

func TestTheComposerShowsASanitizedReasonWhenATurnFails(t *testing.T) {
	home := shortTemp(t)
	d := startComposerIn(t, home)
	// The agent's error names a file under the person's home directory, which the core must not pass on.
	d.do("type fail cannot read " + home + "/secrets/token")
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	line := waitComposer(t, d, `tone=failed`)
	if !strings.Contains(line, `status="Failed: the agent failed: cannot read ~/secrets/token"`) {
		t.Fatalf("the turn failed but the composer says %q", line)
	}
	// The request is the person's own text and stays in the field, so only the status label is checked. Its drawn text may
	// be cut to the width, so it is the label's start that must be the sanitized reason.
	label := ""
	for _, op := range strings.Split(drawn(d), "\n") {
		if strings.Contains(op, " Label ") {
			label = op
		}
	}
	if !strings.Contains(label, `"Failed: the agent failed: cannot read ~/`) || strings.Contains(label, home) {
		t.Fatalf("the failure is not drawn as the sanitized reason, the status label is %q", label)
	}
}

func TestTheComposerReportsASubmitTheCoreWillNotStart(t *testing.T) {
	d := startComposer(t)
	d.do("type write NOTES.md hello")
	d.do("submit")
	waitComposer(t, d, `tone=changed`)
	// The change is neither kept nor undone yet, so the core starts no other turn.
	d.do("type write MORE.md hello")
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	line := waitComposer(t, d, `tone=not-started`)
	if !strings.Contains(line, `status="Not started: keep or undo the last turn's changes first" text="write MORE.md hello"`) {
		t.Fatalf("the core refused a turn but the composer says %q", line)
	}
}

func TestTheComposerEditsLikeATextFieldAndTakesAnInputMethodsText(t *testing.T) {
	d := startComposer(t)
	for _, step := range []struct{ command, want string }{
		{"type add a clock", `text="add a clock" caret=11 selection=11,11`},
		{"key move-word-left", `caret=6`},
		{"key select-word-right", `selection=6,11`},
		{"key delete-backward", `text="add a " caret=6`},
		{"type 🇯🇵", `text="add a 🇯🇵"`},
		{"key delete-backward", `text="add a " caret=6`},
		{"key select-all", `selection=0,6`},
		{"compose とけい", `text="とけい" caret=9 selection=9,9 marked=0,9 can_submit=false`},
		{"commit-compose", `text="とけい" caret=9 selection=9,9 marked=none can_submit=true`},
	} {
		if reply := d.do(step.command); reply != "ok" {
			t.Fatalf("%s: %q", step.command, reply)
		}
		if line := composerLine(d); !strings.Contains(line, step.want) {
			t.Fatalf("after %q the composer says %q, want it to contain %q", step.command, line, step.want)
		}
	}
}

// TestReleaseCoreIgnoresTheFakeAgent checks that a core built without the devtrigger tag runs turns with the real agent
// whatever DM_FAKE_AGENT says, so the scripted agent cannot be reached outside a development build.
func TestReleaseCoreIgnoresTheFakeAgent(t *testing.T) {
	bin := buildCore(t, "")
	home := shortTemp(t)
	marker := filepath.Join(shortTemp(t), "ran")
	// An empty PATH leaves the real agent nothing to start, so the turn ends failed without a model.
	_, _, client, _ := startStartupCore(t, bin, home, fakeAgentEnv+"="+fakeAgent(t), "PATH="+shortTemp(t))
	for {
		if _, ok := startupReceive(t, client).(wire.WidgetList); ok {
			break
		}
	}
	submitAndAwaitResult(t, client, "signal "+marker)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the release core ran the scripted fake agent")
	}
}

// submitAndAwaitResult sends a turn and returns its result.
func submitAndAwaitResult(t *testing.T, client *wireclient.Client, text string) wire.TurnResult {
	t.Helper()
	if err := client.Send(wire.TurnSubmit{Text: text}); err != nil {
		t.Fatal(err)
	}
	for {
		if result, ok := startupReceive(t, client).(wire.TurnResult); ok {
			if result.Outcome != wire.OutcomeFailed {
				t.Fatalf("the release core's turn ended %+v, want failed", result)
			}
			return result
		}
	}
}
