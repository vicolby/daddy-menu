package registry_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// The registry's swap is fed module-change events directly, the way the watcher reports them.

func viewOf(id string) watcher.Module   { return watcher.Module{Extension: id, Kind: watcher.View} }
func serverOf(id string) watcher.Module { return watcher.Module{Extension: id, Kind: watcher.Server} }

func (r *rig) swap(reg *registry.Registry, mods ...watcher.Module) []any {
	r.t.Helper()
	if err := reg.Swap(context.Background(), mods); err != nil {
		r.t.Fatal(err)
	}
	return r.drain()
}

// counterV2 is counterSource with a visible version, so a test can tell which code rendered.
func counterV2(version string) string {
	return strings.Replace(counterSource, `"count=%d shown=%d last=%s"`, `"`+version+` count=%d shown=%d last=%s"`, 1)
}

func TestSavingAWidgetSourceSwapsRendersAndDeliversShownOnAFreshInstance(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()
	ctx := context.Background()
	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, []string{"v1 count=1 shown=1 last=p"}) {
		t.Fatalf("setup trees %q", got)
	}

	r.extension("counter", counterV2("v2"))
	got := states(t, r.swap(reg, viewOf("counter")), "counter")
	if want := []string{"v2 count=0 shown=0 last=", "v2 count=0 shown=1 last="}; !slices.Equal(got, want) {
		t.Fatalf("swap sent %q, want the new code's render and then its render after shown %q", got, want)
	}
}

func TestASwapOfOneWidgetLeavesTheOthersAlone(t *testing.T) {
	r := newRig(t)
	r.extension("one", counterV2("v1"))
	r.extension("two", counterV2("v1"))
	reg := r.start()
	r.drain()

	r.extension("one", counterV2("v2"))
	got := r.swap(reg, viewOf("one"))
	if s := states(t, got, "two"); len(s) != 0 {
		t.Fatalf("an unnamed widget was touched: %q", s)
	}
}

func TestABrokenEditKeepsTheOldInstanceServingWithTheSanitizedErrorOnItsCard(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()
	ctx := context.Background()

	r.extension("counter", brokenSource)
	got := r.swap(reg, viewOf("counter"))
	for _, m := range got {
		if _, ok := m.(wire.WidgetStopped); ok {
			t.Fatal("a broken edit stopped the widget")
		}
		if _, ok := m.(wire.WidgetRemoved); ok {
			t.Fatal("a broken edit removed the widget")
		}
	}
	byID := trees(t, got)
	card := texts(t, byID["counter"].Tree)
	all := strings.Join(card, "\n")
	if !slices.Contains(card, "v1 count=0 shown=1 last=") {
		t.Fatalf("the old tree is not still shown: %q", card)
	}
	if !strings.Contains(all, "undefinedName") {
		t.Fatalf("the card lacks the compiler's reason:\n%s", all)
	}
	if strings.Contains(all, r.scratch) {
		t.Fatalf("the card leaks a path:\n%s", all)
	}

	// The old instance is the one serving: it keeps its state, and the notice stays on the card it renders.
	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	after := texts(t, trees(t, r.drain())["counter"].Tree)
	if !slices.Contains(after, "v1 count=1 shown=1 last=p") || !strings.Contains(strings.Join(after, "\n"), "undefinedName") {
		t.Fatalf("after a press the card is %q", after)
	}

	// Fixing the source clears the notice and swaps in the new code.
	r.extension("counter", counterV2("v3"))
	fixed := states(t, r.swap(reg, viewOf("counter")), "counter")
	if want := []string{"v3 count=0 shown=0 last=", "v3 count=0 shown=1 last="}; !slices.Equal(fixed, want) {
		t.Fatalf("the fix sent %q, want %q", fixed, want)
	}
}

func TestAFailedEditThenAnotherFailureReplacesTheNoticeAndOneFixClearsIt(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()

	r.extension("counter", brokenSource)
	r.swap(reg, viewOf("counter"))
	r.extension("counter", "package main\n\nfunc main() { alsoUndefined() }\n")
	card := strings.Join(texts(t, trees(t, r.swap(reg, viewOf("counter")))["counter"].Tree), "\n")
	if !strings.Contains(card, "alsoUndefined") || strings.Contains(card, "undefinedName()") {
		t.Fatalf("the card does not show only the latest failure:\n%s", card)
	}
	r.extension("counter", counterV2("v2"))
	r.swap(reg, viewOf("counter"))
	if err := reg.Deliver(context.Background(), "counter", abi.Event{Kind: abi.EventPress, Handler: 1}); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(texts(t, trees(t, r.drain())["counter"].Tree), "\n"); strings.Contains(all, "alsoUndefined") {
		t.Fatalf("the notice outlived the fix:\n%s", all)
	}
}

