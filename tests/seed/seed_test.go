package seed_test

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// sdkDir is where the tests place the SDK, outside any workspace.
func sdkDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "sdk")
}

// defaults is the managed side of a workspace whose SDK is at dir.
func defaults(t *testing.T, dir string) seed.Set {
	t.Helper()
	set, err := seed.Defaults(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// sdkSet is the managed side of the SDK directory.
func sdkSet(t *testing.T) seed.Set {
	t.Helper()
	set, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// assertSeeded fails unless every managed file in dir holds exactly the set's bytes.
func assertSeeded(t *testing.T, dir string, set seed.Set) {
	t.Helper()
	for path, want := range set.Files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from the managed copy", path)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree records every entry under dir with its kind, content or link target, and modification time.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		desc := info.Mode().String() + " " + info.ModTime().Format(time.RFC3339Nano)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			desc += " -> " + target
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			desc += " " + string(data)
		}
		entries[rel] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestWorkspaceDefaultsAreTheAgentInstructionsAndNoExtension(t *testing.T) {
	dir := sdkDir(t)
	set := defaults(t, dir)
	if got := slices.Sorted(maps.Keys(set.Files)); !reflect.DeepEqual(got, []string{"AGENTS.md"}) {
		t.Fatalf("workspace defaults %v, want only AGENTS.md", got)
	}
	if len(set.Owned) != 0 {
		t.Fatalf("the workspace owns directories %v, want none", set.Owned)
	}
	text := string(set.Files["AGENTS.md"])
	if !strings.Contains(text, dir) {
		t.Fatalf("the instructions do not name the SDK directory %s", dir)
	}
	if strings.Contains(text, "{{") {
		t.Fatalf("the instructions leave a placeholder unfilled:\n%s", text)
	}
	if strings.Contains(strings.ToLower(text), "starter") {
		t.Fatal("the instructions still send the agent to a starter")
	}
}

// The go.mod the instructions show must be one the SDK accepts: its go directive is the SDK's own.
func TestInstructionsShowTheSDKsGoDirective(t *testing.T) {
	goMod, err := fs.ReadFile(sdk.Source, "go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var goLine string
	for _, line := range strings.Split(string(goMod), "\n") {
		if strings.HasPrefix(line, "go ") {
			goLine = line
		}
	}
	text := string(defaults(t, sdkDir(t)).Files["AGENTS.md"])
	if goLine == "" || !strings.Contains(text, "\n"+goLine+"\n") {
		t.Fatalf("the instructions' go.mod lacks the SDK's %q", goLine)
	}
}

func TestInstructionsQuoteAnSDKDirectoryThatNeedsIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Jo Smith", "sdk")
	text := string(defaults(t, dir).Files["AGENTS.md"])
	if want := "replace " + sdk.Module + " => " + `"` + dir + `"`; !strings.Contains(text, want) {
		t.Fatalf("the go.mod example does not quote the path:\n%s", text)
	}
}

func TestSDKSetIsTheCoreSDKOwnedWhole(t *testing.T) {
	set := sdkSet(t)
	if !reflect.DeepEqual(set.Owned, []string{"."}) {
		t.Fatalf("owned %v, want the whole directory", set.Owned)
	}
	for _, path := range []string{"go.mod", "sdk.go", "abi/view_tree.go", "view/view.go"} {
		if _, ok := set.Files[path]; !ok {
			t.Fatalf("the SDK set lacks %s", path)
		}
	}
	repoSDK := filepath.Join("..", "..", "sdk")
	shipped := map[string]bool{}
	err := filepath.WalkDir(repoSDK, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(repoSDK, path)
		key := filepath.ToSlash(rel)
		shipped[key] = true
		want, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(set.Files[key], want) {
			t.Errorf("%s is not the core's copy", key)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path := range set.Files {
		if !shipped[path] {
			t.Errorf("%s is not in the core's SDK", path)
		}
	}
}

func TestSeedFillsAFreshSDKDirectory(t *testing.T) {
	set := sdkSet(t)
	dir := filepath.Join(t.TempDir(), "state", "sdk")
	report, err := seed.Seed(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, dir, set)
	if want := slices.Sorted(maps.Keys(set.Files)); !reflect.DeepEqual(report.Written, want) {
		t.Fatalf("written %v, want %v", report.Written, want)
	}
	if len(report.Removed) != 0 {
		t.Fatalf("removed %v", report.Removed)
	}
}

func TestSeedFillsAFreshWorkspace(t *testing.T) {
	set := defaults(t, sdkDir(t))
	ws := filepath.Join(t.TempDir(), "extensions")
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	if want := []string{"AGENTS.md"}; !reflect.DeepEqual(report.Written, want) {
		t.Fatalf("written %v, want %v", report.Written, want)
	}
	if len(report.Removed) != 0 {
		t.Fatalf("removed %v", report.Removed)
	}
}

func TestSeedWritesNothingWhenTheDirectoryIsCurrent(t *testing.T) {
	for name, set := range map[string]seed.Set{"sdk": sdkSet(t), "workspace": defaults(t, sdkDir(t))} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := seed.Seed(dir, set); err != nil {
				t.Fatal(err)
			}
			before := tree(t, dir)
			report, err := seed.Seed(dir, set)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Written)+len(report.Removed) != 0 {
				t.Fatalf("report %+v", report)
			}
			if after := tree(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatal("a current directory was rewritten")
			}
		})
	}
}

func TestSeedRestoresModifiedAndDeletedSDKFiles(t *testing.T) {
	set := sdkSet(t)
	dir := t.TempDir()
	if _, err := seed.Seed(dir, set); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "abi", "view_tree.go"), "package abi\n")
	if err := os.RemoveAll(filepath.Join(dir, "view")); err != nil {
		t.Fatal(err)
	}
	report, err := seed.Seed(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, dir, set)
	for _, path := range []string{"abi/view_tree.go", "view/view.go"} {
		if !slices.Contains(report.Written, path) {
			t.Fatalf("written %v lacks %s", report.Written, path)
		}
	}
	if slices.Contains(report.Written, "go.mod") {
		t.Fatalf("an intact file was rewritten: %v", report.Written)
	}
}

