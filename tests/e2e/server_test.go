package e2e_test

import (
	"strings"
	"testing"
	"time"
)

// This test drives the real shell, the real core, a Wasm view module and its Wasm server module: the view invokes a
// server action when the popover is shown, and the answer comes back through on_message and is drawn.
func TestAServerResultIsShownAfterThePopoverOpens(t *testing.T) {
	t.Parallel()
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
		deadline := time.Now().Add(hangGuard())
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
	before := workCounters(d.query("counters"))
	time.Sleep(300 * time.Millisecond)
	if after := workCounters(d.query("counters")); before != after {
		t.Fatalf("closed server widget did work:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	t.Logf("closed popover counters unchanged:\n%s", before)
	d.do("open-popover")
	t.Log(waitDrawn(t, d, `"answer=hello from server to popover #3"`))
}

// workCounters is the counters reply without either process's kernel accounting. A counters query wakes the shell
// before it samples wakeups, and reading the core's snapshot wakes the core, so wakeups and the resident size move
// when the widget did nothing.
func workCounters(lines []string) string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		name, _, _ := strings.Cut(line, " ")
		switch name {
		case "wakeups", "rss_bytes", "core_wakeups", "core_rss_bytes":
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
