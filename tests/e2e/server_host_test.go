package e2e_test

import (
	"testing"
	"time"
)

// This test drives the real shell, the real core, a Wasm view module and its Wasm server module: the server action
// starts real processes and reads and writes a real file, and the limits answer as typed errors.
func TestAServerActionRunsProcessesAndTouchesFiles(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installFixture(t, home, "serverhost")
	_, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)

	const want = "answer=exec=hi/0/<nil> file=round/<nil>/<nil> missing=true output=true fifth=true"
	deadline := time.Now().Add(hangGuard())
	got := ""
	for time.Now().Before(deadline) {
		if got = textWithPrefix(t, d, "serverhost", "answer="); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the widget shows %q, want %q", got, want)
}