func TestSeedRestoresDeletedInstructions(t *testing.T) {
	set := defaults(t, sdkDir(t))
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "AGENTS.md"), "edited\n")
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	if !slices.Contains(report.Written, "AGENTS.md") {
		t.Fatalf("written %v lacks AGENTS.md", report.Written)
	}
}

func TestSeedRemovesStrayFilesFromTheSDKDirectory(t *testing.T) {
	set := sdkSet(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "view", "stale.go"), "package view\n")
	writeFile(t, filepath.Join(dir, "gone", "gone.go"), "package gone\n")
	writeFile(t, filepath.Join(dir, "notes.txt"), "stray\n")
	report, err := seed.Seed(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, dir, set)
	want := []string{"gone/gone.go", "notes.txt", "view/stale.go"}
	if !reflect.DeepEqual(report.Removed, want) {
		t.Fatalf("removed %v, want %v", report.Removed, want)
	}
	if _, err := os.Lstat(filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("emptied directory left behind: %v", err)
	}
}

func TestSeedRemovesARepositoryFromTheSDKDirectory(t *testing.T) {
	set := sdkSet(t)
	dir := t.TempDir()
	for _, p := range []string{".git/HEAD", ".git/objects/ab/cdef"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(p)), "ref: refs/heads/main\n")
	}
	report, err := seed.Seed(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, dir, set)
	if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("seeding left .git: %v", err)
	}
	if want := []string{".git/HEAD", ".git/objects/ab/cdef"}; !reflect.DeepEqual(report.Removed, want) {
		t.Fatalf("removed %v, want %v", report.Removed, want)
	}
}

