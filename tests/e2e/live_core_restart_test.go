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
	"time"
)

// firstTreeSettle and treeSettle are how long a core takes to send the starter widget's first tree, from a cold Wasm
// compilation cache and a warm one: the core logs nothing when it does, and the live shell has no test driver to ask.
const (
	firstTreeSettle = 45 * time.Second
	treeSettle      = 12 * time.Second
)

// This test runs the dev app bundle on the real display and drives its real tray button, like TestLiveHostStates. Run
// with DM_NATIVE_UI_TEST=1; DM_LIVE_EVIDENCE names the directory that keeps the screenshots and logs.
//
// For each appearance it captures the open popover while the core is
//
//	connected    the starter widget's real tree
//	restarting   killed with SIGKILL, with the starter's last tree under a "Core restarting" card
//	restarted    back, with the banner gone
//	down         killed on every restart until the supervisor gives up, with the recovery text above the last tree
func TestLiveCoreRestart(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 to drive the real menu bar and display")
	}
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
			// The first restart waits long enough to capture it; the second run reaches down in milliseconds.
			for _, run := range []struct{ backoff, last string }{
				{"30000,600000", "restarted"},
				{"10,80", "down"},
			} {
				cmd, l := startShell(t, dir, "HOME="+shortTemp(t), "DM_TEST_BACKOFF_MS="+run.backoff)
				m := l.waitFor(`shell: connected to core pid=(\d+)`)
				popover := func(args ...string) {
					t.Helper()
					out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
					if err != nil {
						t.Fatalf("live-popover %v: %v\n%s", args, err, out)
					}
				}
				shot := func(state string) {
					t.Helper()
					popover("open") // a long wait can dismiss the popover; a closed one is clicked open, an open one is left
					popover("capture", filepath.Join(evidence, state+"-"+appearance+".png"))
				}
				kill := func(m []string) {
					t.Helper()
					pid, _ := strconv.Atoi(m[1])
					if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
						t.Fatal(err)
					}
				}
				l.waitFor(`^core: popover visible=false$`)
				popover("open")
				l.waitFor(`^core: popover visible=true$`)

				time.Sleep(firstTreeSettle)
				if run.last == "restarted" {
					shot("1-connected")
					// 30000,600000: the first death waits 30s, and each death after that doubles it.
					attempt := restartAttempt(l.seen)
					delay, _ := backoffDelay(attempt, 30*time.Second, 600*time.Second)
					kill(m)
					l.waitFor(fmt.Sprintf(`shell: core restarting attempt=%d delay=%s`, attempt, delay))
					shot("2-restarting")
					l.waitFor(`shell: connected to core pid=`)
					time.Sleep(treeSettle)
					shot("3-restarted")
				} else {
					// 10, 20 and 40ms, then the 80ms cap is refused on the fourth death.
					attempt := restartAttempt(l.seen)
					kill(m)
					for attempt < 4 {
						kill(l.waitFor(`shell: connected to core pid=(\d+)`))
						attempt = restartAttempt(l.seen)
					}
					l.waitFor(`shell: core down: the core stopped 4 times in a row`)
					shot("4-down")
				}
				popover("close")
				cmd.Process.Kill()
				l.waitEnd(hangGuard())
				name := "log-" + run.last + "-" + appearance + ".txt"
				if err := os.WriteFile(filepath.Join(evidence, name), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
