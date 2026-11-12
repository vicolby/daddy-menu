package e2e_test

import (
	"bufio"
	"errors"
	"fmt"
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
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// hangGuard only fails a test that would otherwise hang; no test waits for it to pass.
const hangGuard = 60 * time.Second

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

// binaries builds the real shell and core once for the whole run.
// A missing toolchain fails the test.
func binaries(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "dm-bin")
		if buildErr != nil {
			return
		}
		binDir := filepath.Join(buildDir, "DaddyMenu.app", "Contents", "MacOS")
		if buildErr = os.MkdirAll(binDir, 0o755); buildErr != nil {
			return
		}
		goBuild := exec.Command("go", "build", "-o", filepath.Join(binDir, "core"), "./cmd/core")
		goBuild.Dir = filepath.Join("..", "..", "core")
		if out, err := goBuild.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build core: %w\n%s", err, out)
			return
		}
		odinBuild := exec.Command("odin", "build", filepath.Join("..", "..", "shell"), "-out:"+filepath.Join(binDir, "shell"))
		if out, err := odinBuild.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build shell: %w\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return filepath.Join(buildDir, "DaddyMenu.app", "Contents", "MacOS")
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
	guard := time.After(hangGuard)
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
	cmd.Env = append(os.Environ(), "TMPDIR="+shortTemp(t), "HOME="+shortTemp(t))
	cmd.Env = append(cmd.Env, env...)
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closeWrite()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd, l
}

func TestCoreExitsWhenTheClientCloses(t *testing.T) {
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
	l.waitEnd(hangGuard)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("core exit: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket left behind: %v", err)
	}
}

func TestCoreRefusesAMajorMismatch(t *testing.T) {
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
	l.waitEnd(hangGuard)
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("core exit: %v", err)
	}
}

func TestCoreRefusesASecondConnection(t *testing.T) {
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
	_, l := startShell(t, binaries(t))
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.waitFor(`shell: core restarting attempt=1 delay=250ms`)
	m = l.waitFor(`shell: connected to core pid=(\d+)`)
	if restarted, _ := strconv.Atoi(m[1]); restarted == pid {
		t.Fatalf("still pid %d", pid)
	}
}

func TestShellRefusesAMismatchedCore(t *testing.T) {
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
	l.waitEnd(hangGuard)
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("shell exit: %v", err)
	}
	if containsLine(l.seen, `restarting`) {
		t.Fatalf("a mismatch was retried, saw:\n%s", strings.Join(l.seen, "\n"))
	}
}

func TestLaunchSeedsTheWorkspaceAndRepairsItOnEveryCoreStart(t *testing.T) {
	home := shortTemp(t)
	ws := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	_, l := startShell(t, binaries(t), "HOME="+home)
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	if !containsLine(l.seen, `core: seeded workspace .*extensions: wrote \d+, removed 0`) {
		t.Fatalf("no seed report, saw:\n%s", strings.Join(l.seen, "\n"))
	}
	assertSeeded(t, ws, set)

	starterView := filepath.Join(ws, "starter", "view", "main.go")
	if err := os.WriteFile(starterView, []byte("package main\n"), 0o644); err != nil {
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
	l.waitFor(`core: seeded workspace .*extensions: wrote 2, removed 0`)
	l.waitFor(`shell: connected to core`)
	assertSeeded(t, ws, set)
	if data, err := os.ReadFile(mine); err != nil || string(data) != "package main\n" {
		t.Fatalf("user extension changed: %q %v", data, err)
	}
}

func TestLaunchContinuesWhenSeedingFails(t *testing.T) {
	home := shortTemp(t)
	state := filepath.Join(home, ".daddy-menu")
	if err := os.WriteFile(state, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`shell: connected to core`)
	if !containsLine(l.seen, `core: seed: .*`+regexp.QuoteMeta(statedir.Workspace(state))) {
		t.Fatalf("no seed failure naming the workspace, saw:\n%s", strings.Join(l.seen, "\n"))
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

func containsLine(lines []string, pattern string) bool {
	re := regexp.MustCompile(pattern)
	for _, line := range lines {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}
