package e2e_test

import (
	"strings"
	"testing"
	"time"
)

// This test drives the real shell, the real core, a Wasm view module and its Wasm server module: the view invokes a
// server action when the popover is shown, and the answer comes back through on_message and is drawn.
func TestAServerResultIsShownAfterThePopoverOpens(t *testing.T) {
	home := shortTemp(t)
	installFixture(t, home, "serverdata")
	_, l, d := startDriverIn(t, home)
	t.Cleanup(func() {
		if t.Failed() {
			for {
				select {
				case line, ok := <-l.lines:
					if !ok {
						return
					}
					t.Log(line)
				default:
					return
				}
			}
		}
	})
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
	t.Log(waitDrawn(t, d, `"answer=hello from server to popover #2"`))
	d.do("close-popover")
	before := strings.Join(d.query("counters"), "\n")
	time.Sleep(300 * time.Millisecond)
	if after := strings.Join(d.query("counters"), "\n"); before != after {
		t.Fatalf("closed server widget did work:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	t.Logf("closed popover counters unchanged:\n%s", before)
	d.do("open-popover")
	t.Log(waitDrawn(t, d, `"answer=hello from server to popover #3"`))
}
