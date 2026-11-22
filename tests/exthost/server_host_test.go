package exthost_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// serverHost loads the serverhost fixture into a host with the given server config.
func serverHost(t *testing.T, cfg exthost.ServerConfig) *exthost.Instance {
	t.Helper()
	if cfg.ExecPATH == nil {
		cfg.ExecPATH = func() string { return os.Getenv("PATH") }
	}
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(20 * time.Second), Server: cfg})
	return loadServer(t, h, "serverhost")
}

func argv(args ...string) string { return strings.Join(args, "\x00") }

func sh(script string) string { return argv("/bin/sh", "-c", script) }

// execOK runs argv and returns the exit code, stdout, and stderr.
func execOK(t *testing.T, in *exthost.Instance, input string) (int, string, string) {
	t.Helper()
	status, out, err := action(t, in, "exec", input)
	if err != nil || status != abi.MessageOK {
		t.Fatalf("exec %q = %v %q, %v", input, status, out, err)
	}
	parts := strings.SplitN(out, "\x00", 3)
	code, perr := strconv.Atoi(parts[0])
	if perr != nil || len(parts) != 3 {
		t.Fatalf("exec answer %q does not parse", out)
	}
	return code, parts[1], parts[2]
}

// failed runs an action that must answer with an error of the given kind and returns its text.
func failed(t *testing.T, in *exthost.Instance, name, input, kind string) string {
	t.Helper()
	status, out, err := action(t, in, name, input)
	if err != nil || status != abi.MessageError || !strings.HasPrefix(out, kind+": ") {
		t.Fatalf("%s %q = %v %q, %v; want an error of kind %s", name, input, status, out, err, kind)
	}
	return out
}

func TestDefaultServerLimits(t *testing.T) {
	want := exthost.ServerLimits{ExecTimeout: 10 * time.Second, FileBytes: 1 << 20}
	if got := exthost.DefaultServerLimits(); got != want {
		t.Fatalf("limits = %+v, want %+v", got, want)
	}
}

func TestExecReturnsExitCodeAndOutput(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	code, stdout, stderr := execOK(t, in, sh("echo out; echo err >&2; exit 3"))
	if code != 3 || stdout != "out\n" || stderr != "err\n" {
		t.Fatalf("exec = %d %q %q, want exit 3 with out and err", code, stdout, stderr)
	}
	code, stdout, _ = execOK(t, in, argv("/bin/echo", "a b", "c"))
	if code != 0 || stdout != "a b c\n" {
		t.Fatalf("echo = %d %q; arguments are passed whole, with no shell", code, stdout)
	}
}

func TestExecSignalledProcessHasExitCodeMinusOne(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	if code, _, _ := execOK(t, in, sh("kill -9 $$")); code != -1 {
		t.Fatalf("exit code = %d, want -1 for a process a signal ended", code)
	}
}

func TestExecStdinAndEnvAdditions(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	status, out, err := action(t, in, "execenv", "DM_A=1\x00DM_A=2\x00DM_B=x y\x01"+argv("/bin/sh", "-c", `printf '%s|%s|' "$DM_A" "$DM_B"; cat`)+"\x01from stdin")
	if err != nil || status != abi.MessageOK || out != "2|x y|from stdin" {
		t.Fatalf("execenv = %v %q, %v; later additions win and stdin ends with end of file", status, out, err)
	}
}

func TestExecRunsWithTheResolvedPATH(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "dm-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho tool ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var asked int
	in := serverHost(t, exthost.ServerConfig{ExecPATH: func() string {
		asked++
		return dir + ":/usr/bin:/bin"
	}})
	for range 2 {
		if _, stdout, _ := execOK(t, in, argv("dm-tool")); stdout != "tool ran\n" {
			t.Fatalf("dm-tool printed %q, want it found on the resolved PATH", stdout)
		}
	}
	if _, stdout, _ := execOK(t, in, sh(`echo "$PATH"`)); !strings.HasPrefix(stdout, dir+":") {
		t.Fatalf("PATH = %q, want the resolved one", stdout)
	}
	if asked != 1 {
		t.Fatalf("PATH was resolved %d times, want once", asked)
	}
	// An addition may replace PATH, and the lookup follows it.
	status, out, err := action(t, in, "execenv", "PATH=/nonexistent\x01"+argv("dm-tool")+"\x01")
	if err != nil || status != abi.MessageError || !strings.HasPrefix(out, "notexist: ") {
		t.Fatalf("with PATH replaced, dm-tool = %v %q, %v; want not found", status, out, err)
	}
}

