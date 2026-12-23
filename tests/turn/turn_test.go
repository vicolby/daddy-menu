package turn_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/agent/fake"
	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/gitrepo"
	"github.com/vicolby/daddy-menu/core/turn"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/core/wireserver"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// hangGuard only fails a test that would otherwise hang; no test waits for it to pass.
const hangGuard = 60 * time.Second

var fakeAgentBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dm-fakeagent")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeAgentBinary = filepath.Join(dir, "fakeagent")
	build := exec.Command("go", "build", "-o", fakeAgentBinary, "./testdata/fakeagent")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build fakeagent: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// countingSessions counts the change sessions the runner begins and can refuse the next Begin.
type countingSessions struct {
	inner changesession.Adapter
	begun atomic.Int32
	// refuse, when set, is returned by the next Begin instead of opening a session.
	refuse atomic.Pointer[changesession.RefusedError]
	// invalidName, when set, makes each session report one more change whose name is not valid UTF-8,
	// as a file on a filesystem that stores arbitrary name bytes would.
	invalidName atomic.Bool
	// cleanupFails, when set, makes each session's Keep and Undo complete the session and then report a cleanup failure,
	// as an adapter whose last step after restoring or keeping can fail would.
	cleanupFails atomic.Bool
}

// cleanupFailureSession completes the session and then returns an error, so the session is done and the call still failed.
type cleanupFailureSession struct{ changesession.Session }

func (s cleanupFailureSession) Keep() error {
	return errors.Join(s.Session.Keep(), errors.New("discard record: permission denied"))
}

func (s cleanupFailureSession) Undo() error {
	return errors.Join(s.Session.Undo(), errors.New("discard record: permission denied"))
}

// invalidNameSession reports an extra change named by bytes that are not valid UTF-8.
type invalidNameSession struct{ changesession.Session }

func (s invalidNameSession) Changes() ([]changesession.Change, error) {
	changes, err := s.Session.Changes()
	if err != nil {
		return nil, err
	}
	return append(changes, changesession.Change{Surface: changesession.SurfaceExtension, Name: "bad\xffname", Kind: changesession.KindCreated}), nil
}

func (c *countingSessions) Begin(workspace string) (changesession.Session, error) {
	if err := c.refuse.Swap(nil); err != nil {
		return nil, err
	}
	c.begun.Add(1)
	session, err := c.inner.Begin(workspace)
	if err == nil && c.invalidName.Load() {
		session = invalidNameSession{session}
	}
	if err == nil && c.cleanupFails.Load() {
		session = cleanupFailureSession{session}
	}
	return session, err
}

// rig is a core with a turn runner, a workspace, and a wire test client connected to it.
type rig struct {
	t         *testing.T
	workspace string
	scratch   string
	sessions  *countingSessions
	client    *wireclient.Client
	cancel    context.CancelFunc
	received  chan any
}

func newRig(t *testing.T) *rig { return newRigTitled(t, nil) }

// titleBook is a turn.Titles that answers from a fixed table and records what it was asked. known is what it knows
// before any lookup, as the titles the widgets showed when a turn begins.
type titleBook struct {
	mu     sync.Mutex
	titles map[string]string
	known  map[string]string
	asked  [][]string
}

func (b *titleBook) Known() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.known
}

func (b *titleBook) Titles(_ context.Context, ids []string) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, append([]string(nil), ids...))
	return b.titles
}

