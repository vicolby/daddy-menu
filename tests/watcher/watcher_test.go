package watcher_test

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/watcher"
)

const (
	debounce = 100 * time.Millisecond
	// burstDebounce is the quiet time of the burst test, which must stay under settle with the report's latency.
	burstDebounce = 400 * time.Millisecond
	// settle is long enough for FSEvents and the debounce to report anything that is going to be reported.
	settle = 700 * time.Millisecond
	// hangGuard only fails a test that would otherwise hang.
	hangGuard = time.Minute
)

type rig struct {
	t    *testing.T
	root string
	w    *watcher.Watcher
}

func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigDebounced(t, debounce)
}

// newRigDebounced is a rig whose watcher waits quiet for quiet before it reports.
func newRigDebounced(t *testing.T, quiet time.Duration) *rig {
	t.Helper()
	root, err := os.MkdirTemp("", "dmw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	for _, dir := range []string{"weather/view", "weather/server", "sdk/abi", ".hidden"} {
		mkdir(t, filepath.Join(root, dir))
	}
	write(t, filepath.Join(root, "AGENTS.md"), "x")
	w, err := watcher.Watch(context.Background(), root, watcher.Config{Debounce: quiet})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	drain(w)
	return &rig{t: t, root: root, w: w}
}

// drain discards what FSEvents replays from the moments before the stream started, such as the fixture's own creation.
func drain(w *watcher.Watcher) {
	select {
	case <-w.Changes():
	case <-time.After(settle):
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// batch returns the next batch the watcher reports.
func (r *rig) batch() []watcher.Module {
	r.t.Helper()
	select {
	case b, ok := <-r.w.Changes():
		if !ok {
			r.t.Fatal("the watcher stopped")
		}
		return b
	case <-time.After(hangGuard):
		r.t.Fatal("no batch arrived")
	}
	return nil
}

// quiet fails when the watcher reports anything within settle.
func (r *rig) quiet() {
	r.t.Helper()
	select {
	case b := <-r.w.Changes():
		r.t.Fatalf("unexpected batch %v", b)
	case <-time.After(settle):
	}
}

// sentinels numbers the marker extensions so each marker is new to the watcher.
var sentinels atomic.Int64

// through writes a marker extension and returns every module reported until the marker is, without the marker.
// FSEvents delivers in order, so what the caller wrote before the marker is all reported by then, however a loaded
// machine splits it across batches. It replaces guessing with a wall-clock gap how long the watcher needs.
func (r *rig) through() []watcher.Module {
	r.t.Helper()
	marker := fmt.Sprintf("zz-marker%d", sentinels.Add(1))
	write(r.t, filepath.Join(r.root, marker, "view/main.go"), "package main")
	seen := map[watcher.Module]struct{}{}
	for {
		batch := r.batch()
		reached := false
		for _, m := range batch {
			if m.Extension == marker {
				reached = true
			} else if !strings.HasPrefix(m.Extension, "zz-marker") {
				seen[m] = struct{}{}
			}
		}
		if reached {
			break
		}
	}
	mods := slices.Collect(maps.Keys(seen))
	slices.SortFunc(mods, func(a, b watcher.Module) int {
		return cmp.Or(cmp.Compare(a.Extension, b.Extension), cmp.Compare(a.Kind, b.Kind))
	})
	return mods
}

func view(ext string) watcher.Module   { return watcher.Module{Extension: ext, Kind: watcher.View} }
func server(ext string) watcher.Module { return watcher.Module{Extension: ext, Kind: watcher.Server} }

func TestThroughExcludesEarlierMarkers(t *testing.T) {
	r := newRig(t)
	r.through()
	marker := fmt.Sprintf("zz-marker%d", sentinels.Load())
	write(t, filepath.Join(r.root, marker, "view/main.go"), "package main\n// edited")
	write(t, filepath.Join(r.root, marker, "server/main.go"), "package main")
	write(t, filepath.Join(r.root, marker, "go.mod"), "module marker\n")
	write(t, filepath.Join(r.root, "weather/view/main.go"), "package main")
	if got, want := r.through(), []watcher.Module{view("weather")}; !slices.Equal(got, want) {
		t.Fatalf("collection included earlier markers or missed the edit: got %v, want %v", got, want)
	}
}

// Launch loads the existing workspace itself. Replaying its earlier writes would reset live widget state in Swap.
func TestWritesBeforeWatchDoNotReportChanges(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "weather/view/main.go"), "package main")
	write(t, filepath.Join(root, "weather/server/main.go"), "package main")
	write(t, filepath.Join(root, "weather/go.mod"), "module weather")
	removed := filepath.Join(root, "removed")
	write(t, filepath.Join(removed, "view/main.go"), "package main")
	if err := os.RemoveAll(removed); err != nil {
		t.Fatal(err)
	}
	w, err := watcher.Watch(context.Background(), root, watcher.Config{Debounce: debounce})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	r := &rig{t: t, root: root, w: w}
	r.quiet()
	write(t, filepath.Join(root, "weather/view/main.go"), "package main\n// edited")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("weather")}) {
		t.Fatalf("edit after watching reached %v", got)
	}
	r.quiet()
}

