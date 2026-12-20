package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Issue 75 requires the rendered display title in pending and decided rows.
// Delay the first real build past the former title lookup deadline: a slug-only
// result must not become permanent when the titled widget eventually appears.
func TestColdFirstWidgetUsesItsDisplayTitleInPendingAndKeptRows(t *testing.T) {
	t.Parallel()
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	shim := shortTemp(t)
	script := `#!/bin/sh
if [ "$1" = build ]; then
	case "$PWD" in */starter/view) sleep 31 ;; esac
fi
exec "$DM_REAL_TINYGO" "$@"
`
	if err := os.WriteFile(filepath.Join(shim, "tinygo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	home := shortTemp(t)
	coldModuleCache(home)
	cmd, l, d := startDriverIn(t, home,
		fakeAgentEnv+"="+fakeAgent(t),
		"PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DM_REAL_TINYGO="+tinygo)
	t.Cleanup(func() {
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
	})
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	staged := stageExtension(t, "clock", clockView)
	ask(t, d, "copy "+staged+" clock")
	waitWidget(t, d, "clock", "clock ", clockText)
	line := waitBar(t, d, "phase=pending")
	if !strings.Contains(line, "Created Clock (clock)") {
		t.Fatalf("the widget rendered Clock but its pending row says %q", line)
	}
	requireDrawn(t, d, "Created Clock", "clock", clockText, notKeptNew)
	recordChangeSession(t, d, "cold-created-pending")
	if reply := d.do("press keep"); reply != "ok sent" {
		t.Fatal(reply)
	}
	waitBar(t, d, "phase=closed", "Kept new Clock (clock)")
	requireDrawn(t, d, "Kept new Clock", "clock", clockText)
	requireNotDrawn(t, d, notKeptNew)
	recordChangeSession(t, d, "cold-created-kept")
}