// newRigTitled is newRig with titles naming the extensions a turn changed.
func newRigTitled(t *testing.T, titles turn.Titles) *rig {
	t.Helper()
	// t.TempDir paths can pass the 104-byte socket path limit.
	scratch, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(scratch) })
	workspace := filepath.Join(scratch, "extensions")
	writeFile(t, filepath.Join(workspace, "clock", "view", "main.go"), "package main\n")
	writeFile(t, filepath.Join(workspace, "AGENTS.md"), "# workspace\n")

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(scratch, "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan *wireserver.Server, 1)
	go func() {
		srv, err := wireserver.Serve(context.Background(), ln)
		if err != nil {
			t.Error(err)
		}
		served <- srv
	}()
	client, err := wireclient.Dial(filepath.Join(scratch, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	srv := <-served
	if srv == nil {
		t.FailNow()
	}

	r := &rig{
		t:         t,
		workspace: workspace,
		scratch:   scratch,
		sessions:  &countingSessions{inner: gitrepo.Adapter{}},
		client:    client,
		received:  make(chan any, 64),
	}
	runner := turn.New(turn.Config{
		Workspace: workspace,
		Sessions:  r.sessions,
		Agent:     fake.Adapter{Command: fakeAgentBinary},
		Out:       srv,
		Titles:    titles,
	})
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		for msg := range srv.Messages() {
			runner.Handle(ctx, msg)
		}
	}()
	go func() {
		for {
			msg, err := client.Receive()
			if err != nil {
				close(r.received)
				return
			}
			r.received <- msg
		}
	}()
	t.Cleanup(func() {
		cancel()
		srv.Close()
		runner.Wait()
	})
	return r
}

// next returns the next message from the core.
func (r *rig) next() any {
	r.t.Helper()
	select {
	case msg, ok := <-r.received:
		if !ok {
			r.t.Fatal("wire closed")
		}
		return msg
	case <-time.After(hangGuard):
		r.t.Fatal("no message from the core")
		return nil
	}
}

func (r *rig) nextStatus() wire.TurnStatus {
	r.t.Helper()
	msg := r.next()
	status, ok := msg.(wire.TurnStatus)
	if !ok {
		r.t.Fatalf("got %#v, want a turn status", msg)
	}
	return status
}

// result skips status updates and returns the turn result.
func (r *rig) result() wire.TurnResult {
	r.t.Helper()
	for {
		switch m := r.next().(type) {
		case wire.TurnStatus:
			if m.State == wire.TurnRejected || m.State == wire.TurnRefused {
				r.t.Fatalf("turn not accepted: %+v", m)
			}
		case wire.TurnResult:
			return m
		default:
			r.t.Fatalf("got %#v, want a turn result", m)
		}
	}
}

func (r *rig) submit(script ...string) {
	r.t.Helper()
	if err := r.client.Send(wire.TurnSubmit{Text: strings.Join(script, "\n")}); err != nil {
		r.t.Fatal(err)
	}
}

// turn submits script and returns its result.
func (r *rig) turn(script ...string) wire.TurnResult {
	r.t.Helper()
	r.submit(script...)
	return r.result()
}

func (r *rig) action(msg any) wire.ChangeActionResult {
	r.t.Helper()
	if err := r.client.Send(msg); err != nil {
		r.t.Fatal(err)
	}
	got, ok := r.next().(wire.ChangeActionResult)
	if !ok {
		r.t.Fatal("want a change action result")
	}
	return got
}

func (r *rig) path(rel string) string { return filepath.Join(r.workspace, filepath.FromSlash(rel)) }

func (r *rig) sentinel(name string) string { return filepath.Join(r.scratch, name) }

// waitFor blocks until path exists. The helper creates it, so this follows the agent and never a clock.
func (r *rig) waitFor(path string) {
	r.t.Helper()
	deadline := time.Now().Add(hangGuard)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s never appeared", path)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func extension(name string, kind uint8) wire.ChangeEntry {
	return wire.ChangeEntry{Surface: wire.SurfaceExtension, Name: name, Kind: kind}
}

func TestATurnThatCreatesAnExtensionReportsItCreated(t *testing.T) {
	r := newRig(t)
	r.submit("write weather/view/main.go package main")

	if got := r.nextStatus(); got.State != wire.TurnAccepted {
		t.Fatalf("first status %+v", got)
	}
	got := r.result()
	want := wire.TurnResult{
		Outcome: wire.OutcomeChanged,
		Changes: []wire.ChangeEntry{extension("weather", wire.ChangeCreated)},
		CanKeep: true,
		CanUndo: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if data, err := os.ReadFile(r.path("weather/view/main.go")); err != nil || string(data) != "package main" {
		t.Fatalf("workspace file %q %v", data, err)
	}
}

func TestTheFakeAgentCopiesAStagedTreeIntoTheWorkspaceAsOneExtension(t *testing.T) {
	r := newRig(t)
	staged := r.sentinel("staged")
	writeFile(t, filepath.Join(staged, "go.mod"), "module orbit\n")
	writeFile(t, filepath.Join(staged, "view", "main.go"), "package main\n")
	before := tree(t, r.workspace)

	got := r.turn("copy "+staged+" orbit", "text copied")
	if want := []wire.ChangeEntry{extension("orbit", wire.ChangeCreated)}; !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes %+v want %+v", got.Changes, want)
	}
	if data, err := os.ReadFile(r.path("orbit/view/main.go")); err != nil || string(data) != "package main\n" {
		t.Fatalf("copied file %q %v", data, err)
	}
	if res := r.action(wire.Undo{}); !res.Ok {
		t.Fatalf("undo %+v", res)
	}
	if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
		t.Fatalf("workspace after undo %v want %v", after, before)
	}
}

