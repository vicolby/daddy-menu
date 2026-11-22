package registry_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

func TestSwappingAServerThatNeverRanLeavesTheNextInvokeToBuildFromTheNewSource(t *testing.T) {
	r := newRig(t)
	// The view has no shown fetch here, so the server is only instantiated by a press.
	r.extension("feed", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1))
	r.server("feed", fetcherServer)
	reg := r.start()
	r.drain()
	r.server("feed", fetcherServerV2())
	r.swapQuiet(reg, serverOf("feed"))
	if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
		t.Fatal(err)
	}
	r.waitText("feed", "ok:echo2:press")
}
