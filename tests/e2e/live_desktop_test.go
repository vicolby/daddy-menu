package e2e_test

import (
	"os"
	"sync"
	"testing"
)

// liveDesktop is held by each native UI test for its whole run. They share one menu bar, one mouse and one active
// popover, so two at once open, close and click each other's windows.
var liveDesktop sync.Mutex

// requireLiveDesktop skips t unless DM_NATIVE_UI_TEST=1 is set, and otherwise holds the live desktop until t ends.
// Headless tests keep running in parallel with it.
func requireLiveDesktop(t *testing.T) {
	t.Helper()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 to drive the real menu bar and display")
	}
	lockLiveDesktop(t)
}

func lockLiveDesktop(t *testing.T) {
	t.Helper()
	liveDesktop.Lock()
	t.Cleanup(liveDesktop.Unlock)
}