func TestATurnThatChangesNothingSaysSo(t *testing.T) {
	r := newRig(t)
	got := r.turn("text I looked and there is nothing to do")
	want := wire.TurnResult{Outcome: wire.OutcomeChangedNothing, Changes: []wire.ChangeEntry{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if res := r.action(wire.Keep{}); res.Ok {
		t.Fatalf("keep after a no-op turn: %+v", res)
	}
	// The no-op turn left no open session, so the next turn is accepted.
	if got := r.turn("write weather/main.go x"); got.Outcome != wire.OutcomeChanged {
		t.Fatalf("next turn %+v", got)
	}
}

func TestStatusStreamsAgentActivity(t *testing.T) {
	r := newRig(t)
	r.submit("text reading the starter", "tool editing clock")
	var details []string
	for {
		switch m := r.next().(type) {
		case wire.TurnStatus:
			if m.State == wire.TurnWorking {
				details = append(details, m.Detail)
			}
			continue
		case wire.TurnResult:
		default:
			t.Fatalf("got %#v", m)
		}
		break
	}
	if !reflect.DeepEqual(details, []string{"reading the starter", "editing clock"}) {
		t.Fatalf("details %q", details)
	}
}

// The agent writes Markdown, and the status line shows its words, not the syntax around them.
func TestAgentTextReachesTheStatusAsPlainProse(t *testing.T) {
	r := newRig(t)
	cases := []struct{ said, shown string }{
		{"I added an **Amsterdam** weather widget in `weather/`.", "I added an Amsterdam weather widget in weather/."},
		{"Now *verify* it against __the live API__.", "Now verify it against the live API."},
		{"See [the docs](https://example.com/a_b) and ~~old~~ notes.", "See the docs and old notes."},
		{"## Done", "Done"},
		{"- Reads `**/*.go` with `a_b_c`", "Reads **/*.go with a_b_c"},
		{"1. Shows 5 * 3 = 15 for top_mem_view", "Shows 5 * 3 = 15 for top_mem_view"},
		{"> Quoted ``code with ` tick``", "Quoted code with ` tick"},
		{"*Moon* *phase* and __a__ __b__", "Moon phase and a b"},
		{"**Moon** **phase** and ~~a~~ ~~b~~", "Moon phase and a b"},
		{"See [`prose.go`](core/turn/prose.go), **`weather/`** and *`x`*", "See prose.go, weather/ and x"},
		{"Keeps `[*a*](_b_)` and `**`", "Keeps [*a*](_b_) and **"},
		{"2 ** 10 = 1024 and 3 ** 2", "2 ** 10 = 1024 and 3 ** 2"},
		{"Matches **/*.go files", "Matches **/*.go files"},
		{"Edited src/**/*.ts", "Edited src/**/*.ts"},
		{"Matches **/*.go and src/**/*.ts files", "Matches **/*.go and src/**/*.ts files"},
		{"Copied src/*/a.go and lib/*/b.go", "Copied src/*/a.go and lib/*/b.go"},
		{"**Note:** see *docs/* and **src/**", "Note: see docs/ and src/"},
		{"Rules ____ and ~~~~ and ***bold italic***", "Rules ____ and ~~~~ and bold italic"},
	}
	var script []string
	for _, c := range cases {
		script = append(script, "text "+c.said)
	}
	r.submit(script...)
	var details []string
	for {
		switch m := r.next().(type) {
		case wire.TurnStatus:
			if m.State == wire.TurnWorking {
				details = append(details, m.Detail)
			}
			continue
		case wire.TurnResult:
		default:
			t.Fatalf("got %#v", m)
		}
		break
	}
	if len(details) != len(cases) {
		t.Fatalf("details %q", details)
	}
	for i, c := range cases {
		if details[i] != c.shown {
			t.Errorf("agent said %q, status %q, want %q", c.said, details[i], c.shown)
		}
	}
}

func TestAFailedTurnSaysSoAndKeepsPartialChangesUndoable(t *testing.T) {
	r := newRig(t)
	before := tree(t, r.workspace)
	got := r.turn("write weather/main.go half", "write clock/view/main.go edited", "fail the model ran out of budget")
	if got.Outcome != wire.OutcomeFailed || !strings.Contains(got.Detail, "the model ran out of budget") {
		t.Fatalf("got %+v", got)
	}
	wantChanges := []wire.ChangeEntry{extension("clock", wire.ChangeUpdated), extension("weather", wire.ChangeCreated)}
	if !reflect.DeepEqual(got.Changes, wantChanges) || !got.CanKeep || !got.CanUndo {
		t.Fatalf("partial changes %+v", got)
	}

	if res := r.action(wire.Undo{}); !res.Ok || res.Action != wire.ActionUndo {
		t.Fatalf("undo %+v", res)
	}
	if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
		t.Fatalf("workspace after undo %v want %v", after, before)
	}
}

func TestARefusedTurnIsReportedAsFailed(t *testing.T) {
	r := newRig(t)
	got := r.turn("refuse I cannot help with that")
	if got.Outcome != wire.OutcomeFailed || !strings.Contains(got.Detail, "refused") || !strings.Contains(got.Detail, "I cannot help with that") {
		t.Fatalf("got %+v", got)
	}
	if got.CanKeep || got.CanUndo || len(got.Changes) != 0 {
		t.Fatalf("a refusal that changed nothing has nothing to keep or undo: %+v", got)
	}
}

func TestAnAgentThatExitsEarlyFails(t *testing.T) {
	r := newRig(t)
	got := r.turn("write weather/main.go x", "exit 3")
	if got.Outcome != wire.OutcomeFailed || !strings.Contains(got.Detail, "exited early") {
		t.Fatalf("got %+v", got)
	}
	if !got.CanUndo || len(got.Changes) != 1 {
		t.Fatalf("the partial write stays undoable: %+v", got)
	}
}

func TestAnOverlappingSubmitIsRejectedBeforeASessionBegins(t *testing.T) {
	r := newRig(t)
	release := r.sentinel("release")
	r.submit("wait "+release, "write weather/main.go x")
	if got := r.nextStatus(); got.State != wire.TurnAccepted {
		t.Fatalf("first status %+v", got)
	}

	r.submit("write other/main.go y")
	got := r.nextStatus()
	if got.State != wire.TurnRejected || got.Detail != "a turn is already running" {
		t.Fatalf("overlap %+v", got)
	}
	if n := r.sessions.begun.Load(); n != 1 {
		t.Fatalf("%d change sessions began, want only the first turn's", n)
	}
	if res := r.action(wire.Undo{}); res.Ok || res.Detail != "a turn is running" {
		t.Fatalf("undo during a turn %+v", res)
	}

	writeFile(t, release, "")
	if got := r.result(); got.Outcome != wire.OutcomeChanged {
		t.Fatalf("first turn %+v", got)
	}
	if _, err := os.Stat(r.path("other")); err == nil {
		t.Fatal("the rejected turn ran")
	}
}

func TestASubmitWhileChangesAreUndecidedIsRejected(t *testing.T) {
	r := newRig(t)
	r.turn("write weather/main.go x")
	r.submit("write other/main.go y")
	if got := r.nextStatus(); got.State != wire.TurnRejected {
		t.Fatalf("got %+v", got)
	}
	if n := r.sessions.begun.Load(); n != 1 {
		t.Fatalf("%d change sessions began", n)
	}
	if res := r.action(wire.Keep{}); !res.Ok {
		t.Fatalf("keep %+v", res)
	}
	if got := r.turn("write other/main.go y"); got.Outcome != wire.OutcomeChanged {
		t.Fatalf("turn after keep %+v", got)
	}
}

func TestARefusedChangeSessionStartsNoAgent(t *testing.T) {
	r := newRig(t)
	ran := r.sentinel("ran")
	r.sessions.refuse.Store(changesession.Refuse(changesession.ReasonWorkspaceUnusable, "the workspace has uncommitted changes"))
	r.submit("signal "+ran, "write weather/main.go x")
	got := r.nextStatus()
	if got.State != wire.TurnRefused || got.Detail != "the workspace has uncommitted changes" {
		t.Fatalf("got %+v", got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the agent started")
	}
	if _, err := os.Stat(r.path("weather")); err == nil {
		t.Fatal("the workspace changed")
	}
	// A refusal leaves no turn running.
	if got := r.turn("write weather/main.go x"); got.Outcome != wire.OutcomeChanged {
		t.Fatalf("next turn %+v", got)
	}
}

func TestUndoAfterATurnRestoresTheWorkspace(t *testing.T) {
	r := newRig(t)
	before := tree(t, r.workspace)
	got := r.turn("write weather/view/main.go package main", "write clock/view/main.go edited", "remove AGENTS.md")
	wantChanges := []wire.ChangeEntry{
		extension("clock", wire.ChangeUpdated),
		extension("weather", wire.ChangeCreated),
		{Surface: wire.SurfaceInstructions, Name: "AGENTS.md", Kind: wire.ChangeRemoved},
	}
	if !reflect.DeepEqual(got.Changes, wantChanges) {
		t.Fatalf("changes %+v", got.Changes)
	}

	if res := r.action(wire.Undo{}); !res.Ok || res.Open || res.Action != wire.ActionUndo || res.Detail != "" {
		t.Fatalf("undo %+v", res)
	}
	if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
		t.Fatalf("workspace after undo %v want %v", after, before)
	}
	if res := r.action(wire.Undo{}); res.Ok || res.Open {
		t.Fatalf("a second undo %+v", res)
	}
}

func TestAChangeNameThatIsNotUTF8StillReachesTheShellAndUndoWorks(t *testing.T) {
	r := newRig(t)
	r.sessions.invalidName.Store(true)
	before := tree(t, r.workspace)
	// result fails the test if the frame cannot be decoded, which is how the shell would lose the connection.
	got := r.turn("write weather/view/main.go package main")
	want := []wire.ChangeEntry{
		extension("weather", wire.ChangeCreated),
		{Surface: wire.SurfaceExtension, Name: "bad\uFFFDname", Kind: wire.ChangeCreated},
	}
	if !reflect.DeepEqual(got.Changes, want) || !got.CanKeep || !got.CanUndo {
		t.Fatalf("result %+v", got)
	}
	if res := r.action(wire.Undo{}); !res.Ok {
		t.Fatalf("undo %+v", res)
	}
	if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
		t.Fatalf("workspace after undo %v want %v", after, before)
	}
}

