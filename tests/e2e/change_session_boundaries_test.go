package e2e_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordChangeSession retains observable product state, rather than agent claims.
func recordChangeSession(t *testing.T, d *driver, name string) {
	t.Helper()
	if dir := os.Getenv("DM_CHANGE_EVIDENCE"); dir != "" {
		text := composerLine(d) + "\n" + barLine(d) + "\n" + fullFrame(t, d)
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Let the watcher build before ending the turn, so cold toolchain startup does
// not consume the title lookup's deadline in tests of subsequent decisions.
func askForBuiltClock(t *testing.T, d *driver) {
	t.Helper()
	staged := stageExtension(t, "clock", clockView)
	release := filepath.Join(shortTemp(t), "release")
	ask(t, d, "copy "+staged+" clock ; text Writing files ; wait "+release)
	waitWidget(t, d, "clock", "clock ", clockText)
	waitDrawn(t, d, notKeptNew)
	recordChangeSession(t, d, "created-writing")
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitBar(t, d, "phase=pending", "Created Clock (clock)")
}

// Issues 73-75 require current display titles, meaningful decided verbs, and a
// slug fallback. A renamed or recreated widget must not retain an older title.
func TestChangeSessionRenamedRemovedAndRecreatedWidgetTitles(t *testing.T) {
	t.Parallel()
	d := startComposer(t)
	askForBuiltClock(t, d)
	recordChangeSession(t, d, "created-pending")
	d.do("press keep")
	waitBar(t, d, "phase=closed", "Kept new Clock (clock)")
	recordChangeSession(t, d, "created-kept")

	renamed := stageExtension(t, "clock", strings.Replace(clockView, `view.Card("Clock",`, `view.Card("Desk time",`, 1))
	ask(t, d, "copy "+renamed+" clock")
	waitBar(t, d, "phase=pending", "Updated Desk time (clock)")
	requireDrawn(t, d, "Updated Desk time", "clock", "Edited - not kept yet")
	recordChangeSession(t, d, "renamed-pending")
	d.do("press keep")
	waitBar(t, d, "phase=closed", "Kept changes to Desk time (clock)")
	requireNotDrawn(t, d, "Edited - not kept yet")

	// Undo brings back the widget as it was, so the row names it by the title it shows again, not the one undone.
	retitled := stageExtension(t, "clock", strings.Replace(clockView, `view.Card("Clock",`, `view.Card("Wall time",`, 1))
	ask(t, d, "copy "+retitled+" clock")
	waitBar(t, d, "phase=pending", "Updated Wall time (clock)")
	d.do("press undo")
	waitBar(t, d, "phase=closed", `rows="Reverted Desk time (clock)"`)
	waitDrawn(t, d, `Title ellipsis=false "Desk time"`)
	requireDrawn(t, d, "Reverted Desk time")
	requireNotDrawn(t, d, "Wall time", "Edited - not kept yet")
	recordChangeSession(t, d, "retitled-undone")

	ask(t, d, "remove clock")
	waitBar(t, d, "phase=pending", "Removed Desk time (clock)")
	waitNoWidget(t, d, "clock")
	recordChangeSession(t, d, "removed-pending")
	d.do("press undo")
	waitBar(t, d, "phase=closed", "Restored Desk time (clock)")
	waitWidget(t, d, "clock", "clock ", clockText)
	requireNotDrawn(t, d, notKeptNew, "Edited - not kept yet")
	recordChangeSession(t, d, "removed-undone")

	ask(t, d, "remove clock")
	waitBar(t, d, "phase=pending", "Removed Desk time (clock)")
	d.do("press keep")
	waitBar(t, d, "phase=closed")
	plain := stageExtension(t, "clock", strings.Replace(clockView, `view.Card("Clock", view.Text("clock says hello"))`, `view.Text("clock says hello")`, 1))
	ask(t, d, "copy "+plain+" clock")
	waitBar(t, d, "phase=pending", "Created clock")
	requireDrawn(t, d, "Created clock", clockText, notKeptNew)
	requireNotDrawn(t, d, "Created Desk time", "Created Clock")
	recordChangeSession(t, d, "recreated-leaf-pending")
	d.do("press undo")
	waitBar(t, d, "phase=closed", "Removed clock")
	waitNoWidget(t, d, "clock")
	waitComposer(t, d, `tone=none status=""`)
	recordChangeSession(t, d, "recreated-leaf-undone")
}

// Issue 73 clears unsuccessful-turn status after either successful decision.
func TestChangeSessionKeepClearsFailedAndStoppedStatus(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"failed", "stopped"} {
		t.Run(outcome, func(t *testing.T) {
			d := startComposer(t)
			staged := stageExtension(t, "clock", clockView)
			if outcome == "failed" {
				ask(t, d, "copy "+staged+" clock ; fail service unavailable")
			} else {
				scratch := shortTemp(t)
				ready := filepath.Join(scratch, "ready")
				ask(t, d, "copy "+staged+" clock ; text Writing files ; signal "+ready+" ; wait "+filepath.Join(scratch, "release"))
				waitFile(t, ready)
				waitWidget(t, d, "clock", "clock ", clockText)
				waitDrawn(t, d, notKeptNew)
				if reply := d.do("press stop"); reply != "ok sent" {
					t.Fatal(reply)
				}
			}
			waitComposer(t, d, "tone="+outcome)
			waitBar(t, d, "phase=pending", "Created Clock (clock)")
			recordChangeSession(t, d, outcome+"-pending")
			if reply := d.do("press keep"); reply != "ok sent" {
				t.Fatal(reply)
			}
			waitBar(t, d, "phase=closed", "Kept new Clock (clock)")
			waitComposer(t, d, `tone=none status=""`)
			requireDrawn(t, d, clockText, "Kept new Clock")
			requireNotDrawn(t, d, notKeptNew, "Stopped", "Partial changes on disk")
			recordChangeSession(t, d, outcome+"-kept")
		})
	}
}

// Issue 74 marks source edits even when their rendered tree is identical, and
// keeps known membership when a moved HEAD makes the final diff unavailable.
func TestChangeSessionMarksUnchangedTreeAndRetainsMarksWhenHeadMoves(t *testing.T) {
	t.Parallel()
	d, workspace, _ := trackedWorkspace(t)
	askForBuiltClock(t, d)
	d.do("press keep")
	waitBar(t, d, "phase=closed")
	base := strings.TrimSpace(git(t, workspace, "rev-parse", "HEAD"))
	staged := stageExtension(t, "clock", clockView+"\n// Source changed, display unchanged.\n")
	release := filepath.Join(shortTemp(t), "release")
	ask(t, d, "copy "+staged+" clock ; text Writing files ; wait "+release)
	waitComposer(t, d, `status="Writing files"`)
	waitDrawn(t, d, "Edited - not kept yet")
	recordChangeSession(t, d, "unchanged-tree-writing")
	git(t, workspace, "commit", "-q", "--allow-empty", "-m", "move head during turn")
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitComposer(t, d, "tone=failed")
	waitBar(t, d, "phase=pending", "The changes could not be read")
	requireDrawn(t, d, "Edited - not kept yet")
	recordChangeSession(t, d, "unavailable-diff-marked")
	d.do("press undo")
	waitBar(t, d, "phase=pending", "Undo failed:")
	requireDrawn(t, d, "Edited - not kept yet")
	git(t, workspace, "reset", "--soft", base)
	d.do("press undo")
	waitBar(t, d, "phase=closed")
	waitComposer(t, d, `tone=none status=""`)
	requireNotDrawn(t, d, "Edited - not kept yet")
	recordChangeSession(t, d, "unavailable-diff-undone")
}
