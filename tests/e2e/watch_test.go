package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
)

// These tests edit real files in the dev bundle's workspace and wait for the real FSEvents watcher, the debounce, the
// builder, the Wasm host, the wire, and the shell's retained trees and drawing to catch up.

// watchedView is a view whose text names its version and how many shown events this instance has seen, and whose
// "Count" button counts presses, so a test tells a fresh instance from the same one.
const watchedView = `package main
import (
	"fmt"
	"unsafe"
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)
func main() {}
var out []byte
var shown, presses int
func init() {
	widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
		if ev.Kind == view.EventShown { shown++; return }
		presses++
	})
}
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Card("Watched", view.Text(fmt.Sprintf("watch VERSION shown=%d presses=%d", shown, presses)), view.Button("Count", 1, nil)))
	if err != nil { panic(err) }
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

func watched(version string) string { return strings.Replace(watchedView, "VERSION", version, 1) }

const brokenWatched = "package main\n\nfunc main() { undefinedName() }\n"

// writeSource writes content the way an editor does, in place, so the watcher sees a modify.
func writeSource(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// waitWidget waits until the shell retains text with prefix for the widget and it contains want.
func waitWidget(t *testing.T, d *driver, id, prefix, want string) string {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	got := ""
	for time.Now().Before(deadline) {
		got = textWithPrefix(t, d, id, prefix)
		if strings.Contains(got, want) {
			t.Logf("shell retained %s: %s", id, got)
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("shell shows %q for %s, want %q", got, id, want)
	return ""
}

// hasWidget reports whether the shell retains a tree for id.
func hasWidget(d *driver, id string) bool {
	head := d.do("tree-bytes " + id)
	if strings.HasPrefix(head, "error: ") {
		return false
	}
	// An answer carries its tree on the next line.
	d.replies.Scan()
	return true
}

// watchedRig is a running dev bundle with one watched widget.
type watchedRig struct {
	l    *logs
	d    *driver
	home string
	// dir is the widget's extension directory in the workspace.
	dir string
}

func (r watchedRig) workspace() string { return filepath.Join(r.home, ".daddy-menu", "extensions") }

func (r watchedRig) cache() string { return filepath.Join(r.home, ".daddy-menu", "cache", "modules") }

func startWatched(t *testing.T, id string) watchedRig {
	t.Helper()
	home := shortTemp(t)
	dir := installServerProbe(t, home, id, watched("v1"), "")
	cmd, l, d := startDriverIn(t, home)
	t.Cleanup(func() {
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
		t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
	})
	l.waitFor(`shell: connected to core`)
	waitWidget(t, d, id, "watch ", "watch v1 shown=1")
	// Opening the popover delivers shown to the widget once more.
	d.do("open-popover")
	waitWidget(t, d, id, "watch ", "watch v1 shown=2")
	return watchedRig{l: l, d: d, home: home, dir: dir}
}

// logLines returns every log line up to the first quiet spell, so lines the test never waited for are counted too.
func logLines(l *logs, quiet time.Duration) []string {
	for {
		select {
		case line, ok := <-l.lines:
			if !ok {
				return l.seen
			}
			l.seen = append(l.seen, line)
		case <-time.After(quiet):
			return l.seen
		}
	}
}

func TestSavingAWidgetsSourceRebuildsSwapsRendersAndDeliversShown(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	l, d, dir := r.l, r.d, r.dir
	pressServerWidget(t, d, "watched", "Count")
	waitWidget(t, d, "watched", "watch ", "watch v1 shown=2 presses=1")

	writeSource(t, filepath.Join(dir, "view", "main.go"), watched("v2"))

	// The new instance starts with fresh state, so presses is back to zero, and shown reached it after its first render.
	waitWidget(t, d, "watched", "watch ", "watch v2 shown=1 presses=0")
	probeDrawing(t, d, "watch v2 shown=1 presses=0")
	l.waitFor(`core: workspace changed: watched/view`)
}

func TestABrokenEditKeepsTheOldInstanceServingWithTheSanitizedErrorOnItsCard(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	d, dir := r.d, r.dir
	pressServerWidget(t, d, "watched", "Count")
	waitWidget(t, d, "watched", "watch ", "presses=1")

	writeSource(t, filepath.Join(dir, "view", "main.go"), brokenWatched)
	waitWidget(t, d, "watched", "Build failed", "undefinedName")
	// The old tree is still on the card, from the old instance that kept its state.
	if text := textWithPrefix(t, d, "watched", "watch "); text != "watch v1 shown=2 presses=1" {
		t.Fatalf("the old tree is %q", text)
	}
	if text := textWithPrefix(t, d, "watched", "Build failed"); strings.Contains(text, dir) || strings.Contains(text, r.home) {
		t.Fatalf("the notice leaks a path: %q", text)
	}
	// The shell draws the old card with an unavailable status under it; the status is one line, so a long reason ends in an ellipsis.
	probeDrawing(t, d, "Status_Unavailable")
	probeDrawing(t, d, "Build failed: main.go:3:15")

	// The old instance still takes input.
	pressServerWidget(t, d, "watched", "Count")
	waitWidget(t, d, "watched", "watch ", "presses=2")
	waitWidget(t, d, "watched", "Build failed", "undefinedName")

	// Fixing the source clears the notice and swaps in the new code.
	writeSource(t, filepath.Join(dir, "view", "main.go"), watched("v3"))
	waitWidget(t, d, "watched", "watch ", "watch v3 shown=1 presses=0")
	if text := textWithPrefix(t, d, "watched", "Build failed"); text != "" {
		t.Fatalf("the notice outlived the fix: %q", text)
	}
}

func TestABrokenLeafRootEditShowsTheErrorBesideTheOldContent(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	source := strings.Replace(watched("leaf"), `view.Card("Watched", view.Text(fmt.Sprintf("watch leaf shown=%d presses=%d", shown, presses)), view.Button("Count", 1, nil))`, `view.Text(fmt.Sprintf("watch leaf shown=%d presses=%d", shown, presses))`, 1)
	writeSource(t, filepath.Join(r.dir, "view", "main.go"), source)
	waitWidget(t, r.d, "watched", "watch ", "watch leaf shown=1 presses=0")
	writeSource(t, filepath.Join(r.dir, "view", "main.go"), brokenWatched)
	waitWidget(t, r.d, "watched", "Build failed", "undefinedName")
	probeDrawing(t, r.d, "watch leaf shown=1 presses=0")
	probeDrawing(t, r.d, "Status_Unavailable")
	probeDrawing(t, r.d, "Build failed: main.go:3:15")
}

func TestABrokenRowRootEditKeepsTheContentAboveTheNotice(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"view", "server"} {
		t.Run(kind, func(t *testing.T) {
			r := startWatched(t, "watched")
			source := strings.Replace(watched("row"), `view.Card("Watched", view.Text(fmt.Sprintf("watch row shown=%d presses=%d", shown, presses)), view.Button("Count", 1, nil))`, `view.Row(view.Text(fmt.Sprintf("watch row shown=%d presses=%d", shown, presses)))`, 1)
			writeSource(t, filepath.Join(r.dir, "view", "main.go"), source)
			waitWidget(t, r.d, "watched", "watch ", "watch row shown=1 presses=0")
			probeDrawing(t, r.d, "watch row shown=1 presses=0")
			writeSource(t, filepath.Join(r.dir, kind, "main.go"), brokenWatched)
			prefix := "Build failed"
			if kind == "server" {
				prefix = "Server: "
			}
			waitWidget(t, r.d, "watched", prefix, "undefinedName")
			probeDrawing(t, r.d, "Status_Unavailable")
			probeDrawing(t, r.d, "watch row shown=1 presses=0")
		})
	}
}

func TestAServerBuildNoticeSurvivesViewRecoveryThroughTheShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	dir := installServerProbe(t, home, "probe", probeView(`if len(messages) > 0 { ctx.Invoke("echo", []byte("shown")) }`, `ctx.Invoke("echo", []byte("press"))`, "", ""), serverProbeServer)
	_, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	waitProbe(t, d, "1:ok:echo:press")
	pressProbe(t, d, "Ping")
	waitProbe(t, d, "probe clicks=1 msgs=")
	writeSource(t, filepath.Join(dir, "server", "main.go"), brokenWatched)
	waitWidget(t, d, "probe", "Server: ", "undefinedName")
	pressProbe(t, d, "Stop view")
	probeDrawing(t, d, "Stopped responding")
	d.do("close-popover")
	d.do("open-popover")
	waitProbe(t, d, "probe clicks=0 msgs=")
	notice := textWithPrefix(t, d, "probe", "Server: ")
	if !strings.Contains(notice, "undefinedName") || strings.Contains(notice, home) {
		t.Fatalf("view recovery lost the sanitized server error: %q", notice)
	}
	probeDrawing(t, d, "Status_Unavailable")
	pressProbe(t, d, "Run")
	waitProbe(t, d, "1:ok:echo:press")
	waitWidget(t, d, "probe", "Server: ", "undefinedName")
	writeSource(t, filepath.Join(dir, "server", "main.go"), serverProbeServer)
	waitProbe(t, d, "2:ok:echo:shown")
	if notice := textWithPrefix(t, d, "probe", "Server: "); notice != "" {
		t.Fatalf("successful server swap kept the notice: %q", notice)
	}
}

func TestANewPressOnlyWidgetsBrokenServerShowsItsErrorOnCreation(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	installServerProbe(t, r.home, "added", probeView("clicks++", `ctx.Invoke("echo", []byte("press"))`, "", ""), brokenWatched)
	waitWidget(t, r.d, "added", "Server: ", "undefinedName")
	waitWidget(t, r.d, "added", "probe ", "probe clicks=1 msgs=")
	// Shown rewrites the body after the notice is on the card, so that frame's damage is the body line.
	// Redraw paints the whole card, including the status that frame left in place.
	if reply := r.d.do("redraw"); reply != "ok" {
		t.Fatalf("redraw answered %q", reply)
	}
	probeDrawing(t, r.d, "Status_Unavailable")
	if notice := textWithPrefix(t, r.d, "added", "Server: "); strings.Contains(notice, r.home) {
		t.Fatalf("server error leaked a path: %q", notice)
	}
}

func TestNewAndDeletedExtensionDirectoriesAddAndRemoveWidgets(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	d := r.d
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	added := filepath.Join(r.workspace(), "added")
	writeSource(t, filepath.Join(added, "go.mod"), strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module added", 1))
	writeSource(t, filepath.Join(added, "view", "main.go"), watched("new"))

	waitWidget(t, d, "added", "watch ", "watch new shown=1")
	if !hasWidget(d, "watched") {
		t.Fatal("adding an extension removed another")
	}

	if err := os.RemoveAll(added); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(hangGuard())
	for hasWidget(d, "added") {
		if time.Now().After(deadline) {
			t.Fatal("the deleted extension's widget is still shown")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !hasWidget(d, "watched") {
		t.Fatal("deleting an extension removed another")
	}
}

func TestABurstOfWritesYieldsOneBuildPerModule(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	d, dir, cache := r.d, r.dir, r.cache()
	before := countModules(t, cache)

	// Every write is a different program, so a build of an intermediate one would leave its own module in the cache.
	// The suite runs in parallel, so a write can be descheduled for longer than the debounce and legitimately split the burst.
	// Each gap that long allows one more batch; with none, the burst must fold into exactly one.
	const splitGap = 50 * time.Millisecond
	allowed := 1
	var last time.Time
	for i := 1; i <= 25; i++ {
		writeSource(t, filepath.Join(dir, "view", "main.go"), watched(fmt.Sprintf("burst%d", i)))
		now := time.Now()
		if !last.IsZero() && now.Sub(last) >= splitGap {
			allowed++
		}
		last = now
		time.Sleep(10 * time.Millisecond)
	}
	waitWidget(t, d, "watched", "watch ", "watch burst25 shown=1")
	// Anything late would arrive after a quiet spell, so wait one out and then count.
	time.Sleep(2 * time.Second)
	if got := countModules(t, cache) - before; got < 1 || got > allowed {
		t.Fatalf("a burst of 25 writes left %d new modules in the cache, want 1 to %d", got, allowed)
	}
	changes := 0
	for _, line := range logLines(r.l, 500*time.Millisecond) {
		if strings.Contains(line, "core: workspace changed: watched/view") {
			changes++
		}
	}
	if changes < 1 || changes > allowed {
		t.Fatalf("the core reported %d batches for the burst, want 1 to %d; log:\n%s", changes, allowed, strings.Join(r.l.seen, "\n"))
	}
}

func countModules(t *testing.T, cache string) int {
	t.Helper()
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".wasm") {
			n++
		}
	}
	return n
}