func TestKeepRetainsTheChangesAndCompletesTheSession(t *testing.T) {
	r := newRig(t)
	r.turn("write weather/main.go x")
	if res := r.action(wire.Keep{}); !res.Ok || res.Open || res.Action != wire.ActionKeep {
		t.Fatalf("keep %+v", res)
	}
	if _, err := os.Stat(r.path("weather/main.go")); err != nil {
		t.Fatal(err)
	}
	if res := r.action(wire.Undo{}); res.Ok || res.Open {
		t.Fatalf("undo after keep %+v", res)
	}
	if res := r.action(wire.Keep{}); res.Ok || res.Open {
		t.Fatalf("keep after keep %+v", res)
	}
}

func TestTheAgentProcessExistsOnlyWhileTheTurnRuns(t *testing.T) {
	r := newRig(t)
	pidFile, ready, release := r.sentinel("pid"), r.sentinel("ready"), r.sentinel("release")
	r.submit("pid "+pidFile, "signal "+ready, "wait "+release)
	r.waitFor(ready)
	pid := readPid(t, pidFile)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("agent %d is not running during the turn: %v", pid, err)
	}

	writeFile(t, release, "")
	r.result()
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("agent %d after the turn: %v", pid, err)
	}
}

func TestCancelingAHungTurnStopsTheAgent(t *testing.T) {
	r := newRig(t)
	pidFile, ready := r.sentinel("pid"), r.sentinel("ready")
	r.submit("write weather/main.go x", "pid "+pidFile, "signal "+ready, "wait "+r.sentinel("release"))
	r.waitFor(ready)
	pid := readPid(t, pidFile)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("agent %d is not running before cancel: %v", pid, err)
	}
	if data, err := os.ReadFile(r.path("weather/main.go")); err != nil || string(data) != "x" {
		t.Fatalf("partial write before cancel: %q, %v", data, err)
	}

	r.cancel()
	got := r.result()
	if got.Outcome != wire.OutcomeFailed || !strings.Contains(got.Detail, "the turn was canceled") || !got.CanUndo || len(got.Changes) != 1 {
		t.Fatalf("got %+v", got)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("agent %d after cancel: %v", pid, err)
	}
}

