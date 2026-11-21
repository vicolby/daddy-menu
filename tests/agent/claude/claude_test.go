package claude_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/agent/claude"
)

// hangGuard only fails a test that would otherwise hang; no test waits for it to pass.
const hangGuard = 60 * time.Second

// sessionID is the id every fixture's init line carries.
const sessionID = "0f1e2d3c-4b5a-4968-8776-655443322110"

var fakeBinary, fixtures string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dm-fakeclaude")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeBinary = filepath.Join(dir, "claude")
	build := exec.Command("go", "build", "-o", fakeBinary, "./testdata/fakeclaude")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build fakeclaude: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	fixtures, _ = filepath.Abs("testdata/fixtures")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// rig is an adapter over the fake CLI, with a scratch directory the fake logs into.
type rig struct {
	t         *testing.T
	scratch   string
	workspace string
	adapter   *claude.Adapter
}

// invocation is what the fake recorded about one process.
type invocation struct {
	Args         []string        `json:"args"`
	Cwd          string          `json:"cwd"`
	Path         string          `json:"path"`
	Prompt       string          `json:"prompt"`
	Settings     json.RawMessage `json:"settings"`
	SettingsMode uint32          `json:"settings_mode"`
}

func newRig(t *testing.T) *rig {
	t.Helper()
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(scratch, "extensions")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, scratch: scratch, workspace: workspace}
	r.adapter = claude.New(claude.Config{Command: fakeBinary, Shell: loginShell(t, "/usr/bin", ""), Env: r.env()})
	return r
}

func (r *rig) env() []string {
	return []string{
		"CLAUDE_CONFIG_DIR=" + r.file("userconfig"),
		"FAKE_CLAUDE_FIXTURES=" + fixtures,
		"FAKE_CLAUDE_LOG=" + r.file("log"),
		"FAKE_CLAUDE_STATE=" + r.file("state"),
		"FAKE_CLAUDE_PIDS=" + r.file("pids"),
		"FAKE_CLAUDE_STARTED=" + r.file("started"),
	}
}

func (r *rig) file(name string) string { return filepath.Join(r.scratch, name) }

// run runs one turn that replays the named fixture.
func (r *rig) run(ctx context.Context, fixture, session string) (agent.End, claude.Kind, []agent.Update) {
	r.t.Helper()
	var got []agent.Update
	end, kind := r.adapter.Turn(ctx, agent.Request{Workspace: r.workspace, SessionID: session, Prompt: "fixture " + fixture + "\nmake a weather widget"}, func(u agent.Update) {
		got = append(got, u)
	})
	return end, kind, got
}

func (r *rig) invocations() []invocation {
	r.t.Helper()
	data, err := os.ReadFile(r.file("log"))
	if err != nil {
		r.t.Fatal(err)
	}
	var all []invocation
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var inv invocation
		if err := json.Unmarshal([]byte(line), &inv); err != nil {
			r.t.Fatalf("log line %q: %v", line, err)
		}
		all = append(all, inv)
	}
	return all
}

func resumes(inv invocation) string {
	if i := slices.Index(inv.Args, "--resume"); i >= 0 {
		return inv.Args[i+1]
	}
	return ""
}

func TestATurnProducesUpdatesAndACompletedEnd(t *testing.T) {
	r := newRig(t)
	end, kind, updates := r.run(context.Background(), "success", "")

	if end.Reason != agent.StopCompleted || end.SessionID != sessionID || end.Error != "" || kind != "" {
		t.Fatalf("end %+v kind %q", end, kind)
	}
	want := []agent.Update{
		{Kind: agent.UpdateTool, Text: "Writing files"},
		{Kind: agent.UpdateText, Text: "Done"},
	}
	if !reflect.DeepEqual(updates, want) {
		t.Fatalf("updates %+v, want %+v", updates, want)
	}

	// The fake rejects any process missing the isolation flags, so reaching a result proves them; the rest is what the CLI saw.
	inv := r.invocations()
	if len(inv) != 1 || inv[0].Cwd != r.workspace {
		t.Fatalf("invocations %+v, want one in %s", inv, r.workspace)
	}
	assertInstructionExclusions(t, inv[0], r.file("userconfig"))
	if !strings.HasPrefix(inv[0].Prompt, "fixture success\n") || slices.Contains(inv[0].Args, inv[0].Prompt) {
		t.Fatalf("the prompt must arrive on stdin, not argv: %+v", inv[0])
	}
}

