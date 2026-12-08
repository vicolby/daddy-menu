package registry_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// rawBuildText is what a half-written widget's toolchain output looks like in a card.
var rawBuildText = []string{"Build failed", "undefinedName", "main.go"}

func (r *rig) assertNoRawBuildText(msgs []any, id string) {
	r.t.Helper()
	for _, m := range msgs {
		tree, ok := m.(wire.WidgetTree)
		if !ok || tree.ExtensionID != id {
			continue
		}
		card := strings.Join(texts(r.t, tree.Tree), "\n")
		for _, raw := range rawBuildText {
			if strings.Contains(card, raw) {
				r.t.Fatalf("%s showed raw toolchain text %q:\n%s", id, raw, card)
			}
		}
	}
}

// lastCard returns the strings of the last tree sent for id.
func lastCard(t *testing.T, msgs []any, id string) []string {
	t.Helper()
	var card []string
	for _, m := range msgs {
		if tree, ok := m.(wire.WidgetTree); ok && tree.ExtensionID == id {
			card = texts(t, tree.Tree)
		}
	}
	if card == nil {
		t.Fatalf("no tree was sent for %s", id)
	}
	return card
}

func TestABuildFailureOfANewWidgetDuringATurnShowsOnlyBuilding(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)

	r.extension("fresh", brokenSource)
	msgs := r.swap(reg, viewOf("fresh"))
	card := lastCard(t, msgs, "fresh")
	if !slices.Contains(card, "Building…") {
		t.Fatalf("a widget still being written shows %q, want a Building state", card)
	}
	r.assertNoRawBuildText(msgs, "fresh")

	// The agent fixes it before the turn ends: the widget shows, and no error was ever shown.
	r.widget("fresh", "fresh ready")
	msgs = r.swap(reg, viewOf("fresh"))
	r.assertNoRawBuildText(msgs, "fresh")
	if card := lastCard(t, msgs, "fresh"); !slices.Contains(card, "fresh ready") {
		t.Fatalf("the fixed widget shows %q", card)
	}
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, m := range r.drain() {
		if tree, ok := m.(wire.WidgetTree); ok && tree.ExtensionID == "fresh" {
			r.assertNoRawBuildText([]any{m}, "fresh")
			if !slices.Contains(texts(t, tree.Tree), "fresh ready") {
				t.Fatalf("ending the turn changed the fixed widget to %q", texts(t, tree.Tree))
			}
		}
	}
}

func TestABuildFailureOfAnEditedWidgetDuringATurnKeepsItsCardAndSaysBuilding(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.widget("edited", "edited v1")
	reg := r.start()
	r.drain()
	r.beginTurn(reg)

	r.extension("edited", brokenSource)
	msgs := r.swap(reg, viewOf("edited"))
	card := lastCard(t, msgs, "edited")
	if !slices.Contains(card, "edited v1") || !slices.Contains(card, "Building…") {
		t.Fatalf("an edited widget shows %q, want its last render and a Building state", card)
	}
	r.assertNoRawBuildText(msgs, "edited")
}

func TestAFixOnDiskBeforeTheTurnEndsLeavesNoErrorEvenWithoutASwap(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	r.extension("fresh", brokenSource)
	r.assertNoRawBuildText(r.swap(reg, viewOf("fresh")), "fresh")

	// The turn ends before the watcher reports the fix; ending it looks at what is on disk.
	r.widget("fresh", "fresh ready")
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := r.drain()
	r.assertNoRawBuildText(msgs, "fresh")
	if card := lastCard(t, msgs, "fresh"); !slices.Contains(card, "fresh ready") {
		t.Fatalf("the fixed widget shows %q", card)
	}
}

