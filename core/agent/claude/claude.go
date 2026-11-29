// Package claude is the agent adapter for the Claude Code CLI.
// It runs one print-mode process per attempt with streaming JSON output and translates the stream to the agent seam.
// It hides argv construction, environment isolation, stream parsing, session id threading, recovery from an unresumable session,
// and the mapping of failures to typed messages that carry no provider payload or credential.
//
// The fake CLI replays protocol fixtures from tests/agent/claude/testdata/fixtures;
// that directory's README records their provenance.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/runtimedeps"
	"github.com/vicolby/daddy-menu/core/shellpath"
)

// Config configures an Adapter. Every field is optional.
type Config struct {
	// Command is the CLI to run. A bare name is looked up on the login shell's PATH. It defaults to "claude".
	Command string
	// Shell is the login shell asked for PATH. It defaults to $SHELL, then /bin/zsh.
	Shell string
	// StateDir is where the CLI keeps what it writes while it works: session transcripts and its own configuration file.
	// The CLI reuses the user's existing login, which lives in the OS keychain, without a new sign-in and without a copy of it.
	// When empty, the CLI keeps that state in the user's own configuration directory.
	StateDir string
	// Env is extra KEY=VALUE environment for the CLI process.
	Env []string
}

// Adapter drives the Claude Code CLI. Use New.
type Adapter struct {
	cfg       Config
	path      string
	pathReady bool
	pathGate  chan struct{}
}

var _ agent.Agent = (*Adapter)(nil)

// New returns an Adapter. The first completed login-shell PATH result is cached.
func New(cfg Config) *Adapter {
	if cfg.Command == "" {
		cfg.Command = runtimedeps.Claude.Command
	}
	if cfg.Shell == "" {
		cfg.Shell = os.Getenv("SHELL")
	}
	if cfg.Shell == "" {
		cfg.Shell = "/bin/zsh"
	}
	return &Adapter{cfg: cfg, pathGate: make(chan struct{}, 1)}
}

// killDelay bounds how long Run waits for the process's pipes to close after it is killed.
const killDelay = 2 * time.Second

// Run implements agent.Agent.
func (a *Adapter) Run(ctx context.Context, req agent.Request, updates func(agent.Update)) agent.End {
	end, _ := a.Turn(ctx, req, updates)
	return end
}

// Turn is Run, and also reports the kind of failure, which is the zero Kind when the turn completed.
//
// A session id the CLI cannot resume is dropped and the turn runs once more without it, so that a conversation
// lost on the CLI's side costs the user context, not the turn. The retry happens once and only for that failure.
func (a *Adapter) Turn(ctx context.Context, req agent.Request, updates func(agent.Update)) (agent.End, Kind) {
	end, kind := a.attempt(ctx, req, updates)
	if kind == KindSession && req.SessionID != "" {
		updates(agent.Update{Kind: agent.UpdateText, Text: "The earlier conversation could not be resumed, so this turn starts a new one."})
		req.SessionID = ""
		return a.attempt(ctx, req, updates)
	}
	return end, kind
}

