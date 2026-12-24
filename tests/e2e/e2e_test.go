package e2e_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// guards holds the allowances that grow with the builds measured during the run. Tests read them while other tests
// are still building, so they are only reached through hangGuard, wasmCallGuard, and allowBuildTime.
var guards = struct {
	sync.Mutex
	hang, wasmCall time.Duration
}{hang: 60 * time.Second, wasmCall: time.Second}

// hangGuard only fails a test that would otherwise hang; no test waits for it to pass.
func hangGuard() time.Duration {
	guards.Lock()
	defer guards.Unlock()
	return guards.hang
}

// wasmCallGuard is the Wasm call allowance. Functional tests exercise state transitions, not the machine's frame rate.
// The development core gets scheduling headroom; release limits stay unchanged.
func wasmCallGuard() time.Duration {
	guards.Lock()
	defer guards.Unlock()
	return guards.wasmCall
}

func allowBuildTime(elapsed time.Duration) {
	guards.Lock()
	defer guards.Unlock()
	guards.hang = max(guards.hang, 30*elapsed)
	guards.wasmCall = max(guards.wasmCall, elapsed/10)
}

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

// binaries assembles the dev app bundle once for the whole run and returns the directory holding its shell and core.
// A missing toolchain fails the test.
func binaries(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		started := time.Now()
		buildDir, buildErr = os.MkdirTemp("", "dm-bin")
		if buildErr != nil {
			return
		}
		bundle := exec.Command("make", "-C", filepath.Join("..", ".."), "bundle", "BUNDLE="+filepath.Join(buildDir, "DaddyMenuDev.app"))
		if out, err := bundle.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("make bundle: %w\n%s", err, out)
		}
		allowBuildTime(time.Since(started))
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return filepath.Join(buildDir, "DaddyMenuDev.app", "Contents", "MacOS")
}

func TestMain(m *testing.M) {
	code := m.Run()
	if buildDir != "" {
		os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

// shortTemp is a private directory short enough to hold a socket path.
func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// logs delivers a process's stderr line by line and closes when every holder of the pipe has exited.
// The pipe is inherited by the core, so its end proves the core is gone without polling for a pid.
type logs struct {
	t     *testing.T
	lines chan string
	seen  []string
}

func capture(t *testing.T, cmd *exec.Cmd) (*logs, func()) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = w
	l := &logs{t: t, lines: make(chan string, 64)}
	t.Cleanup(func() {
		if t.Failed() {
			l.drain()
			t.Logf("process stderr:\n%s", strings.Join(l.seen, "\n"))
		}
	})
	go func() {
		defer close(l.lines)
		defer r.Close()
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			l.lines <- scanner.Text()
		}
	}()
	return l, func() { w.Close() }
}

// waitFor returns the groups of the first new line matching pattern.
func (l *logs) waitFor(pattern string) []string {
	l.t.Helper()
	re := regexp.MustCompile(pattern)
	guard := time.After(hangGuard())
	for {
		select {
		case line, open := <-l.lines:
			if !open {
				l.t.Fatalf("log ended waiting for %q, saw:\n%s", pattern, strings.Join(l.seen, "\n"))
			}
			l.seen = append(l.seen, line)
			if m := re.FindStringSubmatch(line); m != nil {
				return m
			}
		case <-guard:
			l.t.Fatalf("no log line matched %q, saw:\n%s", pattern, strings.Join(l.seen, "\n"))
		}
	}
}

// drain moves every line already captured into seen without waiting for more.
// waitFor reads only up to its match, so a line logged after it is not in seen until something reads it.
func (l *logs) drain() {
	for {
		select {
		case line, open := <-l.lines:
			if !open {
				return
			}
			l.seen = append(l.seen, line)
		default:
			return
		}
	}
}

func (l *logs) waitForAll(patterns ...string) {
	l.t.Helper()
	for _, pattern := range patterns {
		if !containsLine(l.seen, pattern) {
			l.waitFor(pattern)
		}
	}
}