func TestTerminalMessagesAllowImmediateNextRequests(t *testing.T) {
	r := newRig(t)
	for i := range 20 {
		r.sessions.refuse.Store(changesession.Refuse(changesession.ReasonWorkspaceUnusable, "workspace unavailable"))
		r.submit("text must not run")
		if got := r.nextStatus(); got.State != wire.TurnRefused {
			t.Fatalf("refusal %d: %+v", i, got)
		}
		if got := r.turn(); got.Outcome != wire.OutcomeChangedNothing {
			t.Fatalf("no-op %d: %+v", i, got)
		}
		if got := r.turn("write weather/main.go x"); got.Outcome != wire.OutcomeChanged || !got.CanKeep || !got.CanUndo {
			t.Fatalf("change %d: %+v", i, got)
		}
		if got := r.action(wire.Keep{}); !got.Ok {
			t.Fatalf("keep %d: %+v", i, got)
		}
		if got := r.turn("write weather/main.go y", "fail partial edit"); got.Outcome != wire.OutcomeFailed || !got.CanUndo {
			t.Fatalf("failure %d: %+v", i, got)
		}
		if got := r.action(wire.Undo{}); !got.Ok {
			t.Fatalf("undo %d: %+v", i, got)
		}
		if got := r.turn("remove weather"); got.Outcome != wire.OutcomeChanged {
			t.Fatalf("remove %d: %+v", i, got)
		}
		if got := r.action(wire.Keep{}); !got.Ok {
			t.Fatalf("keep removal %d: %+v", i, got)
		}
	}
}