func TestSeedNeverTouchesUserExtensions(t *testing.T) {
	set := defaults(t, sdkDir(t))
	ws := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "outside\n")
	writeFile(t, filepath.Join(ws, "mine", "view", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "mine", "server", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "mine", "go.mod"), "module mine\n")
	writeFile(t, filepath.Join(ws, "layout", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "notes.md"), "mine\n")
	// These names were host-owned once. The workspace owns no directory now, so they are a user's like any other.
	writeFile(t, filepath.Join(ws, "sdk", "mine.go"), "package mine\n")
	writeFile(t, filepath.Join(ws, "starter", "view", "main.go"), "package main\n")
	if err := os.Symlink(outside, filepath.Join(ws, "mine", "link")); err != nil {
		t.Fatal(err)
	}
	user := tree(t, ws)
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	// Seed a second time over an existing workspace, the path every launch after the first takes.
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	after := tree(t, ws)
	for path, desc := range user {
		if path == "." {
			continue
		}
		if after[path] != desc {
			t.Fatalf("user entry %s changed:\n%s\n%s", path, desc, after[path])
		}
	}
	if data, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(data) != "outside\n" {
		t.Fatalf("link target changed: %q %v", data, err)
	}
}

func TestSeedWritesThroughASymlinkedDirectoryItDoesNotOwn(t *testing.T) {
	set := defaults(t, sdkDir(t))
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "extensions")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "mine.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := seed.Seed(link, set)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
	if target, _ := os.Readlink(link); target != real {
		t.Fatalf("link now points at %s", target)
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if report.Workspace != resolved {
		t.Fatalf("directory %s, want %s", report.Workspace, resolved)
	}
	assertSeeded(t, real, set)
	if data, err := os.ReadFile(filepath.Join(real, "mine.txt")); err != nil || string(data) != "mine\n" {
		t.Fatalf("a file of the user's changed: %q %v", data, err)
	}
}

// The SDK directory is owned whole, so seeding prunes everything in it. A link there must be replaced by a real
// directory and never followed: what it points at is not the host's to prune.
func TestSeedReplacesASymlinkedSDKDirectoryWithoutTouchingItsTarget(t *testing.T) {
	set := sdkSet(t)
	target := t.TempDir()
	keep := map[string]string{"notes.txt": "mine\n", "src/main.go": "package main\n"}
	for rel, content := range keep {
		p := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "sdk")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(link, set); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || !info.IsDir() {
		t.Fatalf("the SDK location is still not a real directory: %v", err)
	}
	assertSeeded(t, link, set)
	for rel, content := range keep {
		data, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(rel)))
		if err != nil || string(data) != content {
			t.Fatalf("the link target's %s changed: %q %v", rel, data, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(target, "sdk.go")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the SDK was written through the link: %v", err)
	}
}

func TestSeedRefusesADanglingSymlink(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	link := filepath.Join(t.TempDir(), "extensions")
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	_, err := seed.Seed(link, defaults(t, sdkDir(t)))
	if err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("err %v does not name %s", err, link)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v", err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the link target was created: %v", err)
	}
}

func TestSeedReplacesASymlinkInsideTheSDKDirectoryWithoutFollowingIt(t *testing.T) {
	set := sdkSet(t)
	dir := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "view", "view.go"), "package view\n")
	if err := os.Symlink(outside, filepath.Join(dir, "abi")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, outside)
	if _, err := seed.Seed(dir, set); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(dir, "abi")); err != nil || !info.IsDir() {
		t.Fatalf("abi is not a directory: %v", err)
	}
	assertSeeded(t, dir, set)
	if after := tree(t, outside); !reflect.DeepEqual(before, after) {
		t.Fatal("seeding wrote through a symlink out of the SDK directory")
	}
}

func TestSeedReportsAFailureWithItsPathAndSeedsTheRest(t *testing.T) {
	set := defaults(t, sdkDir(t))
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "AGENTS.md", "mine.md"), "mine\n")
	report, err := seed.Seed(ws, set)
	want := filepath.Join(report.Workspace, "AGENTS.md")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err %v does not name %s", err, want)
	}
	if data, rerr := os.ReadFile(filepath.Join(ws, "AGENTS.md", "mine.md")); rerr != nil || string(data) != "mine\n" {
		t.Fatalf("user file under AGENTS.md changed: %q %v", data, rerr)
	}
}