func TestExecFollowsSymlinkBeforeParent(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	for _, absoluteJump := range []bool{false, true} {
		t.Run("explicit/"+strconv.FormatBool(absoluteJump), func(t *testing.T) {
			root := symlinkExecTree(t, absoluteJump)
			if _, out, _ := execOK(t, in, argv(root+"/jump/../tool")); out != "selected" {
				t.Fatalf("output = %q", out)
			}
		})
		t.Run("path/"+strconv.FormatBool(absoluteJump), func(t *testing.T) {
			root := symlinkExecTree(t, absoluteJump)
			status, out, err := action(t, in, "execenv", "PATH="+root+"/jump/.."+"\x01"+argv("tool")+"\x01")
			if err != nil || status != abi.MessageOK || out != "selected" {
				t.Fatalf("PATH lookup = %v %q %v", status, out, err)
			}
		})
	}
	t.Run("relative", func(t *testing.T) {
		root := symlinkExecTree(t, false)
		t.Chdir(root)
		if _, out, _ := execOK(t, in, argv("jump/../tool")); out != "selected" {
			t.Fatalf("relative output = %q", out)
		}
		status, out, err := action(t, in, "execenv", "PATH=jump/.."+"\x01"+argv("tool")+"\x01")
		if err != nil || status != abi.MessageOK || out != "selected" {
			t.Fatalf("relative PATH lookup = %v %q %v", status, out, err)
		}
	})
}

func symlinkExecTree(t *testing.T, absoluteJump bool) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "other", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	jump := "other/deep"
	if absoluteJump {
		jump = root + "/other/deep"
	}
	if err := os.Symlink(jump, filepath.Join(root, "jump")); err != nil {
		t.Fatal(err)
	}
	script := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf "+text+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script(filepath.Join(root, "other", "tool"), "selected")
	script(filepath.Join(root, "tool"), "wrong")
	return root
}

