package claude_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/agent/claude"
)

// Opt in with DADDY_MENU_TEST_CLAUDE=/absolute/path/to/claude. The real CLI
// sends requests to a local provider; no account or model inference is used.
func TestRealCLIInstructionExclusionsTreatDirectoryNamesLiterally(t *testing.T) {
	command := os.Getenv("DADDY_MENU_TEST_CLAUDE")
	if command == "" {
		t.Skip("set DADDY_MENU_TEST_CLAUDE to run the real CLI regression")
	}
	for _, name := range []string{"clientplain", "client[prod]"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			repo := r.file(name + "/repo")
			workspace := filepath.Join(repo, ".claude/worktrees/x/.daddy-menu/extensions")
			config := r.file(name + "/config")
			for _, fixture := range []struct{ file, marker string }{
				{filepath.Join(config, "CLAUDE.md"), "USER_INSTRUCTION_FORBIDDEN_81729"},
				{filepath.Join(config, "rules/private.md"), "USER_RULE_FORBIDDEN_81729"},
				{filepath.Join(repo, "CLAUDE.md"), "ANCESTOR_INSTRUCTION_FORBIDDEN_81729"},
				{filepath.Join(repo, ".claude/rules/private.md"), "ANCESTOR_RULE_FORBIDDEN_81729"},
				{filepath.Join(workspace, "CLAUDE.md"), "WORKSPACE_INSTRUCTION_REQUIRED_81729"},
				{filepath.Join(workspace, ".claude/rules/nested/style.md"), "WORKSPACE_RULE_REQUIRED_81729"},
			} {
				if err := os.MkdirAll(filepath.Dir(fixture.file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fixture.file, []byte(fixture.marker), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			requests := make(chan string, 64)
			provider := localProvider(t, requests)
			a := claude.New(claude.Config{Command: command, Shell: loginShell(t, "/usr/bin:/bin", ""), Env: []string{
				"HOME=" + r.scratch,
				"TMPDIR=" + r.scratch,
				"CLAUDE_CONFIG_DIR=" + config,
				"ANTHROPIC_BASE_URL=" + provider.URL,
				"ANTHROPIC_API_KEY=sk-ant-disposable-local-test",
				"ANTHROPIC_AUTH_TOKEN=",
				"CLAUDE_CODE_OAUTH_TOKEN=",
				"CLAUDECODE=",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
				"DISABLE_AUTOUPDATER=1",
				"DISABLE_TELEMETRY=1",
				"DISABLE_ERROR_REPORTING=1",
				"API_MAX_RETRIES=0",
			}})
			ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
			defer cancel()
			end, kind := a.Turn(ctx, agent.Request{Workspace: workspace, Prompt: "Reply with a short greeting."}, func(agent.Update) {})
			if end.Reason != agent.StopCompleted || kind != "" || end.SessionID == "" {
				t.Fatalf("real CLI end %+v, kind %q", end, kind)
			}
			close(requests)
			var sent strings.Builder
			for request := range requests {
				sent.WriteString(request)
			}
			for _, marker := range []string{"USER_INSTRUCTION_FORBIDDEN_81729", "USER_RULE_FORBIDDEN_81729", "ANCESTOR_INSTRUCTION_FORBIDDEN_81729", "ANCESTOR_RULE_FORBIDDEN_81729"} {
				if strings.Contains(sent.String(), marker) {
					t.Errorf("real CLI sent excluded instruction %s to the provider", marker)
				}
			}
			for _, marker := range []string{"WORKSPACE_INSTRUCTION_REQUIRED_81729", "WORKSPACE_RULE_REQUIRED_81729"} {
				if !strings.Contains(sent.String(), marker) {
					t.Errorf("real CLI omitted workspace instruction %s from provider requests", marker)
				}
			}
		})
	}
}

// localProvider answers the CLI's model requests with a fixed reply and hands each request body to requests.
func localProvider(t *testing.T, requests chan<- string) *httptest.Server {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/count_tokens") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":100}`)
			return
		}
		if !strings.HasSuffix(req.URL.Path, "/messages") {
			http.NotFound(w, req)
			return
		}
		var body json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		requests <- string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []struct{ name, data string }{
			{"message_start", `{"type":"message_start","message":{"id":"msg_local","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":100,"output_tokens":0}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Completed."}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.name, event.data)
		}
	}))
	t.Cleanup(provider.Close)
	return provider
}

// Opt in with DADDY_MENU_TEST_CLAUDE=/absolute/path/to/claude, as above.
// The login itself is the OS keychain's and is checked by hand against a real account: docs/development.md says how.
func TestRealCLIKeepsSessionStateUnderTheStateDir(t *testing.T) {
	command := os.Getenv("DADDY_MENU_TEST_CLAUDE")
	if command == "" {
		t.Skip("set DADDY_MENU_TEST_CLAUDE to run the real CLI regression")
	}
	r := newRig(t)
	home, userConfig, state := r.file("home"), r.file("home/.claude"), r.file("daddy-menu/agents/claude")
	requests := make(chan string, 64)
	provider := localProvider(t, requests)
	a := claude.New(claude.Config{Command: command, Shell: loginShell(t, "/usr/bin:/bin", ""), StateDir: state, Env: []string{
		"HOME=" + home,
		"TMPDIR=" + r.scratch,
		"CLAUDE_CONFIG_DIR=",
		"ANTHROPIC_BASE_URL=" + provider.URL,
		"ANTHROPIC_API_KEY=sk-ant-disposable-local-test",
		"ANTHROPIC_AUTH_TOKEN=",
		"CLAUDE_CODE_OAUTH_TOKEN=",
		"CLAUDECODE=",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
		"DISABLE_TELEMETRY=1",
		"DISABLE_ERROR_REPORTING=1",
		"API_MAX_RETRIES=0",
	}})
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	end, kind := a.Turn(ctx, agent.Request{Workspace: r.workspace, Prompt: "Reply with a short greeting."}, func(agent.Update) {})
	if end.Reason != agent.StopCompleted || kind != "" || end.SessionID == "" {
		t.Fatalf("real CLI end %+v, kind %q", end, kind)
	}
	if got := transcripts(t, state); len(got) != 1 || filepath.Base(got[0]) != end.SessionID+".jsonl" {
		t.Fatalf("the transcript of session %s is not under the state dir: %q", end.SessionID, got)
	}
	if got := transcripts(t, userConfig); len(got) != 0 {
		t.Fatalf("the real CLI left transcripts in the user's Claude dir: %q", got)
	}

	// A later turn resumes the conversation from the same state dir.
	end, kind = a.Turn(ctx, agent.Request{Workspace: r.workspace, SessionID: end.SessionID, Prompt: "And again."}, func(agent.Update) {})
	if end.Reason != agent.StopCompleted || kind != "" {
		t.Fatalf("the second turn: end %+v, kind %q", end, kind)
	}
	if got := transcripts(t, userConfig); len(got) != 0 {
		t.Fatalf("the second turn left transcripts in the user's Claude dir: %q", got)
	}
}