func TestSeededSDKSpeaksTheCoresABI(t *testing.T) {
	dir := sdkDir(t)
	if _, err := seed.Seed(dir, sdkSet(t)); err != nil {
		t.Fatal(err)
	}
	probe, err := filepath.Abs(filepath.Join("testdata", "abi-version", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	run := exec.Command("go", "run", probe)
	run.Dir = dir
	run.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	data, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("seeded SDK probe: %v\n%s", err, data)
	}
	tree, err := abi.Decode(data)
	if err != nil {
		t.Fatalf("seeded SDK emitted an incompatible tree: %v", err)
	}
	if tree.Major != abi.ABIMajor || tree.Minor != abi.ABIMinor {
		t.Fatalf("seeded SDK speaks %d.%d, core speaks %d.%d", tree.Major, tree.Minor, abi.ABIMajor, abi.ABIMinor)
	}
}

// legacyWorkspace is a workspace as an earlier build left it: the SDK and the starter seeded inside it, a repository in
// each, and extensions whose go.mod points the SDK at ../sdk.
func legacyWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	if _, err := seed.Seed(filepath.Join(ws, "sdk"), sdkSet(t)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws, "sdk", ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(ws, "starter", "go.mod"), legacyGoMod("starter"))
	writeFile(t, filepath.Join(ws, "starter", "view", "main.go"), "package main\nfunc main() {}\n")
	writeFile(t, filepath.Join(ws, "starter", ".git", "HEAD"), "ref: refs/heads/main\n")
	for _, id := range []string{"chatgptusage", "claudeusage"} {
		writeFile(t, filepath.Join(ws, id, "go.mod"), legacyGoMod(id))
		writeFile(t, filepath.Join(ws, id, "view", "main.go"), "package main\nfunc main() {}\n")
	}
	return ws
}

func legacyGoMod(module string) string {
	return "module " + module + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => ../sdk\n"
}