func TestExecClassifiesLookupFailures(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("loop", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(root, "tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf selected\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := serverHost(t, exthost.ServerConfig{})
	failed(t, in, "exec", argv(filepath.Join(root, "loop")), "other")
	failed(t, in, "exec", argv(file+"/no-such"), "other")
	failed(t, in, "exec", argv(root), "permission")
	failed(t, in, "execenv", "PATH="+filepath.Join(root, "loop")+"\x01"+argv("tool")+"\x01", "other")
	failed(t, in, "execenv", "PATH="+file+":/bin\x01"+argv("no-such-cmd")+"\x01", "notexist")
	failed(t, in, "execenv", "PATH="+file+"\x01"+argv("no-such-cmd")+"\x01", "notexist")
	blocked := filepath.Join(root, "blocked")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "missing-tool"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	failed(t, in, "execenv", "PATH="+blocked+":"+file+"\x01"+argv("missing-tool")+"\x01", "permission")
	status, out, err := action(t, in, "execenv", "PATH="+file+":"+root+"\x01"+argv("tool")+"\x01")
	if err != nil || status != abi.MessageOK || out != "selected" {
		t.Fatalf("PATH past a non-directory = %v %q %v", status, out, err)
	}
}

func TestExecTypedFailures(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	failed(t, in, "exec", argv("dm-no-such-program"), "notexist")
	failed(t, in, "exec", argv("/no/such/program"), "notexist")
	failed(t, in, "exec", "", "invalid")

	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(plain, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	failed(t, in, "exec", argv(plain), "permission")
	failed(t, in, "execenv", "NOEQUALS\x01"+argv("true")+"\x01", "invalid")
	failed(t, in, "execenv", "=x\x01"+argv("true")+"\x01", "invalid")
}

func TestFifthProcessInACallFailsWithALimitError(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	status, out, err := action(t, in, "execmany", "5\x01"+argv("true"))
	want := "ok\nok\nok\nok\nlimit: a call may start 4 processes"
	if err != nil || status != abi.MessageOK || out != want {
		t.Fatalf("five processes = %v %q, %v; want four to run and the fifth to fail:\n%s", status, out, err, want)
	}
	// Each call into the extension starts again from zero.
	if status, out, err = action(t, in, "execmany", "4\x01"+argv("true")); err != nil || status != abi.MessageOK || out != "ok\nok\nok\nok" {
		t.Fatalf("four more in the next call = %v %q, %v", status, out, err)
	}
}

func TestFailedStartsCountTowardTheProcessLimit(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	_, out, _ := action(t, in, "execmany", "5\x01"+argv("dm-no-such-program"))
	if got := strings.Count(out, "notexist: "); got != 4 || !strings.HasSuffix(out, "limit: a call may start 4 processes") {
		t.Fatalf("five failed starts = %q, want four not found then the limit", out)
	}
}

func TestExecOutputAtTheCapPassesAndOverIt(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	if _, stdout, _ := execOK(t, in, sh("head -c 1048576 /dev/zero | tr '\\0' a")); len(stdout) != 1<<20 {
		t.Fatalf("stdout at the cap = %d bytes, want 1 MiB", len(stdout))
	}
	if _, _, stderr := execOK(t, in, sh("head -c 1048576 /dev/zero | tr '\\0' a >&2")); len(stderr) != 1<<20 {
		t.Fatalf("stderr at the cap = %d bytes, want 1 MiB", len(stderr))
	}
	out := failed(t, in, "exec", sh("head -c 1048577 /dev/zero"), "limit")
	if !strings.Contains(out, "stdout") {
		t.Fatalf("stdout over the cap = %q, want an error naming stdout", out)
	}
	out = failed(t, in, "exec", sh("head -c 1048577 /dev/zero >&2"), "limit")
	if !strings.Contains(out, "stderr") {
		t.Fatalf("stderr over the cap = %q, want an error naming stderr", out)
	}
}

func TestEndlessOutputIsKilledAtTheCap(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	start := time.Now()
	failed(t, in, "exec", argv("yes"), "limit")
	if time.Since(start) > 5*time.Second {
		t.Fatalf("endless output took %v to fail; it must be killed at the cap, not at the time limit", time.Since(start))
	}
}

// gone waits for the process to be gone, as kill with signal 0 says.
func gone(t *testing.T, pid int) {
	t.Helper()
	for range 100 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d is still running", pid)
}

// background starts a child that sleeps and writes its pid to a file, and waits for it, so the shell is its parent.
func background(t *testing.T) (script string, pid func() int) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	return "sleep 60 & echo $! > " + "'" + strings.ReplaceAll(pidFile, "'", "'\\''") + "'; wait", func() int {
		t.Helper()
		data, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatalf("the child never wrote its pid: %v", err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
}

func TestTimedOutProcessIsKilledWithItsChildren(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{Limits: exthost.ServerLimits{ExecTimeout: 500 * time.Millisecond}})
	script, child := background(t)
	start := time.Now()
	out := failed(t, in, "exec", sh(script), "limit")
	if !strings.Contains(out, "500ms") || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout = %q after %v, want a limit error at 500ms", out, time.Since(start))
	}
	gone(t, child())
	// The instance is not cut off: a time limit is an answer.
	if code, _, _ := execOK(t, in, argv("true")); code != 0 {
		t.Fatalf("exec after a timeout exited %d", code)
	}
}

func TestCallDeadlineKillsTheProcessGroup(t *testing.T) {
	table := deadlines(20 * time.Second)
	table[exthost.Action] = exthost.Deadline{Hard: 400 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table, Server: exthost.ServerConfig{ExecPATH: func() string { return os.Getenv("PATH") }}})
	in := loadServer(t, h, "serverhost")
	script, child := background(t)

	_, _, err := action(t, in, "exec", sh(script))
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline {
		t.Fatalf("cut-off = %+v, want the call's deadline", cut)
	}
	gone(t, child())
}

func TestPrivilegedCallOutsideAnActionIsAFault(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	_, err := h.Load(context.Background(), fixture(t, "serverinitexec"), exthost.KindServer)
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonTrap || !strings.Contains(cut.Error(), "legal only while an action runs") {
		t.Fatalf("exec from init = %v, want a trap saying it is legal only in an action", err)
	}
}

func TestViewModulesHaveNoProcessOrFilesystemImports(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	for _, name := range []string{"exec", "fs", "take"} {
		for _, got := range h.Imports(exthost.KindView) {
			if got == name {
				t.Fatalf("the view import table has %s", name)
			}
		}
	}
}

func TestFileRoundTrip(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	path := filepath.Join(t.TempDir(), "note.txt")

	if status, out, err := action(t, in, "write", path+"\x00hello\x00world"); err != nil || status != abi.MessageOK || out != "written" {
		t.Fatalf("write = %v %q, %v", status, out, err)
	}
	if status, out, err := action(t, in, "read", path); err != nil || status != abi.MessageOK || out != "hello\x00world" {
		t.Fatalf("read = %v %q, %v", status, out, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("created file = %v, %v; want mode 0644", info, err)
	}
	// A write replaces the whole file.
	action(t, in, "write", path+"\x00x")
	if data, _ := os.ReadFile(path); string(data) != "x" {
		t.Fatalf("file after an overwrite = %q, want x", data)
	}
	// An empty file is a file.
	action(t, in, "write", path+"\x00")
	if status, out, err := action(t, in, "read", path); err != nil || status != abi.MessageOK || out != "" {
		t.Fatalf("read of an empty file = %v %q, %v", status, out, err)
	}
	// The path is cleaned.
	dir := filepath.Dir(path)
	if status, out, _ := action(t, in, "read", dir+"/sub/../note.txt"); status != abi.MessageOK || out != "" {
		t.Fatalf("read through .. = %v %q", status, out)
	}
}

func TestFileNotFoundErrorsAreTyped(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	dir := t.TempDir()
	failed(t, in, "read", filepath.Join(dir, "missing"), "notexist")
	failed(t, in, "write", filepath.Join(dir, "no", "such", "dir", "f")+"\x00x", "notexist")
	if _, err := os.Stat(filepath.Join(dir, "no")); err == nil {
		t.Fatal("a write created a directory")
	}
	// A file where a directory should be.
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o644)
	failed(t, in, "read", filepath.Join(file, "child"), "notexist")
}

func TestFilePermissionErrorsAreTyped(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	in := serverHost(t, exthost.ServerConfig{})
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	os.WriteFile(secret, []byte("x"), 0o000)
	failed(t, in, "read", secret, "permission")
	failed(t, in, "write", secret+"\x00y", "permission")
	locked := filepath.Join(dir, "locked")
	os.Mkdir(locked, 0o555)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	failed(t, in, "write", filepath.Join(locked, "f")+"\x00y", "permission")
}

func TestFileInvalidRequestsAreTyped(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	dir := t.TempDir()
	failed(t, in, "read", "relative/path", "invalid")
	failed(t, in, "read", "", "invalid")
	failed(t, in, "write", "relative\x00x", "invalid")
	failed(t, in, "read", "~/file", "invalid")
	failed(t, in, "read", dir, "invalid")
	failed(t, in, "write", dir+"\x00x", "invalid")
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	failed(t, in, "read", fifo, "invalid")
	failed(t, in, "write", fifo+"\x00x", "invalid")
}

func TestFileSizeCap(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{Limits: exthost.ServerLimits{FileBytes: 1024}})
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	at := strings.Repeat("a", 1024)
	if status, _, err := action(t, in, "write", path+"\x00"+at); err != nil || status != abi.MessageOK {
		t.Fatalf("write at the cap = %v, %v", status, err)
	}
	if status, out, err := action(t, in, "read", path); err != nil || status != abi.MessageOK || out != at {
		t.Fatalf("read at the cap = %v %d bytes, %v", status, len(out), err)
	}

	failed(t, in, "write", path+"\x00"+at+"b", "limit")
	if data, _ := os.ReadFile(path); string(data) != at {
		t.Fatalf("a refused write changed the file to %d bytes", len(data))
	}
	big := filepath.Join(dir, "big")
	os.WriteFile(big, []byte(at+"b"), 0o644)
	failed(t, in, "read", big, "limit")
}

