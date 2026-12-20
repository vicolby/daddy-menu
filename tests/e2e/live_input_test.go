package e2e_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// addButton is the center of the counter fixture's Add button, in points from the popover's top-left corner.
const addButtonX, addButtonY = 180.0, 70.0

// This test opens the real popover on the real display and presses the counter fixture's Add button with a real mouse
// click, which reaches the platform's mouseDown, the shell's hit test, the wire, the core and the Wasm view. It requires
// an unlocked desktop and Accessibility and event-posting access. Run with DM_NATIVE_UI_TEST=1. DM_LIVE_EVIDENCE names
// the directory that keeps the screenshots and the log; it defaults to a temporary one that is removed.
func TestLiveClickPressesAKitButton(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 to drive the real menu bar and display")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	home := shortTemp(t)
	installFixture(t, home, "counter")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`^core: listening pid=(\d+)$`)
	l.waitFor(`^core: popover visible=false$`)
	popover := func(args ...string) {
		t.Helper()
		out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("live-popover %v: %v\n%s", args, err, out)
		}
	}
	shot := func(name string) {
		t.Helper()
		popover("capture", filepath.Join(evidence, name+".png"))
	}

	popover("open")
	l.waitFor(`^core: popover visible=true$`)
	// The counter's first tree can arrive after the popover opens. A click that lands before it hits nothing, so
	// the click repeats until the core reports the press.
	clickCtx, stopClicking := context.WithCancel(context.Background())
	clicked := make(chan struct{})
	t.Cleanup(func() {
		stopClicking()
		<-clicked
	})
	go func() {
		defer close(clicked)
		for {
			select {
			case <-clickCtx.Done():
				return
			case <-time.After(time.Second):
				exec.CommandContext(clickCtx, "swift", "./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid), "click", fmt.Sprint(addButtonX), fmt.Sprint(addButtonY)).Run()
			}
		}
	}()
	l.waitFor(`^core: input counter handler=1`)
	stopClicking()
	<-clicked
	shot("pressed")

	popover("close")
	l.waitFor(`^core: popover visible=false$`)
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if err := os.WriteFile(filepath.Join(evidence, "log.txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
