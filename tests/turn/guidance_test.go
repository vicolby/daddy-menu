package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/changesession/gitrepo"
	"github.com/vicolby/daddy-menu/core/guidance"
	"github.com/vicolby/daddy-menu/core/turn"
	"github.com/vicolby/daddy-menu/core/wire"
)

// recordingAgent keeps the request of each turn it runs.
type recordingAgent struct{ requests chan agent.Request }

func (a recordingAgent) Run(_ context.Context, req agent.Request, _ func(agent.Update)) agent.End {
	a.requests <- req
	return agent.End{Reason: agent.StopCompleted}
}

type discard struct{}

func (discard) Send(any) error { return nil }

func TestEveryTurnCarriesTheAgentPromptAndTheUsersTextUnchanged(t *testing.T) {
	scratch := t.TempDir()
	workspace := filepath.Join(scratch, "extensions")
	writeFile(t, filepath.Join(workspace, "AGENTS.md"), "# workspace\n")
	rec := recordingAgent{requests: make(chan agent.Request, 2)}
	runner := turn.New(turn.Config{
		Workspace: workspace,
		Sessions:  gitrepo.Adapter{},
		Agent:     rec,
		Out:       discard{},
	})
	for i, text := range []string{"show the time", "make it bigger"} {
		runner.Handle(context.Background(), wire.TurnSubmit{Text: text})
		runner.Wait()
		req := <-rec.requests
		if req.Prompt != text {
			t.Fatalf("turn %d: prompt %q, want the user's text %q", i, req.Prompt, text)
		}
		if req.Guidance != guidance.Prompt() || req.Guidance == "" {
			t.Fatalf("turn %d: guidance %q, want the agent prompt", i, req.Guidance)
		}
	}
}

// editingAgent writes one widget file per turn and keeps each request. A turn whose fail is set ends failed before any
// agent session exists, as a CLI that is not signed in does.
type editingAgent struct {
	requests      chan agent.Request
	fail          *bool
	turns         *int
	stopAfterEdit *bool
	renameWidget  *bool
	edited        chan struct{}
}

func (a editingAgent) Run(ctx context.Context, req agent.Request, _ func(agent.Update)) agent.End {
	a.requests <- req
	if *a.fail {
		return agent.End{Reason: agent.StopFailed, Error: "not signed in"}
	}
	*a.turns++
	dir := filepath.Join(req.Workspace, "clock", "view")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return agent.End{Reason: agent.StopFailed, Error: err.Error()}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(strings.Repeat("//\n", *a.turns)), 0o644); err != nil {
		return agent.End{Reason: agent.StopFailed, Error: err.Error()}
	}
	if *a.renameWidget {
		if err := os.Rename(filepath.Join(req.Workspace, "clock"), filepath.Join(req.Workspace, "timer")); err != nil {
			return agent.End{Reason: agent.StopFailed, Error: err.Error()}
		}
	}
	if *a.stopAfterEdit {
		close(a.edited)
		<-ctx.Done()
		return agent.End{Reason: agent.StopFailed}
	}
	return agent.End{Reason: agent.StopCompleted, SessionID: "agent-session"}
}

// recordingOut keeps every message the runner sends.
type recordingOut struct{ msgs chan any }

func (o recordingOut) Send(msg any) error {
	o.msgs <- msg
	return nil
}

type undoRig struct {
	t      *testing.T
	runner *turn.Runner
	agent  editingAgent
	out    recordingOut
}

func newUndoRig(t *testing.T) *undoRig {
	scratch := t.TempDir()
	workspace := filepath.Join(scratch, "extensions")
	writeFile(t, filepath.Join(workspace, "AGENTS.md"), "# workspace\n")
	fail, stopAfterEdit, renameWidget, turns := false, false, false, 0
	r := &undoRig{t: t, agent: editingAgent{requests: make(chan agent.Request, 8), fail: &fail, turns: &turns, stopAfterEdit: &stopAfterEdit, renameWidget: &renameWidget, edited: make(chan struct{})}, out: recordingOut{msgs: make(chan any, 64)}}
	r.runner = turn.New(turn.Config{
		Workspace: workspace,
		Sessions:  gitrepo.Adapter{},
		Agent:     r.agent,
		Out:       r.out,
	})
	return r
}

// turn runs one turn and returns the guidance its agent received.
func (r *undoRig) turn(text string) string {
	r.t.Helper()
	r.runner.Handle(context.Background(), wire.TurnSubmit{Text: text})
	r.runner.Wait()
	return (<-r.agent.requests).Guidance
}

// decide keeps or undoes the open change session and fails unless it went through.
func (r *undoRig) decide(msg any) {
	r.t.Helper()
	r.runner.Handle(context.Background(), msg)
	for {
		if res, ok := (<-r.out.msgs).(wire.ChangeActionResult); ok {
			if !res.Ok {
				r.t.Fatalf("%T failed: %s", msg, res.Detail)
			}
			return
		}
	}
}