func TestDefaultFileCapIsOneMiB(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	big := filepath.Join(t.TempDir(), "big")
	os.WriteFile(big, make([]byte, 1<<20+1), 0o644)
	failed(t, in, "read", big, "limit")
	os.WriteFile(big, make([]byte, 1<<20), 0o644)
	if status, out, err := action(t, in, "read", big); err != nil || status != abi.MessageOK || len(out) != 1<<20 {
		t.Fatalf("read of 1 MiB = %v %d bytes, %v", status, len(out), err)
	}
}

func TestWritesNeverTouchTheAppBundle(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "Daddy Menu.app")
	macos := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(macos, "core"), []byte("binary"), 0o755)
	hardlink := filepath.Join(root, "hardlink")
	if err := os.Link(filepath.Join(macos, "core"), hardlink); err != nil {
		t.Fatal(err)
	}
	// A real path and a link name the bundle in the guard's eyes, and so does a symlinked ancestor.
	link := filepath.Join(root, "link")
	os.Symlink(bundle, link)
	dangling := filepath.Join(root, "dangling")
	os.Symlink(filepath.Join(macos, "created"), dangling)
	other := filepath.Join(root, "other")
	os.Mkdir(other, 0o755)

	in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
	alias := filepath.Join(root, "daddy menu.APP", "contents", "macos", "core")
	if _, err := os.Stat(alias); err == nil {
		failed(t, in, "write", alias+"\x00x", "permission")
		failed(t, in, "write", filepath.Join(filepath.Dir(alias), "new-alias")+"\x00x", "permission")
	}
	for _, path := range []string{
		hardlink,
		filepath.Join(macos, "core"),
		filepath.Join(macos, "created"),
		filepath.Join(bundle, "Contents", "Info.plist"),
		filepath.Join(link, "Contents", "MacOS", "core"),
		filepath.Join(link, "new"),
		dangling,
		filepath.Join(other, "..", "Daddy Menu.app", "new"),
		bundle,
	} {
		out := failed(t, in, "write", path+"\x00x", "permission")
		if !strings.Contains(out, "app bundle") {
			t.Errorf("write to %s = %q, want a refusal naming the app bundle", path, out)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(macos, "core")); string(data) != "binary" {
		t.Fatalf("the bundle's executable is now %q", data)
	}
	for _, path := range []string{filepath.Join(macos, "created"), filepath.Join(bundle, "Contents", "Info.plist")} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%s exists after a refused write", path)
		}
	}
	// The bundle may be read, and a sibling whose name starts with its name may be written.
	if status, out, _ := action(t, in, "read", filepath.Join(macos, "core")); status != abi.MessageOK || out != "binary" {
		t.Fatalf("read of the bundle = %v %q", status, out)
	}
	sibling := filepath.Join(root, "Daddy Menu.app.bak")
	if status, _, err := action(t, in, "write", sibling+"\x00x"); err != nil || status != abi.MessageOK {
		t.Fatalf("write beside the bundle = %v, %v", status, err)
	}
}