// waitEnd blocks until every process holding the log pipe has exited.
func (l *logs) waitEnd(timeout time.Duration) {
	l.t.Helper()
	guard := time.After(timeout)
	for {
		select {
		case line, open := <-l.lines:
			if !open {
				return
			}
			l.seen = append(l.seen, line)
		case <-guard:
			l.t.Fatalf("a process outlived the test, saw:\n%s", strings.Join(l.seen, "\n"))
		}
	}
}

// startCore runs the real core and returns once it is listening.
func startCore(t *testing.T) (*exec.Cmd, *logs, string) {
	t.Helper()
	path := filepath.Join(shortTemp(t), "s")
	cmd := exec.Command(filepath.Join(binaries(t), "core"), "--socket", path)
	cmd.Env = append(os.Environ(), "HOME="+shortTemp(t))
	cmd.Env = prepareHome(t, cmd.Env)
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closeWrite()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	l.waitFor(`listening`)
	return cmd, l, path
}

// startShell runs the shell in dir with a private home directory, unless env names another.
func startShell(t *testing.T, dir string, env ...string) (*exec.Cmd, *logs) {
	t.Helper()
	cmd := exec.Command(filepath.Join(dir, "shell"))
	// The shell creates its own private socket directory. Another nested temp directory can exceed Unix socket limits.
	cmd.Env = append(os.Environ(), "TMPDIR="+os.TempDir(), "HOME="+shortTemp(t))
	cmd.Env = append(cmd.Env, env...)
	cmd.Env = prepareHome(t, cmd.Env)
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closeWrite()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd, l
}

func TestCoreExitsWhenTheClientCloses(t *testing.T) {
	t.Parallel()
	cmd, l, path := startCore(t)
	client, err := wireclient.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	version, err := client.Handshake(wireclient.Current())
	if err != nil {
		t.Fatal(err)
	}
	if want := (wire.Version{Major: wire.ProtocolMajor, Minor: wire.ProtocolMinor}); version != want {
		t.Fatalf("version %v", version)
	}
	l.waitFor(`negotiated protocol 1\.0`)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("core exit: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket left behind: %v", err)
	}
}

func TestCoreLogsEachVisibilityChange(t *testing.T) {
	t.Parallel()
	_, l, path := startCore(t)
	client, err := wireclient.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	for _, visible := range []bool{true, false} {
		if err := client.Send(wire.Visibility{Visible: visible}); err != nil {
			t.Fatal(err)
		}
		l.waitFor(fmt.Sprintf(`^core: popover visible=%t$`, visible))
	}
}

func TestCoreRefusesAMajorMismatch(t *testing.T) {
	t.Parallel()
	cmd, l, path := startCore(t)
	client, err := wireclient.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	hello := wireclient.Current()
	hello.ProtocolMajor = wire.ProtocolMajor + 1
	_, err = client.Handshake(hello)
	var refused *wire.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("err %v", err)
	}
	l.waitFor(`protocol mismatch: core speaks 1\.0, shell speaks 2\.0`)
	l.waitEnd(hangGuard())
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("core exit: %v", err)
	}
}

func TestCoreRefusesASecondConnection(t *testing.T) {
	t.Parallel()
	_, _, path := startCore(t)
	client, err := wireclient.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	if _, err := wireclient.Dial(path); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("second dial %v", err)
	}
}

func TestCoreRejectsAMissingSocketFlag(t *testing.T) {
	t.Parallel()
	out, err := exec.Command(filepath.Join(binaries(t), "core")).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("exit %v", err)
	}
	if !strings.Contains(string(out), "--socket is required") {
		t.Fatalf("output %s", out)
	}
}

func TestShellStartsTheCoreAndTheCoreExitsWhenTheShellIsKilled(t *testing.T) {
	t.Parallel()
	cmd, l := startShell(t, binaries(t))
	l.waitFor(`shell: connected to core pid=\d+, negotiated protocol 1\.0`)
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.waitEnd(2 * time.Second)
	for _, want := range []string{`core: negotiated protocol 1\.0`, `core: shell gone, exiting`} {
		if !containsLine(l.seen, want) {
			t.Fatalf("no line %q, saw:\n%s", want, strings.Join(l.seen, "\n"))
		}
	}
}

