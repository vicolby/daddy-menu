package e2e_test

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/view"
)

// coreRestartBackoff makes the first restart wait long enough to look at the popover, and the cap far away.
const coreRestartBackoff = "DM_TEST_BACKOFF_MS=1500,600000"

// waitCoreState polls the driver until the shell's view of the core is want.
func waitCoreState(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if d.do("core-state") == "ok "+want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the core state never became %q, last %q", want, d.do("core-state"))
}

func killCore(t *testing.T, l *logs) int {
	t.Helper()
	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	return pid
}

// waitDrawn polls the draw list until it holds want, and returns it.
func waitDrawn(t *testing.T, d *driver, want string) string {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	for time.Now().Before(deadline) {
		if list := drawn(d); drawListContains(list, want) {
			return list
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never drawn:\n%s", want, drawn(d))
	return ""
}

// drawListContains also reads consecutive glyph runs as visible text, since a label may wrap. A wrap drops the space it
// breaks at, and a long word may break without one, so the runs are read both joined by a space and joined directly.
func drawListContains(list, want string) bool {
	if strings.Contains(list, want) {
		return true
	}
	var runs []string
	found := func() bool {
		return strings.Contains(strings.Join(runs, " "), want) || strings.Contains(strings.Join(runs, ""), want)
	}
	for _, line := range strings.Split(list, "\n") {
		if strings.HasPrefix(line, "glyphs ") {
			if start := strings.IndexByte(line, '"'); start >= 0 {
				if quoted, err := strconv.QuotedPrefix(line[start:]); err == nil {
					run, _ := strconv.Unquote(quoted)
					runs = append(runs, run)
				}
			}
		} else {
			if found() {
				return true
			}
			runs = runs[:0]
		}
	}
	return found()
}

func drawn(d *driver) string { return strings.Join(d.query("draw-list"), "\n") }

func TestKillingTheCoreKeepsEveryTreeUnderACoreRestartingState(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t, coreRestartBackoff)
	waitForStarter(t, d)
	tree, err := view.Finish(view.Card("Build", view.Text("passing")))
	if err != nil {
		t.Fatal(err)
	}
	if reply := d.do(fmt.Sprintf("put-tree ci %x", tree)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	d.do("open-popover")
	if got := d.do("core-state"); got != "ok connected" {
		t.Fatalf("core-state before the kill answered %q", got)
	}
	before := drawn(d)
	if strings.Contains(before, "Core restarting") {
		t.Fatalf("a running core drew the restarting state:\n%s", before)
	}

	killCore(t, l)
	waitCoreState(t, d, "restarting")
	list := drawn(d)
	for _, want := range []string{`"Core restarting"`, `"Ask for a widget"`, `"passing"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the popover lacks %q while the core restarts:\n%s", want, list)
		}
	}
	if got := d.query("tree-summary"); len(got) != 2 {
		t.Fatalf("the retained trees changed on a restart (ci, starter): %q", got)
	}
	if got := d.query("tree-bytes ci"); len(got) != 1 || got[0] != fmt.Sprintf("%x", tree) {
		t.Fatalf("the ci tree is not the one the dead core's session put: %q", got)
	}
}

func TestTheRestartedCoresLaunchRenderReplacesTreesInPlaceAndClearsTheState(t *testing.T) {
	t.Parallel()
	_, l, d := startDriver(t, "DM_TEST_BACKOFF_MS=300,600000")
	waitForStarter(t, d)
	stale, err := view.Finish(view.Card("Stale", view.Text("stale starter")))
	if err != nil {
		t.Fatal(err)
	}
	if reply := d.do(fmt.Sprintf("put-tree starter %x", stale)); reply != "ok stored" {
		t.Fatalf("put-tree answered %q", reply)
	}
	d.do("open-popover")

	pid := killCore(t, l)
	waitCoreState(t, d, "restarting")
	if list := drawn(d); !strings.Contains(list, `"stale starter"`) || !strings.Contains(list, `"Core restarting"`) {
		t.Fatalf("the last tree and the state are not both drawn:\n%s", list)
	}

	m := l.waitFor(`shell: connected to core pid=(\d+)`)
	if again, _ := strconv.Atoi(m[1]); again == pid {
		t.Fatalf("still pid %d", pid)
	}
	waitCoreState(t, d, "connected")
	list := waitDrawn(t, d, `"Ask for a widget"`)
	for _, gone := range []string{"stale starter", "Core restarting", "Core is down"} {
		if strings.Contains(list, gone) {
			t.Fatalf("%q is still drawn after the core came back:\n%s", gone, list)
		}
	}
	if got := d.query("tree-summary"); len(got) != 1 || !strings.Contains(got[0], "widget=starter ") {
		t.Fatalf("the retained trees after the restart: %q", got)
	}
}

func TestACoreThatKeepsDyingEndsDownWithHowToRecover(t *testing.T) {
	t.Parallel()
	cmd, l, d := startDriver(t, "DM_TEST_BACKOFF_MS=10,80")
	waitForStarter(t, d)
	d.do("open-popover")

	// 10, 20 and 40ms restarts, then the 80ms the cap allows is refused: the fourth death.
	// A core that exits before listening has already spent an attempt, so the kill that reaches four may be an earlier pass of this loop.
	for {
		killCore(t, l)
		if restartAttempt(l.seen) >= 4 {
			break
		}
	}
	l.waitFor(`shell: core down: the core stopped 4 times in a row`)
	waitCoreState(t, d, "down")
	list := drawn(d)
	for _, want := range []string{`"Core is down"`, "Quit Daddy Menu", `"the core stopped 4 times in a row`, `"Ask for a widget"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the down popover lacks %q:\n%s", want, list)
		}
	}
	if strings.Contains(list, "Core restarting") {
		t.Fatalf("down still says restarting:\n%s", list)
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the shell ended when the core went down: %v", err)
	}
}
