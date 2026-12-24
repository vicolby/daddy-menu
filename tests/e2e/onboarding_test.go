package e2e_test

import "testing"

// The host ships no widget, so a new install opens to the composer alone: no card explains it, and nothing is held for it.
func TestAnEmptyWorkspaceOpensToTheComposerAlone(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	emptyWorkspace(home)
	d := startComposerIn(t, home)
	waitComposer(t, d, `tone=none status=""`)
	requireDrawn(t, d, "Ask for a widget or a change")
	if got := d.query("tree-summary"); len(got) != 0 {
		t.Fatalf("an empty workspace holds widget trees: %q", got)
	}
	if reply := d.do("type a clock widget"); reply != "ok" {
		t.Fatalf("type: %q", reply)
	}
	requireDrawn(t, d, "a clock widget")
	requireNotDrawn(t, d, "Ask for a widget or a change")
}

// The first widget a person asks for is the only one, and it is the only one after a relaunch too.
func TestAKeptFirstWidgetIsTheOnlyWidgetAndStaysSoOnRelaunch(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	emptyWorkspace(home)
	t.Run("fresh then kept", func(t *testing.T) {
		d := startComposerIn(t, home)
		askForTheClock(t, d, "")
		if reply := d.do("press keep"); reply != "ok sent" {
			t.Fatalf("press keep: %q", reply)
		}
		waitBar(t, d, "phase=closed", `rows="Kept new Clock (clock)"`)
		requireDrawn(t, d, clockText)
		if got := d.query("tree-summary"); len(got) != 1 {
			t.Fatalf("the shell holds %q, want the clock alone", got)
		}
	})
	d := startComposerIn(t, home)
	waitWidget(t, d, "clock", "clock ", clockText)
	requireDrawn(t, d, clockText)
	if got := d.query("tree-summary"); len(got) != 1 {
		t.Fatalf("the relaunch holds %q, want the clock alone", got)
	}
}