func TestBundleSymlinksDoNotBlockOutsideWrites(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "DaddyMenu.app")
	resources := filepath.Join(bundle, "Contents", "Resources")
	macos := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(resources, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/no/such", filepath.Join(resources, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", filepath.Join(resources, "loop")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(macos, "bin")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(root, "hard")
	if err := os.Link(bin, hard); err != nil {
		t.Fatal(err)
	}
	in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
	outside := filepath.Join(root, "cache.json")
	for _, data := range []string{"hello", "replaced"} {
		status, out, err := action(t, in, "write", outside+"\x00"+data)
		if err != nil || status != abi.MessageOK {
			t.Fatalf("write outside = %v %q %v", status, out, err)
		}
		if got, err := os.ReadFile(outside); err != nil || string(got) != data {
			t.Fatalf("outside file = %q %v", got, err)
		}
	}
	failed(t, in, "write", hard+"\x00changed", "permission")
	if got, err := os.ReadFile(bin); err != nil || string(got) != "binary" {
		t.Fatalf("bundle file = %q %v", got, err)
	}
}

func TestFailedCreateLeavesNoEmptyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can list a directory with mode 000")
	}
	root := t.TempDir()
	bundle := filepath.Join(root, "DaddyMenu.app")
	secret := filepath.Join(bundle, "Contents", "Secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secret, 0o700) })
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
	outside := filepath.Join(root, "cache.json")
	failed(t, in, "write", outside+"\x00hello", "permission")
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("failed create left a file: %v", err)
	}
	if err := os.Chmod(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(secret, "keep")); err != nil || string(got) != "keep" {
		t.Fatalf("bundle file = %q %v", got, err)
	}
}

