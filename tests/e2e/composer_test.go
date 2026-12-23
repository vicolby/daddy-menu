package e2e_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	deadline := time.Now().Add(hangGuard())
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
	deadline := time.Now().Add(hangGuard())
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

// startComposerIn is startComposer with the given HOME, and env added to the app's environment.
func startComposerIn(t *testing.T, home string, env ...string) *driver {
	t.Helper()
	_, l, d := startDriverIn(t, home, append([]string{fakeAgentEnv + "=" + fakeAgent(t)}, env...)...)
	l.waitFor(`shell: connected to core pid=\d+, negotiated protocol 1\.0`)
	l.waitFor(`^core: popover visible=false$`)
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover: %q", reply)
	}
	return d
}

func TestTheComposerSubmitsATurnAndShowsItRunAndChangeTheWorkspace(t *testing.T) {
	t.Parallel()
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
	// The bar says what changed, so the composer does not say it again: its status is empty and takes no row.
	if !strings.Contains(line, `tone=none status="" text=""`) {
		t.Fatalf("the turn changed NOTES.md but the composer says %q", line)
	}
	waitBar(t, d, "phase=pending", "NOTES.md")
	requireDrawn(t, d, "Created NOTES.md")
	requireNotDrawn(t, d, "Changed NOTES.md")
}

func TestTheComposerSaysSoWhenATurnChangedNothing(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	// The agent's error names a file under the person's home directory, which the core must not pass on.
	d.do("type fail cannot read " + home + "/secrets/token")
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	line := waitComposer(t, d, `tone=failed`)
	if !strings.Contains(line, `status="Failed: cannot read ~/secrets/token"`) {
		t.Fatalf("the turn failed but the composer says %q", line)
	}
	// The request is the person's own text and stays in the field, so only the status label is checked. A finished turn's
	// status wraps onto as many rows as it needs, so the rows are read together as the sanitized reason.
	var rows []string
	for _, op := range strings.Split(drawn(d), "\n") {
		if start := strings.IndexByte(op, '"'); start >= 0 && strings.Contains(op, " Label ") {
			if quoted, err := strconv.QuotedPrefix(op[start:]); err == nil {
				row, _ := strconv.Unquote(quoted)
				rows = append(rows, row)
			}
		}
	}
	label := strings.Join(rows, " ")
	if label != "Failed: cannot read ~/secrets/token" || strings.Contains(label, home) {
		t.Fatalf("the failure is not drawn as the sanitized reason, the status label is %q", label)
	}
}