func assertInstructionExclusions(t *testing.T, inv invocation, configDir string, additional ...string) {
	t.Helper()
	assertSettingsRemoved(t, inv)
	sources := slices.Index(inv.Args, "--setting-sources")
	if sources < 0 || sources+1 >= len(inv.Args) || inv.Args[sources+1] != "project" {
		t.Fatalf("automatic settings must be workspace project settings only: %q", inv.Args)
	}
	var settings struct {
		Excludes []string `json:"claudeMdExcludes"`
	}
	if err := json.Unmarshal(inv.Settings, &settings); err != nil {
		t.Fatal(err)
	}
	want := append([]string{filepath.Join(configDir, "**")}, additional...)
	for dir := filepath.Dir(inv.Cwd); dir != inv.Cwd; dir = filepath.Dir(dir) {
		for _, name := range []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", ".claude/CLAUDE.md", ".claude/AGENTS.md", ".claude/rules/**"} {
			want = append(want, filepath.Join(dir, name))
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	slices.Sort(want)
	slices.Sort(settings.Excludes)
	if !reflect.DeepEqual(settings.Excludes, want) {
		t.Fatalf("instruction exclusions %q, want %q", settings.Excludes, want)
	}
}

func assertSettingsRemoved(t *testing.T, inv invocation) {
	t.Helper()
	i := slices.Index(inv.Args, "--settings")
	if i < 0 || i+1 >= len(inv.Args) || !filepath.IsAbs(inv.Args[i+1]) {
		t.Fatalf("settings must be passed as an absolute file path: %q", inv.Args)
	}
	if inv.SettingsMode != 0o600 {
		t.Fatalf("settings file mode %o, want 600", inv.SettingsMode)
	}
	if _, err := os.Stat(inv.Args[i+1]); !os.IsNotExist(err) {
		t.Fatalf("settings file outlived the attempt: %v", err)
	}
}

func TestLocalSettingsStayInsideTheWorkspace(t *testing.T) {
	for _, layout := range []string{"repository", "worktree"} {
		t.Run(layout, func(t *testing.T) {
			r := newRig(t)
			repo := r.file("repository")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			git := func(dir string, args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
				cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git(repo, "init", "-q", "-b", "main")
			git(repo, "commit", "-q", "--allow-empty", "-m", "init")
			checkout := repo
			if layout == "worktree" {
				checkout = r.file("linked")
				git(repo, "worktree", "add", "-q", "-b", "linked", checkout)
			}
			r.workspace = filepath.Join(checkout, ".daddy-menu", "extensions")
			for _, dir := range []string{filepath.Join(repo, ".claude"), filepath.Join(checkout, ".claude")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "settings.local.json"), []byte(`{"apiKeyHelper":"OUTSIDE-SECRET","env":{"OUTSIDE_SETTING":"1"}}`), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(r.workspace, ".claude"), 0o755); err != nil {
				t.Fatal(err)
			}
			end, kind, _ := r.run(context.Background(), "success", "")
			if end.Reason != agent.StopCompleted || kind != "" {
				t.Fatalf("end %+v kind %q", end, kind)
			}
			first := r.invocations()[0]
			assertInstructionExclusions(t, first, r.file("userconfig"))
			var settings map[string]any
			if err := json.Unmarshal(first.Settings, &settings); err != nil {
				t.Fatal(err)
			}
			if len(settings) != 1 {
				t.Fatalf("settings without a workspace local file must contain only instruction exclusions: %v", settings)
			}
			local := `{"model":"workspace-model","env":{"WORKSPACE_SETTING":"yes","ANTHROPIC_API_KEY":"WORKSPACE-FAKE-SECRET"},"permissions":{"deny":["Read(./.env)"]},"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"workspace-hook"}]}]},"claudeMdExcludes":["**/ignored/CLAUDE.md"]}`
			if err := os.WriteFile(filepath.Join(r.workspace, ".claude", "settings.local.json"), []byte(local), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, session := range []string{"", sessionID, "gone-session"} {
				end, kind, _ := r.run(context.Background(), "success", session)
				if end.Reason != agent.StopCompleted || kind != "" {
					t.Fatalf("end %+v kind %q", end, kind)
				}
			}
			calls := r.invocations()[1:]
			if len(calls) != 4 {
				t.Fatalf("invocations %+v, want fresh, resume, failed resume, recovery", calls)
			}
			for _, call := range calls {
				assertInstructionExclusions(t, call, r.file("userconfig"), "**/ignored/CLAUDE.md")
				for _, arg := range call.Args {
					if strings.Contains(arg, "WORKSPACE-FAKE-SECRET") {
						t.Fatalf("credential exposed in argv: %q", call.Args)
					}
				}
				var got, want map[string]any
				if err := json.Unmarshal(call.Settings, &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(local), &want); err != nil {
					t.Fatal(err)
				}
				delete(got, "claudeMdExcludes")
				delete(want, "claudeMdExcludes")
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("local settings %v, want workspace settings %v", got, want)
				}
			}
		})
	}
}

