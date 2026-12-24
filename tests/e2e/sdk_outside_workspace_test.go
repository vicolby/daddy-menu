package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk"
)

// The SDK lives in the state directory beside the workspace, so the workspace holds only what a person or the agent made.
// Every folder in it, whatever it is called, is recorded by a change session, shown in the bar, and kept or undone.
func TestEveryWorkspaceFolderIsKeptOrUndoneWhateverItIsCalled(t *testing.T) {
	t.Parallel()
	for _, decision := range []string{"keep", "undo"} {
		t.Run(decision, func(t *testing.T) {
			home := shortTemp(t)
			ws := workspaceOf(home)
			names := []string{"layout", "sdk", "starter", ".settings"}
			for _, name := range names {
				writeSource(t, filepath.Join(ws, name, "notes.txt"), "before")
			}
			d := startComposerIn(t, home)
			script := []string{}
			for _, name := range names {
				script = append(script, "write "+name+"/notes.txt after")
			}
			ready := filepath.Join(shortTemp(t), "ready")
			script = append(script, "signal "+ready)
			ask(t, d, strings.Join(script, " ; "))
			waitFile(t, ready)
			waitBar(t, d, "phase=pending", "layout", "Updated sdk", "Updated starter", ".settings")
			recordChangeSession(t, d, "folders-"+decision+"-pending")
			if reply := d.do("press " + decision); reply != "ok sent" {
				t.Fatal(reply)
			}
			waitBar(t, d, "phase=closed")
			expected := "after"
			if decision == "undo" {
				expected = "before"
			}
			for _, name := range names {
				got, err := os.ReadFile(filepath.Join(ws, name, "notes.txt"))
				if err != nil || string(got) != expected {
					t.Fatalf("%s after %s: %q, %v", name, decision, got, err)
				}
				if committed := repoGit(t, home, name, "show", "HEAD:notes.txt"); committed != expected {
					t.Fatalf("%s committed %q, want %q", name, committed, expected)
				}
			}
			recordChangeSession(t, d, "folders-"+decision+"-decided")
			if reply := d.do("quit"); reply != "ok" {
				t.Fatal(reply)
			}
		})
	}
}

// legacyGoMod is the go.mod an earlier build gave each extension: the SDK was the sdk folder beside it.
func legacyGoMod(id string) string { return goModFor(id, "../sdk") }

// gitInit puts a committed repository in dir, as an earlier build's change sessions did in every folder.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "legacy history"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// A device that ran an earlier build has the SDK and the starter in its workspace, repositories in them, and extensions
// whose go.mod points at ../sdk. Launching the new core must retire the two folders, repoint those go.mod files at the
// SDK's new place, and still build and draw the extensions: a real TinyGo build, from a cold module cache.
func TestLaunchMigratesAWorkspaceAnEarlierBuildSeeded(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	coldModuleCache(home)
	ws := workspaceOf(home)
	sdkSet, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(filepath.Join(ws, "sdk"), sdkSet); err != nil {
		t.Fatal(err)
	}
	writeSource(t, filepath.Join(ws, "starter", "go.mod"), legacyGoMod("starter"))
	writeSource(t, filepath.Join(ws, "starter", "view", "main.go"), helloSource)
	for _, id := range []string{"legacyusage", "otherusage"} {
		writeSource(t, filepath.Join(ws, id, "go.mod"), legacyGoMod(id))
		writeSource(t, filepath.Join(ws, id, "view", "main.go"), strings.ReplaceAll(helloSource, "Hello", "Usage of "+id))
	}
	writeSource(t, filepath.Join(ws, "user-notes", "legacy.txt"), "legacy")
	for _, name := range []string{"sdk", "starter", "user-notes"} {
		gitInit(t, filepath.Join(ws, name))
	}
	before := repoGit(t, home, "user-notes", "rev-parse", "HEAD")

	d := startComposerIn(t, home)
	for _, id := range []string{"legacyusage", "otherusage"} {
		waitWidget(t, d, id, "Usage of", "Usage of "+id)
		got, err := os.ReadFile(filepath.Join(ws, id, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if want := goModFor(id, sdkOf(home)); string(got) != want {
			t.Errorf("%s/go.mod after launch:\n%s\nwant:\n%s", id, got, want)
		}
	}
	for _, name := range []string{"sdk", "starter"} {
		requireExists(t, filepath.Join(ws, name), false)
	}
	requireExists(t, filepath.Join(sdkOf(home), "go.mod"), true)
	if got := repoGit(t, home, "user-notes", "rev-parse", "HEAD"); got != before {
		t.Fatalf("launch changed a user repository: %s -> %s", before, got)
	}
	if hasWidget(d, "starter") {
		t.Fatal("the retired starter still has a widget")
	}
	if reply := d.do("quit"); reply != "ok" {
		t.Fatal(reply)
	}
	t.Logf("legacy workspace migrated; the %s module is now in %s", sdk.Module, sdkOf(home))
}
