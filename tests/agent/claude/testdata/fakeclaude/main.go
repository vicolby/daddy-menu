// Command fakeclaude stands in for the Claude Code CLI in the adapter tests.
// It checks the argv contract, reads the prompt from stdin, and replays a fixture from FAKE_CLAUDE_FIXTURES.
//
// The first line of the prompt is "fixture <name>". Behavior is otherwise fixed by the fixture, and every wait is on a file, never on time:
//
//	slow         after the fixture, start tool processes, write their pids to FAKE_CLAUDE_PIDS, create FAKE_CLAUDE_STARTED, and block until killed
//	truncated    after the fixture, exit with status 3 and no result
//	resume_missing  is played whatever the arguments, and also when --resume names a session no earlier run produced
//
// Every invocation appends a JSON line with its arguments, working directory, PATH, prompt, and the environment that
// decides where the real CLI keeps its state and finds its login to FAKE_CLAUDE_LOG.
//
// The fake follows the real CLI's rules for those two places, which were read from the CLI and checked against it:
//   - A session transcript is written to <config dir>/projects/<working directory with / and . as ->/<session id>.jsonl,
//     where the config dir is $CLAUDE_CONFIG_DIR, else $HOME/.claude.
//   - The login is the OS keychain item "Claude Code-credentials" plus "-" and the first 8 hex digits of the SHA-256 of a
//     directory, except for the default directory. That directory is $CLAUDE_SECURESTORAGE_CONFIG_DIR when it is set, else
//     $CLAUDE_CONFIG_DIR. An empty directory is the default one. FAKE_CLAUDE_KEYCHAIN lists the item names the fake keychain
//     holds, one per line; a login that is not there plays the auth_error fixture.
//
// A session id is known once a fixture other than an error has produced it, kept in FAKE_CLAUDE_STATE.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "tool" {
		child := exec.Command("sleep", "1000")
		must(child.Start())
		pids := strconv.Itoa(os.Getppid()) + "\n" + strconv.Itoa(os.Getpid()) + "\n" + strconv.Itoa(child.Process.Pid) + "\n"
		must(os.WriteFile(os.Getenv("FAKE_CLAUDE_PIDS"), []byte(pids), 0o644))
		must(os.WriteFile(os.Getenv("FAKE_CLAUDE_STARTED"), nil, 0o644))
		must(child.Wait())
		return
	}
	prompt, err := io.ReadAll(os.Stdin)
	if err != nil {
		fatal(err)
	}
	args := os.Args[1:]
	cwd, _ := os.Getwd()
	for _, want := range [][]string{
		{"-p"}, {"--output-format", "stream-json"}, {"--verbose"}, {"--setting-sources", "project"}, {"--settings"},
		{"--strict-mcp-config"}, {"--disable-slash-commands"}, {"--permission-mode", "bypassPermissions"},
	} {
		if !contains(args, want) {
			fatal(fmt.Errorf("missing argument %v", want))
		}
	}
	i := slices.Index(args, "--settings")
	if i+1 >= len(args) {
		fatal(fmt.Errorf("missing settings path"))
	}
	settings, err := os.ReadFile(args[i+1])
	must(err)
	info, err := os.Stat(args[i+1])
	must(err)
	record(map[string]any{
		"args": args, "cwd": cwd, "path": os.Getenv("PATH"), "prompt": string(prompt),
		"settings": json.RawMessage(settings), "settings_mode": info.Mode().Perm(),
		"config_dir": os.Getenv("CLAUDE_CONFIG_DIR"), "secure_storage_dir": os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"),
		"secure_storage_set": isSet("CLAUDE_SECURESTORAGE_CONFIG_DIR"),
	})

	name := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(string(prompt), "\n", 2)[0], "fixture "))
	if i := slices.Index(args, "--resume"); i >= 0 && name != "resume_missing" && !known(args[i+1]) {
		name = "resume_missing"
	}
	if os.Getenv("FAKE_CLAUDE_KEYCHAIN") != "" && !signedIn() {
		name = "auth_error"
	}
	lines := fixture(name)
	for _, l := range lines {
		fmt.Println(l)
	}
	switch name {
	case "success", "refusal":
		learn(lines[0])
		transcript(lines[0], cwd)
	case "slow":
		child := exec.Command("sleep", "1000")
		if os.Getenv("FAKE_CLAUDE_DETACHED_TOOL") != "" {
			child = exec.Command(os.Args[0], "tool")
			child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		}
		if err := child.Start(); err != nil {
			fatal(err)
		}
		if os.Getenv("FAKE_CLAUDE_DETACHED_TOOL") == "" {
			pids := strconv.Itoa(os.Getpid()) + "\n" + strconv.Itoa(child.Process.Pid) + "\n"
			must(os.WriteFile(os.Getenv("FAKE_CLAUDE_PIDS"), []byte(pids), 0o644))
			must(os.WriteFile(os.Getenv("FAKE_CLAUDE_STARTED"), nil, 0o644))
		}
		must(child.Wait())
	case "truncated":
		os.Exit(3)
	case "auth_error", "rate_limit", "provider_error", "resume_missing":
		os.Exit(1)
	}
}