func TestAnEditThatBuildsButCannotRenderKeepsTheOldInstanceServing(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()

	// A module without a render export instantiates but cannot render.
	r.extension("counter", "package main\n\nfunc main() {}\n")
	card := texts(t, trees(t, r.swap(reg, viewOf("counter")))["counter"].Tree)
	if !slices.Contains(card, "v1 count=0 shown=1 last=") || len(card) < 3 {
		t.Fatalf("the old tree and a notice were expected: %q", card)
	}
}

func TestAWidgetWhoseFirstBuildFailedGetsItsTreeOnceTheSourceIsFixed(t *testing.T) {
	r := newRig(t)
	r.extension("late", brokenSource)
	reg := r.start()
	if card := strings.Join(texts(t, trees(t, r.drain())["late"].Tree), "\n"); !strings.Contains(card, "undefinedName") {
		t.Fatalf("setup card:\n%s", card)
	}

	r.extension("late", counterV2("v1"))
	got := states(t, r.swap(reg, viewOf("late")), "late")
	if want := []string{"v1 count=0 shown=0 last=", "v1 count=0 shown=1 last="}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAWidgetWithNoOldInstanceGetsTheErrorCardWhenItsEditFails(t *testing.T) {
	r := newRig(t)
	r.extension("late", brokenSource)
	reg := r.start()
	r.drain()

	r.extension("late", "package main\n\nfunc main() { stillUndefined() }\n")
	card := strings.Join(texts(t, trees(t, r.swap(reg, viewOf("late")))["late"].Tree), "\n")
	if !strings.Contains(card, "stillUndefined") {
		t.Fatalf("the error card does not say why:\n%s", card)
	}
}

func TestANewExtensionDirectoryBecomesAWidgetThatIsShown(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()

	r.extension("fresh", counterV2("new"))
	got := r.swap(reg, viewOf("fresh"), serverOf("fresh"))
	if ids := list(t, got); !slices.Equal(ids, []string{"counter", "fresh", "starter"}) {
		t.Fatalf("widget list %v", ids)
	}
	if s := states(t, got, "fresh"); !slices.Equal(s, []string{"new count=0 shown=0 last=", "new count=0 shown=1 last="}) {
		t.Fatalf("new widget trees %q", s)
	}
	if !slices.Contains(reg.Extensions(), "fresh") {
		t.Fatalf("extensions %v", reg.Extensions())
	}
}

func TestADeletedExtensionDirectoryRemovesItsWidget(t *testing.T) {
	r := newRig(t)
	r.extension("counter", counterV2("v1"))
	reg := r.start()
	r.drain()

	if err := os.RemoveAll(filepath.Join(r.workspace, "counter")); err != nil {
		t.Fatal(err)
	}
	got := r.swap(reg, viewOf("counter"), serverOf("counter"))
	if !slices.Contains(got, any(wire.WidgetRemoved{ExtensionID: "counter"})) {
		t.Fatalf("no removal in %v", got)
	}
	if ids := list(t, got); !slices.Equal(ids, []string{"starter"}) {
		t.Fatalf("widget list %v", ids)
	}
	if slices.Contains(reg.Extensions(), "counter") {
		t.Fatalf("extensions %v", reg.Extensions())
	}
}

func TestAChangeToAnExtensionThatIsNotRunningIsIgnored(t *testing.T) {
	r := newRig(t)
	reg := r.start()
	r.drain()
	if got := r.swap(reg, viewOf("ghost")); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestSwapAfterCloseFails(t *testing.T) {
	r := newRig(t)
	reg := r.start()
	reg.Close()
	if err := reg.Swap(context.Background(), []watcher.Module{viewOf("starter")}); err == nil {
		t.Fatal("a closed registry swapped")
	}
}

// fetcherServerV2 answers echo with a different prefix, so a test can tell which server code ran.
func fetcherServerV2() string {
	return strings.Replace(fetcherServer, `[]byte("echo:")`, `[]byte("echo2:")`, 1)
}

// swapQuiet swaps without draining, so a test can wait on what the swap's shown event fetches.
func (r *rig) swapQuiet(reg *registry.Registry, mods ...watcher.Module) {
	r.t.Helper()
	if err := reg.Swap(context.Background(), mods); err != nil {
		r.t.Fatal(err)
	}
}

func TestSwappingTheServerModuleDeliversShownSoTheViewFetchesThroughTheNewCode(t *testing.T) {
	r := newRig(t)
	r.fetcher("feed")
	reg := r.start()
	r.waitText("feed", "ok:echo:shown")
	r.drain()

	r.server("feed", fetcherServerV2())
	r.swapQuiet(reg, serverOf("feed"))
	// Shown made the view invoke echo again, and the new server answered it.
	r.waitText("feed", "ok:echo2:shown")
}

func TestABrokenServerEditKeepsTheOldServerServingAndTheErrorOnTheWidgetsCard(t *testing.T) {
	r := newRig(t)
	r.fetcher("feed")
	reg := r.start()
	r.waitText("feed", "ok:echo:shown")
	r.drain()

	r.server("feed", brokenSource)
	got := r.swap(reg, serverOf("feed"))
	card := strings.Join(texts(t, trees(t, got)["feed"].Tree), "\n")
	if !strings.Contains(card, "undefinedName") || !strings.Contains(card, "Server") {
		t.Fatalf("the card lacks the server's error:\n%s", card)
	}
	if strings.Contains(card, r.scratch) {
		t.Fatalf("the card leaks a path:\n%s", card)
	}
	// The old server still answers.
	if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
		t.Fatal(err)
	}
	seen := r.waitText("feed", "ok:echo:press")
	last := seen[len(seen)-1].(wire.WidgetTree)
	if !strings.Contains(strings.Join(texts(t, last.Tree), "\n"), "undefinedName") {
		t.Fatal("the notice was lost when the old server answered")
	}

	r.server("feed", fetcherServerV2())
	r.swapQuiet(reg, serverOf("feed"))
	seen = r.waitText("feed", "ok:echo2:shown")
	last = seen[len(seen)-1].(wire.WidgetTree)
	if strings.Contains(strings.Join(texts(t, last.Tree), "\n"), "undefinedName") {
		t.Fatal("the notice outlived the fix")
	}
}

func TestSwappingAServerThatNeverRanBuildsBeforeTheNextInvoke(t *testing.T) {
	r := newRig(t)
	// The view has no shown fetch here, so the server is only instantiated by a press.
	r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
	r.server("feed", fetcherServer)
	reg := r.start()
	r.drain()
	r.server("feed", fetcherServerV2())
	r.swapQuiet(reg, serverOf("feed"))
	r.server("feed", brokenSource)
	if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
		t.Fatal(err)
	}
	r.waitText("feed", "ok:echo2:press")
}