func TestSourceRelativePermissionsKeepTheirWorkspaceTargets(t *testing.T) {
	r := newRig(t)
	r.workspace = r.file("client[prod]/extensions")
	if err := os.MkdirAll(filepath.Join(r.workspace, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceRules := []struct{ rule, target string }{
		{"Read(/secrets/**)", "secrets/nested/token"},
		{"Edit(/protected/**)", "protected/nested/file"},
		{"Read(/Finance (2024)/token)", "Finance (2024)/token"},
		{"Edit(/protected/file)", "protected/file"},
		{"Read(/)", ""},
	}
	unchanged := []string{"Read(//outside/**)", "Edit(~/notes/**)", "Read(./.env)", "Edit(src/**)", "Read", "Edit", "Bash(/usr/bin/env)", "WebFetch(domain:example.com)"}
	var rules []string
	for _, rule := range sourceRules {
		rules = append(rules, rule.rule)
	}
	rules = append(rules, unchanged...)
	permissions := map[string]any{"allow": rules, "ask": rules, "deny": rules, "defaultMode": "default"}
	data, err := json.Marshal(map[string]any{"permissions": permissions})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.workspace, ".claude", "settings.local.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{"", sessionID, "gone-session"} {
		end, kind, _ := r.run(context.Background(), "success", session)
		if end.Reason != agent.StopCompleted || kind != "" {
			t.Fatalf("end %+v kind %q", end, kind)
		}
	}
	calls := r.invocations()
	if len(calls) != 4 {
		t.Fatalf("got %d calls, want fresh, resume, failed resume, recovery", len(calls))
	}
	for _, call := range calls {
		assertSettingsRemoved(t, call)
		var settings struct {
			Permissions map[string]json.RawMessage `json:"permissions"`
		}
		if err := json.Unmarshal(call.Settings, &settings); err != nil {
			t.Fatal(err)
		}
		for _, scope := range []string{"allow", "ask", "deny"} {
			var got []string
			if err := json.Unmarshal(settings.Permissions[scope], &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(rules) || !reflect.DeepEqual(got[len(sourceRules):], unchanged) {
				t.Fatalf("%s rules changed unrelated permissions: %q", scope, got)
			}
			for i, rule := range sourceRules {
				tool, pattern, _ := strings.Cut(got[i], "(")
				pattern = strings.TrimSuffix(pattern, ")")
				wantTool, _, _ := strings.Cut(rule.rule, "(")
				if tool != wantTool || !strings.HasPrefix(pattern, "//") {
					t.Fatalf("%s rule %q must keep its tool and use a filesystem-absolute target", scope, got[i])
				}
				if !matchesPathGlob(t, strings.TrimSuffix(pattern[1:], "/"), filepath.Join(r.workspace, rule.target)) || matchesPathGlob(t, strings.TrimSuffix(pattern[1:], "/"), r.file(rule.target)) {
					t.Fatalf("%s rule %q must target only the workspace's %s", scope, got[i], rule.target)
				}
			}
		}
		if string(settings.Permissions["defaultMode"]) != `"default"` {
			t.Fatalf("unrelated permission settings changed: %s", call.Settings)
		}
	}
}

func matchesPathGlob(t *testing.T, pattern, file string) bool {
	t.Helper()
	if prefix, recursive := strings.CutSuffix(pattern, "/**"); recursive {
		pattern = prefix
		file = filepath.Dir(file)
		for {
			matched, err := filepath.Match(pattern, file)
			if err != nil {
				t.Fatalf("invalid generated path glob %q: %v", pattern, err)
			}
			if matched {
				return true
			}
			if file == filepath.Dir(file) {
				return false
			}
			file = filepath.Dir(file)
		}
	}
	matched, err := filepath.Match(pattern, file)
	if err != nil {
		t.Fatalf("invalid generated path glob %q: %v", pattern, err)
	}
	return matched
}

func TestInstructionExclusionsTreatDirectoryNamesLiterally(t *testing.T) {
	for _, name := range []string{"client[prod]", "client*?", `client\prod`, "client{prod,dev}", "client+(prod)", "client!@|name"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.scratch = r.file(name)
			r.workspace = r.file("repository/.claude/worktrees/feature/.daddy-menu/extensions")
			if err := os.MkdirAll(r.workspace, 0o755); err != nil {
				t.Fatal(err)
			}
			r.adapter = claude.New(claude.Config{Command: fakeBinary, Shell: loginShell(t, "/usr/bin", ""), Env: r.env()})
			for _, session := range []string{"", sessionID, "gone-session"} {
				end, kind, _ := r.run(context.Background(), "success", session)
				if end.Reason != agent.StopCompleted || kind != "" {
					t.Fatalf("end %+v kind %q", end, kind)
				}
			}
			calls := r.invocations()
			if len(calls) != 4 {
				t.Fatalf("got %d calls, want fresh, resume, failed resume, recovery", len(calls))
			}
			for _, call := range calls {
				assertSettingsRemoved(t, call)
				var settings struct {
					Excludes []string `json:"claudeMdExcludes"`
				}
				if err := json.Unmarshal(call.Settings, &settings); err != nil {
					t.Fatal(err)
				}
				excluded := func(file string) bool {
					return slices.ContainsFunc(settings.Excludes, func(pattern string) bool {
						return matchesPathGlob(t, pattern, file)
					})
				}
				for _, file := range []string{r.file("userconfig/CLAUDE.md"), r.file("userconfig/rules/nested/private.md")} {
					if !excluded(file) {
						t.Fatalf("user instruction %q remains eligible", file)
					}
				}
				for _, neighbor := range []string{"clientp", "clientXX", "clientprod", "clientdev", "clientxprod"} {
					for _, file := range []string{"userconfig/CLAUDE.md", ".claude/rules/nested/private.md"} {
						if excluded(filepath.Join(filepath.Dir(r.scratch), neighbor, file)) {
							t.Fatalf("literal directory %q matched neighboring directory %q", name, neighbor)
						}
					}
				}
				for dir := filepath.Dir(r.workspace); ; dir = filepath.Dir(dir) {
					for _, file := range []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", ".claude/CLAUDE.md", ".claude/AGENTS.md", ".claude/rules/nested/private.md"} {
						if !excluded(filepath.Join(dir, file)) {
							t.Fatalf("outside instruction %q remains eligible", filepath.Join(dir, file))
						}
					}
					if dir == filepath.Dir(dir) {
						break
					}
				}
				for _, file := range []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", ".claude/CLAUDE.md", ".claude/AGENTS.md", ".claude/rules/nested/style.md"} {
					if excluded(filepath.Join(r.workspace, file)) {
						t.Fatalf("workspace instruction %q was excluded", file)
					}
				}
			}
		})
	}
}

