package e2e_test

import (
	"testing"
	"time"
)

// This test drives the real shell, the real core, a Wasm view module and its Wasm server module: the view invokes a
// server action when the popover is shown, and the answer comes back through on_message and is drawn.
func TestAServerResultIsShownAfterThePopoverOpens(t *testing.T) {
	home := shortTemp(t)
	installFixture(t, home, "serverdata")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(hangGuard)
		got := ""
		for time.Now().Before(deadline) {
			if got = textWithPrefix(t, d, "serverdata", "answer="); got == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("the widget shows %q, want %q", got, want)
	}
	waitText("answer=hello from server to popover #1")

	d.do("open-popover")
	waitDrawn(t, d, `"answer=hello from server to popover #2"`)
}