func TestTheComposerReportsASubmitTheCoreWillNotStart(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	d.do("type write NOTES.md hello")
	d.do("submit")
	waitBar(t, d, "phase=pending")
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
	t.Parallel()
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
	t.Parallel()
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

// The driver measures at seven points per character and thirteen per line.
func composerFieldHeight(t *testing.T, d *driver) float64 {
	t.Helper()
	d.do("redraw")
	for _, op := range d.query("draw-list") {
		var x, y, w, h float64
		var fill string
		if n, _ := fmt.Sscanf(op, "quad %f %f %f %f %s", &x, &y, &w, &h, &fill); n == 5 && fill == "Card" {
			return h
		}
	}
	t.Fatal("composer field was not drawn")
	return 0
}

func TestTheComposerWrapsAndGrowsThenScrollsAtSixLines(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	initial := composerFieldHeight(t, d)
	d.do("type " + strings.Repeat("a", 70))
	if got := composerFieldHeight(t, d); got != initial+13 {
		t.Fatalf("wrapped field height %v, want %v", got, initial+13)
	}
	d.do("type " + strings.Repeat("b", 1000))
	if got := composerFieldHeight(t, d); got != initial+5*13 {
		t.Fatalf("capped field height %v, want %v", got, initial+5*13)
	}
	// The end of the request and caret are visible. Moving to the start scrolls back.
	if !strings.Contains(drawn(d), strings.Repeat("b", 10)) {
		t.Fatal("end of request is missing")
	}
	d.do("key move-home")
	if !strings.Contains(drawn(d), strings.Repeat("a", 10)) {
		t.Fatal("start of request is missing after Home")
	}
}

func TestTheComposerPreservesPastedLinesAndLineBreakThenSubmitsUnchanged(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	path := filepath.Join(shortTemp(t), "prompt")
	text := "  prompt " + path + "\r\ntext first\u2028soft line\u2029paragraph\rmore text\n\ntext second  "
	if reply := d.do("paste " + strconv.Quote(text)); reply != "ok" {
		t.Fatalf("paste: %s", reply)
	}
	if line := composerLine(d); !strings.Contains(line, "text="+strconv.Quote(text)) {
		t.Fatalf("paste changed text: %s", line)
	}
	if reply := d.do("selector insertLineBreak:"); reply != "ok" {
		t.Fatalf("line break: %s", reply)
	}
	text += "\n"
	if line := composerLine(d); !strings.Contains(line, "state=idle") || !strings.Contains(line, "text="+strconv.Quote(text)) {
		t.Fatalf("line-break command did not insert a newline: %s", line)
	}
	if reply := d.do("selector insertNewline:"); reply != "ok" {
		t.Fatalf("Enter: %s", reply)
	}
	waitComposer(t, d, "tone=nothing")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != text {
		t.Fatalf("agent received %q, want %q", raw, text)
	}
}

func TestStopCancelsTheAgentAndLeavesPartialWidgetChangesUndoable(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	d := startComposerIn(t, home)
	scratch := shortTemp(t)
	pidFile, release := filepath.Join(scratch, "pid"), filepath.Join(scratch, "release")
	staged := stageExtension(t, "clock", clockView)
	script := "copy " + staged + " clock ; text Writing files ; pid " + pidFile + " ; wait " + release + " ; write LATE.md should-not-exist"
	ask(t, d, script)
	waitFile(t, pidFile)
	// This fixture is first compiled after the agent copies it. Allow a cold
	// TinyGo build to finish before applying the normal rendered-text guard.
	buildDeadline := time.Now().Add(3 * time.Minute)
	for !hasWidget(d, "clock") && time.Now().Before(buildDeadline) {
		time.Sleep(20 * time.Millisecond)
	}
	waitWidget(t, d, "clock", "clock ", clockText)
	waitComposer(t, d, `state=running tone=running status="Writing files"`)
	requireDrawn(t, d, notKeptNew)
	frame := fullFrame(t, d)
	if strings.Contains(frame, `"Locked"`) || !strings.Contains(frame, `"Stop"`) {
		t.Fatalf("busy composer should show Stop alone:\n%s", frame)
	}
	for _, op := range strings.Split(frame, "\n") {
		if strings.Contains(op, " Body ") && !strings.HasSuffix(op, "fill=Text") {
			t.Fatalf("running request is dimmed: %s", op)
		}
	}
	if reply := d.do("press stop"); reply != "ok sent" {
		t.Fatalf("Stop: %s", reply)
	}
	line := waitComposer(t, d, "tone=stopped")
	if !strings.Contains(line, "state=idle") || !strings.Contains(line, "Stopped") {
		t.Fatalf("stopped turn: %s", line)
	}
	waitBar(t, d, "phase=pending", "keep=enabled", "undo=enabled", "clock")
	pidBytes, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(pidBytes))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("agent %d is still alive: %v", pid, err)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workspaceOf(home), "LATE.md")); !os.IsNotExist(err) {
		t.Fatalf("agent continued after Stop: %v", err)
	}
	if reply := d.do("press undo"); reply != "ok sent" {
		t.Fatalf("Undo: %s", reply)
	}
	waitBar(t, d, "phase=closed")
	waitNoWidget(t, d, "clock")
	if _, err := os.Stat(filepath.Join(workspaceOf(home), "clock")); !os.IsNotExist(err) {
		t.Fatalf("Undo left partial files: %v", err)
	}
	waitComposer(t, d, `tone=none status=""`)
}

func TestTheCappedComposerCanScrollWithoutMovingTheCaret(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	text := "first line\n" + strings.Repeat("middle line\n", 12) + "last line"
	d.do("paste " + strconv.Quote(text))
	if frame := fullFrame(t, d); !strings.Contains(frame, `"last line"`) || strings.Contains(frame, `"first line"`) {
		t.Fatalf("caret was not revealed at the end:\n%s", frame)
	}
	if reply := d.do("scroll-composer -10000"); reply != "ok" {
		t.Fatalf("scroll: %s", reply)
	}
	if frame := fullFrame(t, d); !strings.Contains(frame, `"first line"`) || strings.Contains(frame, `"last line"`) {
		t.Fatalf("cannot scroll back to read start:\n%s", frame)
	}
	if line := composerLine(d); !strings.Contains(line, fmt.Sprintf("caret=%d", len(text))) {
		t.Fatalf("scroll moved caret: %s", line)
	}
	d.do("key delete-backward")
	if frame := fullFrame(t, d); !strings.Contains(frame, `"last lin"`) {
		t.Fatalf("editing did not reveal caret again:\n%s", frame)
	}
}