func TestABuildThatStillFailsWhenTheTurnEndsIsShownInPersonWordsWithExpandableDetail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	r.extension("fresh", brokenSource)
	r.assertNoRawBuildText(r.swap(reg, viewOf("fresh")), "fresh")

	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := r.drain()
	card := lastCard(t, msgs, "fresh")
	if !slices.Contains(card, "Couldn't build this widget yet") || !slices.Contains(card, "Show details") {
		t.Fatalf("a failed build after the turn shows %q", card)
	}
	r.assertNoRawBuildText(msgs, "fresh")
	if joined := strings.Join(card, "\n"); strings.Contains(joined, r.scratch) {
		t.Fatalf("the card shows an internal path:\n%s", joined)
	}

	ctx := context.Background()
	press := abi.Event{Kind: abi.EventPress, Handler: registry.DetailsHandler}
	if err := reg.Deliver(ctx, "fresh", press); err != nil {
		t.Fatal(err)
	}
	card = lastCard(t, r.drain(), "fresh")
	if joined := strings.Join(card, "\n"); !strings.Contains(joined, "undefinedName") || !slices.Contains(card, "Hide details") || strings.Contains(joined, r.scratch) {
		t.Fatalf("expanded detail shows %q", card)
	}
	if err := reg.Deliver(ctx, "fresh", press); err != nil {
		t.Fatal(err)
	}
	r.assertNoRawBuildText(r.drain(), "fresh")
}

func TestAStillFailingEditAfterTheTurnKeepsTheOldCardWithAReadableNotice(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.widget("edited", "edited v1")
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	r.extension("edited", brokenSource)
	r.assertNoRawBuildText(r.swap(reg, viewOf("edited")), "edited")

	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := r.drain()
	card := lastCard(t, msgs, "edited")
	if !slices.Contains(card, "edited v1") || !slices.Contains(card, "Couldn't build this widget yet") || !slices.Contains(card, "Show details") {
		t.Fatalf("a failed edit after the turn shows %q", card)
	}
	r.assertNoRawBuildText(msgs, "edited")
}

func TestAViewOnlyFailureWithProductionChangesKeepsServingTheOldView(t *testing.T) {
	t.Parallel()
	t.Log("Build-swap contract: a failed view edit keeps its serving instance, including when the session diff names both modules")
	for _, server := range []string{"absent", "healthy"} {
		t.Run(server, func(t *testing.T) {
			r := newRig(t)
			r.extension("edited", fetcherNoShown())
			if server == "healthy" {
				r.server("edited", fetcherServer)
			}
			reg := r.start()
			r.drain()
			r.beginTurn(reg)
			r.extension("edited", brokenSource)
			msgs := r.swap(reg, viewOf("edited"))
			card := strings.Join(lastCard(t, msgs, "edited"), "\n")
			if !strings.Contains(card, "clicks=0") || !strings.Contains(card, "Building…") {
				t.Fatalf("failed replacement did not keep the serving view during the turn: %s", card)
			}
			changes := []changesession.Change{{Surface: changesession.SurfaceExtension, Name: "edited", Kind: changesession.KindUpdated}}
			if err := reg.EndTurn(context.Background(), changes...); err != nil {
				t.Fatal(err)
			}
			msgs = r.drain()
			card = strings.Join(lastCard(t, msgs, "edited"), "\n")
			if !strings.Contains(card, "clicks=0") || !strings.Contains(card, "Couldn't build this widget yet") || !strings.Contains(card, "Show details") || strings.Contains(card, "Building…") {
				t.Fatalf("final view-only failure discarded working content: %s", card)
			}
			r.assertNoRawBuildText(msgs, "edited")
			if err := reg.Deliver(context.Background(), "edited", press(7)); err != nil {
				t.Fatal(err)
			}
			r.assertNoRawBuildText(r.waitText("edited", "clicks=1"), "edited")
			if err := reg.Deliver(context.Background(), "edited", abi.Event{Kind: abi.EventPress, Handler: registry.DetailsHandler}); err != nil {
				t.Fatal(err)
			}
			card = strings.Join(lastCard(t, r.drain(), "edited"), "\n")
			if !strings.Contains(card, "clicks=1") || !strings.Contains(card, "undefinedName") {
				t.Fatalf("disclosure lost serving content or build details: %s", card)
			}
			r.extension("edited", fetcherNoShown())
			card = strings.Join(lastCard(t, r.swap(reg, viewOf("edited")), "edited"), "\n")
			if !strings.Contains(card, "clicks=0") || strings.Contains(card, "Couldn't build") || strings.Contains(card, "Show details") {
				t.Fatalf("successful replacement did not recover: %s", card)
			}
		})
	}
}

