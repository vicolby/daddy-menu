package turn_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

func TestTurnOutcomeIgnoresAgentProseAndUsesFinalDiskState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		script  []string
		outcome uint8
		changes []wire.ChangeEntry
	}{
		{
			name:    "claims an extension without creating it",
			script:  []string{"text I created the weather extension"},
			outcome: wire.OutcomeChangedNothing,
			changes: []wire.ChangeEntry{},
		},
		{
			name:    "denies a real edit",
			script:  []string{"write weather/view/main.go package main", "text I changed nothing"},
			outcome: wire.OutcomeChanged,
			changes: []wire.ChangeEntry{extension("weather", wire.ChangeCreated)},
		},
		{
			name:    "reverts its own edit",
			script:  []string{"write weather/main.go temporary", "remove weather", "text I created weather"},
			outcome: wire.OutcomeChangedNothing,
			changes: []wire.ChangeEntry{},
		},
		{
			name:    "fails without editing",
			script:  []string{"fail budget exhausted"},
			outcome: wire.OutcomeFailed,
			changes: []wire.ChangeEntry{},
		},
		{
			name:    "refuses after a partial edit",
			script:  []string{"write weather/main.go partial", "refuse cannot finish"},
			outcome: wire.OutcomeFailed,
			changes: []wire.ChangeEntry{extension("weather", wire.ChangeCreated)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			before := tree(t, r.workspace)
			got := r.turn(tc.script...)
			if got.Outcome != tc.outcome || !reflect.DeepEqual(got.Changes, tc.changes) {
				t.Fatalf("result %+v, want outcome %d and changes %+v", got, tc.outcome, tc.changes)
			}
			changed := len(tc.changes) > 0
			if got.CanKeep != changed || got.CanUndo != changed {
				t.Fatalf("actions do not match disk changes: %+v", got)
			}
			if changed {
				if reflect.DeepEqual(tree(t, r.workspace), before) {
					t.Fatal("reported changes without changing disk")
				}
				if got := r.action(wire.Undo{}); !got.Ok {
					t.Fatalf("undo: %+v", got)
				}
			}
			if after := tree(t, r.workspace); !reflect.DeepEqual(after, before) {
				t.Fatalf("workspace after turn and undo: %v, want %v", after, before)
			}
		})
	}
}

func TestUnavailableWorkspaceRefusesBeforeStartingAgentAndCanRetry(t *testing.T) {
	r := newRig(t)
	backup := r.sentinel("workspace-backup")
	if err := os.Rename(r.workspace, backup); err != nil {
		t.Fatal(err)
	}
	ran := r.sentinel("agent-started")
	r.submit("signal " + ran)
	if got := r.nextStatus(); got.State != wire.TurnRefused || !strings.Contains(got.Detail, "no such file or directory") {
		t.Fatalf("workspace refusal: %+v", got)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("agent started despite workspace refusal: %v", err)
	}
	if _, err := os.Stat(r.sentinel("snapshots")); !os.IsNotExist(err) {
		t.Fatalf("snapshot store created despite workspace refusal: %v", err)
	}
	if err := os.Rename(backup, r.workspace); err != nil {
		t.Fatal(err)
	}
	if got := r.turn("write weather/main.go retry"); got.Outcome != wire.OutcomeChanged {
		t.Fatalf("turn after restoring workspace: %+v", got)
	}
	if got := r.action(wire.Undo{}); !got.Ok {
		t.Fatalf("undo after retry: %+v", got)
	}
}