func TestCoreExitsWhenTheShellIsKilledBeforeConnecting(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortTemp(t), "DaddyMenu.app", "Contents", "MacOS")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shell", "core"} {
		data, err := os.ReadFile(filepath.Join(binaries(t), name))
		if err != nil {
			t.Fatal(err)
		}
		target := name
		if name == "core" {
			target = "realcore"
		}
		if err := os.WriteFile(filepath.Join(dir, target), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "core"), "./testdata/stopbeforeconnect")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build stopbeforeconnect: %v\n%s", err, out)
	}
	cmd, l := startShell(t, dir)
	m := l.waitFor(`core: listening pid=(\d+)`)
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	l.waitEnd(2 * time.Second)
	if containsLine(l.seen, `negotiated protocol`) {
		t.Fatalf("shell connected before it was killed, saw:\n%s", strings.Join(l.seen, "\n"))
	}
}

func TestCoreExitsWhenTheLifetimePipeCloses(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"accept", "handshake", "connected"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(shortTemp(t), "s")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			cmd := exec.Command(filepath.Join(binaries(t), "core"), "--socket", path, "--shell-lifetime-stdin")
			cmd.Env = append(os.Environ(), "HOME="+shortTemp(t))
			cmd.Stdin = r
			l, closeWrite := capture(t, cmd)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			r.Close()
			closeWrite()
			t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
			l.waitFor(`listening`)
			if stage != "accept" {
				client, err := wireclient.Dial(path)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				if stage == "handshake" {
					err = client.WriteRaw([]byte{7, 0})
				} else {
					_, err = client.Handshake(wireclient.Current())
				}
				if err != nil {
					t.Fatal(err)
				}
				if stage == "connected" {
					l.waitFor(`negotiated protocol 1\.0`)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			l.waitEnd(2 * time.Second)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("core exit: %v", err)
			}
		})
	}
}

func TestShellRestartsAKilledCoreAndReportsIt(t *testing.T) {
	t.Parallel()
	_, l := startShell(t, binaries(t))
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	// The first death of a fresh supervisor waits 250ms. A core that exits before it listens has already spent that attempt, and the kill is the next one: the delay doubles, and at the 30s cap the shell gives up.
	attempt := restartAttempt(l.seen)
	delay, giveUp := backoffDelay(attempt, 250*time.Millisecond, 30*time.Second)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if giveUp {
		l.waitFor(fmt.Sprintf(`shell: core down: the core stopped %d times in a row`, attempt))
		return
	}
	l.waitFor(fmt.Sprintf(`shell: core restarting attempt=%d delay=%s reason=wire to the core closed`, attempt, delay))
	m = l.waitFor(`shell: connected to core pid=(\d+)`)
	if restarted, _ := strconv.Atoi(m[1]); restarted == pid {
		t.Fatalf("still pid %d", pid)
	}
}

// restartAttempt is the attempt the next core death gets.
// The supervisor numbers the first death 1 and keeps that count across a connection that has not stayed up for a minute, so a death before the first listen is already in the log when the connection arrives.
func restartAttempt(seen []string) int {
	re := regexp.MustCompile(`shell: core restarting attempt=(\d+) `)
	spent := 0
	for _, line := range seen {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err == nil && n > spent {
			spent = n
		}
	}
	return spent + 1
}

// backoffDelay is the supervisor's wait for attempt.
// It starts at initial and doubles for each later attempt, and giveUp is set once that wait reaches cap: the shell reports down instead of restarting.
func backoffDelay(attempt int, initial, cap time.Duration) (delay time.Duration, giveUp bool) {
	delay = initial
	for range attempt - 1 {
		delay *= 2
		if delay >= cap {
			return cap, true
		}
	}
	return delay, delay >= cap
}