func TestAWidgetTheTurnDidNotTouchKeepsItsBuildErrorThroughTheTurn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.extension("old", brokenSource)
	r.widget("other", "other v1")
	reg := r.start()
	if card := lastCard(t, r.drain(), "old"); !strings.Contains(strings.Join(card, "\n"), "Build failed") {
		t.Fatalf("setup: %q", card)
	}
	r.beginTurn(reg)
	r.widget("other", "other v2")
	msgs := r.swap(reg, viewOf("other"))
	for _, m := range msgs {
		if tree, ok := m.(wire.WidgetTree); ok && tree.ExtensionID == "old" {
			t.Fatalf("an untouched widget was re-sent: %q", texts(t, tree.Tree))
		}
	}
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, m := range r.drain() {
		if tree, ok := m.(wire.WidgetTree); ok && tree.ExtensionID == "old" {
			t.Fatalf("ending the turn re-sent an untouched widget: %q", texts(t, tree.Tree))
		}
	}
}

func TestABuildFailureOutsideATurnIsStillShownAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.extension("fresh", brokenSource)
	card := lastCard(t, r.swap(reg, viewOf("fresh")), "fresh")
	if !strings.Contains(strings.Join(card, "\n"), "Build failed") {
		t.Fatalf("a failure outside a turn shows %q", card)
	}
}