func (a *Adapter) attempt(ctx context.Context, req agent.Request, updates func(agent.Update)) (agent.End, Kind) {
	path := a.searchPath(ctx)
	if ctx.Err() != nil {
		return failed(KindCanceled, message(KindCanceled))
	}
	bin, err := lookPath(a.cfg.Command, path)
	if err != nil {
		return failed(KindNotFound, message(KindNotFound))
	}
	workspace, err := filepath.Abs(req.Workspace)
	if err == nil {
		workspace, err = filepath.EvalSymlinks(workspace)
	}
	if err != nil {
		return failed(KindExit, "could not open the extension workspace.")
	}
	settings, err := turnSettings(a.configDirs(), workspace)
	if err != nil {
		return failed(KindExit, "could not read the extension workspace's local Claude Code settings.")
	}
	tmpDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return failed(KindExit, "could not prepare private Claude Code settings.")
	}
	settingsFile, err := os.CreateTemp(tmpDir, "daddy-menu-claude-*.json")
	if err != nil {
		return failed(KindExit, "could not prepare private Claude Code settings.")
	}
	defer os.Remove(settingsFile.Name())
	_, writeErr := settingsFile.WriteString(settings)
	closeErr := settingsFile.Close()
	if writeErr != nil || closeErr != nil {
		return failed(KindExit, "could not prepare private Claude Code settings.")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args(settingsFile.Name(), req.SessionID, req.Guidance)...)
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), "PATH="+path)
	cmd.Env = append(cmd.Env, a.cfg.Env...)
	if a.cfg.StateDir != "" {
		if err := os.MkdirAll(a.cfg.StateDir, 0o700); err != nil {
			return failed(KindExit, "could not prepare the Claude Code state directory.")
		}
		cmd.Env = append(cmd.Env, a.stateEnv()...)
	}
	// Tools can start their own process groups, so cancellation also follows descendants.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killProcessTree(cmd.Process.Pid) }
	cmd.WaitDelay = killDelay
	// The user's text goes in on stdin, so it is neither parsed as a flag nor visible in the process list.
	cmd.Stdin = strings.NewReader(req.Prompt)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return failed(KindExit, "could not start Claude Code: "+errText(err))
	}
	if err := cmd.Start(); err != nil {
		return failed(KindExit, "could not start Claude Code: "+errText(err))
	}

	var s stream
	s.read(stdout, updates)
	if s.unreadable {
		// A process that is still talking cannot be waited for.
		cancel()
	}
	waitErr := cmd.Wait()

	switch {
	case ctx.Err() != nil:
		return failed(KindCanceled, message(KindCanceled))
	case s.unreadable:
		return failed(KindProtocol, message(KindProtocol))
	case s.result == nil:
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			return failed(KindExit, fmt.Sprintf("Claude Code exited before finishing (exit status %d).", exit.ExitCode()))
		}
		return failed(KindExit, "Claude Code ended its output without finishing.")
	case s.result.StopReason == "refusal":
		return agent.End{Reason: agent.StopRefused, SessionID: s.sessionID, Error: message(KindRefused)}, KindRefused
	case s.result.IsError:
		kind, msg := classify(s.result, s.apiError)
		return failed(kind, msg)
	}
	return agent.End{Reason: agent.StopCompleted, SessionID: s.sessionID}, ""
}

// searchPath is the PATH the CLI is looked up on and runs with.
func (a *Adapter) searchPath(ctx context.Context) string {
	select {
	case a.pathGate <- struct{}{}:
		defer func() { <-a.pathGate }()
	case <-ctx.Done():
		return ""
	}
	if ctx.Err() != nil {
		return ""
	}
	if !a.pathReady {
		path := shellpath.Resolve(ctx, a.cfg.Shell)
		if ctx.Err() != nil {
			return ""
		}
		a.path, a.pathReady = path, true
	}
	return a.path
}

// lookupEnv is the CLI process's value for key before the adapter's own state variables: the adapter's Env, then the core's.
func (a *Adapter) lookupEnv(key string) (string, bool) {
	for _, kv := range slices.Backward(a.cfg.Env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v, true
		}
	}
	return os.LookupEnv(key)
}

// stateEnv moves the CLI's state to StateDir and leaves its login where it is.
//
// The CLI keeps its login in the OS keychain in an item named after its configuration directory, so moving the directory
// alone would sign the user out. CLAUDE_SECURESTORAGE_CONFIG_DIR names the directory whose login to use, independently
// of CLAUDE_CONFIG_DIR: empty names the default one, and any other value names the item the CLI would use for a
// CLAUDE_CONFIG_DIR of that value. The user's own choice of either variable therefore keeps selecting the same login.
// This variable is not in the CLI's documentation, so the real-CLI test and docs/development.md record how it was found.
func (a *Adapter) stateEnv() []string {
	env := []string{"CLAUDE_CONFIG_DIR=" + a.cfg.StateDir}
	if _, ok := a.lookupEnv("CLAUDE_SECURESTORAGE_CONFIG_DIR"); !ok {
		login, _ := a.lookupEnv("CLAUDE_CONFIG_DIR")
		env = append(env, "CLAUDE_SECURESTORAGE_CONFIG_DIR="+login)
	}
	return env
}

