package turn_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/changesession/snapshot"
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
		Sessions:  snapshot.Adapter{Store: filepath.Join(scratch, "snapshots")},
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
