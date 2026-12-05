package registry_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/registry"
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
	r := newRig(t)
	reg := r.start()
	r.drain()
	reg.BeginTurn()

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
	r := newRig(t)
	r.widget("edited", "edited v1")
	reg := r.start()
	r.drain()
	reg.BeginTurn()

	r.extension("edited", brokenSource)
	msgs := r.swap(reg, viewOf("edited"))
	card := lastCard(t, msgs, "edited")
	if !slices.Contains(card, "edited v1") || !slices.Contains(card, "Building…") {
		t.Fatalf("an edited widget shows %q, want its last render and a Building state", card)
	}
	r.assertNoRawBuildText(msgs, "edited")
}

func TestAFixOnDiskBeforeTheTurnEndsLeavesNoErrorEvenWithoutASwap(t *testing.T) {
	r := newRig(t)
	reg := r.start()
	r.drain()
	reg.BeginTurn()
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
	r := newRig(t)
	reg := r.start()
	r.drain()
	reg.BeginTurn()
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
	r := newRig(t)
	r.widget("edited", "edited v1")
	reg := r.start()
	r.drain()
	reg.BeginTurn()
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

func TestAWidgetTheTurnDidNotTouchKeepsItsBuildErrorThroughTheTurn(t *testing.T) {
	r := newRig(t)
	r.extension("old", brokenSource)
	r.widget("other", "other v1")
	reg := r.start()
	if card := lastCard(t, r.drain(), "old"); !strings.Contains(strings.Join(card, "\n"), "Build failed") {
		t.Fatalf("setup: %q", card)
	}
	reg.BeginTurn()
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
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.extension("fresh", brokenSource)
	card := lastCard(t, r.swap(reg, viewOf("fresh")), "fresh")
	if !strings.Contains(strings.Join(card, "\n"), "Build failed") {
		t.Fatalf("a failure outside a turn shows %q", card)
	}
}
