//go:build darwin

package budget_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/sdk"
	"github.com/vicolby/daddy-menu/tests/budget"
)

// The fixed points of a run. They are the sample points of the memory spike, so a run can be compared with its numbers.
const (
	launchSettle = 20 * time.Second // closed-launch, after launch
	openSettle   = 5 * time.Second  // open-1, open-scrolled, closed-1 and open-warm, after the move
	cycleHold    = 3 * time.Second  // each way of the four cycles between closed-1 and open-warm
	idleOpen     = 30 * time.Second // open-idle-30, after open-warm
	closeSettle  = 10 * time.Second // closed-warm, after the sixth close
	idleClosed   = 60 * time.Second // closed-long, after closed-warm: the idle window
)

// hostSample is the shell and the core at one point of the run.
type hostSample struct {
	phase       string
	open        bool
	shell, core budget.Usage
}

func (s hostSample) total() uint64 { return s.shell.Footprint + s.core.Footprint }

func mib(bytes uint64) float64 { return float64(bytes) / (1 << 20) }

func mb(bytes uint64) float64 { return float64(bytes) / 1e6 }

// TestThePackagedAppStaysWithinTheMemoryAndIdleBudgets is the budget test of the package comment.
func TestThePackagedAppStaysWithinTheMemoryAndIdleBudgets(t *testing.T) {
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 (make test-budget) to run the packaged app on the real menu bar and display")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}

	work, err := os.MkdirTemp("", "dmb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })

	bundle := packagedBundle(t, work)
	popover := popoverDriver(t, work)
	if state := popover.run(t, 0, "desktop-state"); strings.TrimSpace(state) != "unlocked" {
		t.Fatalf("the desktop is %q: the run needs an unlocked, awake display", strings.TrimSpace(state))
	}
	home := isolatedHome(t, work)
	widgets := installWidgets(t, home)

	// The first launch builds every widget, which fills the module and compilation caches. The run is a later launch,
	// as every launch of an installed app after its first is.
	warm := launch(t, bundle, home, "warm-up.log")
	warm.waitForModules(t, widgets)
	time.Sleep(5 * time.Second)
	popover.run(t, warm.cmd.Process.Pid, "open")
	requireWorkload(t, warm, popover, filepath.Join(evidence, "warm-up"))
	warm.stop(t)

	app := launch(t, bundle, home, "run.log")
	samples := runProtocol(t, app, popover, evidence)

	t.Logf("%-14s %-6s %9s %9s %10s %10s", "sample", "popover", "shell MiB", "core MiB", "total MB", "budget MB")
	for _, s := range samples {
		limit, state := uint64(closedBudget), "closed"
		if s.open {
			limit, state = openBudget, "open"
		}
		t.Logf("%-14s %-6s %9.1f %9.1f %10.1f %10.0f", s.phase, state, mib(s.shell.Footprint), mib(s.core.Footprint), mb(s.total()), mb(limit))
	}

	t.Run("memory", func(t *testing.T) {
		for _, line := range memoryViolations(samples) {
			t.Error(line)
		}
	})

	t.Run("idle wakeups", func(t *testing.T) {
		from, to := samples[len(samples)-2], samples[len(samples)-1]
		if from.phase != "closed-warm" || to.phase != "closed-long" {
			t.Fatalf("the idle window runs from closed-warm to closed-long, not %s to %s", from.phase, to.phase)
		}
		shell := to.shell.Wakeups - from.shell.Wakeups
		core := to.core.Wakeups - from.core.Wakeups
		t.Logf("with the popover closed and nothing due, over %v: the shell took %d wakeups, at most %d are a sleeping process; the core took %d, which is logged and not held to the budget, because the Go runtime wakes it in bursts after activity", idleClosed, shell, idleWakeupBudget, core)
		failures, note := wakeupVerdict(shell, wakeupsKnownFailing)
		if note != "" {
			t.Log(note)
		}
		for _, line := range failures {
			t.Error(line)
		}
	})
}

func TestLaunchStopsTheAppWhenSetupExitsEarly(t *testing.T) {
	work := t.TempDir()
	bin := filepath.Join(work, "Budget.app", "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "shell"), []byte("#!/bin/sh\nexec /bin/sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var started *app
	t.Cleanup(func() {
		if started != nil && started.cmd.ProcessState == nil {
			_ = started.cmd.Process.Kill()
			_ = started.cmd.Wait()
		}
	})
	t.Run("setup exits before an explicit stop", func(t *testing.T) {
		started = launch(t, filepath.Dir(filepath.Dir(bin)), isolatedHome(t, work), "early-exit.log")
		t.SkipNow()
	})
	if started == nil {
		t.Fatal("launch did not start the app")
	}
	if err := syscall.Kill(started.cmd.Process.Pid, 0); err != syscall.ESRCH {
		t.Fatalf("app survived setup exit: %v", err)
	}
	if started.cmd.ProcessState == nil {
		t.Fatal("app was not reaped")
	}
}

// runProtocol runs the popover through the fixed points of the package comment and returns the samples in order.
func runProtocol(t *testing.T, app *app, popover driver, evidence string) []hostSample {
	t.Helper()
	var samples []hostSample
	sample := func(phase string, open bool) {
		t.Helper()
		app.requireHealthyWidgets(t)
		shell, err := budget.ReadUsage(app.cmd.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		core, err := budget.ReadUsage(app.corePID(t))
		if err != nil {
			t.Fatal(err)
		}
		samples = append(samples, hostSample{phase: phase, open: open, shell: shell, core: core})
	}
	pid := app.cmd.Process.Pid
	open := func() { popover.run(t, pid, "open") }
	closePopover := func() { popover.run(t, pid, "close") }

	time.Sleep(time.Until(app.started.Add(launchSettle)))
	sample("closed-launch", false)

	open()
	time.Sleep(openSettle)
	sample("open-1", true)
	requireWorkload(t, app, popover, evidence)
	time.Sleep(openSettle)
	sample("open-scrolled", true)

	closePopover()
	time.Sleep(openSettle)
	sample("closed-1", false)

	for range 4 {
		open()
		time.Sleep(cycleHold)
		closePopover()
		time.Sleep(cycleHold)
	}
	open()
	time.Sleep(openSettle)
	sample("open-warm", true)
	time.Sleep(idleOpen)
	sample("open-idle-30", true)

	closePopover()
	time.Sleep(closeSettle)
	sample("closed-warm", false)
	time.Sleep(idleClosed)
	sample("closed-long", false)
	return samples
}

func requireWorkload(t *testing.T, app *app, popover driver, evidence string) {
	t.Helper()
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	pid := app.cmd.Process.Pid
	top := filepath.Join(evidence, "open-1.png")
	popover.run(t, pid, "capture", top)
	text := popover.run(t, pid, "read-text", top)
	bottom := filepath.Join(evidence, "scrolled-down.png")
	for range 20 {
		popover.run(t, pid, "scroll", "-5", "2")
		popover.run(t, pid, "capture", bottom)
		text += "\n" + popover.run(t, pid, "read-text", bottom)
	}
	if missing := missingWidgetTitles(text); len(missing) > 0 {
		t.Fatalf("the popover did not render every fixture; missing titles %q:\n%s\n%s", missing, text, app.logText())
	}
	app.requireHealthyWidgets(t)
	popover.run(t, pid, "scroll", "5", "60")
}

func (a *app) requireHealthyWidgets(t *testing.T) {
	t.Helper()
	if text := a.logText(); strings.Contains(text, "registry: ") {
		t.Fatalf("the budget workload has a failed widget:\n%s", text)
	}
}

// packagedBundle builds the release app bundle, gives the copy under test an identity of its own, and signs it ad hoc.
// The copy shares nothing with the installed app: not its bundle identifier, so not its preferences, and not its signature.
func packagedBundle(t *testing.T, work string) string {
	t.Helper()
	bundle := filepath.Join(work, "Budget.app")
	root := filepath.Join("..", "..")
	build := exec.Command("make", "-C", root, "release-bundle", "VERSION=0.0.1", "RELEASE_BUNDLE="+bundle)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make release-bundle: %v\n%s", err, out)
	}
	const id = "com.github.vicolby.daddy-menu.budget-test"
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	for _, args := range [][]string{
		{"plutil", "-replace", "CFBundleIdentifier", "-string", id, plist},
		{"plutil", "-replace", "CFBundleName", "-string", "Daddy Menu budget test", plist},
		{"codesign", "--force", "--sign", "-", "--identifier", id, bundle},
		{"codesign", "--verify", "--strict", bundle},
	} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return bundle
}

// driver is the compiled Swift driver of the native UI tests.
type driver string

// popoverDriver compiles the driver once, so each command starts without the Swift interpreter.
func popoverDriver(t *testing.T, work string) driver {
	t.Helper()
	bin := filepath.Join(work, "live-popover")
	source := filepath.Join("..", "e2e", "testdata", "live-popover.swift")
	if out, err := exec.Command("swiftc", "-O", "-o", bin, source).CombinedOutput(); err != nil {
		t.Fatalf("swiftc %s: %v\n%s", source, err, out)
	}
	return driver(bin)
}

// run sends a command to the popover of the shell with the given pid and returns what it printed.
func (d driver) run(t *testing.T, pid int, args ...string) string {
	t.Helper()
	cmd := exec.Command(string(d), append([]string{strconv.Itoa(pid)}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("live-popover %v: %v\n%s%s", args, err, out, stderr.Bytes())
	}
	return string(out)
}

// isolatedHome makes the HOME the app runs with: a private directory, so the state directory, the module and compilation
// caches and the Go build cache are the run's own. launch chooses a temporary root that fits the socket path.
func isolatedHome(t *testing.T, work string) string {
	t.Helper()
	home := filepath.Join(work, "home")
	if err := os.MkdirAll(filepath.Join(home, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

// installWidgets writes the widgets of testdata/widgets into home's workspace, with the go.mod the workspace
// instructions teach, and returns how many it wrote. The SDK is placed first, as the core places it at launch.
func installWidgets(t *testing.T, home string) int {
	t.Helper()
	state := filepath.Join(home, ".daddy-menu")
	sdkDir := statedir.SDK(state)
	set, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(sdkDir, set); err != nil {
		t.Fatal(err)
	}
	dirs, err := filepath.Glob(filepath.Join("testdata", "widgets", "*", "view", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range dirs {
		id := filepath.Base(filepath.Dir(filepath.Dir(source)))
		code, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(statedir.Workspace(state), id)
		if err := os.MkdirAll(filepath.Join(dir, "view"), 0o755); err != nil {
			t.Fatal(err)
		}
		gomod := "module " + id + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => " + sdkDir + "\n"
		for name, content := range map[string][]byte{"go.mod": []byte(gomod), filepath.Join("view", "main.go"): code} {
			if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(dirs) != widgetCount {
		t.Fatalf("testdata/widgets holds %d widgets, the budget is for %d", len(dirs), widgetCount)
	}
	return len(dirs)
}

// app is one launch of the packaged shell, with the core it started.
type app struct {
	cmd     *exec.Cmd
	home    string
	log     string
	started time.Time
}

var listening = regexp.MustCompile(`(?m)^core: listening pid=(\d+)$`)

// launch starts the packaged shell as the app a user launches, with nothing of the test's environment but what it needs.
func launch(t *testing.T, bundle, home, logName string) *app {
	t.Helper()
	log := filepath.Join(filepath.Dir(home), logName)
	f, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	cmd := exec.Command(filepath.Join(bundle, "Contents", "MacOS", "shell"))
	cmd.Dir = home
	tmp := filepath.Join(home, "tmp")
	// macOS Unix socket names must fit in sun_path[104]. The shell appends /dm-XXXXXX/core.sock.
	// A deeply nested test HOME can exceed that limit; use the test runner's temporary root in that case.
	if len(tmp)+len("/dm-XXXXXX/core.sock") >= 104 {
		tmp = os.TempDir()
	}
	// GOPROXY=off and GOTOOLCHAIN=local make a widget build that would reach the network fail instead.
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + tmp, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "GOPROXY=off", "GOTOOLCHAIN=local"}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &app{cmd: cmd, home: home, log: log, started: time.Now()}
	t.Cleanup(func() { a.stop(t) })
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("%s:\n%s", logName, a.logText())
		}
	})
	return a
}

func (a *app) logText() string {
	text, _ := os.ReadFile(a.log)
	return string(text)
}

// corePID is the pid of the core the shell started. A core that restarted during the run ends it, because the memory of a
// run that lost its widgets and rebuilt them is not the budget's workload.
func (a *app) corePID(t *testing.T) int {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if found := listening.FindAllStringSubmatch(a.logText(), -1); len(found) > 1 {
			t.Fatalf("the core restarted during the run:\n%s", a.logText())
		} else if len(found) == 1 {
			pid, _ := strconv.Atoi(found[0][1])
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("the core never announced itself:\n%s", a.logText())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitForModules returns once the core has built a module for each widget.
func (a *app) waitForModules(t *testing.T, widgets int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for {
		a.requireHealthyWidgets(t)
		modules, _ := filepath.Glob(filepath.Join(a.home, ".daddy-menu", "cache", "modules", "*.wasm"))
		if len(modules) >= widgets {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d widget modules built:\n%s", len(modules), widgets, a.logText())
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// stop ends the shell and waits until it and its core are gone, so one launch never overlaps the next.
func (a *app) stop(t *testing.T) {
	t.Helper()
	if a.cmd.ProcessState != nil {
		return
	}
	core := 0
	if found := listening.FindAllStringSubmatch(a.logText(), -1); len(found) > 0 {
		core, _ = strconv.Atoi(found[len(found)-1][1])
	}
	_ = a.cmd.Process.Signal(syscall.SIGTERM)
	_ = a.cmd.Wait()
	deadline := time.Now().Add(30 * time.Second)
	for core != 0 && syscall.Kill(core, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(core, syscall.SIGKILL)
			t.Fatalf("the core %d outlived its shell", core)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
