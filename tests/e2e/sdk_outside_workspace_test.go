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

// The upgrade must preserve a valid vendored build after retiring ../sdk. Both the view and server must still run,
// and a subsequent server edit must rebuild without inconsistent vendoring errors.
func TestLaunchMigratesAVendoredWidgetAndItsServerStillRebuilds(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	coldModuleCache(home)
	dir := installServerProbe(t, home, "probe", probeView(`ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("echo", []byte("press"))`, "", ""), serverProbeServer)
	set, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(filepath.Join(workspaceOf(home), "sdk"), set); err != nil {
		t.Fatal(err)
	}
	writeSource(t, filepath.Join(dir, "go.mod"), legacyGoMod("probe"))
	vendor := exec.Command("go", "mod", "vendor")
	vendor.Dir = dir
	vendor.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOPROXY=off", "GOFLAGS=")
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("vendor legacy widget: %v\n%s", err, out)
	}
	_, d := startProbe(t, home)
	waitProbe(t, d, ":ok:echo:shown")
	requireExists(t, filepath.Join(workspaceOf(home), "sdk"), false)
	requireExists(t, filepath.Join(sdkOf(home), "go.mod"), true)
	pressProbe(t, d, "Run")
	waitProbe(t, d, ":ok:echo:press")
	writeSource(t, filepath.Join(dir, "server", "main.go"), strings.Replace(serverProbeServer, `[]byte("echo:")`, `[]byte("upgraded:")`, 1))
	waitProbe(t, d, ":ok:upgraded:shown")
	probeDrawing(t, d, ":ok:upgraded:shown")
}

// Version-qualified SDK replacements were valid in the old workspace. An upgrade must keep both Wasm modules
// working with the relocated SDK, including when the manifest also has a wildcard replacement.
func TestLaunchMigratesVersionQualifiedSDKAndBothModulesStillRebuild(t *testing.T) {
	t.Parallel()
	for _, wildcard := range []bool{false, true} {
		name := "versioned"
		if wildcard {
			name = "versioned-and-wildcard"
		}
		t.Run(name, func(t *testing.T) {
			home := shortTemp(t)
			coldModuleCache(home)
			dir := installServerProbe(t, home, "probe", probeView(`ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("echo", []byte("press"))`, "", ""), serverProbeServer)
			manifest := strings.Replace(legacyGoMod("probe"), sdk.Module+" =>", sdk.Module+" v0.0.0 =>", 1)
			if wildcard {
				manifest += "replace " + sdk.Module + " => ../sdk\n"
			}
			writeSource(t, filepath.Join(dir, "go.mod"), manifest)
			_, d := startProbe(t, home)
			waitProbe(t, d, ":ok:echo:shown")
			pressProbe(t, d, "Run")
			waitProbe(t, d, ":ok:echo:press")
			writeSource(t, filepath.Join(dir, "server", "main.go"), strings.Replace(serverProbeServer, `[]byte("echo:")`, `[]byte("migrated:")`, 1))
			waitProbe(t, d, ":ok:migrated:shown")
			probeDrawing(t, d, ":ok:migrated:shown")
			requireExists(t, filepath.Join(workspaceOf(home), "sdk"), false)
		})
	}
}

// The host's SDK is authoritative even when a widget's manifest names a stale or unusable copy. The public oracle is
// a working view/server round trip; compiling the named broken SDK would instead fail before any response appeared.
func TestTheCoreBuildsViewAndServerWithItsSDKDespiteAStaleReplacement(t *testing.T) {
	t.Parallel()
	for _, replacement := range []string{"../missing-sdk", "../broken-sdk"} {
		t.Run(replacement, func(t *testing.T) {
			home := shortTemp(t)
			coldModuleCache(home)
			dir := installServerProbe(t, home, "probe", probeView(`ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("echo", []byte("press"))`, "", ""), serverProbeServer)
			manifest := goModFor("probe", replacement)
			writeSource(t, filepath.Join(dir, "go.mod"), manifest)
			writeSource(t, filepath.Join(workspaceOf(home), "broken-sdk", "go.mod"), "module "+sdk.Module+"\n\ngo 1.26\n")
			writeSource(t, filepath.Join(workspaceOf(home), "broken-sdk", "view", "view.go"), "this cannot compile")
			_, d := startProbe(t, home)
			waitProbe(t, d, ":ok:echo:shown")
			pressProbe(t, d, "Run")
			waitProbe(t, d, ":ok:echo:press")
			got, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil || string(got) != manifest {
				t.Fatalf("building changed the author's manifest: %q, %v", got, err)
			}
			requireExists(t, filepath.Join(workspaceOf(home), "sdk"), false)
		})
	}
}

// These names now belong to users. Launch must retain both widgets and the watcher must rebuild either one on edit.
func TestUserWidgetsNamedSDKAndStarterSurviveLaunchAndRebuild(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	coldModuleCache(home)
	for _, id := range []string{"sdk", "starter"} {
		writeExtension(t, home, id, map[string]string{"view/main.go": strings.ReplaceAll(helloSource, "Hello", "User "+id)})
	}
	d := startComposerIn(t, home)
	for _, id := range []string{"sdk", "starter"} {
		waitWidget(t, d, id, "User ", "User "+id)
		writeSource(t, filepath.Join(workspaceOf(home), id, "view", "main.go"), strings.ReplaceAll(helloSource, "Hello", "Edited "+id))
		waitWidget(t, d, id, "Edited ", "Edited "+id)
	}
	if got := d.query("tree-summary"); len(got) != 2 {
		t.Fatalf("user widgets were removed or hidden: %q", got)
	}
	requireDrawn(t, d, "Edited sdk", "Edited starter")
}