func TestTheTurnAfterAnUndoTellsTheAgentItsChangesAreGone(t *testing.T) {
	if after := guidance.AfterUndo(); !strings.HasSuffix(after, "The request follows.") || len(after) <= len(guidance.Prompt()) {
		t.Fatalf("the prompt after an undo adds nothing to the agent prompt, or does not end with it: %q", after)
	}
	r := newUndoRig(t)
	if got := r.turn("show the time"); got != guidance.Prompt() {
		t.Fatalf("the first turn's guidance is %q, want the agent prompt alone", got)
	}
	r.decide(wire.Undo{})
	// The agent remembers the turn the user undid, and only the guidance says its changes are no longer on disk.
	if got := r.turn("show the date"); got != guidance.AfterUndo() {
		t.Fatalf("the turn after an undo has guidance %q, want the agent prompt and the undo note", got)
	}
	r.decide(wire.Keep{})
	if got := r.turn("make it bigger"); got != guidance.Prompt() {
		t.Fatalf("the turn after a keep has guidance %q, want the agent prompt alone", got)
	}
}

// An Undo that cannot restore a widget the turn renamed still rewrites the rest of the workspace and ends the session,
// so the next turn carries the same reminder as after an Undo that restored everything.
func TestTheTurnAfterAnUndoThatCouldNotRestoreAWidgetCarriesTheReminder(t *testing.T) {
	r := newUndoRig(t)
	r.turn("show the time")
	r.decide(wire.Keep{})
	*r.agent.renameWidget = true
	r.turn("rename the clock")
	*r.agent.renameWidget = false
	r.runner.Handle(context.Background(), wire.Undo{})
	for {
		res, ok := (<-r.out.msgs).(wire.ChangeActionResult)
		if !ok {
			continue
		}
		if res.Ok || res.Open || !strings.Contains(res.Detail, "clock") {
			t.Fatalf("undo of a renamed widget: ok %v, open %v, detail %q, want a closed failure naming clock", res.Ok, res.Open, res.Detail)
		}
		break
	}
	if got := r.turn("show the date"); got != guidance.AfterUndo() {
		t.Fatalf("the turn after an Undo that could not restore a widget has guidance %q, want the agent prompt and the undo note", got)
	}
}

func TestTheUndoNoteWaitsForATurnThatReachesTheAgentSession(t *testing.T) {
	r := newUndoRig(t)
	r.turn("show the time")
	r.decide(wire.Undo{})
	*r.agent.fail = true
	if got := r.turn("show the date"); got != guidance.AfterUndo() {
		t.Fatalf("the turn after an undo has guidance %q, want the agent prompt and the undo note", got)
	}
	*r.agent.fail = false
	if got := r.turn("show the date"); got != guidance.AfterUndo() {
		t.Fatalf("a failed turn that never resumed the agent session dropped the undo note: guidance %q", got)
	}
}

func TestTheUndoReminderRemainsTrueAfterKeepingAStoppedTurnsEdits(t *testing.T) {
	r := newUndoRig(t)
	r.turn("show the time")
	r.decide(wire.Undo{})
	*r.agent.stopAfterEdit = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.runner.Handle(ctx, wire.TurnSubmit{Text: "show the date"})
	select {
	case <-r.agent.edited:
	case <-time.After(hangGuard):
		t.Fatal("the agent did not finish its partial edit")
	}
	r.runner.Handle(ctx, wire.TurnStop{})
	r.runner.Wait()
	stopped := <-r.agent.requests
	r.decide(wire.Keep{})
	kept := filepath.Join(stopped.Workspace, "clock", "view", "main.go")
	data, err := os.ReadFile(kept)
	if err != nil || string(data) != "//\n//\n" {
		t.Fatalf("the stopped turn's edits were not kept: %q, %v", data, err)
	}
	*r.agent.stopAfterEdit = false
	want := strings.TrimSuffix(guidance.Prompt(), "The request follows.") +
		"The user undid changes from an earlier turn. Do not rely on what you remember writing or removing: inspect the current files on disk before making changes.\n\nThe request follows."
	if stopped.Guidance != want {
		t.Fatalf("the stopped turn received guidance %q, want %q", stopped.Guidance, want)
	}
	if got := r.turn("make it bigger"); got != want {
		t.Fatalf("after keeping a stopped turn's edits, guidance %q, want %q", got, want)
	}
	r.decide(wire.Keep{})
	if got := r.turn("change its color"); got != guidance.Prompt() {
		t.Fatalf("after the agent acknowledged the reminder, guidance %q, want the ordinary prompt", got)
	}
}