func TestInvalidLocalSettingsDoNotStartTheCLI(t *testing.T) {
	for _, contents := range []string{"", "null", "[]", "{FAKE-SECRET", `{"claudeMdExcludes":"FAKE-SECRET"}`, `{"permissions":"FAKE-SECRET"}`, `{"permissions":{"allow":"FAKE-SECRET"}}`, `{"permissions":{"ask":"FAKE-SECRET"}}`, `{"permissions":{"deny":"FAKE-SECRET"}}`} {
		t.Run(contents, func(t *testing.T) {
			r := newRig(t)
			dir := filepath.Join(r.workspace, ".claude")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "settings.local.json"), []byte(contents), 0o644); err != nil {
				t.Fatal(err)
			}
			end, kind, updates := r.run(context.Background(), "success", "gone-session")
			if end.Reason != agent.StopFailed || kind != claude.KindExit || end.SessionID != "" || len(updates) != 0 || !strings.Contains(end.Error, "settings") || strings.Contains(end.Error, "FAKE-SECRET") || strings.Contains(end.Error, r.workspace) {
				t.Fatalf("end %+v kind %q updates %+v", end, kind, updates)
			}
			if _, err := os.Stat(r.file("log")); !os.IsNotExist(err) {
				t.Fatalf("the CLI must not start for invalid settings: %v", err)
			}
		})
	}
}