func TestAViewWriteReportsOnlyTheViewModule(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "weather/view/main.go"), "package main")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("weather")}) {
		t.Fatalf("got %v", got)
	}
	r.quiet()
}

func TestAServerWriteReportsOnlyTheServerModule(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "weather/server/main.go"), "package main")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{server("weather")}) {
		t.Fatalf("got %v", got)
	}
}

func TestAFileSharedByBothModulesReportsBoth(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "weather/go.mod"), "module weather")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("weather"), server("weather")}) {
		t.Fatalf("got %v", got)
	}
	write(t, filepath.Join(r.root, "weather/shared/shared.go"), "package shared")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("weather"), server("weather")}) {
		t.Fatalf("got %v", got)
	}
}

func TestABurstOfWritesIsOneBatch(t *testing.T) {
	// The debounce is well over the gap between writes, so a busy machine that stretches a gap past the usual debounce
	// does not split the burst.
	r := newRigDebounced(t, burstDebounce)
	for i := range 40 {
		write(t, filepath.Join(r.root, "weather/view/main.go"), string(rune('a'+i%26)))
		write(t, filepath.Join(r.root, "weather/server/main.go"), string(rune('a'+i%26)))
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("weather"), server("weather")}) {
		t.Fatalf("got %v", got)
	}
	r.quiet()
}

func TestTheSDKTheWorkspaceFilesAndDotEntriesAreIgnored(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "sdk/abi/x.go"), "package abi")
	write(t, filepath.Join(r.root, "AGENTS.md"), "changed")
	write(t, filepath.Join(r.root, ".hidden/x"), "x")
	write(t, filepath.Join(r.root, "weather/.git/HEAD"), "ref")
	write(t, filepath.Join(r.root, "weather/view/.main.go.swp"), "swap")
	r.quiet()
}

func TestANewExtensionDirectoryIsReported(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "clock/go.mod"), "module clock")
	write(t, filepath.Join(r.root, "clock/view/main.go"), "package main")
	if got := r.batch(); !slices.Equal(got, []watcher.Module{view("clock"), server("clock")}) {
		t.Fatalf("got %v", got)
	}
}

func TestARemovedExtensionDirectoryIsReported(t *testing.T) {
	r := newRig(t)
	if err := os.RemoveAll(filepath.Join(r.root, "weather")); err != nil {
		t.Fatal(err)
	}
	got := r.batch()
	if len(got) == 0 || got[0].Extension != "weather" {
		t.Fatalf("got %v", got)
	}
}

func TestEventsDuringASlowConsumerJoinTheNextBatch(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "weather/view/main.go"), "1")
	time.Sleep(settle)
	// The first batch is ready but not taken; later writes must merge into it and not be lost.
	write(t, filepath.Join(r.root, "clock/view/main.go"), "2")
	time.Sleep(settle)
	got := r.batch()
	if !slices.Contains(got, view("weather")) || !slices.Contains(got, view("clock")) {
		t.Fatalf("got %v", got)
	}
}

func TestAnUnbrokenStreamOfWritesIsStillReported(t *testing.T) {
	root := t.TempDir()
	mkdir(t, filepath.Join(root, "weather/view"))
	w, err := watcher.Watch(context.Background(), root, watcher.Config{Debounce: time.Second, MaxDelay: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				os.WriteFile(filepath.Join(root, "weather/view/main.go"), []byte{byte(i)}, 0o644)
			}
		}
	}()
	select {
	case <-w.Changes():
	case <-time.After(5 * time.Second):
		t.Fatal("writes that never paused starved the report")
	}
}

func TestAWorkspaceReachedThroughASymlinkIsWatched(t *testing.T) {
	real := t.TempDir()
	mkdir(t, filepath.Join(real, "weather/view"))
	link := filepath.Join(t.TempDir(), "ws")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	w, err := watcher.Watch(context.Background(), link, watcher.Config{Debounce: debounce})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	drain(w)
	write(t, filepath.Join(real, "weather/view/main.go"), "x")
	select {
	case got := <-w.Changes():
		if !slices.Equal(got, []watcher.Module{view("weather")}) {
			t.Fatalf("got %v", got)
		}
	case <-time.After(hangGuard):
		t.Fatal("no batch")
	}
}

func TestCloseStopsTheWatcherAndClosesTheChannel(t *testing.T) {
	r := newRig(t)
	r.w.Close()
	select {
	case _, ok := <-r.w.Changes():
		if ok {
			t.Fatal("a batch arrived after Close")
		}
	case <-time.After(hangGuard):
		t.Fatal("the channel stayed open")
	}
	r.w.Close()
}

func TestCancelingTheContextStopsTheWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w, err := watcher.Watch(ctx, t.TempDir(), watcher.Config{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-w.Changes():
		if ok {
			t.Fatal("a batch arrived")
		}
	case <-time.After(hangGuard):
		t.Fatal("the watcher kept running")
	}
}

func TestAMissingWorkspaceIsAnError(t *testing.T) {
	if _, err := watcher.Watch(context.Background(), filepath.Join(t.TempDir(), "nope"), watcher.Config{}); err == nil {
		t.Fatal("watching a directory that does not exist succeeded")
	}
}

func TestRelativeReplacementWritesReachEveryConsumingModule(t *testing.T) {
	r := newRig(t)
	write(t, filepath.Join(r.root, "common/go.mod"), "module example.com/common\ngo 1.26\n")
	write(t, filepath.Join(r.root, "common/value.go"), "package common\nconst Value = 1\n")
	write(t, filepath.Join(r.root, "weather/go.mod"), "module weather\ngo 1.26\nreplace example.com/common => ../common\n")
	write(t, filepath.Join(r.root, "clock/view/go.mod"), "module clock\ngo 1.26\nreplace example.com/common => ../../common\n")
	write(t, filepath.Join(r.root, "clock/view/main.go"), "package main")
	mkdir(t, filepath.Join(r.root, "clock/server"))
	r.batch()
	time.Sleep(settle)
	drain(r.w)
	write(t, filepath.Join(r.root, "common/value.go"), "package common\nconst Value = 2\n")
	if got, want := r.batch(), []watcher.Module{view("clock"), view("common"), server("common"), view("weather"), server("weather")}; !slices.Equal(got, want) {
		t.Fatalf("replacement edit reached %v, want %v", got, want)
	}
	r.quiet()
	if err := os.RemoveAll(filepath.Join(r.root, "common")); err != nil {
		t.Fatal(err)
	}
	if got := r.batch(); !slices.Contains(got, view("clock")) || !slices.Contains(got, view("weather")) || !slices.Contains(got, server("weather")) {
		t.Fatalf("replacement removal missed its consumers: %v", got)
	}
}

func TestMovingTheWorkspaceStillReportsAnEmptyRescan(t *testing.T) {
	r := newRig(t)
	moved := r.root + "-moved"
	t.Cleanup(func() { os.RemoveAll(moved) })
	if err := os.Rename(r.root, moved); err != nil {
		t.Fatal(err)
	}
	if got := r.batch(); len(got) != 0 {
		t.Fatalf("empty rescan reported modules: %v", got)
	}
}

func TestVendorModeReplacementWritesReachOnlyActiveConsumers(t *testing.T) {
	for _, tc := range []struct {
		name, goLine, metadata string
		nested                 bool
		consumers              []watcher.Module
	}{
		{name: "automatic vendor", goLine: "go 1.26\n", metadata: "# example.com/common v0.0.0 => ../common\n"},
		{name: "missing metadata", goLine: "go 1.26\n"},
		{name: "old Go", goLine: "go 1.13\n", consumers: []watcher.Module{view("weather"), server("weather")}},
		{name: "no Go directive", consumers: []watcher.Module{view("weather"), server("weather")}},
		{name: "workspace metadata", goLine: "go 1.26\n", metadata: "## explicit; workspace\n", consumers: []watcher.Module{view("weather"), server("weather")}},
		{name: "independent server manifest", goLine: "go 1.26\n", nested: true, consumers: []watcher.Module{server("weather")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			write(t, filepath.Join(r.root, "common/go.mod"), "module example.com/common\ngo 1.26\n")
			write(t, filepath.Join(r.root, "common/value.go"), "package common\nconst Value = 1\n")
			write(t, filepath.Join(r.root, "weather/go.mod"), "module weather\n"+tc.goLine+"replace example.com/common => ../common\n")
			mkdir(t, filepath.Join(r.root, "weather/vendor"))
			if tc.metadata != "" {
				write(t, filepath.Join(r.root, "weather/vendor/modules.txt"), tc.metadata)
			}
			if tc.nested {
				write(t, filepath.Join(r.root, "weather/server/go.mod"), "module backend\ngo 1.26\nreplace example.com/common => ../../common\n")
			}
			r.through()
			write(t, filepath.Join(r.root, "common/value.go"), "package common\nconst Value = 2\n")
			want := append([]watcher.Module{view("common"), server("common")}, tc.consumers...)
			if got := r.through(); !slices.Equal(got, want) {
				t.Fatalf("external replacement edit reached %v, want only active consumers %v", got, want)
			}
			write(t, filepath.Join(r.root, "weather/vendor/example.com/common/value.go"), "package common\nconst Value = 3\n")
			if got := r.through(); !slices.Contains(got, view("weather")) || !tc.nested && !slices.Contains(got, server("weather")) {
				t.Fatalf("vendored source edit missed its enclosing module: %v", got)
			}
		})
	}
}