// configDirs are the directories whose instructions never reach a turn: the user's own configuration directory,
// and the directory the CLI treats as its own when its state is moved.
func (a *Adapter) configDirs() []string {
	var dirs []string
	for _, dir := range []string{a.configDir(), a.cfg.StateDir} {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// configDir is the user's own Claude configuration directory: $CLAUDE_CONFIG_DIR, else ~/.claude.
// A turn excludes instructions there. With StateDir set, the CLI keeps its own state in StateDir instead.
func (a *Adapter) configDir() string {
	if v, _ := a.lookupEnv("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	home, _ := a.lookupEnv("HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return ""
		}
	}
	return filepath.Join(home, ".claude")
}

// args is the CLI's argv for one turn.
//
//	-p, stream-json, --verbose   print mode with one JSON event per line; stream-json requires --verbose
//	--strict-mcp-config          with no --mcp-config, no MCP servers at all
//	--disable-slash-commands     no skills and no slash commands
//	--permission-mode            no permission prompts; the change session is the safety boundary
//	--append-system-prompt       the guidance, which is not a secret, so it is safe in argv; the user's text stays on stdin
func args(settingsPath, sessionID, guidance string) []string {
	a := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--setting-sources", "project",
		"--settings", settingsPath,
		"--strict-mcp-config",
		"--disable-slash-commands",
		"--permission-mode", "bypassPermissions",
	}
	if guidance != "" {
		a = append(a, "--append-system-prompt", guidance)
	}
	if sessionID != "" {
		a = append(a, "--resume", sessionID)
	}
	return a
}

func turnSettings(configDirs []string, workspace string) (string, error) {
	settings := map[string]json.RawMessage{}
	data, err := os.ReadFile(filepath.Join(workspace, ".claude", "settings.local.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return "", err
		}
		if settings == nil {
			return "", errors.New("settings must be an object")
		}
	}
	if raw, ok := settings["permissions"]; ok {
		var permissions map[string]json.RawMessage
		if err := json.Unmarshal(raw, &permissions); err != nil {
			return "", err
		}
		for _, scope := range []string{"allow", "ask", "deny"} {
			raw, ok := permissions[scope]
			if !ok {
				continue
			}
			var rules []string
			if err := json.Unmarshal(raw, &rules); err != nil {
				return "", err
			}
			for i, rule := range rules {
				tool, pattern, ok := strings.Cut(rule, "(")
				if !ok || (tool != "Read" && tool != "Edit") || !strings.HasSuffix(pattern, ")") {
					continue
				}
				pattern = strings.TrimSuffix(pattern, ")")
				// A single leading slash anchors to the settings source; use a filesystem-absolute
				// pattern so moving local settings to a temporary file preserves the workspace target.
				if strings.HasPrefix(pattern, "/") && !strings.HasPrefix(pattern, "//") {
					rules[i] = tool + "(/" + escapeGlobPath(strings.TrimSuffix(workspace, "/")) + pattern + ")"
				}
			}
			permissions[scope], _ = json.Marshal(rules)
		}
		settings["permissions"], _ = json.Marshal(permissions)
	}
	var excludes []string
	if raw, ok := settings["claudeMdExcludes"]; ok {
		if err := json.Unmarshal(raw, &excludes); err != nil {
			return "", err
		}
	}
	for _, dir := range configDirs {
		excludes = append(excludes, filepath.Join(escapeInstructionGlobPath(dir), "**"))
	}
	for dir := filepath.Dir(workspace); dir != workspace; dir = filepath.Dir(dir) {
		literalDir := escapeInstructionGlobPath(dir)
		excludes = append(excludes,
			filepath.Join(literalDir, "CLAUDE.md"),
			filepath.Join(literalDir, "CLAUDE.local.md"),
			filepath.Join(literalDir, "AGENTS.md"),
			filepath.Join(literalDir, ".claude", "CLAUDE.md"),
			filepath.Join(literalDir, ".claude", "AGENTS.md"),
			filepath.Join(literalDir, ".claude", "rules", "**"),
		)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if excludes == nil {
		excludes = []string{}
	}
	settings["claudeMdExcludes"], _ = json.Marshal(excludes)
	data, err = json.Marshal(settings)
	return string(data), err
}

// Instruction exclusions need a character class for a literal opening bracket;
// Claude's instruction matcher does not honor backslash-escaped brackets.
// Permission rules use a different matcher and retain their backslash escapes.
func escapeInstructionGlobPath(path string) string {
	return strings.NewReplacer(`\[`, `[[]`, `\]`, `]`).Replace(escapeGlobPath(path))
}

func escapeGlobPath(path string) string {
	return strings.NewReplacer(
		`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`,
		`{`, `\{`, `}`, `\}`, `(`, `\(`, `)`, `\)`, `!`, `\!`,
		`+`, `\+`, `@`, `\@`, `|`, `\|`,
	).Replace(path)
}

// failed ends the turn. It carries no session id, so a session that never held a conversation is not resumed next turn.
func failed(kind Kind, msg string) (agent.End, Kind) {
	return agent.End{Reason: agent.StopFailed, Error: msg}, kind
}

// errText is an error's text without the path of the program.
func errText(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