func TestRestartAttemptAndBackoffFollowTheSupervisorSchedule(t *testing.T) {
	t.Parallel()
	// A fresh supervisor's first death is attempt 1. One logged death means the next kill is attempt 2.
	if got := restartAttempt(nil); got != 1 {
		t.Fatalf("fresh attempt = %d", got)
	}
	seen := []string{
		"shell: core restarting attempt=1 delay=250ms reason=core exited before listening",
		"shell: connected to core pid=9, negotiated protocol 1.0",
	}
	if got := restartAttempt(seen); got != 2 {
		t.Fatalf("attempt after a death before listening = %d", got)
	}
	// 250ms doubles. 10ms doubles through 20 and 40, and the fourth death is the 80ms cap, which is refused.
	for _, tc := range []struct {
		attempt      int
		initial, cap time.Duration
		want         time.Duration
		giveUp       bool
	}{
		{1, 250 * time.Millisecond, 30 * time.Second, 250 * time.Millisecond, false},
		{2, 250 * time.Millisecond, 30 * time.Second, 500 * time.Millisecond, false},
		{1, 10 * time.Millisecond, 80 * time.Millisecond, 10 * time.Millisecond, false},
		{2, 10 * time.Millisecond, 80 * time.Millisecond, 20 * time.Millisecond, false},
		{3, 10 * time.Millisecond, 80 * time.Millisecond, 40 * time.Millisecond, false},
		{4, 10 * time.Millisecond, 80 * time.Millisecond, 80 * time.Millisecond, true},
	} {
		delay, giveUp := backoffDelay(tc.attempt, tc.initial, tc.cap)
		if delay != tc.want || giveUp != tc.giveUp {
			t.Fatalf("attempt %d (%v cap %v) = %v giveUp %v, want %v giveUp %v", tc.attempt, tc.initial, tc.cap, delay, giveUp, tc.want, tc.giveUp)
		}
	}
}

func TestShellRefusesAMismatchedCore(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(shortTemp(t), "DaddyMenu.app", "Contents", "MacOS")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shellBin, err := os.ReadFile(filepath.Join(binaries(t), "shell"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shell"), shellBin, 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "core"), "./testdata/badcore")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build badcore: %v\n%s", err, out)
	}
	cmd, l := startShell(t, dir)
	l.waitFor(`shell: core down: protocol mismatch: shell speaks 1\.0, core speaks 9\.3`)
	refusedAt := len(l.seen)
	// The shell stays up, so the popover can say how to recover.
	time.Sleep(200 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the shell ended with the core down: %v", err)
	}
	l.drain()
	// The core was refused, so nothing after the refusal may restart it.
	if containsLine(l.seen[refusedAt:], `restarting`) {
		t.Fatalf("a mismatch was retried, saw:\n%s", strings.Join(l.seen, "\n"))
	}
	// A restart before the refusal is the shell retrying a core the OS failed to start. A freshly built binary can exit before it runs a line under load, and the shell is right to retry that. Any other reason is the handshake being retried.
	for _, line := range l.seen[:refusedAt] {
		if strings.Contains(line, `core restarting`) && !strings.Contains(line, `reason=core exited before listening`) {
			t.Fatalf("a mismatch was retried, saw:\n%s", strings.Join(l.seen, "\n"))
		}
	}
}

