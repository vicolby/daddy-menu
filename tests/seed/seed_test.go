package seed_test

import (
	"bytes"
	"context"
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

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func defaults(t *testing.T) seed.Set {
	t.Helper()
	set, err := seed.Defaults()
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

func TestSeedFillsAFreshWorkspace(t *testing.T) {
	set := defaults(t)
	ws := filepath.Join(t.TempDir(), "extensions")
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	want := slices.Sorted(maps.Keys(set.Files))
	if !reflect.DeepEqual(report.Written, want) {
		t.Fatalf("written %v, want %v", report.Written, want)
	}
	if len(report.Removed) != 0 {
		t.Fatalf("removed %v", report.Removed)
	}
	for _, path := range []string{"AGENTS.md", "sdk/go.mod", "sdk/abi/view_tree.go", "sdk/view/view.go", "starter/go.mod", "starter/view/main.go"} {
		if _, ok := set.Files[path]; !ok {
			t.Fatalf("defaults lack %s", path)
		}
	}
}

func TestSeedWritesNothingWhenTheWorkspaceIsCurrent(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	before := tree(t, ws)
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Written)+len(report.Removed) != 0 {
		t.Fatalf("report %+v", report)
	}
	if after := tree(t, ws); !reflect.DeepEqual(before, after) {
		t.Fatal("a current workspace was rewritten")
	}
}

func TestSeedRestoresModifiedAndDeletedManagedFiles(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws, "starter", "view", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "sdk", "abi", "view_tree.go"), "package abi\n")
	if err := os.Remove(filepath.Join(ws, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(ws, "sdk", "view")); err != nil {
		t.Fatal(err)
	}
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	for _, path := range []string{"AGENTS.md", "sdk/abi/view_tree.go", "sdk/view/view.go", "starter/view/main.go"} {
		if !slices.Contains(report.Written, path) {
			t.Fatalf("written %v lacks %s", report.Written, path)
		}
	}
	if slices.Contains(report.Written, "sdk/go.mod") {
		t.Fatalf("an intact file was rewritten: %v", report.Written)
	}
}

func TestSeedRemovesStrayFilesFromHostOwnedDirectories(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "sdk", "view", "stale.go"), "package view\n")
	writeFile(t, filepath.Join(ws, "sdk", "gone", "gone.go"), "package gone\n")
	writeFile(t, filepath.Join(ws, "starter", "view", "extra.go"), "package main\n")
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	want := []string{"sdk/gone/gone.go", "sdk/view/stale.go", "starter/view/extra.go"}
	if !reflect.DeepEqual(report.Removed, want) {
		t.Fatalf("removed %v, want %v", report.Removed, want)
	}
	if _, err := os.Lstat(filepath.Join(ws, "sdk", "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("emptied directory left behind: %v", err)
	}
}

// The change session keeps each widget folder's history in a .git inside it, host-owned folders included.
// Seeding at every launch must not erase that history, and must still remove stray files beside it.
func TestSeedLeavesTheChangeSessionRepositoryOfAHostOwnedDirectory(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	for _, p := range []string{"sdk/.git/HEAD", "sdk/.git/objects/ab/cdef", "starter/.git/HEAD"} {
		writeFile(t, filepath.Join(ws, filepath.FromSlash(p)), "ref: refs/heads/main\n")
	}
	writeFile(t, filepath.Join(ws, "starter", "view", "extra.go"), "package main\n")
	report, err := seed.Seed(ws, set)
	if err != nil {
		t.Fatal(err)
	}
	assertSeeded(t, ws, set)
	for _, p := range []string{"sdk/.git/HEAD", "sdk/.git/objects/ab/cdef", "starter/.git/HEAD"} {
		if _, err := os.Lstat(filepath.Join(ws, filepath.FromSlash(p))); err != nil {
			t.Errorf("seeding removed %s: %v", p, err)
		}
	}
	if want := []string{"starter/view/extra.go"}; !reflect.DeepEqual(report.Removed, want) {
		t.Fatalf("removed %v, want %v", report.Removed, want)
	}
}

func TestSeedNeverTouchesUserExtensions(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "outside\n")
	writeFile(t, filepath.Join(ws, "mine", "view", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "mine", "server", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "mine", "go.mod"), "module mine\n")
	writeFile(t, filepath.Join(ws, "layout", "main.go"), "package main\n")
	writeFile(t, filepath.Join(ws, "notes.md"), "mine\n")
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