func TestABrokenEditToANeverRunServerShowsTheSanitizedErrorOnSave(t *testing.T) {
	r := newRig(t)
	r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
	r.server("feed", fetcherServer)
	reg := r.start()
	r.drain()
	r.server("feed", brokenSource)
	card := strings.Join(texts(t, trees(t, r.swap(reg, serverOf("feed")))["feed"].Tree), "\n")
	if !strings.Contains(card, "undefinedName") || strings.Contains(card, r.scratch) {
		t.Fatalf("server error card: %q", card)
	}
	if err := reg.Deliver(context.Background(), "feed", press(7)); err != nil {
		t.Fatal(err)
	}
	card = strings.Join(texts(t, trees(t, r.drain())["feed"].Tree), "\n")
	if !strings.Contains(card, "clicks=1") || !strings.Contains(card, "undefinedName") {
		t.Fatalf("old view stopped serving with its notice: %q", card)
	}
}

func blockFirstServerBuild(t *testing.T) (func(), func(), string) {
	t.Helper()
	real, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	gate, bin := t.TempDir(), t.TempDir()
	t.Setenv("DM_TEST_TINYGO", real)
	t.Setenv("DM_TEST_BUILD_GATE", gate)
	path := filepath.Join(bin, "tinygo")
	script := `#!/bin/sh
if [ "$1" = build ]; then
  case "$PWD" in
    */feed/server)
      printf 'build\n' >> "$DM_TEST_BUILD_GATE/builds"
      if mkdir "$DM_TEST_BUILD_GATE/claimed" 2>/dev/null; then
        touch "$DM_TEST_BUILD_GATE/started"
        while [ ! -f "$DM_TEST_BUILD_GATE/release" ]; do sleep 0.01; done
      fi
      ;;
  esac
fi
exec "$DM_TEST_TINYGO" "$@"
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	release := func() { write(t, filepath.Join(gate, "release"), "") }
	t.Cleanup(release)
	wait := func() {
		t.Helper()
		deadline := time.After(hangGuard)
		for {
			if _, err := os.Stat(filepath.Join(gate, "started")); err == nil {
				return
			}
			select {
			case <-deadline:
				t.Fatal("server compilation never started")
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	return wait, release, filepath.Join(gate, "builds")
}

func TestAnObsoleteLazyBuildCannotReplaceOrFailTheSwappedServer(t *testing.T) {
	for _, source := range []string{fetcherServer, brokenSource} {
		t.Run(fmt.Sprintf("broken=%t", source == brokenSource), func(t *testing.T) {
			r := newBuildRig(t)
			wait, release, _ := blockFirstServerBuild(t)
			r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
			r.server("feed", source)
			reg := r.start()
			r.drain()
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			wait()
			r.server("feed", fetcherServerV2())
			r.swapQuiet(reg, serverOf("feed"))
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			release()
			r.waitText("feed", "ok:echo2:press")
			if err := reg.Deliver(context.Background(), "feed", press(4)); err != nil {
				t.Fatal(err)
			}
			seen := r.waitText("feed", "ok:echo2:press|ok:1")
			last := seen[len(seen)-1].(wire.WidgetTree)
			if strings.Contains(strings.Join(texts(t, last.Tree), "\n"), "ok:echo:press") {
				t.Fatal("obsolete lazy build served a request after swap")
			}
		})
	}
}

func TestCancelingAServerSwapStopsCompilationAndKeepsTheOldView(t *testing.T) {
	r := newBuildRig(t)
	wait, release, _ := blockFirstServerBuild(t)
	defer release()
	r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
	r.server("feed", fetcherServer)
	reg := r.start()
	r.drain()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- reg.Swap(ctx, []watcher.Module{serverOf("feed")}) }()
	wait()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("swap returned %v, want cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled swap kept waiting for compilation")
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("canceled swap published %v", got)
	}
	if err := reg.Deliver(context.Background(), "feed", press(7)); err != nil {
		t.Fatal(err)
	}
	r.waitText("feed", "clicks=1")
}

func TestAnOldActionCutOffDoesNotFailTheReplacementsShownFetch(t *testing.T) {
	r := newRig(t)
	started, release := make(chan struct{}), make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(release) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(started)
		select {
		case <-release:
		case <-req.Context().Done():
		}
	}))
	defer srv.Close()
	defer releaseOld()
	r.fetcher("feed")
	r.extension("feed", strings.NewReplacer(`ctx.Invoke("echo", []byte("queued1"))`, `ctx.Invoke("count", nil)`, `ctx.Invoke("echo", []byte("queued2"))`, `ctx.Invoke("count", nil)`).Replace(fetcherSource))
	r.server("feed", fetcherServerV2())
	if _, err := builder.New(r.stateDir).Build(context.Background(), filepath.Join(r.workspace, "feed", "server")); err != nil {
		t.Fatal(err)
	}
	r.server("feed", strings.Replace(fetcherServer, `time.Sleep(300 * time.Millisecond); panic("action panic")`, fmt.Sprintf(`server.Get(%q); panic("action panic")`, srv.URL), 1))
	reg := r.start()
	r.waitText("feed", "ok:echo:shown")
	if err := reg.Deliver(context.Background(), "feed", press(3)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(hangGuard):
		t.Fatal("old action never reached HTTP")
	}
	r.server("feed", fetcherServerV2())
	r.swapQuiet(reg, serverOf("feed"))
	releaseOld()
	r.waitText("feed", "ok:echo:shown"+strings.Repeat(`|err:The server for "feed" stopped responding`, 3)+"|ok:echo2:shown")
	if err := reg.Deliver(context.Background(), "feed", press(4)); err != nil {
		t.Fatal(err)
	}
	r.waitText("feed", "ok:echo2:shown|ok:1")
}

func TestASwapAndFirstInvokeShareTheServerCompilation(t *testing.T) {
	for _, source := range []string{fetcherServerV2(), brokenSource} {
		t.Run(fmt.Sprintf("broken=%t", source == brokenSource), func(t *testing.T) {
			r := newBuildRig(t)
			wait, release, log := blockFirstServerBuild(t)
			defer release()
			r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
			r.server("feed", source)
			reg := r.start()
			r.drain()
			done := make(chan error, 1)
			go func() { done <- reg.Swap(context.Background(), []watcher.Module{serverOf("feed")}) }()
			wait()
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			want := "ok:echo2:press"
			if source == brokenSource {
				want = "err:Build failed:"
			}
			r.waitText("feed", want)
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(calls), "build\n"); n != 1 {
				t.Fatalf("one source change and its concurrent first invoke compiled %d times, want 1", n)
			}
		})
	}
}

func TestASharedEditDoesNotInventAServerForAViewOnlyWidget(t *testing.T) {
	r := newRig(t)
	r.widget("feed", "value")
	reg := r.start()
	r.drain()
	r.widget("feed", "new value")
	card := texts(t, trees(t, r.swap(reg, viewOf("feed"), serverOf("feed")))["feed"].Tree)
	if !slices.Equal(card, []string{"new value"}) {
		t.Fatalf("view-only edit added a server error: %q", card)
	}
}

func TestNewWidgetsValidateTheirServersBeforeShown(t *testing.T) {
	for _, tc := range []struct {
		name, server, reason string
	}{
		{"build failure", brokenSource, "undefinedName"},
		{"instantiate failure", strings.Replace(fetcherServer, "func init() {", "func init() { panic(\"server init failed\")", 1), "Could not start"},
		{"success", fetcherServerV2(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			reg := r.start()
			r.drain()
			r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "clicks++", 1))
			r.server("feed", tc.server)
			msgs := r.swap(reg, viewOf("feed"))
			if got, want := states(t, msgs, "feed"), []string{"clicks=0 msgs= kept=", "clicks=1 msgs= kept="}; !slices.Equal(got, want) {
				t.Fatalf("new widget render and shown: %q, want %q", got, want)
			}
			for _, msg := range msgs {
				if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "feed" {
					card := strings.Join(texts(t, tree.Tree), "\n")
					if tc.reason != "" && (!strings.Contains(card, tc.reason) || !strings.Contains(card, "Server: ")) || strings.Contains(card, r.scratch) {
						t.Fatalf("new widget published without its sanitized server failure: %q", card)
					}
				}
			}
			if tc.reason != "" {
				r.server("feed", fetcherServerV2())
				r.swapQuiet(reg, serverOf("feed"))
			} else {
				r.server("feed", brokenSource)
			}
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			seen := r.waitText("feed", "ok:echo2:press")
			last := seen[len(seen)-1].(wire.WidgetTree)
			if card := strings.Join(texts(t, last.Tree), "\n"); strings.Contains(card, "Server: ") {
				t.Fatalf("healthy server retained its notice: %q", card)
			}
		})
	}
}

func TestAnUnlistedNewWidgetValidatesItsServerDuringReconciliation(t *testing.T) {
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
	r.server("feed", brokenSource)
	msgs := r.swap(reg)
	for _, msg := range msgs {
		if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "feed" {
			card := strings.Join(texts(t, tree.Tree), "\n")
			if !strings.Contains(card, "undefinedName") || strings.Contains(card, r.scratch) {
				t.Fatalf("reconciliation published a new widget without its sanitized server failure: %q", card)
			}
			return
		}
	}
	t.Fatal("reconciliation did not publish the new widget")
}

func TestAServerBuildNoticeSurvivesEveryViewFailure(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		handler      uint32
		message      bool
		errorCard    bool
		brokenView   bool
	}{
		{name: "event", source: fetcherSource, handler: 2},
		{name: "render", source: strings.Replace(fetcherSource, "func render(ptr, n uint32) uint64 {", "func render(ptr, n uint32) uint64 { if clicks > 0 { panic(\"render failed\") }", 1), handler: 7},
		{name: "message", source: strings.Replace(fetcherSource, "func onMessage(m widget.Message) {", "func onMessage(m widget.Message) { if clicks > 0 { panic(\"message failed\") }", 1), handler: 7, message: true},
		{name: "error card", source: strings.Replace(fetcherSource, "func render(ptr, n uint32) uint64 {", "func render(ptr, n uint32) uint64 { if clicks > 0 { return 0 }", 1), handler: 7, errorCard: true},
		{name: "failed view installation", source: fetcherSource, handler: 2, brokenView: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.extension("feed", tc.source)
			r.server("feed", fetcherServer)
			reg := r.start()
			r.waitText("feed", "ok:echo:shown")
			r.drain()
			r.server("feed", brokenSource)
			r.swap(reg, serverOf("feed"))
			if err := reg.Deliver(context.Background(), "feed", press(tc.handler)); err != nil {
				t.Fatal(err)
			}
			if tc.message {
				if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.errorCard {
				card := strings.Join(texts(t, trees(t, r.drain())["feed"].Tree), "\n")
				if !strings.Contains(card, "Render failed") || !strings.Contains(card, "undefinedName") {
					t.Fatalf("view error card lost the server failure: %q", card)
				}
				if err := reg.Sync(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else {
				r.waitStopped("feed")
			}
			if tc.brokenView {
				r.extension("feed", "package main\nfunc main() { viewUndefined() }\n")
				card := strings.Join(texts(t, trees(t, r.swap(reg, viewOf("feed")))["feed"].Tree), "\n")
				if !strings.Contains(card, "viewUndefined") || !strings.Contains(card, "undefinedName") {
					t.Fatalf("failed view installation lost a failure: %q", card)
				}
				r.extension("feed", tc.source)
				r.swapQuiet(reg, viewOf("feed"))
			} else if err := reg.Deliver(context.Background(), "feed", abi.Event{Kind: abi.EventShown}); err != nil {
				t.Fatal(err)
			}
			seen := r.waitText("feed", "ok:echo:shown")
			last := seen[len(seen)-1].(wire.WidgetTree)
			if card := strings.Join(texts(t, last.Tree), "\n"); !strings.Contains(card, "undefinedName") || strings.Contains(card, r.scratch) {
				t.Fatalf("view recovery lost the sanitized server failure: %q", card)
			}
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			r.waitText("feed", "ok:echo:press")
			r.server("feed", fetcherServerV2())
			r.swapQuiet(reg, serverOf("feed"))
			seen = r.waitText("feed", "ok:echo2:shown")
			last = seen[len(seen)-1].(wire.WidgetTree)
			if card := strings.Join(texts(t, last.Tree), "\n"); strings.Contains(card, "undefinedName") {
				t.Fatalf("server fix retained the notice: %q", card)
			}
		})
	}
}

func TestServerNoticesUpdateWhileTheViewShowsAnErrorCard(t *testing.T) {
	r := newRig(t)
	r.fetcher("feed")
	reg := r.start()
	r.waitText("feed", "ok:echo:shown")
	r.drain()
	r.server("feed", brokenSource)
	r.swap(reg, serverOf("feed"))
	if err := reg.Deliver(context.Background(), "feed", press(2)); err != nil {
		t.Fatal(err)
	}
	r.waitStopped("feed")
	r.extension("feed", "package main\nfunc main() { viewUndefined() }\n")
	r.swap(reg, viewOf("feed"))
	r.server("feed", fetcherServerV2())
	card := strings.Join(texts(t, trees(t, r.swap(reg, serverOf("feed")))["feed"].Tree), "\n")
	if !strings.Contains(card, "viewUndefined") || strings.Contains(card, "undefinedName") {
		t.Fatalf("server success did not clear only its own failure: %q", card)
	}
	r.server("feed", brokenSource)
	card = strings.Join(texts(t, trees(t, r.swap(reg, serverOf("feed")))["feed"].Tree), "\n")
	if !strings.Contains(card, "viewUndefined") || !strings.Contains(card, "undefinedName") {
		t.Fatalf("server failure did not update the existing error card: %q", card)
	}
	r.extension("feed", fetcherSource)
	r.swapQuiet(reg, viewOf("feed"))
	seen := r.waitText("feed", "ok:echo2:shown")
	card = strings.Join(texts(t, seen[len(seen)-1].(wire.WidgetTree).Tree), "\n")
	if strings.Contains(card, "viewUndefined") || !strings.Contains(card, "undefinedName") {
		t.Fatalf("view recovery did not clear only its own failure: %q", card)
	}
}
