package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// systemDarkMode reads or sets the desktop appearance, which the popover follows each time it opens.
func systemDarkMode(t *testing.T, set *bool) bool {
	t.Helper()
	script := `tell application "System Events" to tell appearance preferences to get dark mode`
	if set != nil {
		script = fmt.Sprintf(`tell application "System Events" to tell appearance preferences to set dark mode to %t`, *set)
	}
	out, err := exec.Command("osascript", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("osascript: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out)) == "true"
}

// This test runs the dev app bundle on the real display and clicks its real tray button. It requires an unlocked
// desktop, Accessibility and event-posting access, and permission to change the system appearance, which it restores.
// Run with DM_NATIVE_UI_TEST=1. DM_LIVE_EVIDENCE names the directory that keeps the screenshots and logs; it defaults to
// a temporary one that is removed.
//
// For each appearance it starts a fresh shell and core in a fresh HOME whose workspace holds the hostdemo fixture,
// with the development trigger armed, and captures the popover three times:
//
//	loading     the core announced every widget but sent no tree yet (the trigger holds them back)
//	loaded      SIGUSR1 let the first trees through, which clears loading
//	stopped     SIGUSR2 re-rendered every widget and the fixture, which spins on its second render, was cut off
func TestLiveHostStates(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	original := systemDarkMode(t, nil)
	t.Cleanup(func() { systemDarkMode(t, &original) })

	dir := binaries(t)
	for _, dark := range []bool{false, true} {
		appearance := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(appearance, func(t *testing.T) {
			systemDarkMode(t, &dark)
			home := shortTemp(t)
			installHostDemo(t, home)
			cmd, l := startShell(t, dir, "HOME="+home, devTriggerEnv+"=1")
			pid := l.waitFor(`^core: listening pid=(\d+)$`)[1]
			l.waitForAll(`^core: dev trigger armed`, `^core: popover visible=false$`)
			core, err := strconv.Atoi(pid)
			if err != nil {
				t.Fatal(err)
			}
			popover := func(args ...string) {
				t.Helper()
				out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("live-popover %v: %v\n%s", args, err, out)
				}
			}
			shot := func(state string) {
				t.Helper()
				popover("capture", filepath.Join(evidence, fmt.Sprintf("%s-%s.png", state, appearance)))
			}

			popover("open")
			l.waitFor(`^core: popover visible=true$`)
			shot("1-loading")

			if err := syscall.Kill(core, syscall.SIGUSR1); err != nil {
				t.Fatal(err)
			}
			// The fixture is the only widget: the starter runs only while the workspace has no user widget.
			l.waitFor(`^core: dev trigger: released 1 held trees err=<nil>$`)
			shot("2-loaded")

			if err := syscall.Kill(core, syscall.SIGUSR2); err != nil {
				t.Fatal(err)
			}
			l.waitFor(`^registry: hostdemo: render stopped responding: .*hard deadline`)
			shot("3-stopped")

			popover("close")
			l.waitFor(`^core: popover visible=false$`)
			cmd.Process.Kill()
			l.waitEnd(hangGuard())
			if err := os.WriteFile(filepath.Join(evidence, "log-"+appearance+".txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}
