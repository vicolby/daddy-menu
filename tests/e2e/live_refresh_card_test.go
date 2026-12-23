package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Captures the real native popover for a card with a refresh icon button.
// This uses only a disposable HOME and never changes the desktop appearance.
func TestLiveRefreshCardAppearance(t *testing.T) {
	t.Parallel()
	requireLiveDesktop(t)
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		t.Fatal("DM_LIVE_EVIDENCE must name an evidence directory")
	}
	home := shortTemp(t)
	installFixture(t, home, "refreshcard")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`^core: popover visible=false$`)
	popover := func(args ...string) {
		t.Helper()
		out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("native popover %v: %v\n%s", args, err, out)
		}
	}
	popover("open")
	l.waitFor(`^core: popover visible=true$`)
	popover("capture", filepath.Join(evidence, "refresh-icon.png"))
	if os.Getenv("DM_REFRESH_CLICK_X") != "" {
		popover("click", os.Getenv("DM_REFRESH_CLICK_X"), os.Getenv("DM_REFRESH_CLICK_Y"))
		l.waitFor(`^core: input refreshcard handler=1`)
		popover("capture", filepath.Join(evidence, "refresh-icon-after-click.png"))
	}
	popover("close")
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if err := os.WriteFile(filepath.Join(evidence, "refresh-icon-native-log.txt"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