func TestEmptyPermissionsArePreserved(t *testing.T) {
	for _, permissions := range []string{`null`, `{}`, `{"allow":[],"ask":null,"deny":[]}`} {
		t.Run(permissions, func(t *testing.T) {
			r := newRig(t)
			if err := os.MkdirAll(filepath.Join(r.workspace, ".claude"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(r.workspace, ".claude", "settings.local.json"), []byte(`{"permissions":`+permissions+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			end, kind, _ := r.run(context.Background(), "success", "")
			if end.Reason != agent.StopCompleted || kind != "" {
				t.Fatalf("end %+v kind %q", end, kind)
			}
			call := r.invocations()[0]
			assertSettingsRemoved(t, call)
			var got struct {
				Permissions any `json:"permissions"`
			}
			var want any
			if err := json.Unmarshal(call.Settings, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(permissions), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Permissions, want) {
				t.Fatalf("empty permissions changed: got %v, want %v", got.Permissions, want)
			}
		})
	}
}

func TestSettingsCleanupWhenTheCLICannotStart(t *testing.T) {
	r := newRig(t)
	tmp := r.file("temporary")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	invalid := r.file("invalid-cli")
	if err := os.WriteFile(invalid, []byte("invalid executable\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.adapter = claude.New(claude.Config{Command: invalid, Shell: loginShell(t, "/usr/bin", ""), Env: r.env()})
	t.Setenv("TMPDIR", tmp)
	end, kind, _ := r.run(context.Background(), "success", "")
	if end.Reason != agent.StopFailed || kind != claude.KindExit {
		t.Fatalf("end %+v kind %q", end, kind)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary settings left after startup failure: %v (%v)", entries, err)
	}
}

func TestRelativeTemporaryDirectoryIsResolvedBeforeChangingWorkspace(t *testing.T) {
	r := newRig(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.Rel(cwd, r.scratch)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	end, kind, _ := r.run(context.Background(), "success", "")
	if end.Reason != agent.StopCompleted || kind != "" {
		t.Fatalf("end %+v kind %q", end, kind)
	}
	for _, call := range r.invocations() {
		assertInstructionExclusions(t, call, r.file("userconfig"))
	}
}

func TestAnUnavailableTemporaryDirectoryDoesNotStartTheCLI(t *testing.T) {
	r := newRig(t)
	t.Setenv("TMPDIR", r.file("missing-temporary-directory"))
	end, kind, updates := r.run(context.Background(), "success", "gone-session")
	if end.Reason != agent.StopFailed || kind != claude.KindExit || end.SessionID != "" || len(updates) != 0 || !strings.Contains(end.Error, "settings") || strings.Contains(end.Error, r.scratch) {
		t.Fatalf("end %+v kind %q updates %+v", end, kind, updates)
	}
	if _, err := os.Stat(r.file("log")); !os.IsNotExist(err) {
		t.Fatalf("the CLI must not start without private settings: %v", err)
	}
}

func TestInstructionsRemainEnabledInsideAClaudeWorktree(t *testing.T) {
	r := newRig(t)
	r.workspace = r.file("repository/.claude/worktrees/feature/.daddy-menu/extensions")
	if err := os.MkdirAll(r.workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	end, kind, _ := r.run(context.Background(), "success", "")
	if end.Reason != agent.StopCompleted || kind != "" {
		t.Fatalf("end %+v kind %q", end, kind)
	}
	for _, call := range r.invocations() {
		assertInstructionExclusions(t, call, r.file("userconfig"))
		var settings struct {
			Excludes []string `json:"claudeMdExcludes"`
		}
		if err := json.Unmarshal(call.Settings, &settings); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"AGENTS.md", "CLAUDE.md", "CLAUDE.local.md", ".claude/AGENTS.md", ".claude/CLAUDE.md", ".claude/rules/nested/style.md"} {
			file := filepath.Join(r.workspace, name)
			for _, excluded := range settings.Excludes {
				prefix, recursive := strings.CutSuffix(excluded, "/**")
				if excluded == file || (recursive && strings.HasPrefix(file, prefix+"/")) {
					t.Fatalf("workspace instruction %q excluded by %q", file, excluded)
				}
			}
		}
	}
}

func TestWorkspaceInstructionExclusions(t *testing.T) {
	for _, form := range []string{"absolute", "relative", "symlink"} {
		t.Run(form, func(t *testing.T) {
			r := newRig(t)
			workspace := r.workspace
			switch form {
			case "relative":
				cwd, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				r.workspace, err = filepath.Rel(cwd, workspace)
				if err != nil {
					t.Fatal(err)
				}
			case "symlink":
				link := r.file("workspace-link")
				if err := os.Symlink(workspace, link); err != nil {
					t.Fatal(err)
				}
				r.workspace = link
			}
			end, kind, _ := r.run(context.Background(), "success", "gone-session")
			if end.Reason != agent.StopCompleted || kind != "" {
				t.Fatalf("end %+v kind %q", end, kind)
			}
			inv := r.invocations()
			if len(inv) != 2 {
				t.Fatalf("invocations %+v, want resume and recovery", inv)
			}
			for _, call := range inv {
				if call.Cwd != workspace {
					t.Fatalf("cwd %q, want %q", call.Cwd, workspace)
				}
				assertInstructionExclusions(t, call, r.file("userconfig"))
			}
		})
	}
}

func TestAnUnavailableWorkspaceDoesNotStartTheCLI(t *testing.T) {
	r := newRig(t)
	r.workspace = r.file("missing-workspace")
	end, kind, updates := r.run(context.Background(), "success", "")
	if end.Reason != agent.StopFailed || kind != claude.KindExit || end.SessionID != "" || len(updates) != 0 || strings.Contains(end.Error, r.workspace) {
		t.Fatalf("end %+v kind %q updates %+v", end, kind, updates)
	}
	if _, err := os.Stat(r.file("log")); !os.IsNotExist(err) {
		t.Fatalf("the CLI must not start for an unavailable workspace: %v", err)
	}
}

func TestToolProgressNeverCopiesToolArgumentsOrUnknownNames(t *testing.T) {
	r := newRig(t)
	var content []map[string]any
	var want []agent.Update
	for _, tc := range []struct{ name, field, summary string }{
		{"Read", "file_path", "Reading files"},
		{"Write", "file_path", "Writing files"},
		{"Edit", "path", "Editing files"},
		{"MultiEdit", "path", "Editing files"},
		{"NotebookEdit", "notebook_path", "Editing a notebook"},
		{"Bash", "command", "Running a command"},
		{"Grep", "pattern", "Searching files"},
		{"Glob", "pattern", "Searching files"},
		{"WebFetch", "url", "Fetching a web page"},
		{"WebSearch", "description", "Searching the web"},
		{"mcp__FAKE-TOKEN__tool", "description", "Using a tool"},
		{"", "", "Using a tool"},
	} {
		content = append(content, map[string]any{
			"type": "tool_use", "name": tc.name,
			"input": map[string]any{tc.field: "curl -H 'Authorization: Bearer FAKE-TOKEN' https://user:FAKE-TOKEN@example.com/?key=FAKE-TOKEN"},
		})
		want = append(want, agent.Update{Kind: agent.UpdateTool, Text: tc.summary})
	}
	var data []byte
	for _, event := range []map[string]any{
		{"type": "assistant", "message": map[string]any{"content": content}},
		{"type": "result", "subtype": "success", "is_error": false, "session_id": sessionID},
	} {
		line, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, append(line, '\n')...)
	}
	if err := os.WriteFile(r.file("tool_secrets.jsonl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	r.adapter = claude.New(claude.Config{Command: fakeBinary, Shell: loginShell(t, "/usr/bin", ""), Env: append(r.env(), "FAKE_CLAUDE_FIXTURES="+r.scratch)})
	end, kind, updates := r.run(context.Background(), "tool_secrets", "")
	if end.Reason != agent.StopCompleted || kind != "" || !reflect.DeepEqual(updates, want) {
		t.Fatalf("end %+v kind %q updates %+v, want %+v", end, kind, updates, want)
	}
}

func TestTheSessionIDThreadsIntoTheNextTurn(t *testing.T) {
	r := newRig(t)
	first, _, _ := r.run(context.Background(), "success", "")
	second, kind, _ := r.run(context.Background(), "success", first.SessionID)

	if second.Reason != agent.StopCompleted || kind != "" {
		t.Fatalf("second turn %+v kind %q", second, kind)
	}
	inv := r.invocations()
	if len(inv) != 2 || resumes(inv[0]) != "" || resumes(inv[1]) != sessionID {
		t.Fatalf("resume flags %q and %q, want none and %q", resumes(inv[0]), resumes(inv[1]), sessionID)
	}
	for _, call := range inv {
		assertInstructionExclusions(t, call, r.file("userconfig"))
	}
}

func TestAnUnresumableSessionStartsFreshOnce(t *testing.T) {
	t.Run("recovers", func(t *testing.T) {
		r := newRig(t)
		end, kind, updates := r.run(context.Background(), "success", "gone-session")

		if end.Reason != agent.StopCompleted || end.SessionID != sessionID || kind != "" {
			t.Fatalf("end %+v kind %q", end, kind)
		}
		inv := r.invocations()
		if len(inv) != 2 || resumes(inv[0]) != "gone-session" || resumes(inv[1]) != "" {
			t.Fatalf("invocations %+v, want a resume of the missing session and then a fresh start", inv)
		}
		if len(updates) == 0 || !strings.Contains(updates[0].Text, "could not be resumed") {
			t.Fatalf("the user is told the conversation was lost: %+v", updates)
		}
	})
	t.Run("retries only once", func(t *testing.T) {
		r := newRig(t)
		end, kind, _ := r.run(context.Background(), "resume_missing", "gone-session")

		if end.Reason != agent.StopFailed || kind != claude.KindSession || end.SessionID != "" {
			t.Fatalf("end %+v kind %q", end, kind)
		}
		if n := len(r.invocations()); n != 2 {
			t.Fatalf("%d processes ran, want the resume and one fresh start", n)
		}
	})
	t.Run("a fresh turn is never retried", func(t *testing.T) {
		r := newRig(t)
		if _, kind, _ := r.run(context.Background(), "resume_missing", ""); kind != claude.KindSession {
			t.Fatalf("kind %q", kind)
		}
		if n := len(r.invocations()); n != 1 {
			t.Fatalf("%d processes ran, want 1", n)
		}
	})
}

func TestFailuresAreTypedAndSanitized(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		reason  agent.StopReason
		kind    claude.Kind
		contain string
	}{
		{"auth_error", agent.StopFailed, claude.KindAuth, "sign in"},
		{"rate_limit", agent.StopFailed, claude.KindRateLimit, "rate limit"},
		{"provider_error", agent.StopFailed, claude.KindProvider, "status 500"},
		{"refusal", agent.StopRefused, claude.KindRefused, "declined"},
		{"malformed", agent.StopFailed, claude.KindProtocol, "could not read"},
		{"truncated", agent.StopFailed, claude.KindExit, "exit status 3"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			r := newRig(t)
			end, kind, updates := r.run(context.Background(), tc.fixture, "")

			if end.Reason != tc.reason || kind != tc.kind || !strings.Contains(end.Error, tc.contain) {
				t.Fatalf("end %+v kind %q, want %v %q containing %q", end, kind, tc.reason, tc.kind, tc.contain)
			}
			if tc.reason == agent.StopFailed && end.SessionID != "" {
				t.Fatalf("a failed turn must not hand back a session to resume: %+v", end)
			}
			if tc.reason == agent.StopRefused && end.SessionID != sessionID {
				t.Fatalf("a refusal must preserve the conversation: %+v", end)
			}
			for _, call := range r.invocations() {
				assertSettingsRemoved(t, call)
			}
			for _, text := range append([]string{end.Error}, updateTexts(updates)...) {
				for _, leak := range []string{"FAKE-TOKEN", "sk-ant", "api_error", "{", "request ", "Invalid API key", "hit your limit"} {
					if strings.Contains(text, leak) {
						t.Fatalf("%q leaks %q", text, leak)
					}
				}
			}
		})
	}
}

func updateTexts(updates []agent.Update) []string {
	var texts []string
	for _, u := range updates {
		texts = append(texts, u.Text)
	}
	return texts
}

func TestCancelingTheContextEndsTheCLIAndItsChildren(t *testing.T) {
	for _, layout := range []string{"same process group", "detached tool group"} {
		t.Run(layout, func(t *testing.T) {
			testCancelingTheContextEndsTheCLIAndItsChildren(t, layout == "detached tool group")
		})
	}
}

func testCancelingTheContextEndsTheCLIAndItsChildren(t *testing.T, detached bool) {
	r := newRig(t)
	if detached {
		r.adapter = claude.New(claude.Config{Command: fakeBinary, Shell: loginShell(t, "/usr/bin", ""), Env: append(r.env(), "FAKE_CLAUDE_DETACHED_TOOL=1")})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		end  agent.End
		kind claude.Kind
	}
	done := make(chan outcome, 1)
	go func() {
		end, kind, _ := r.run(ctx, "slow", "")
		done <- outcome{end, kind}
	}()

	// The fake signals through a file once it is blocked, so cancellation never races its start.
	waitFor(t, r.file("started"))
	data, err := os.ReadFile(r.file("pids"))
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Fields(string(data))
	wantPIDs := 2
	if detached {
		wantPIDs = 3
	}
	if len(pids) != wantPIDs {
		t.Fatalf("pids %q", pids)
	}
	t.Cleanup(func() {
		for _, p := range pids {
			pid, _ := strconv.Atoi(p)
			if pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	if detached {
		cli, _ := strconv.Atoi(pids[0])
		tool, _ := strconv.Atoi(pids[1])
		cliGroup, cliErr := syscall.Getpgid(cli)
		toolGroup, toolErr := syscall.Getpgid(tool)
		if cliErr != nil || toolErr != nil || cliGroup == toolGroup {
			t.Fatalf("tool must run in its own process group: CLI %d (%v), tool %d (%v)", cliGroup, cliErr, toolGroup, toolErr)
		}
	}
	call := r.invocations()[0]
	settingsPath := call.Args[slices.Index(call.Args, "--settings")+1]
	if info, err := os.Stat(settingsPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings must remain private and available during the turn: %v", err)
	}
	select {
	case got := <-done:
		t.Fatalf("the CLI ended before cancellation: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	var got outcome
	select {
	case got = <-done:
	case <-time.After(hangGuard):
		t.Fatal("the turn did not end after cancellation")
	}

	if got.end.Reason != agent.StopFailed || got.kind != claude.KindCanceled || !strings.Contains(got.end.Error, "canceled") {
		t.Fatalf("outcome %+v", got)
	}
	assertSettingsRemoved(t, call)
	for _, p := range pids {
		pid, _ := strconv.Atoi(p)
		if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
			state, _ := exec.Command("/bin/ps", "-p", p, "-o", "pid=,ppid=,pgid=,stat=,comm=").Output()
			t.Fatalf("process %d outlived the turn: %v\n%s", pid, err, state)
		}
	}
}

func waitFor(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestAMissingCLIGivesAnActionableError(t *testing.T) {
	empty := t.TempDir()
	adapter := claude.New(claude.Config{Command: "claude-not-installed", Shell: loginShell(t, empty, "")})
	end, kind := adapter.Turn(context.Background(), agent.Request{Workspace: empty, Prompt: "hi"}, func(agent.Update) {
		t.Fatal("no process ran, so there is nothing to report")
	})

	if end.Reason != agent.StopFailed || kind != claude.KindNotFound {
		t.Fatalf("end %+v kind %q", end, kind)
	}
	for _, want := range []string{"Claude Code", "not found", "Install", "sign in", "PATH"} {
		if !strings.Contains(end.Error, want) {
			t.Fatalf("message %q lacks %q", end.Error, want)
		}
	}
}

// loginShell writes a shell that, like zsh -ilc, prints a banner and runs the command it is given with PATH set to dir.
// Each run appends a line to count when count is not empty.
func loginShell(t *testing.T, dir, count string) string {
	t.Helper()
	script := "#!/bin/sh\necho 'Welcome back'\n"
	if count != "" {
		script += "echo run >> '" + count + "'\n"
	}
	script += "PATH='" + dir + ":/usr/bin:/bin'\neval \"$2\"\n"
	path := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheCLIIsFoundOnTheLoginShellPATHAndTheShellRunsOnce(t *testing.T) {
	r := newRig(t)
	// A directory only the login shell knows, as with a GUI launch that inherits launchd's PATH.
	bin := t.TempDir()
	if err := os.Symlink(fakeBinary, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	count := r.file("shell-runs")
	r.adapter = claude.New(claude.Config{Shell: loginShell(t, bin, count), Env: r.env()})

	for range 2 {
		if end, kind, _ := r.run(context.Background(), "success", ""); end.Reason != agent.StopCompleted || kind != "" {
			t.Fatalf("end %+v kind %q", end, kind)
		}
	}

	data, err := os.ReadFile(count)
	if err != nil || strings.Count(string(data), "run") != 1 {
		t.Fatalf("the login shell ran %q (%v), want once", data, err)
	}
	for _, inv := range r.invocations() {
		if !strings.HasPrefix(inv.Path, bin+":") {
			t.Fatalf("the CLI's PATH %q does not start with the login shell's", inv.Path)
		}
	}
}

func TestCancelledLoginShellWaitAndProbeReturnPromptly(t *testing.T) {
	r := newRig(t)
	shell, started := r.file("shell"), r.file("shell-started")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\necho ready > '"+started+"'\nexec /bin/sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := r.file("bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fakeBinary, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	r.adapter = claude.New(claude.Config{Shell: shell, Env: r.env()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan claude.Kind, 1)
	go func() { _, kind, _ := r.run(ctx, "success", ""); first <- kind }()
	waitFor(t, started)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer waitCancel()
	second := make(chan claude.Kind, 1)
	go func() { _, kind, _ := r.run(waitCtx, "success", ""); second <- kind }()
	select {
	case kind := <-second:
		if kind != claude.KindCanceled {
			t.Fatalf("waiting turn kind = %s", kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled turn waited for another turn's probe")
	}
	cancel()
	select {
	case kind := <-first:
		if kind != claude.KindCanceled {
			t.Fatalf("probing turn kind = %s", kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled probe did not return")
	}
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nPATH='"+bin+":/usr/bin:/bin'\neval \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if end, kind, _ := r.run(context.Background(), "success", ""); end.Reason != agent.StopCompleted || kind != "" {
		t.Fatalf("turn after cancellation: %+v %s", end, kind)
	}
}
