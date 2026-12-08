package e2e_test

import "testing"

func TestFreshOnboardingDescribesTheAlreadyOpenComposer(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	waitForStarter(t, d)
	requireDrawn(t, d, "Ask for a widget")
	frame := fullFrame(t, d)
	if want := "Describe the widget you want in plain English."; !drawListContains(frame, want) {
		t.Fatalf("%q is not drawn:\n%s", want, frame)
	}
	if drawListContains(frame, "Open the composer") {
		t.Fatalf("onboarding tells the user to open the already open composer:\n%s", frame)
	}
	if reply := d.do("type a clock widget"); reply != "ok" {
		t.Fatalf("type: %q", reply)
	}
	requireDrawn(t, d, "a clock widget")
}

// Issue 72: onboarding belongs to an empty workspace, not below a person's widgets.
func TestOnboardingDisappearsAfterAKeptWidgetAndStaysGoneOnRelaunch(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	t.Run("fresh then kept", func(t *testing.T) {
		d := startComposerIn(t, home)
		waitForStarter(t, d)
		requireDrawn(t, d, "Ask for a widget")

		askForTheClock(t, d, "")
		if reply := d.do("press keep"); reply != "ok sent" {
			t.Fatalf("press keep: %q", reply)
		}
		waitBar(t, d, "phase=closed", `rows="Kept new Clock (clock)"`)
		requireDrawn(t, d, clockText)
		requireNotDrawn(t, d, "Ask for a widget")
		waitNoWidget(t, d, "starter")
	})
	d := startComposerIn(t, home)
	waitWidget(t, d, "clock", "clock ", clockText)
	requireDrawn(t, d, clockText)
	requireNotDrawn(t, d, "Ask for a widget")
	if hasWidget(d, "starter") {
		t.Fatal("relaunch restored onboarding beside a kept widget")
	}
}