func (r *rig) beginTurn(reg *registry.Registry) {
	r.t.Helper()
	if err := reg.BeginTurn(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func TestACanceledTurnCannotEnterTheBuildingState(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := reg.BeginTurn(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled turn start: %v", err)
	}
	r.extension("fresh", brokenSource)
	if card := strings.Join(lastCard(t, r.swap(reg, viewOf("fresh")), "fresh"), "\n"); !strings.Contains(card, "Build failed") {
		t.Fatalf("canceled turn left build failures masked: %s", card)
	}
}

func TestTurnServerBuildErrorsStayBehindHostDisclosure(t *testing.T) {
	t.Parallel()
	for _, cross := range []bool{false, true} {
		t.Run(map[bool]string{false: "self", true: "cross-extension"}[cross], func(t *testing.T) {
			r := newRig(t)
			reg := r.start()
			r.drain()
			r.beginTurn(reg)
			id, source := "feed", fetcherSource
			if cross {
				id, source = "backend", fetcherCaller()
			}
			r.extension("feed", source)
			if cross {
				r.widget(id, "backend content")
			}
			r.server(id, brokenSource)
			msgs := r.swap(reg, viewOf("feed"), viewOf(id))
			if !strings.Contains(strings.Join(lastCard(t, msgs, "feed"), "\n"), "err:Building…") {
				msgs = append(msgs, r.waitText("feed", "err:Building…")...)
			}
			r.assertNoRawBuildText(msgs, "feed")
			if err := reg.Deliver(context.Background(), "feed", press(8)); err != nil {
				t.Fatal(err)
			}
			msgs = r.waitText("feed", strings.TrimSuffix(strings.Repeat("err:Building…|", 4), "|"))
			r.assertNoRawBuildText(msgs, "feed")
			if err := reg.EndTurn(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.assertNoRawBuildText(r.drain(), "feed")
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			msgs = r.waitText("feed", "err:Couldn't build this widget yet")
			r.assertNoRawBuildText(msgs, "feed")
			if err := reg.Deliver(context.Background(), id, abi.Event{Kind: abi.EventPress, Handler: registry.DetailsHandler}); err != nil {
				t.Fatal(err)
			}
			if card := strings.Join(lastCard(t, r.drain(), id), "\n"); !strings.Contains(card, "undefinedName") {
				t.Fatalf("missing server diagnostic: %s", card)
			}
			r.server(id, fetcherServer)
			if err := reg.Swap(context.Background(), []watcher.Module{serverOf(id)}); err != nil {
				t.Fatal(err)
			}
			if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
				t.Fatal(err)
			}
			msgs = r.waitText("feed", "ok:echo:press")
			r.assertNoRawBuildText(msgs, "feed")
		})
	}
}

func TestAHealthyTurnDoesNotMaskALaterUnrelatedBuildFailure(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	r.widget("fresh", "ready")
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.drain()
	r.extension("fresh", brokenSource)
	card := strings.Join(lastCard(t, r.swap(reg, viewOf("fresh")), "fresh"), "\n")
	if !strings.Contains(card, "Build failed") {
		t.Fatalf("outside-turn failure was masked: %s", card)
	}
}

func TestAServerBuildFailureReachedByAPressBeforeTheWatcherReportsItIsHidden(t *testing.T) {
	t.Parallel()
	for _, cross := range []bool{false, true} {
		name := "self"
		if cross {
			name = "cross-extension"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			target, source := "feed", fetcherNoShown()
			if cross {
				target = "backend"
				source = strings.ReplaceAll(source, "ctx.Invoke(", `ctx.InvokeExtension("backend", `)
				r.widget(target, "backend ready")
			}
			r.extension("feed", source)
			r.server(target, fetcherServer)
			reg := r.start()
			r.drain()
			r.beginTurn(reg)
			r.server(target, brokenSource)
			if err := reg.Deliver(context.Background(), "feed", press(8)); err != nil {
				t.Fatal(err)
			}
			msgs := r.waitText("feed", "err:Building…|err:Building…|err:Building…")
			r.assertNoRawBuildText(msgs, "feed")
			r.assertNoRawBuildText(msgs, target)
			if card := lastCard(t, msgs, target); !slices.Contains(card, "Building…") {
				t.Fatalf("target failure was not masked: %q", card)
			}
			if err := reg.EndTurn(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.assertNoRawBuildText(r.drain(), target)
		})
	}
}

func TestAViewBuildFailureFoundBySyncDuringATurnIsHidden(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	r.extension("fresh", brokenSource)
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := r.drain()
	r.assertNoRawBuildText(msgs, "fresh")
	if card := lastCard(t, msgs, "fresh"); !slices.Contains(card, "Building…") {
		t.Fatalf("pre-swap view failure: %q", card)
	}
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs = r.drain()
	r.assertNoRawBuildText(msgs, "fresh")
	if card := lastCard(t, msgs, "fresh"); !slices.Contains(card, "Show details") {
		t.Fatalf("post-turn view failure: %q", card)
	}
}

func TestAnyServerBuildFailureDuringATurnIsHidden(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.extension("feed", fetcherNoShown())
	r.server("feed", brokenSource)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
		t.Fatal(err)
	}
	r.assertNoRawBuildText(r.waitText("feed", "err:Building…"), "feed")
	if err := reg.EndTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAServerBuildFailureOfASupersededSourceNeverReachesTheView(t *testing.T) {
	r := newBuildRig(t)
	wait, release, _ := blockFirstServerBuild(t)
	defer release()
	r.extension("feed", fetcherNoShown())
	r.server("feed", brokenSource)
	reg := r.start()
	r.drain()
	r.beginTurn(reg)
	if err := reg.Deliver(context.Background(), "feed", press(1)); err != nil {
		t.Fatal(err)
	}
	wait()
	// The source is fixed and swapped in while the first compilation, of the broken source, is still running.
	r.server("feed", fetcherServer)
	r.swap(reg, serverOf("feed"))
	release()
	msgs := r.waitText("feed", "ok:echo:press")
	r.assertNoRawBuildText(msgs, "feed")
}