func TestCleanupFailureDoesNotLeaveCompletedActionsPending(t *testing.T) {
	for _, action := range []string{"no-op", "keep", "undo"} {
		t.Run(action, func(t *testing.T) {
			r := newRig(t)
			r.sessions.cleanupFails.Store(true)
			before := tree(t, r.workspace)
			if action == "no-op" {
				ready, release := r.sentinel("ready"), r.sentinel("release")
				r.submit("signal "+ready, "wait "+release)
				r.waitFor(ready)
				writeFile(t, release, "")
				if got := r.result(); got.Outcome != wire.OutcomeChangedNothing || got.CanKeep || got.CanUndo {
					t.Fatalf("no-op cleanup: %+v", got)
				}
			} else {
				r.turn("write weather/main.go x")
				var msg any = wire.Keep{}
				if action == "undo" {
					msg = wire.Undo{}
				}
				if got := r.action(msg); got.Ok || got.Open || !strings.Contains(got.Detail, "discard record") {
					t.Fatalf("cleanup failure: %+v", got)
				}
			}
			if action == "keep" {
				if data, err := os.ReadFile(r.path("weather/main.go")); err != nil || string(data) != "x" {
					t.Fatalf("kept write: %q, %v", data, err)
				}
			} else if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
				t.Fatalf("workspace %v want %v", after, before)
			}
			r.sessions.cleanupFails.Store(false)
			if got := r.turn("write next/main.go x"); got.Outcome != wire.OutcomeChanged {
				t.Fatalf("next turn: %+v", got)
			}
		})
	}
}

func TestUndoFailureBeforeCompletionRemainsRetryable(t *testing.T) {
	r := newRig(t)
	before := tree(t, r.workspace)
	r.turn("write weather/main.go x")
	// Someone commits in a widget folder's repository while the turn waits to be decided, so Undo refuses to reset past it.
	repository := filepath.Join(r.workspace, "clock", ".git")
	head := strings.TrimSpace(gitIn(t, repository, "rev-parse", "HEAD"))
	headTree := strings.TrimSpace(gitIn(t, repository, "rev-parse", "HEAD^{tree}"))
	moved := strings.TrimSpace(gitIn(t, repository, "commit-tree", headTree, "-p", head, "-m", "someone else"))
	gitIn(t, repository, "update-ref", "HEAD", moved)
	if got := r.action(wire.Undo{}); got.Ok || !got.Open || !strings.Contains(got.Detail, "HEAD of") {
		t.Fatalf("undo refusal: %+v", got)
	}
	r.submit("write other/main.go x")
	if got := r.nextStatus(); got.State != wire.TurnRejected || got.Detail != "keep or undo the last turn's changes first" {
		t.Fatalf("submit during incomplete undo: %+v", got)
	}
	gitIn(t, repository, "update-ref", "HEAD", head)
	if got := r.action(wire.Undo{}); !got.Ok || got.Open {
		t.Fatalf("undo retry: %+v", got)
	}
	if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
		t.Fatalf("workspace %v want %v", after, before)
	}
}