func TestMigrateRetiresTheSDKAndStarterAnEarlierBuildSeeded(t *testing.T) {
	ws := legacyWorkspace(t)
	dir := sdkDir(t)
	changed, err := seed.Migrate(ws, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sdk", "starter"} {
		if _, err := os.Lstat(filepath.Join(ws, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still in the workspace: %v", name, err)
		}
	}
	for _, want := range []string{"sdk", "starter"} {
		if !slices.Contains(changed, want) {
			t.Errorf("changed %v lacks %s", changed, want)
		}
	}
}

func TestMigrateRepointsAnExtensionsSDKAtTheSDKDirectory(t *testing.T) {
	ws := legacyWorkspace(t)
	dir := sdkDir(t)
	other := filepath.Join(ws, "claudeusage", "view", "main.go")
	writeFile(t, other, "package main\n// untouched\nfunc main() {}\n")
	if _, err := seed.Migrate(ws, dir); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"chatgptusage", "claudeusage"} {
		got, err := os.ReadFile(filepath.Join(ws, id, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		want := "module " + id + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => " + dir + "\n"
		if string(got) != want {
			t.Errorf("%s/go.mod:\n%s\nwant:\n%s", id, got, want)
		}
	}
	if data, _ := os.ReadFile(other); string(data) != "package main\n// untouched\nfunc main() {}\n" {
		t.Fatalf("migrating a go.mod changed other source: %q", data)
	}
}

func TestMigratePreservesVendoredExtension(t *testing.T) {
	ws := legacyWorkspace(t)
	ext := filepath.Join(ws, "chatgptusage")
	manifest := legacyGoMod("chatgptusage")
	writeFile(t, filepath.Join(ext, "view", "main.go"), "package main\nimport _ \""+sdk.Module+"/abi\"\nfunc main() {}\n")
	output := filepath.Join(t.TempDir(), "view.wasm")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = ext
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off", "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, data)
		}
	}
	run("mod", "vendor")
	run("build", "-o", output, "./view")
	before := tree(t, filepath.Join(ext, "vendor"))
	changed, err := seed.Migrate(ws, sdkDir(t))
	if err != nil {
		t.Fatal(err)
	}
	run("build", "-o", output, "./view")
	got, err := os.ReadFile(filepath.Join(ext, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != manifest {
		t.Fatalf("migration changed a vendored extension's go.mod:\n%s", got)
	}
	if after := tree(t, filepath.Join(ext, "vendor")); !reflect.DeepEqual(before, after) {
		t.Fatal("migration changed a vendored extension's vendor directory")
	}
	if slices.Contains(changed, "chatgptusage/go.mod") {
		t.Fatalf("migration reported an unchanged manifest: %v", changed)
	}
}

func TestMigratePreservesManifestWithEmptyVendorDirectory(t *testing.T) {
	ws := t.TempDir()
	ext := filepath.Join(ws, "mine")
	manifest := legacyGoMod("mine")
	writeFile(t, filepath.Join(ext, "go.mod"), manifest)
	if err := os.Mkdir(filepath.Join(ext, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := tree(t, ws)
	changed, err := seed.Migrate(ws, sdkDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 || !reflect.DeepEqual(before, tree(t, ws)) {
		t.Fatalf("migration changed an extension with a vendor directory: %v", changed)
	}
}

func TestMigrateIsANoOpOnAMigratedWorkspace(t *testing.T) {
	ws := legacyWorkspace(t)
	dir := sdkDir(t)
	if _, err := seed.Migrate(ws, dir); err != nil {
		t.Fatal(err)
	}
	before := tree(t, ws)
	changed, err := seed.Migrate(ws, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Fatalf("a second migration changed %v", changed)
	}
	if after := tree(t, ws); !reflect.DeepEqual(before, after) {
		t.Fatal("a second migration rewrote the workspace")
	}
}

// A person's extension may be called sdk or starter once the host stops owning those names, so only the exact shape an
// earlier build seeded is retired.
func TestMigrateKeepsAUserExtensionNamedLikeAnOldDefault(t *testing.T) {
	ws := t.TempDir()
	dir := sdkDir(t)
	mine := "module " + "starter" + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => " + dir + "\n"
	writeFile(t, filepath.Join(ws, "starter", "go.mod"), mine)
	writeFile(t, filepath.Join(ws, "starter", "view", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "sdk", "go.mod"), "module sdk\n\ngo 1.26\n")
	writeFile(t, filepath.Join(ws, "sdk", "view", "main.go"), "package main\n")
	before := tree(t, ws)
	changed, err := seed.Migrate(ws, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Fatalf("migrating changed %v", changed)
	}
	if after := tree(t, ws); !reflect.DeepEqual(before, after) {
		t.Fatal("migrating touched a user's extension")
	}
}

func TestMigrateLeavesAnUnrelatedGoModAlone(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "plain", "go.mod"), "module plain\n\ngo 1.26\n")
	writeFile(t, filepath.Join(ws, "shared", "go.mod"), "module shared\n\ngo 1.26\n\nrequire example.com/other v1.0.0\n\nreplace example.com/other => ../other\n")
	writeFile(t, filepath.Join(ws, "broken", "go.mod"), "this is not a go.mod\n")
	before := tree(t, ws)
	if _, err := seed.Migrate(ws, sdkDir(t)); err != nil {
		t.Fatal(err)
	}
	if after := tree(t, ws); !reflect.DeepEqual(before, after) {
		t.Fatal("migrating touched a go.mod that does not replace the SDK")
	}
}

func TestMigrateAnAbsentWorkspaceIsNotAnError(t *testing.T) {
	if _, err := seed.Migrate(filepath.Join(t.TempDir(), "missing"), sdkDir(t)); err != nil {
		t.Fatal(err)
	}
}