func TestLaunchSeedsTheWorkspaceAndTheSDKAndRepairsThemOnEveryCoreStart(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	coldModuleCache(home)
	ws := workspaceOf(home)
	sdkDir := sdkOf(home)
	set, err := seed.Defaults(sdkDir)
	if err != nil {
		t.Fatal(err)
	}
	sdkSet, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	_, l := startShell(t, binaries(t), "HOME="+home)
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	if !containsLine(l.seen, `core: seeded SDK .*sdk: wrote \d+, removed 0`) {
		t.Fatalf("no SDK seed report, saw:\n%s", strings.Join(l.seen, "\n"))
	}
	if !containsLine(l.seen, `core: seeded workspace .*extensions: wrote \d+, removed 0`) {
		t.Fatalf("no seed report, saw:\n%s", strings.Join(l.seen, "\n"))
	}
	assertSeeded(t, ws, set)
	assertSeeded(t, sdkDir, sdkSet)
	// The SDK is beside the workspace, never in it.
	for _, name := range []string{"sdk", "starter"} {
		requireExists(t, filepath.Join(ws, name), false)
	}

	sdkView := filepath.Join(sdkDir, "view", "view.go")
	if err := os.WriteFile(sdkView, []byte("package view\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(ws, "mine", "view", "main.go")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.waitFor(`shell: core restarting`)
	l.waitFor(`core: seeded SDK .*sdk: wrote 1, removed 0`)
	l.waitFor(`core: seeded workspace .*extensions: wrote 1, removed 0`)
	l.waitFor(`shell: connected to core`)
	assertSeeded(t, ws, set)
	assertSeeded(t, sdkDir, sdkSet)
	if data, err := os.ReadFile(mine); err != nil || string(data) != "package main\n" {
		t.Fatalf("user extension changed: %q %v", data, err)
	}
}

func TestLaunchContinuesWhenSeedingFails(t *testing.T) {
	t.Parallel()
	for _, blocked := range []string{"state", "workspace"} {
		t.Run(blocked, func(t *testing.T) {
			home := shortTemp(t)
			// The state directory is blocked on purpose, so there is no module cache to seed.
			coldModuleCache(home)
			state := filepath.Join(home, ".daddy-menu")
			path := state
			if blocked == "workspace" {
				if err := os.MkdirAll(state, 0o755); err != nil {
					t.Fatal(err)
				}
				path = statedir.Workspace(state)
			}
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd, l := startShell(t, binaries(t), "HOME="+home)
			l.waitFor(`shell: connected to core`)
			if !containsLine(l.seen, `core: seed: .*`+regexp.QuoteMeta(path)) {
				t.Fatalf("no seed failure naming %s, saw:\n%s", path, strings.Join(l.seen, "\n"))
			}
			l.waitForAll(`^core: popover visible=false$`, `^core: launch render: `)
			if containsLine(l.seen, `shell: core restarting`) {
				t.Fatalf("registry failure restarted the core, saw:\n%s", strings.Join(l.seen, "\n"))
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			l.waitEnd(2 * time.Second)
		})
	}
}

func assertSeeded(t *testing.T, ws string, set seed.Set) {
	t.Helper()
	for path, want := range set.Files {
		got, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s differs from the managed copy", path)
		}
	}
}

// driver is a dev bundle's shell run with its test driver, which stands in for the tray and the window server.
type driver struct {
	t       *testing.T
	stdin   io.WriteCloser
	replies *bufio.Scanner
}

func startDriver(t *testing.T, env ...string) (*exec.Cmd, *logs, *driver) {
	t.Helper()
	return startDriverIn(t, shortTemp(t), env...)
}

// startDriverIn is startDriver with the given HOME, so a test can seed the workspace first.
func startDriverIn(t *testing.T, home string, env ...string) (*exec.Cmd, *logs, *driver) {
	t.Helper()
	cmd := exec.Command(filepath.Join(binaries(t), "shell"), "--test-driver")
	cmd.Env = append(os.Environ(), "TMPDIR="+os.TempDir(), "HOME="+home)
	cmd.Env = append(cmd.Env, env...)
	cmd.Env = prepareHome(t, cmd.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closeWrite()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	replies := bufio.NewScanner(stdout)
	replies.Buffer(nil, int(^uint(0)>>1))
	return cmd, l, &driver{t: t, stdin: stdin, replies: replies}
}

// shareCompilerCache keeps cold TinyGo builds from repeating for every disposable HOME. Application state still
// lives in each HOME's private .daddy-menu. The cache is disposable and removed with the run's dev bundle.
func shareCompilerCache(t *testing.T, env []string) {
	t.Helper()
	home := homeOf(env)
	cache := filepath.Join(buildDir, "compiler-cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "Library"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "Library", "Caches")
	if err := os.Symlink(cache, link); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
}

// do sends one command and returns its reply.
func (d *driver) do(command string) string {
	d.t.Helper()
	if _, err := io.WriteString(d.stdin, command+"\n"); err != nil {
		d.t.Fatal(err)
	}
	reply := make(chan string, 1)
	go func() {
		if d.replies.Scan() {
			reply <- d.replies.Text()
		}
		close(reply)
	}()
	select {
	case line, ok := <-reply:
		if !ok {
			d.t.Fatalf("no reply to %q: %v", command, d.replies.Err())
		}
		return line
	case <-time.After(hangGuard()):
		d.t.Fatalf("no reply to %q", command)
	}
	return ""
}

// query sends a query and returns the lines of its answer, which "ok <n>" announces.
func (d *driver) query(command string) []string {
	d.t.Helper()
	head := d.do(command)
	var n int
	if _, err := fmt.Sscanf(head, "ok %d", &n); err != nil {
		d.t.Fatalf("query %q answered %q", command, head)
	}
	lines := make([]string, n)
	for i := range lines {
		if !d.replies.Scan() {
			d.t.Fatalf("query %q ended after %d of %d lines: %v", command, i, n, d.replies.Err())
		}
		lines[i] = d.replies.Text()
	}
	return lines
}

func TestTheBundleTellsTheCoreEachTimeThePopoverOpensAndCloses(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core pid=\d+, negotiated protocol 1\.0`)
	l.waitFor(`^core: popover visible=false$`)
	for _, step := range []struct {
		command string
		visible bool
	}{{"open-popover", true}, {"close-popover", false}, {"open-popover", true}, {"close-popover", false}} {
		if reply := d.do(step.command); reply != "ok" {
			t.Fatalf("%s: reply %q", step.command, reply)
		}
		l.waitFor(fmt.Sprintf(`^core: popover visible=%t$`, step.visible))
	}
}

func TestTheBundleSendsNothingWhenThePopoverIsAlreadyInPlace(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`^core: popover visible=false$`)
	for _, command := range []string{"close-popover", "open-popover", "open-popover", "close-popover"} {
		if reply := d.do(command); reply != "ok" {
			t.Fatalf("%s: reply %q", command, reply)
		}
	}
	l.waitFor(`^core: popover visible=false$`)
	d.stdin.Close()
	l.waitEnd(hangGuard())
	var changes []string
	for _, line := range l.seen {
		if strings.HasPrefix(line, "core: popover visible=") {
			changes = append(changes, line)
		}
	}
	want := []string{"core: popover visible=false", "core: popover visible=true", "core: popover visible=false"}
	if strings.Join(changes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("visibility messages %q, want %q", changes, want)
	}
}

func TestTheTestDriverRejectsAnUnknownCommand(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	if reply := d.do("explode"); reply != `error: unknown command "explode"` {
		t.Fatalf("reply %q", reply)
	}
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("reply %q after an unknown command", reply)
	}
}

func TestTheTestDriverEndsTheShellAndTheCoreWhenStdinCloses(t *testing.T) {
	t.Parallel()
	cmd, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	d.stdin.Close()
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("shell exit: %v", err)
	}
	if !containsLine(l.seen, `core: shell gone, exiting`) {
		t.Fatalf("core did not exit, saw:\n%s", strings.Join(l.seen, "\n"))
	}
}

func TestTheTestDriverRetainsLargeTrees(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	tree, err := view.Finish(view.Text(strings.Repeat("x", 40*1024)))
	if err != nil {
		t.Fatal(err)
	}
	encoded := fmt.Sprintf("%x", tree)
	if reply := d.do("put-tree large " + encoded); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	if got := d.query("tree-bytes large"); len(got) != 1 || got[0] != encoded {
		t.Fatal("large tree did not round-trip")
	}
	if reply := d.do("put-tree large " + encoded); reply != "ok unchanged" {
		t.Fatalf("repeated put-tree answered %q", reply)
	}
}

func TestTheTestDriverReportsInputErrors(t *testing.T) {
	t.Parallel()
	input, err := os.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard())
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(binaries(t), "shell"), "--test-driver")
	cmd.Env = append(os.Environ(), "TMPDIR="+shortTemp(t), "HOME="+shortTemp(t))
	cmd.Stdin = input
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("shell exit: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "shell: test driver input:") {
		t.Fatalf("input error was not reported:\n%s", out)
	}
}

func TestTheReleaseShellHasNoTestDriver(t *testing.T) {
	t.Parallel()
	out := filepath.Join(shortTemp(t), "shell")
	build := exec.Command("odin", "build", filepath.Join("..", "..", "shell"), "-out:"+out)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build shell: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "open-popover") {
		t.Fatal("a build without DM_TEST_DRIVER contains the test driver")
	}
}

func TestPlatformWindowLifecycle(t *testing.T) {
	t.Parallel()
	lockLiveDesktop(t)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard())
	defer cancel()
	cmd := exec.CommandContext(ctx, "odin", "run", "./testdata/platform", "-vet", "-strict-style", "-out:"+filepath.Join(t.TempDir(), "platform"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("platform lifecycle: %v\n%s", err, out)
	}
}

// This test clicks the real menu bar and requires an unlocked desktop plus
// Accessibility and event-posting access. Run with DM_NATIVE_UI_TEST=1.
func TestNativeTrayClickClosesPopover(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	cmd, l := startShell(t, binaries(t))
	l.waitFor(`^core: popover visible=false$`)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard())
	defer cancel()
	drive := exec.CommandContext(ctx, "swift", "./testdata/tray-click.swift", strconv.Itoa(cmd.Process.Pid))
	out, driveErr := drive.CombinedOutput()
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if driveErr != nil {
		t.Fatalf("native tray clicks: %v\n%s\n%s", driveErr, out, strings.Join(l.seen, "\n"))
	}
	var changes []string
	for _, line := range l.seen {
		if strings.HasPrefix(line, "core: popover visible=") {
			changes = append(changes, line)
		}
	}
	want := []string{
		"core: popover visible=false",
		"core: popover visible=true", "core: popover visible=false", // Tray click.
		"core: popover visible=true", "core: popover visible=false", // Queued tray click.
		"core: popover visible=true", "core: popover visible=false", // Outside click.
		"core: popover visible=true", "core: popover visible=false", // Escape.
	}
	if strings.Join(changes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("visibility messages %q, want %q", changes, want)
	}
}

func containsLine(lines []string, pattern string) bool {
	re := regexp.MustCompile(pattern)
	for _, line := range lines {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

func TestTheTestDriverKeepsTreesWhileClosedAndDrawsThemOnOpen(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	dropCoreWidgets(t, d)
	puts, unchanged := counterOf(t, d, "puts"), counterOf(t, d, "unchanged")

	build := func(text string) []byte {
		tree, err := view.Finish(view.Card("Build", view.Text(text), view.Progress(0.5), view.Status(abi.StateOK, "ok")))
		if err != nil {
			t.Fatal(err)
		}
		return tree
	}
	tree := build("passing")
	if reply := d.do(fmt.Sprintf("put-tree ci %x", tree)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	if reply := d.do(fmt.Sprintf("put-tree ci %x", tree)); reply != "ok unchanged" {
		t.Fatalf("the same tree again answered %q", reply)
	}
	summary := d.query("tree-summary")
	if len(summary) != 1 || !strings.Contains(summary[0], "widget=ci") || !strings.Contains(summary[0], "painted=false") {
		t.Fatalf("summary %q", summary)
	}
	if got := d.query("tree-bytes ci"); len(got) != 1 || got[0] != fmt.Sprintf("%x", tree) {
		t.Fatalf("the retained tree is not the one that was put: %q", got)
	}
	if list := d.query("draw-list"); len(list) != 0 {
		t.Fatalf("a closed popover drew %q", list)
	}
	counters := strings.Join(d.query("counters"), "\n") + "\n"
	for _, want := range []string{"puts " + strconv.Itoa(puts+2) + "\n", "unchanged " + strconv.Itoa(unchanged+1) + "\n", "full_layouts 0\n", "painted_frames 0\n"} {
		if !strings.Contains(counters, want) {
			t.Fatalf("counters while closed lack %q:\n%s", want, counters)
		}
	}

	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover answered %q", reply)
	}
	list := strings.Join(d.query("draw-list"), "\n")
	for _, want := range []string{"damage ", "quad ", `"passing"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("draw list after open lacks %q:\n%s", want, list)
		}
	}
	counters = strings.Join(d.query("counters"), "\n") + "\n"
	if !strings.Contains(counters, "full_layouts 1\n") || !strings.Contains(counters, "painted_frames 1\n") {
		t.Fatalf("counters after open:\n%s", counters)
	}

	if reply := d.do("close-popover"); reply != "ok" {
		t.Fatalf("close-popover answered %q", reply)
	}
	d.do(fmt.Sprintf("put-tree ci %x", build("failing")))
	counters = strings.Join(d.query("counters"), "\n") + "\n"
	if !strings.Contains(counters, "painted_frames 1\n") {
		t.Fatalf("a closed popover painted:\n%s", counters)
	}
}

func TestTheTestDriverRasterizesNoGlyphWhenThePopoverReopens(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t)
	l.waitFor(`shell: connected to core`)
	dropCoreWidgets(t, d)

	tree, err := view.Finish(view.Card("Build", view.Text("passing"), view.Status(abi.StateOK, "ok")))
	if err != nil {
		t.Fatal(err)
	}
	if reply := d.do(fmt.Sprintf("put-tree ci %x", tree)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	counter := func(name string) int {
		t.Helper()
		for _, line := range d.query("counters") {
			if rest, ok := strings.CutPrefix(line, name+" "); ok {
				n, err := strconv.Atoi(rest)
				if err != nil {
					t.Fatalf("counter %q is %q", name, rest)
				}
				return n
			}
		}
		t.Fatalf("no counter %q", name)
		return 0
	}

	if got := counter("glyphs_rasterized"); got != 0 {
		t.Fatalf("a closed popover rasterized %d glyphs", got)
	}
	d.do("open-popover")
	first := counter("glyphs_rasterized")
	if first == 0 {
		t.Fatal("opening the popover rasterized no glyph")
	}
	for range 3 {
		d.do("close-popover")
		d.do("open-popover")
	}
	if got := counter("painted_frames"); got != 4 {
		t.Fatalf("painted_frames %d, want 4: the reopens did not paint", got)
	}
	if got := counter("glyphs_rasterized"); got != first {
		t.Fatalf("glyphs rasterized went from %d to %d across reopens", first, got)
	}
	if counter("glyph_hits") == 0 {
		t.Fatal("the reopened popover did not draw from the atlas")
	}
}

// processGone reports whether no process has pid, waiting for the kernel to reap it.
func processGone(pid int) bool {
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func corePID(t *testing.T, l *logs) int {
	t.Helper()
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func TestQuitEndsTheShellAndTheCoreWithNoOrphan(t *testing.T) {
	t.Parallel()
	cmd, l, d := startDriver(t)
	pid := corePID(t, l)
	waitForHello(t, d)
	if reply := d.do("quit"); reply != "ok" {
		t.Fatalf("quit answered %q", reply)
	}
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the shell did not exit cleanly: %v", err)
	}
	if !processGone(pid) {
		t.Fatalf("core pid %d outlived the shell", pid)
	}
	// The core left because the shell closed the wire, not because something killed it.
	if !containsLine(l.seen, `core: shell gone, exiting`) {
		t.Fatalf("the core did not exit on its own, saw:\n%s", strings.Join(l.seen, "\n"))
	}
}

func TestQuitWhileTheCoreIsRestartingStartsNoNewCore(t *testing.T) {
	t.Parallel()
	cmd, l, d := startDriver(t, coreRestartBackoff)
	waitForHello(t, d)
	killCore(t, l)
	waitCoreState(t, d, "restarting")
	if reply := d.do("quit"); reply != "ok" {
		t.Fatalf("quit answered %q", reply)
	}
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the shell did not exit cleanly: %v", err)
	}
	// The restart wait was 1.5s; a core spawned after the quit would log a second connection.
	time.Sleep(2 * time.Second)
	connections := 0
	for _, line := range l.seen {
		if strings.Contains(line, "shell: connected to core") {
			connections++
		}
	}
	if connections != 1 {
		t.Fatalf("saw %d connections, want 1:\n%s", connections, strings.Join(l.seen, "\n"))
	}
}

func TestQuitWorksWhenTheCoreIsDown(t *testing.T) {
	t.Parallel()
	cmd, l, d := startDriver(t, "DM_TEST_BACKOFF_MS=10,80")
	waitForHello(t, d)
	for {
		killCore(t, l)
		if restartAttempt(l.seen) >= 4 {
			break
		}
	}
	waitCoreState(t, d, "down")
	if reply := d.do("quit"); reply != "ok" {
		t.Fatalf("quit answered %q", reply)
	}
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the shell did not exit cleanly: %v", err)
	}
}