func TestExecCompletionKillsSurvivingChildren(t *testing.T) {
	for _, redirect := range []string{"", " >/dev/null 2>&1", ";exit 3"} {
		t.Run(strconv.Itoa(len(redirect)), func(t *testing.T) {
			in := serverHost(t, exthost.ServerConfig{})
			script, child := background(t)
			if redirect != ";exit 3" {
				script = strings.Replace(script, "sleep 60 &", "sleep 60"+redirect+" &", 1)
			}
			script = strings.TrimSuffix(script, "; wait")
			if redirect == ";exit 3" {
				script += redirect
			}
			status, out, err := action(t, in, "exec", sh(script))
			pid := child()
			t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
			if err != nil {
				t.Fatal(err)
			}
			if redirect != " >/dev/null 2>&1" && (status != abi.MessageError || !strings.HasPrefix(out, "other: ")) {
				t.Fatalf("incomplete output: %v %q", status, out)
			}
			if redirect == " >/dev/null 2>&1" && status != abi.MessageOK {
				t.Fatalf("redirected output: %v %q", status, out)
			}
			gone(t, pid)
		})
	}
}

func TestExecUsesCurrentDirectoryPATHEntries(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("echo", []byte("#!/bin/sh\nprintf selected"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".", "", ":/bin", "missing:.", "missing:"} {
		status, out, err := action(t, in, "execenv", "PATH="+path+"\x01"+argv("echo")+"\x01")
		if err != nil || status != abi.MessageOK || out != "selected" {
			t.Fatalf("PATH=%q: %v %q %v", path, status, out, err)
		}
	}
	if _, out, _ := execOK(t, in, argv("./echo")); out != "selected" {
		t.Fatalf("relative executable output = %q", out)
	}
}

func TestExecSkipsInaccessiblePATHCandidate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores owner permission restriction")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "echo"), []byte("#!/bin/sh\necho wrong"), 0o011); err != nil {
		t.Fatal(err)
	}
	in := serverHost(t, exthost.ServerConfig{})
	status, out, err := action(t, in, "execenv", "PATH="+dir+":/bin\x01"+argv("echo", "selected")+"\x01")
	if err != nil || status != abi.MessageOK || out != "selected\n" {
		t.Fatalf("exec = %v %q %v", status, out, err)
	}
}

func TestExecInvalidEnvironmentDoesNotDiscloseValue(t *testing.T) {
	in := serverHost(t, exthost.ServerConfig{})
	for _, entry := range []string{"credential-without-equals", "=secret", "TOKEN=secret\x00"} {
		out := failed(t, in, "execinvalidenv", entry, "invalid")
		if strings.Contains(out, entry) || strings.Contains(out, "secret") {
			t.Fatalf("environment disclosed: %q", out)
		}
	}
}

func TestExecDefaultResolvesLoginShellPATH(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "login-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nPATH='"+dir+":/bin'\neval \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dm-login-tool"), []byte("#!/bin/sh\nprintf resolved"), 0o755); err != nil {
		t.Fatal(err)
	}
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(20 * time.Second)})
	in := loadServer(t, h, "serverhost")
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin")
	if _, out, _ := execOK(t, in, argv("dm-login-tool")); out != "resolved" {
		t.Fatalf("output = %q", out)
	}
}

func TestCancelledExecDoesNotStartAfterPATHResolution(t *testing.T) {
	resolving, release := make(chan struct{}), make(chan struct{})
	in := serverHost(t, exthost.ServerConfig{ExecPATH: func() string {
		close(resolving)
		<-release
		return "/usr/bin:/bin"
	}})
	marker := filepath.Join(t.TempDir(), "started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := in.Call(ctx, exthost.Action, abi.EncodeAction("exec", []byte(argv("/usr/bin/touch", marker))))
		done <- err
	}()
	select {
	case <-resolving:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("exec never reached PATH resolution")
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled call succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled call did not return")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled exec started its program: %v", err)
	}
}

func TestCreateFileWithSearchOnlyDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	for _, modes := range [][2]os.FileMode{{0o700, 0o300}, {0o100, 0o700}, {0o100, 0o300}} {
		t.Run(strconv.FormatUint(uint64(modes[0]), 8)+"-"+strconv.FormatUint(uint64(modes[1]), 8), func(t *testing.T) {
			root := t.TempDir()
			bundle := filepath.Join(root, "Protected.app")
			ancestor := filepath.Join(root, "ancestor")
			drop := filepath.Join(ancestor, "drop")
			if err := os.MkdirAll(drop, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(bundle, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(ancestor, 0o700); os.Chmod(drop, 0o700) })
			if err := os.Chmod(drop, modes[1]); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(ancestor, modes[0]); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(drop, "os-created"), []byte("allowed"), 0o600); err != nil {
				t.Fatalf("OS rejected creation: %v", err)
			}
			in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
			path := filepath.Join(drop, "host-created")
			for _, data := range []string{"created", "replaced", ""} {
				status, out, err := action(t, in, "write", path+"\x00"+data)
				if err != nil || status != abi.MessageOK {
					t.Fatalf("write = %v %q %v", status, out, err)
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != data {
					t.Fatalf("file = %q %v", got, err)
				}
			}
		})
	}
}