func TestSeedWritesThroughASymlinkedWorkspace(t *testing.T) {
	set := defaults(t)
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "extensions")
	if err := os.Symlink(real, link); err != nil {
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
		t.Fatal("the workspace symlink was replaced")
	}
	if target, _ := os.Readlink(link); target != real {
		t.Fatalf("link now points at %s", target)
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if report.Workspace != resolved {
		t.Fatalf("workspace %s, want %s", report.Workspace, resolved)
	}
	assertSeeded(t, real, set)
}

func TestSeedRefusesADanglingWorkspaceSymlink(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	link := filepath.Join(t.TempDir(), "extensions")
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	_, err := seed.Seed(link, defaults(t))
	if err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("err %v does not name %s", err, link)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the workspace symlink was replaced: %v", err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the link target was created: %v", err)
	}
}

func TestSeedReplacesASymlinkInsideAHostOwnedDirectoryWithoutFollowingIt(t *testing.T) {
	set := defaults(t)
	ws := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "abi", "view_tree.go"), "package abi\n")
	if err := os.Symlink(outside, filepath.Join(ws, "sdk")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, outside)
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(ws, "sdk")); err != nil || !info.IsDir() {
		t.Fatalf("sdk is not a directory: %v", err)
	}
	assertSeeded(t, ws, set)
	if after := tree(t, outside); !reflect.DeepEqual(before, after) {
		t.Fatal("seeding wrote through a symlink out of the workspace")
	}
}

func TestSeedReportsAFailureWithItsPathAndSeedsTheRest(t *testing.T) {
	set := defaults(t)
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
	delete(set.Files, "AGENTS.md")
	assertSeeded(t, ws, set)
}

func TestDefaultInventoryIsExactlyTheStarterWidget(t *testing.T) {
	set := defaults(t)
	if got := set.Extensions; !reflect.DeepEqual(got, []string{"starter"}) {
		t.Fatalf("shipped extensions %v, want only the starter widget", got)
	}
	top := map[string]bool{}
	for path := range set.Files {
		top[strings.SplitN(path, "/", 2)[0]] = true
	}
	want := map[string]bool{"AGENTS.md": true, "sdk": true, "starter": true}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("top-level entries %v, want %v", top, want)
	}
	if _, ok := set.Files["starter/server/main.go"]; ok {
		t.Fatal("the starter widget has a server module")
	}
}

func TestDefaultSDKIsTheCoreSDK(t *testing.T) {
	set := defaults(t)
	repoSDK := filepath.Join("..", "..", "sdk")
	shipped := map[string]bool{}
	err := filepath.WalkDir(repoSDK, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(repoSDK, path)
		key := "sdk/" + filepath.ToSlash(rel)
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
		if strings.HasPrefix(path, "sdk/") && !shipped[path] {
			t.Errorf("%s is not in the core's SDK", path)
		}
	}

	ws := t.TempDir()
	if _, err := seed.Seed(ws, set); err != nil {
		t.Fatal(err)
	}
	probe, err := filepath.Abs(filepath.Join("testdata", "abi-version", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	run := exec.Command("go", "run", probe)
	run.Dir = filepath.Join(ws, "sdk")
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

func TestStarterWidgetBuildsAndRendersACard(t *testing.T) {
	ws := t.TempDir()
	if _, err := seed.Seed(ws, defaults(t)); err != nil {
		t.Fatal(err)
	}
	starter := filepath.Join(ws, "starter")
	env := append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")

	// The seeded widget builds offline against the seeded SDK alone, as the builder builds a view module.
	wasm := filepath.Join(t.TempDir(), "view.wasm")
	build := exec.Command("tinygo", "build", "-target=wasip1", "-buildmode=c-shared", "-no-debug", "-o", wasm, "./view")
	build.Dir, build.Env = starter, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("tinygo build: %v\n%s", err, out)
	}
	module, err := os.ReadFile(wasm)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	host, err := exthost.New(ctx, t.TempDir(), exthost.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close(ctx) })
	in, err := host.Load(ctx, module, exthost.KindView)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(ctx) })
	res, err := in.Call(ctx, exthost.Render, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(res.Output)
	if err != nil {
		t.Fatal(err)
	}
	root := tree.Nodes[0]
	if root.Kind != abi.KindCard || text(root) != "Ask for a widget" {
		t.Fatalf("root %+v", root)
	}
	var body []string
	for _, n := range tree.Nodes[1:] {
		if n.Kind == abi.KindText {
			body = append(body, text(n))
		}
	}
	if !strings.Contains(strings.Join(body, " "), "Describe the widget you want in plain English.") {
		t.Fatalf("the card does not explain how to ask: %q", body)
	}
}

func text(n abi.Node) string {
	for _, p := range n.Props {
		if p.ID == abi.PropText {
			return p.Str
		}
	}
	return ""
}