func isSet(key string) bool {
	_, ok := os.LookupEnv(key)
	return ok
}

// signedIn reports whether the fake keychain holds the login the CLI would look for.
func signedIn() bool {
	dir, set := os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"), isSet("CLAUDE_SECURESTORAGE_CONFIG_DIR")
	if !set {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	item := "Claude Code-credentials"
	if dir != "" {
		sum := sha256.Sum256([]byte(dir))
		item += "-" + hex.EncodeToString(sum[:])[:8]
	}
	data, err := os.ReadFile(os.Getenv("FAKE_CLAUDE_KEYCHAIN"))
	must(err)
	return slices.Contains(strings.Split(strings.TrimSpace(string(data)), "\n"), item)
}

// transcript writes the session's transcript where the real CLI keeps it.
func transcript(initLine, cwd string) {
	var init struct {
		SessionID string `json:"session_id"`
	}
	must(json.Unmarshal([]byte(initLine), &init))
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		must(err)
		dir = filepath.Join(home, ".claude")
	}
	project := strings.NewReplacer("/", "-", ".", "-").Replace(cwd)
	must(os.MkdirAll(filepath.Join(dir, "projects", project), 0o700))
	must(os.WriteFile(filepath.Join(dir, "projects", project, init.SessionID+".jsonl"), []byte("{\"type\":\"user\"}\n"), 0o600))
}

func fixture(name string) []string {
	f, err := os.Open(filepath.Join(os.Getenv("FAKE_CLAUDE_FIXTURES"), name+".jsonl"))
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

func contains(args, want []string) bool {
	i := slices.Index(args, want[0])
	return i >= 0 && (len(want) == 1 || (i+1 < len(args) && args[i+1] == want[1]))
}

func known(id string) bool {
	data, _ := os.ReadFile(os.Getenv("FAKE_CLAUDE_STATE"))
	return slices.Contains(strings.Fields(string(data)), id)
}

// learn remembers the session id of the init line.
func learn(initLine string) {
	var init struct {
		SessionID string `json:"session_id"`
	}
	must(json.Unmarshal([]byte(initLine), &init))
	f, err := os.OpenFile(os.Getenv("FAKE_CLAUDE_STATE"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	must(err)
	defer f.Close()
	fmt.Fprintln(f, init.SessionID)
}

func record(entry map[string]any) {
	data, err := json.Marshal(entry)
	must(err)
	f, err := os.OpenFile(os.Getenv("FAKE_CLAUDE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	must(err)
	defer f.Close()
	fmt.Fprintf(f, "%s\n", data)
}

func must(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "fakeclaude:", err)
	os.Exit(64)
}
