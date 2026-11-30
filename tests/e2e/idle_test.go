package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
)

// The idle tests hold the "idle means idle" rule against the real shell, core and Wasm host through the host counters
// the test driver's counters query reports for both processes. The dev core serves its snapshot on the socket
// DM_CORE_COUNTERS names, and the driver reads that socket while answering counters. The socket is not the wire, so the
// read is not a wire message. They launch the dev app with the starter widget and a fixture widget that fetches
// from its server module, so there is real work to be idle after.
//
// The window is a fixed length, but nothing here races it: a counter that moves during it is a violation however
// the moves are timed, and the one tolerance, a few wakeups, is far below what a timer of any useful period causes.
const (
	// idleWindow is how long each idle check watches an app that has nothing to do.
	idleWindow = 2 * time.Second
	// idleWakeups is how many wakeups a process may take over a window with nothing to do. The reads that bracket the
	// window each wake both processes: the driver's stdin wakes the shell, and the shell reading the core's counters
	// socket wakes the core. The Go runtime also keeps a background thread that wakes about once a minute, so a
	// sleeping process takes a handful, and up to about ten has been seen.
	// A polling timer with a period under 100 ms takes more than the limit over the window.
	idleWakeups = 20
	// settleBound is how long an app gets to finish what it was doing before its idle window starts anyway.
	settleBound = 20 * time.Second
	// idleFixture is the widget that asks its server for data whenever it is shown.
	idleFixture = "serverdata"

	// shellPollEnv and corePollEnv make a dev shell or core run a polling timer with the given period in milliseconds.
	// They only exist to prove the idle tests catch one, and a release build ignores them.
	shellPollEnv = "DM_SHELL_TEST_POLL_MS"
	corePollEnv  = "DM_CORE_TEST_POLL_MS"
	// coreCountersEnv names the socket a dev core serves its counters on. The shell's test driver reads the same variable.
	coreCountersEnv = "DM_CORE_COUNTERS"
)

// hostSnapshot is every counter the driver's counters query reported at one moment, shell and core together.
type hostSnapshot struct {
	counters map[string]int
}

// idleApp is the dev app under an idle test.
type idleApp struct {
	t *testing.T
	d *driver
	l *logs
}

// startIdleApp launches the dev app with the starter widget and the fixture widget, in a fresh home, and returns once
// the core has delivered both widgets' trees. extra is added to the shell's environment, and so to the core's.
func startIdleApp(t *testing.T, extra ...string) *idleApp {
	t.Helper()
	home := shortTemp(t)
	installFixture(t, home, idleFixture)
	counters := filepath.Join(shortTemp(t), "c")
	env := append([]string{fakeAgentEnv + "=" + fakeAgent(t), coreCountersEnv + "=" + counters}, extra...)
	_, l, d := startDriverIn(t, home, env...)
	t.Cleanup(func() {
		if t.Failed() {
			for {
				select {
				case line, ok := <-l.lines:
					if !ok {
						return
					}
					t.Log(line)
				default:
					return
				}
			}
		}
	})
	l.waitFor(`shell: connected to core pid=\d+, negotiated protocol 1\.1`)
	app := &idleApp{t: t, d: d, l: l}
	app.waitTrees("starter", idleFixture)
	app.waitFixtureAnswer()
	return app
}