// gitIn runs git against the repository at gitdir with no user configuration, and returns its output.
func gitIn(t *testing.T, gitdir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"--git-dir", gitdir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestFakeAdapterRequiresExactStopReasons(t *testing.T) {
	for _, reason := range []agent.StopReason{agent.StopCompleted, agent.StopRefused, agent.StopFailed} {
		for _, value := range []string{reason.String(), strings.ToUpper(reason.String()), strings.ToUpper(reason.String()[:1]) + reason.String()[1:]} {
			t.Run(reason.String()+"/"+value, func(t *testing.T) {
				got := (fake.Adapter{Command: fakeAgentBinary}).Run(context.Background(), agent.Request{
					Workspace: t.TempDir(), Prompt: "end " + value,
				}, func(agent.Update) {})
				if value == reason.String() {
					if got.Reason != reason || got.Error != "" {
						t.Fatalf("end: %+v", got)
					}
				} else if got.Reason != agent.StopFailed || !strings.Contains(got.Error, "unknown reason") {
					t.Fatalf("invalid end: %+v", got)
				}
			})
		}
	}
}

func TestTheNextTurnResumesTheAgentSession(t *testing.T) {
	r := newRig(t)
	seen := r.sentinel("session")
	r.turn("session " + seen)
	if data, _ := os.ReadFile(seen); len(data) != 0 {
		t.Fatalf("first turn resumed session %q", data)
	}
	r.turn("session " + seen)
	if data, _ := os.ReadFile(seen); string(data) != "fake-session" {
		t.Fatalf("second turn resumed session %q", data)
	}
}

func TestFailureTextIsSanitized(t *testing.T) {
	r := newRig(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	got := r.turn("fail cannot open " + r.workspace + "/weather/main.go or " + home + "/.ssh/id_rsa\x07")
	// The composer already says the turn failed, so the reason is the whole detail.
	want := "cannot open weather/main.go or ~/.ssh/id_rsa"
	if got.Detail != want {
		t.Fatalf("detail %q want %q", got.Detail, want)
	}
}

// TestFailureTextLeavesASiblingOfHomeAlone feeds a path that merely shares the home directory's prefix through a failing turn.
// Only a path that ends at the home directory's boundary becomes ~; the sibling must come through whole.
func TestFailureTextLeavesASiblingOfHomeAlone(t *testing.T) {
	r := newRig(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	sibling := home + "x/notes.txt"
	got := r.turn("fail open " + sibling + ": denied; and " + home + "/y and " + r.workspace + "-other/z")
	want := "open " + sibling + ": denied; and ~/y and " + r.workspace + "-other/z"
	if got.Detail != want {
		t.Fatalf("detail %q want %q", got.Detail, want)
	}
}

func TestTurnTextLeavesPunctuationBearingSiblingsAlone(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" {
		t.Skip("no home directory")
	}
	r := newRig(t)
	text := "open " + home + "[backup]/notes.txt and " + r.workspace + "[backup]/pkg; using " + home + "/y and " + r.workspace + "/z"
	want := "open " + home + "[backup]/notes.txt and " + r.workspace + "[backup]/pkg; using ~/y and z"
	r.submit("tool "+text, "fail "+text)
	if got := r.nextStatus(); got.State != wire.TurnAccepted {
		t.Fatalf("first status %+v", got)
	}
	if got := r.nextStatus(); got.State != wire.TurnWorking || got.Detail != want {
		t.Fatalf("working status %+v, want detail %q", got, want)
	}
	if got := r.result(); got.Outcome != wire.OutcomeFailed || got.Detail != want {
		t.Fatalf("result %+v, want failed with detail %q", got, want)
	}
}

// TestFailureTextRewritesPathsBeforeCutting puts a home path across the length bound.
// The cut comes after the rewrite, so no half of the home path survives.
func TestFailureTextRewritesPathsBeforeCutting(t *testing.T) {
	r := newRig(t)
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 4 {
		t.Skip("no usable home directory")
	}
	got := r.turn("fail " + strings.Repeat("a", 1995) + " " + home + "/secret")
	if strings.Contains(got.Detail, home[:len(home)/2]) {
		t.Fatalf("detail carries part of the home path: %q", got.Detail[len(got.Detail)-40:])
	}
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatalf("pid file %q", data)
	}
	return pid
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree maps every path under root to its content, with directories as empty strings.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		// The change session keeps a repository in each widget folder; it is not part of what the tests compare.
		if parts := strings.Split(rel, string(filepath.Separator)); len(parts) == 2 && parts[1] == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		out[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestTheCoreBinaryRoutesTurnMessages runs the real core. Built outside a checkout it has no workspace,
// so the turn runner's own refusal is what proves the binary dispatches turn messages to it.
func TestTheCoreBinaryRoutesTurnMessages(t *testing.T) {
	dir, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	bin := filepath.Join(dir, "core")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/vicolby/daddy-menu/core/cmd/core").CombinedOutput(); err != nil {
		t.Fatalf("build core: %v\n%s", err, out)
	}
	socket := filepath.Join(dir, "s")
	core := exec.Command(bin, "--socket", socket)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Process.Kill(); _ = core.Wait() })

	var client *wireclient.Client
	deadline := time.Now().Add(hangGuard)
	for client == nil {
		if client, err = wireclient.Dial(socket); err != nil {
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	defer client.Close()
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(wire.TurnSubmit{Text: "make a clock"}); err != nil {
		t.Fatal(err)
	}
	msg, err := client.Receive()
	if err != nil {
		t.Fatal(err)
	}
	if status, ok := msg.(wire.TurnStatus); !ok || status.State != wire.TurnRefused {
		t.Fatalf("got %#v", msg)
	}
	if err := client.Send(wire.Undo{}); err != nil {
		t.Fatal(err)
	}
	msg, err = client.Receive()
	if res, ok := msg.(wire.ChangeActionResult); err != nil || !ok || res.Ok || res.Open || res.Action != wire.ActionUndo {
		t.Fatalf("got %#v %v", msg, err)
	}
}

func TestStopIsIdempotentAndDoesNotCancelTheNextTurn(t *testing.T) {
	r := newRig(t)
	// An idle Stop has no outcome and must not poison the next turn's context.
	if err := r.client.Send(wire.TurnStop{}); err != nil {
		t.Fatal(err)
	}
	ready := r.sentinel("stop-ready")
	r.submit("signal "+ready, "wait "+r.sentinel("never-release"))
	r.waitFor(ready)
	for range 2 {
		if err := r.client.Send(wire.TurnStop{}); err != nil {
			t.Fatal(err)
		}
	}
	got := r.result()
	if got.Outcome != wire.OutcomeStopped || got.CanKeep || got.CanUndo || len(got.Changes) != 0 {
		t.Fatalf("Stop with no changes: %+v", got)
	}
	if got := r.turn("text next turn"); got.Outcome != wire.OutcomeChangedNothing {
		t.Fatalf("next turn: %+v", got)
	}
}

func TestStopImmediatelyAfterSubmitCannotMissTheTurn(t *testing.T) {
	r := newRig(t)
	for range 5 {
		r.submit("wait " + r.sentinel("never-release"))
		if err := r.client.Send(wire.TurnStop{}); err != nil {
			t.Fatal(err)
		}
		if got := r.result(); got.Outcome != wire.OutcomeStopped {
			t.Fatalf("immediate Stop: %+v", got)
		}
	}
}

func TestStoppedPartialChangesCanBeKept(t *testing.T) {
	r := newRig(t)
	ready := r.sentinel("keep-ready")
	r.submit("write weather/main.go partial", "signal "+ready, "wait "+r.sentinel("never-release"))
	r.waitFor(ready)
	if err := r.client.Send(wire.TurnStop{}); err != nil {
		t.Fatal(err)
	}
	got := r.result()
	if got.Outcome != wire.OutcomeStopped || !got.CanKeep || !got.CanUndo {
		t.Fatalf("stopped partial change: %+v", got)
	}
	if got := r.action(wire.Keep{}); !got.Ok || got.Open {
		t.Fatalf("Keep: %+v", got)
	}
	if data, err := os.ReadFile(r.path("weather/main.go")); err != nil || string(data) != "partial" {
		t.Fatalf("kept partial file: %q, %v", data, err)
	}
	if got := r.turn("text next turn"); got.Outcome != wire.OutcomeChangedNothing {
		t.Fatalf("next turn after Keep: %+v", got)
	}
}
