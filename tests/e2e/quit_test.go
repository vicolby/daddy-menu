package e2e_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuitPreservesRunningAndPendingChangesUntilResolved(t *testing.T) {
	for _, action := range []string{"keep", "undo"} {
		t.Run(action, func(t *testing.T) {
			home := shortTemp(t)
			cmd, l, d := startDriverIn(t, home, fakeAgentEnv+"="+fakeAgent(t))
			pid := corePID(t, l)
			d.do("open-popover")
			scratch := shortTemp(t)
			started, release := filepath.Join(scratch, "started"), filepath.Join(scratch, "release")
			ask(t, d, "write NOTES.md hello ; signal "+started+" ; wait "+release)
			waitFile(t, started)
			waitComposer(t, d, "state=running")
			d.do("close-popover")
			if reply := d.do("quit"); reply != "ok refused" {
				t.Fatalf("Quit during a running change: %q", reply)
			}
			requireDrawn(t, d, "Wait for the turn to finish before quitting")
			if err := os.WriteFile(release, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			waitBar(t, d, "phase=pending")
			d.do("close-popover")
			if reply := d.do("quit"); reply != "ok refused" {
				t.Fatalf("Quit with unresolved changes: %q", reply)
			}
			requireDrawn(t, d, "Keep or Undo the changes before quitting")
			if reply := d.do("press " + action); reply != "ok sent" {
				t.Fatalf("%s after refused Quit: %q", action, reply)
			}
			waitBar(t, d, "phase=closed")
			path := filepath.Join(workspaceOf(home), "NOTES.md")
			data, err := os.ReadFile(path)
			if action == "keep" && (err != nil || string(data) != "hello") {
				t.Fatalf("Keep did not retain the change: %q, %v", data, err)
			}
			if action == "undo" && !os.IsNotExist(err) {
				t.Fatalf("Undo did not remove the change: %v", err)
			}
			if frame := fullFrame(t, d); strings.Contains(frame, "before quitting") {
				t.Fatalf("resolved change still shows Quit refusal: %s", frame)
			}
			if reply := d.do("quit"); reply != "ok" {
				t.Fatalf("Quit after %s: %q", action, reply)
			}
			l.waitEnd(hangGuard)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("shell exit: %v", err)
			}
			if !processGone(pid) {
				t.Fatalf("core %d outlived the shell", pid)
			}
		})
	}
}