func TestComposerArrowKeysNavigateAndSelectVisualLines(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	d.do("paste " + strconv.Quote("first\nsecond\nthird"))
	d.do("selector moveUp:")
	if line := composerLine(d); !strings.Contains(line, "caret=11 selection=11,11") {
		t.Fatalf("Up skipped the preceding line: %s", line)
	}
	d.do("selector moveDown:")
	if line := composerLine(d); !strings.Contains(line, "caret=18 selection=18,18") {
		t.Fatalf("Down skipped the following line: %s", line)
	}
	d.do("selector moveUpAndModifySelection:")
	if line := composerLine(d); !strings.Contains(line, "selection=11,18") {
		t.Fatalf("Shift+Up did not select the preceding line: %s", line)
	}
}

func TestComposerWrappingKeepsGraphemesWhole(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	first := strings.Repeat("a", 44) + " \u0301"
	d.do("paste " + strconv.Quote(first+"z"))
	frame := fullFrame(t, d)
	var body []string
	for _, op := range strings.Split(frame, "\n") {
		if !strings.Contains(op, " Body ") {
			continue
		}
		_, quoted, ok := strings.Cut(op, "ellipsis=false ")
		if !ok {
			continue
		}
		quoted, _, _ = strings.Cut(quoted, " fill=")
		text, err := strconv.Unquote(quoted)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, text)
	}
	if len(body) < 2 || body[0] != first || body[1] != "z" {
		t.Fatalf("wrapping split a grapheme:\n%s", frame)
	}
}

func TestNativeComposerReturnKeys(t *testing.T) {
	t.Parallel()
	lockLiveDesktop(t)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard())
	defer cancel()
	cmd := exec.CommandContext(ctx, "odin", "run", "./testdata/composer-native", "-vet", "-strict-style", "-out:"+filepath.Join(t.TempDir(), "composer-native"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native composer Return keys: %v\n%s", err, out)
	}
}

func TestComposerLineCommandsKeepUnrelatedLines(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	d.do("paste " + strconv.Quote("abc\ndef"))
	d.do("selector deleteToBeginningOfLine:")
	if line := composerLine(d); !strings.Contains(line, `text="abc\n"`) {
		t.Fatalf("line deletion removed unrelated text: %s", line)
	}
	d.do("type def")
	d.do("selector moveToBeginningOfLine:")
	if line := composerLine(d); !strings.Contains(line, "caret=4 selection=4,4") {
		t.Fatalf("line movement crossed a newline: %s", line)
	}
	d.do("selector moveToEndOfLineAndModifySelection:")
	if line := composerLine(d); !strings.Contains(line, "selection=4,7") {
		t.Fatalf("line selection crossed a newline: %s", line)
	}
}

func TestComposerMaximumPasteRemainsResponsive(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	start := time.Now()
	if reply := d.do("paste " + strconv.Quote(strings.Repeat("a\n", 32768))); reply != "ok" {
		t.Fatalf("maximum paste: %s", reply)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("maximum paste blocked input for %v", elapsed)
	}
	d.do("key move-home")
	if line := composerLine(d); !strings.Contains(line, "caret=0 selection=0,0") {
		t.Fatal("maximum paste prevented navigation to the start")
	}
}