// waitTrees polls until the core has delivered a real tree for each widget.
func (a *idleApp) waitTrees(widgets ...string) {
	a.t.Helper()
	deadline := time.Now().Add(hangGuard)
	for time.Now().Before(deadline) {
		summary := strings.Join(a.d.query("tree-summary"), "\n")
		ready := true
		for _, w := range widgets {
			ready = ready && hasRealTree(summary, w)
		}
		if ready {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.t.Fatalf("no tree for %v arrived, the summary is:\n%s", widgets, strings.Join(a.d.query("tree-summary"), "\n"))
}

// waitFixtureAnswer polls until the fixture shows what its server answered when the core delivered shown at launch. The
// server module builds after the view module, so the answer is the one event that says the launch work has ended, which
// no lull in the counters can.
func (a *idleApp) waitFixtureAnswer() {
	a.t.Helper()
	const want = "answer=hello from server to popover #1"
	deadline := time.Now().Add(hangGuard)
	got := ""
	for time.Now().Before(deadline) {
		if got = textWithPrefix(a.t, a.d, idleFixture, "answer="); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.t.Fatalf("the fixture shows %q, want %q", got, want)
}

// hasRealTree reports whether the summary's line for widget shows a tree from the core, not a host state.
func hasRealTree(summary, widget string) bool {
	for _, line := range strings.Split(summary, "\n") {
		if strings.Contains(line, "widget="+widget+" ") && strings.Contains(line, "host=nil") {
			return true
		}
	}
	return false
}

// snapshot reads both processes' counters from the driver's counters query.
func (a *idleApp) snapshot() hostSnapshot {
	a.t.Helper()
	lines := a.d.query("counters")
	counters := map[string]int{}
	for _, line := range lines {
		name, value, ok := strings.Cut(line, " ")
		n, err := strconv.Atoi(value)
		if !ok || err != nil {
			a.t.Fatalf("counters line %q is not \"name value\"", line)
		}
		counters[name] = n
	}
	for _, name := range []string{
		"painted_frames", "frames_requested", "wire_sent", "wire_received", "wakeups", "rss_bytes",
		"core_wire_messages", "core_wasm_calls", "core_wakeups", "core_rss_bytes",
	} {
		if _, ok := counters[name]; !ok {
			a.t.Fatalf("counters query has no %s:\n%s", name, strings.Join(lines, "\n"))
		}
	}
	return hostSnapshot{counters: counters}
}

// idleViolations lists what moved between two snapshots of an app that has nothing to do.
func idleViolations(before, after hostSnapshot) []string {
	var out []string
	still := func(name string) {
		if before.counters[name] != after.counters[name] {
			out = append(out, fmt.Sprintf("%s moved from %d to %d", name, before.counters[name], after.counters[name]))
		}
	}
	for _, name := range []string{"painted_frames", "frames_requested", "wire_sent", "wire_received", "core_wire_messages", "core_wasm_calls"} {
		still(name)
	}
	if woke := after.counters["wakeups"] - before.counters["wakeups"]; woke > idleWakeups {
		out = append(out, fmt.Sprintf("shell took %d wakeups in the window, at most %d are a sleeping process", woke, idleWakeups))
	}
	if woke := after.counters["core_wakeups"] - before.counters["core_wakeups"]; woke > idleWakeups {
		out = append(out, fmt.Sprintf("core took %d wakeups in the window, at most %d are a sleeping process", woke, idleWakeups))
	}
	return out
}

// settleProbes is how many probe windows in a row must show no work before an app counts as settled. Work that follows
// a turn, such as the watcher seeing the files it wrote, lands a moment after the last message, so one quiet probe is
// not proof.
const settleProbes = 6

// settle returns once the app has stopped doing what it was doing: settleProbes probe windows in a row in which no work
// counter moves. It is bounded and never fails, because an app that does not settle is one whose idle window then
// reports why.
func (a *idleApp) settle() {
	a.t.Helper()
	deadline := time.Now().Add(settleBound)
	quiet := 0
	for quiet < settleProbes && time.Now().Before(deadline) {
		before := a.snapshot()
		time.Sleep(250 * time.Millisecond)
		if len(idleViolations(before, a.snapshot())) == 0 {
			quiet++
		} else {
			quiet = 0
		}
	}
}

// idle lets the app settle, watches it for the idle window, and returns what moved.
func (a *idleApp) idle() []string {
	a.t.Helper()
	a.settle()
	return a.window()
}

// window watches the app for the idle window as it is and returns what moved.
func (a *idleApp) window() []string {
	a.t.Helper()
	before := a.snapshot()
	time.Sleep(idleWindow)
	return idleViolations(before, a.snapshot())
}

// requireIdle fails the test with everything that moved in an idle window.
func (a *idleApp) requireIdle(stage string) {
	a.t.Helper()
	if moved := a.idle(); len(moved) > 0 {
		a.t.Fatalf("%s: the app was not idle:\n  %s", stage, strings.Join(moved, "\n  "))
	}
}

func TestTheAppIsIdleAfterLaunchAfterATurnAndAfterThePopoverCloses(t *testing.T) {
	app := startIdleApp(t)
	d := app.d

	app.requireIdle("after launch")

	// Opening shows the popover and asks the fixture's server for data, so every counter that idle holds still has to
	// move here, or the idle checks would pass on counters that cannot move.
	opened := app.snapshot()
	d.do("open-popover")
	waitDrawn(t, d, `"answer=hello from server to popover #`)
	worked := app.snapshot()
	for _, name := range []string{"painted_frames", "frames_requested", "wire_sent", "wire_received", "core_wire_messages", "core_wasm_calls"} {
		if worked.counters[name] <= opened.counters[name] {
			t.Fatalf("opening the popover left %s at %d: the counter does not move with the work", name, worked.counters[name])
		}
	}
	for _, name := range []string{"rss_bytes", "core_rss_bytes"} {
		if worked.counters[name] <= 0 {
			t.Fatalf("%s is %d", name, worked.counters[name])
		}
	}
	d.do("close-popover")
	app.requireIdle("after the popover closes")

	// One turn with the fake agent, kept: the agent runs, the change session reports a change, and Keep closes it.
	d.do("open-popover")
	d.do("type write NOTES.md hello")
	if reply := d.do("submit"); reply != "ok sent" {
		t.Fatalf("submit: %q", reply)
	}
	waitComposer(t, d, `tone=changed`)
	kept := app.snapshot().counters["wire_received"]
	if reply := d.do("keep"); reply != "ok" {
		t.Fatalf("keep: %q", reply)
	}
	waitShellCounter(t, app, "wire_received", kept+1)
	d.do("close-popover")
	app.requireIdle("after a kept turn and the popover closes")
}

// waitShellCounter polls until the shell's counter reaches at least want.
func waitShellCounter(t *testing.T, app *idleApp, name string, want int) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	got := 0
	for time.Now().Before(deadline) {
		if got = app.snapshot().counters[name]; got >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("shell %s is %d, want at least %d", name, got, want)
}

// A polling timer in either process is exactly what the idle test exists to catch, so each runs once with one injected
// into a test build of that process and the idle check must report it.
func TestTheIdleCheckCatchesAPollingTimerInEitherProcess(t *testing.T) {
	for _, c := range []struct{ process, env string }{{"shell", shellPollEnv}, {"core", corePollEnv}} {
		t.Run(c.process, func(t *testing.T) {
			app := startIdleApp(t, c.env+"=10")
			// An app with a timer running never settles, so it is watched as it is.
			moved := app.window()
			if want := c.process + " took "; !strings.Contains(strings.Join(moved, "\n"), want) {
				t.Fatalf("a 10 ms polling timer in the %s was not reported, the idle check said %q", c.process, moved)
			}
			t.Logf("the idle check reports the injected poll:\n  %s", strings.Join(moved, "\n  "))
		})
	}
}

// A release core serves no counters and runs no polling timer whatever the environment says, so neither dev hook
// can be reached outside a development build.
func TestReleaseCoreIgnoresTheCountersAndPollHooks(t *testing.T) {
	bin := buildCore(t, "")
	counters := filepath.Join(shortTemp(t), "c")
	_, _, client, _ := startStartupCore(t, bin, shortTemp(t), coreCountersEnv+"="+counters, corePollEnv+"=1")
	for {
		if _, ok := startupReceive(t, client).(wire.WidgetList); ok {
			break
		}
	}
	if _, err := os.Stat(counters); err == nil {
		t.Fatal("the release core serves counters")
	}
}
