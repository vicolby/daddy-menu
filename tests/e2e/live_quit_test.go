package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func requireNativeQuitDesktop(t *testing.T) {
	t.Helper()
	requireLiveDesktop(t)
	out, err := exec.Command("swift", "./testdata/live-popover.swift", "0", "desktop-state").CombinedOutput()
	if err != nil {
		t.Fatalf("query desktop: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) == "locked" {
		t.Skip("native Quit inputs require an unlocked desktop")
	}
}

func TestLiveQuitMenuAndShortcutPreserveUnresolvedChanges(t *testing.T) {
	t.Parallel()
	requireNativeQuitDesktop(t)
	for _, input := range []string{"menu-quit", "cmd-q"} {
		t.Run(input, func(t *testing.T) {
			home := shortTemp(t)
			cmd, l := startShell(t, binaries(t), "HOME="+home, fakeAgentEnv+"="+fakeAgent(t))
			corePID(t, l)
			ui := func(args ...string) {
				t.Helper()
				out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("live-popover %v: %v\n%s", args, err, out)
				}
			}
			scratch := shortTemp(t)
			started, release, agentPID := filepath.Join(scratch, "started"), filepath.Join(scratch, "release"), filepath.Join(scratch, "pid")
			ui("open")
			ui("type", "pid "+agentPID+" ; write NOTES.md hello ; signal "+started+" ; wait "+release)
			waitFile(t, started)
			// Each quit must reach the shell and be refused, not just leave an open popover open.
			ui(input)
			l.waitFor(`shell: quit refused`)
			ui("visible")
			if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
				t.Fatalf("shell quit during a running turn: %v", err)
			}
			if err := os.WriteFile(release, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(agentPID)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(string(data))
			if err != nil || !processGone(pid) {
				t.Fatalf("agent did not finish: pid=%q, %v", data, err)
			}
			ui(input)
			l.waitFor(`shell: quit refused`)
			ui("visible")
			data, err = os.ReadFile(filepath.Join(workspaceOf(home), "NOTES.md"))
			if err != nil || string(data) != "hello" {
				t.Fatalf("unresolved change was lost: %q, %v", data, err)
			}
		})
	}
}

func TestLiveQuitMenuAndShortcutEndBothProcesses(t *testing.T) {
	t.Parallel()
	requireNativeQuitDesktop(t)
	for _, input := range []string{"menu-quit", "cmd-q"} {
		t.Run(input, func(t *testing.T) {
			cmd, l := startShell(t, binaries(t))
			pid := corePID(t, l)
			for _, command := range []string{"open", input} {
				out, err := exec.Command("swift", "./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid), command).CombinedOutput()
				if err != nil {
					t.Fatalf("live-popover %s: %v\n%s", command, err, out)
				}
			}
			l.waitEnd(hangGuard())
			if err := cmd.Wait(); err != nil {
				t.Fatalf("shell exit: %v", err)
			}
			if !processGone(pid) {
				t.Fatalf("core %d outlived the shell", pid)
			}
		})
	}
}