func TestComposerWordCommandsRespectMultilineSeparators(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	for _, separator := range []string{"\n", "\r\n", "\r", "\t", "\u2028", "\u2029"} {
		text := "abc" + separator + "def"
		prefix := "abc" + separator
		steps := []struct{ command, want string }{
			{"key select-all", ""},
			{"paste " + strconv.Quote(text), "text=" + strconv.Quote(text)},
			{"selector moveWordLeft:", fmt.Sprintf("caret=%d selection=%d,%d", len(prefix), len(prefix), len(prefix))},
			{"selector moveWordRightAndModifySelection:", fmt.Sprintf("selection=%d,%d", len(prefix), len(text))},
			{"key delete-backward", "text=" + strconv.Quote(prefix)},
			{"type def", "text=" + strconv.Quote(text)},
			{"selector moveWordBackwardAndModifySelection:", fmt.Sprintf("selection=%d,%d", len(prefix), len(text))},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector moveWordForward:", "caret=3 selection=3,3"},
			{"selector moveWordLeftAndModifySelection:", "selection=0,3"},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector moveWordForwardAndModifySelection:", "selection=0,3"},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector moveWordRight:", "caret=3 selection=3,3"},
			{"selector moveWordBackward:", "caret=0 selection=0,0"},
			{"key move-end", fmt.Sprintf("caret=%d", len(text))},
			{"selector deleteWordBackward:", "text=" + strconv.Quote(prefix)},
		}
		for _, step := range steps {
			if reply := d.do(step.command); reply != "ok" {
				t.Fatalf("separator %q, %s: %s", separator, step.command, reply)
			}
			if line := composerLine(d); !strings.Contains(line, step.want) {
				t.Fatalf("separator %q, %s: %s, want %s", separator, step.command, line, step.want)
			}
		}
	}
}

func TestComposerRetainedBreaksAgreeAcrossLayoutAndParagraphCommands(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	initial := composerFieldHeight(t, d)
	for _, separator := range []string{"\r", "\n", "\r\n", "\u2028", "\u2029"} {
		text := "abc" + separator + "def"
		start, end := len("abc"+separator), 3
		if separator == "\u2028" {
			start, end = 0, len(text)
		}
		d.do("key select-all")
		d.do("paste " + strconv.Quote(text))
		if got := composerFieldHeight(t, d); got != initial+13 {
			t.Fatalf("separator %q: height %v, want %v", separator, got, initial+13)
		}
		if frame := fullFrame(t, d); !strings.Contains(frame, `"abc"`) || !strings.Contains(frame, `"def"`) {
			t.Fatalf("separator %q did not produce separate visual rows:\n%s", separator, frame)
		}
		for _, step := range []struct{ command, want string }{
			{"selector moveToBeginningOfParagraph:", fmt.Sprintf("caret=%d selection=%d,%d", start, start, start)},
			{"key move-end", fmt.Sprintf("caret=%d", len(text))},
			{"selector moveToBeginningOfParagraphAndModifySelection:", fmt.Sprintf("selection=%d,%d", start, len(text))},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector moveToEndOfParagraph:", fmt.Sprintf("caret=%d selection=%d,%d", end, end, end)},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector moveToEndOfParagraphAndModifySelection:", fmt.Sprintf("selection=0,%d", end)},
			{"key move-home", "caret=0 selection=0,0"},
			{"selector deleteToEndOfParagraph:", "text=" + strconv.Quote(text[end:])},
			{"key select-all", ""},
			{"paste " + strconv.Quote(text), "text=" + strconv.Quote(text)},
			{"selector deleteToBeginningOfParagraph:", "text=" + strconv.Quote(text[:start])},
		} {
			if reply := d.do(step.command); reply != "ok" {
				t.Fatalf("separator %q, %s: %s", separator, step.command, reply)
			}
			if line := composerLine(d); !strings.Contains(line, step.want) {
				t.Fatalf("separator %q, %s: %s, want %s", separator, step.command, line, step.want)
			}
		}
		d.do("key select-all")
		d.do("paste " + strconv.Quote("first"+strings.Repeat(separator, 8)+"last"))
		if got := composerFieldHeight(t, d); got != initial+65 {
			t.Fatalf("separator %q: capped height %v, want %v", separator, got, initial+65)
		}
		if frame := fullFrame(t, d); !strings.Contains(frame, `"last"`) || strings.Contains(frame, `"first"`) {
			t.Fatalf("separator %q: end not visible:\n%s", separator, frame)
		}
		d.do("scroll-composer -10000")
		if frame := fullFrame(t, d); !strings.Contains(frame, `"first"`) || strings.Contains(frame, `"last"`) {
			t.Fatalf("separator %q: cannot scroll to start:\n%s", separator, frame)
		}
	}
}
