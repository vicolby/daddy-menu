package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/seed"
)

// Issue 148: the bar and its decisions operate on user folders and layout,
// while sdk and starter remain host-owned. The oracle is the requested disk
// state, not the scripted agent's completion message.
func TestHostOwnedEditsStayOutsideKeepAndUndo(t *testing.T) {
	t.Parallel()
	for _, decision := range []string{"keep", "undo"} {
		t.Run(decision, func(t *testing.T) {
			home := shortTemp(t)
			ws := workspaceOf(home)
			for _, name := range []string{"layout", "sdk-copy", ".settings"} {
				writeSource(t, filepath.Join(ws, name, "notes.txt"), "before")
			}
			d := startComposerIn(t, home)
			for _, name := range []string{"sdk", "starter"} {
				writeSource(t, filepath.Join(ws, name, "remove-me.txt"), "before")
			}
			staged := shortTemp(t)
			want := map[string]string{}
			script := []string{}
			for _, rel := range []string{"sdk/sdk.go", "starter/view/main.go"} {
				original, err := os.ReadFile(filepath.Join(ws, rel))
				if err != nil {
					t.Fatal(err)
				}
				want[rel] = string(original) + "\n// host-owned turn edit\n"
				from := filepath.Join(staged, filepath.Base(rel))
				writeSource(t, from, want[rel])
				script = append(script, "copy "+from+" "+rel)
			}
			for _, name := range []string{"sdk", "starter"} {
				rel := name + "/added.txt"
				want[rel] = "host-owned addition"
				script = append(script, "write "+rel+" "+want[rel], "remove "+name+"/remove-me.txt")
			}
			for _, name := range []string{"layout", "sdk-copy", ".settings"} {
				script = append(script, "write "+name+"/notes.txt after")
			}
			ready := filepath.Join(staged, "ready")
			script = append(script, "signal "+ready)
			ask(t, d, strings.Join(script, " ; "))
			waitFile(t, ready)
			for _, name := range []string{"sdk", "starter"} {
				requireExists(t, filepath.Join(ws, name, ".git"), false)
			}
			line := waitBar(t, d, "phase=pending", "layout", "sdk-copy", ".settings")
			if strings.Contains(line, "starter") || strings.Contains(line, "SDK") || strings.Contains(line, "sdk/") {
				t.Fatalf("host-owned edits leaked into the bar: %s", line)
			}
			recordChangeSession(t, d, "host-owned-"+decision+"-pending")
			if reply := d.do("press " + decision); reply != "ok sent" {
				t.Fatal(reply)
			}
			waitBar(t, d, "phase=closed")
			state := []string{barLine(d)}
			for rel, expected := range want {
				got, err := os.ReadFile(filepath.Join(ws, rel))
				if err != nil || string(got) != expected {
					t.Fatalf("%s after %s: %q, %v", rel, decision, got, err)
				}
				state = append(state, fmt.Sprintf("%s: turn edit preserved (%d bytes)", rel, len(got)))
			}
			for _, name := range []string{"sdk", "starter"} {
				requireExists(t, filepath.Join(ws, name, ".git"), false)
				requireExists(t, filepath.Join(ws, name, "remove-me.txt"), false)
				state = append(state, name+": .git absent; turn deletion preserved")
			}
			for _, name := range []string{"layout", "sdk-copy", ".settings"} {
				expected := "after"
				if decision == "undo" {
					expected = "before"
				}
				got, err := os.ReadFile(filepath.Join(ws, name, "notes.txt"))
				if err != nil || string(got) != expected {
					t.Fatalf("%s after %s: %q, %v", name, decision, got, err)
				}
				if committed := repoGit(t, home, name, "show", "HEAD:notes.txt"); committed != expected {
					t.Fatalf("%s committed %q, want %q", name, committed, expected)
				}
				state = append(state, name+": disk and HEAD notes.txt="+expected)
			}
			recordChangeSession(t, d, "host-owned-"+decision+"-decided")
			recordHostOwnedState(t, "host-owned-"+decision+"-disk", state)
			if reply := d.do("quit"); reply != "ok" {
				t.Fatal(reply)
			}
		})
	}
}

// A real launch must migrate repositories left by PR 147, including their
// object stores, without deleting a user's ordinary-folder repository.
func TestLaunchPrunesLegacyHostOwnedRepositories(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	ws := workspaceOf(home)
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sdk", "starter", "user-notes"} {
		dir := filepath.Join(ws, name)
		writeSource(t, filepath.Join(dir, "legacy.txt"), "legacy")
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "legacy history"}} {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("legacy git %v: %v\n%s", args, err, out)
			}
		}
	}
	before := repoGit(t, home, "user-notes", "rev-parse", "HEAD")
	d := startComposerIn(t, home)
	for _, name := range []string{"sdk", "starter"} {
		requireExists(t, filepath.Join(ws, name, ".git"), false)
		requireExists(t, filepath.Join(ws, name, "legacy.txt"), false)
	}
	if got := repoGit(t, home, "user-notes", "rev-parse", "HEAD"); got != before {
		t.Fatalf("launch changed user history: %s -> %s", before, got)
	}
	// Host-only work must report no changes and finish without a decision bar.
	ask(t, d, "write sdk/host-only.txt sdk ; write starter/host-only.txt starter")
	waitComposer(t, d, `tone=nothing status="Changed nothing"`)
	line := barLine(d)
	if !strings.Contains(line, `phase=none tone=none keep=hidden undo=hidden height=0 rows=""`) {
		t.Fatalf("host-only turn reported changes: %s", line)
	}
	recordChangeSession(t, d, "legacy-host-only-complete")
	for _, name := range []string{"sdk", "starter"} {
		requireExists(t, filepath.Join(ws, name, ".git"), false)
		requireExists(t, filepath.Join(ws, name, "host-only.txt"), true)
	}
	recordHostOwnedState(t, "legacy-repositories", []string{
		"launch: sdk/.git and starter/.git removed, including committed objects",
		"launch: user-notes HEAD preserved: " + before,
		"host-only turn: " + line,
		"host-only turn completed: sdk/.git and starter/.git still absent; host-only files preserved",
	})
	if reply := d.do("quit"); reply != "ok" {
		t.Fatal(reply)
	}
}

func recordHostOwnedState(t *testing.T, name string, state []string) {
	t.Helper()
	text := strings.Join(state, "\n") + "\n"
	t.Log(text)
	if dir := os.Getenv("DM_CHANGE_EVIDENCE"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