func TestConcurrentFileCreationAndReplacement(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(20 * time.Second)})
	const count = 8
	instances := make([]*exthost.Instance, count)
	for i := range instances {
		instances[i] = loadServer(t, h, "serverhost")
	}
	root := t.TempDir()
	for round := range 16 {
		path := filepath.Join(root, strconv.Itoa(round))
		start := make(chan struct{})
		done := make(chan error, count)
		for i, in := range instances {
			go func() {
				<-start
				result, err := in.Call(context.Background(), exthost.Action, abi.EncodeAction("write", []byte(path+"\x00"+strconv.Itoa(i))))
				if err == nil {
					status, body, ok := abi.DecodeResult(result.Output)
					if !ok || status != abi.MessageOK {
						err = errors.New(string(body))
					}
				}
				done <- err
			}()
		}
		close(start)
		var firstErr error
		for range count {
			if err := <-done; err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if firstErr != nil {
			t.Fatalf("concurrent create: %v", firstErr)
		}
		if data, err := os.ReadFile(path); err != nil || len(data) != 1 {
			t.Fatalf("file = %q %v", data, err)
		}
	}
}

func TestCancelledServerPATHWaitReturnsBeforeResolver(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(20 * time.Second), Server: exthost.ServerConfig{ExecPATH: func() string {
		close(started)
		<-release
		return "/usr/bin:/bin"
	}}})
	first, second := loadServer(t, h, "serverhost"), loadServer(t, h, "serverhost")
	t.Cleanup(func() { close(release) })
	go first.Call(context.Background(), exthost.Action, abi.EncodeAction("exec", []byte(argv("/usr/bin/true"))))
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("resolver never started")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := second.Call(ctx, exthost.Action, abi.EncodeAction("exec", []byte(argv("/usr/bin/true"))))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled waiter succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter blocked on resolver")
	}
}

func TestServerPATHProbeCancellationKillsChildren(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(strconv.FormatBool(deadline), func(t *testing.T) {
			root := t.TempDir()
			shell, pidFile := filepath.Join(root, "shell"), filepath.Join(root, "pids")
			script := "#!/bin/sh\nsleep 60 &\nprintf '%s %s' \"$$\" \"$!\" > '" + pidFile + "'\nwait\n"
			if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			table := deadlines(20 * time.Second)
			if deadline {
				// Allow process startup under build load before testing deadline cleanup.
				table[exthost.Action] = exthost.Deadline{Hard: 2 * time.Second}
			}
			h, _ := newHost(t, exthost.Config{Deadlines: table})
			in := loadServer(t, h, "serverhost")
			t.Setenv("SHELL", shell)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := in.Call(ctx, exthost.Action, abi.EncodeAction("exec", []byte(argv("/usr/bin/true"))))
				done <- err
			}()
			var pids []int
			t.Cleanup(func() {
				for _, pid := range pids {
					syscall.Kill(pid, syscall.SIGKILL)
				}
			})
			until := time.Now().Add(3 * time.Second)
			for time.Now().Before(until) {
				data, _ := os.ReadFile(pidFile)
				fields := strings.Fields(string(data))
				if len(fields) == 2 {
					for _, field := range fields {
						pid, err := strconv.Atoi(field)
						if err != nil {
							t.Fatal(err)
						}
						pids = append(pids, pid)
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if len(pids) != 2 {
				t.Fatal("probe did not start")
			}
			if !deadline {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("cancelled probe succeeded")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("cancelled probe did not return")
			}
			for _, pid := range pids {
				gone(t, pid)
			}
			if err := os.WriteFile(shell, []byte("#!/bin/sh\neval \"$2\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			execOK(t, loadServer(t, h, "serverhost"), argv("/usr/bin/true"))
		})
	}
}
