package changesession_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	cs "github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/snapshot"
)

// workspaceFixture writes a workspace with two extensions, a layout, the SDK, instructions, and recipes.
func workspaceFixture(t *testing.T, root string) {
	t.Helper()
	writableOnCleanup(t, root)
	mkdir(t, root, "weather/view", 0o755)
	write(t, root, "weather/view/main.go", "package main\n", 0o644)
	mkdir(t, root, "weather/server", 0o750)
	write(t, root, "weather/server/main.go", "package main // server\n", 0o600)
	write(t, root, "weather/server/blob.bin", string([]byte{0, 1, 2, 0xff, 0xfe, 0}), 0o644)
	write(t, root, "weather/run.sh", "#!/bin/sh\n", 0o755)
	symlink(t, root, "weather/latest", "server/main.go")
	symlink(t, root, "weather/dangling", "../nowhere")
	mkdir(t, root, "clock/view", 0o755)
	write(t, root, "clock/view/main.go", "package main // clock\n", 0o644)
	mkdir(t, root, "layout", 0o755)
	write(t, root, "layout/main.go", "package main // layout\n", 0o644)
	mkdir(t, root, "sdk/view", 0o755)
	write(t, root, "sdk/view/view.go", "package view\n", 0o444)
	chmod(t, root, "sdk/view", 0o555)
	write(t, root, "AGENTS.md", "# workspace\n", 0o644)
	mkdir(t, root, "recipes", 0o755)
	write(t, root, "recipes/quota.md", "# quota\n", 0o644)
	mkdir(t, root, "empty", 0o700)
}

func begin(t *testing.T, workspace string) cs.Session {
	t.Helper()
	store := t.TempDir()
	writableOnCleanup(t, store)
	s, err := snapshot.Adapter{Store: filepath.Join(store, "snapshots")}.Begin(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func changes(t *testing.T, s cs.Session) []cs.Change {
	t.Helper()
	got, err := s.Changes()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSnapshotNoChange(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
}

func TestSnapshotEmptyWorkspace(t *testing.T) {
	ws := t.TempDir()
	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
	write(t, ws, "AGENTS.md", "x", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(ws); err != nil || len(entries) != 0 {
		t.Fatalf("entries %v, err %v", entries, err)
	}
}

func TestSnapshotClassifiesChanges(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)

	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "package main // quota\n", 0o644)
	write(t, ws, "weather/view/main.go", "package main // edited\n", 0o644)
	removeAll(t, ws, "clock")
	write(t, ws, "layout/main.go", "package main // new layout\n", 0o644)
	write(t, ws, "recipes/quota.md", "# quota v2\n", 0o644)
	write(t, ws, "AGENTS.md", "# workspace v2\n", 0o644)

	want := []cs.Change{
		{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved},
		{Surface: cs.SurfaceExtension, Name: "quota", Kind: cs.KindCreated},
		{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceLayout, Name: "layout", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceRecipes, Name: "recipes", Kind: cs.KindUpdated},
	}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestSnapshotDetectsEveryKindOfEdit(t *testing.T) {
	edits := map[string]func(t *testing.T, ws string){
		"same size contents": func(t *testing.T, ws string) { write(t, ws, "weather/view/main.go", "package mian\n", 0o644) },
		"file mode":          func(t *testing.T, ws string) { chmod(t, ws, "weather/view/main.go", 0o755) },
		"directory mode":     func(t *testing.T, ws string) { chmod(t, ws, "weather/server", 0o755) },
		"symlink target": func(t *testing.T, ws string) {
			removeAll(t, ws, "weather/latest")
			symlink(t, ws, "weather/latest", "run.sh")
		},
		"symlink to file": func(t *testing.T, ws string) {
			removeAll(t, ws, "weather/latest")
			write(t, ws, "weather/latest", "package main // server\n", 0o644)
		},
		"empty directory added": func(t *testing.T, ws string) { mkdir(t, ws, "weather/assets", 0o755) },
		"binary byte": func(t *testing.T, ws string) {
			write(t, ws, "weather/server/blob.bin", string([]byte{0, 1, 2, 0xff, 0xfe, 1}), 0o644)
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			s := begin(t, ws)
			edit(t, ws)
			want := []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}}
			if got := changes(t, s); !slices.Equal(got, want) {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestSnapshotPreservesSymlinkModes(t *testing.T) {
	for _, target := range []string{"server/main.go", "missing", "server", "latest", "external"} {
		for _, edit := range []string{"mode", "unreadable", "remove", "retarget", "replace with file", "remove parent", "unrelated file"} {
			for _, mode := range []fs.FileMode{0o400, 0o755} {
				t.Run(fmt.Sprintf("%s/%s/%o", target, edit, mode), func(t *testing.T) {
					ws := t.TempDir()
					workspaceFixture(t, ws)
					outside := t.TempDir()
					write(t, outside, "file", "outside target", 0o640)
					outsideBefore := manifest(t, outside)
					linkTarget := target
					if target == "external" {
						linkTarget = filepath.Join(outside, "file")
					}
					symlink(t, ws, "weather/link", linkTarget)
					setMode := func(mode fs.FileMode) {
						t.Helper()
						output, err := exec.Command("chmod", "-h", fmt.Sprintf("%o", mode), filepath.Join(ws, "weather/link")).CombinedOutput()
						if err != nil {
							t.Fatalf("chmod symlink: %v: %s", err, output)
						}
					}
					setMode(mode)
					before := manifest(t, ws)
					s := begin(t, ws)
					if got := changes(t, s); len(got) != 0 {
						t.Fatalf("unchanged workspace: %v", got)
					}
					switch edit {
					case "mode":
						setMode(0o700)
					case "unreadable":
						setMode(0o000)
					case "remove":
						removeAll(t, ws, "weather/link")
					case "retarget":
						removeAll(t, ws, "weather/link")
						symlink(t, ws, "weather/link", "changed-target")
						setMode(0o700)
					case "replace with file":
						write(t, ws, "weather/link", "regular file", 0o600)
					case "remove parent":
						removeAll(t, ws, "weather")
					case "unrelated file":
						write(t, ws, "weather/view/main.go", "turn edit", 0o644)
					}
					wantChange := cs.Change{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}
					if edit == "remove parent" {
						wantChange.Kind = cs.KindRemoved
					}
					got, err := s.Changes()
					if edit == "unreadable" && os.Geteuid() != 0 {
						if !errors.Is(err, fs.ErrPermission) {
							t.Fatalf("unreadable symlink changes: %v", err)
						}
					} else if err != nil || !slices.Equal(got, []cs.Change{wantChange}) {
						t.Fatalf("got %v, err %v, want %v", got, err, wantChange)
					}
					if err := s.Undo(); err != nil {
						t.Fatal(err)
					}
					assertManifest(t, ws, before)
					assertManifest(t, outside, outsideBefore)
				})
			}
		}
	}
}

func TestSnapshotClassifiesExtensionTypeTransitions(t *testing.T) {
	for _, kind := range []string{"file", "symlink"} {
		for _, afterDir := range []bool{false, true} {
			for _, empty := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/afterDir=%t/empty=%t", kind, afterDir, empty), func(t *testing.T) {
					ws := t.TempDir()
					create := func(dir bool) {
						if dir {
							mkdir(t, ws, "weather", 0o750)
							if !empty {
								write(t, ws, "weather/main.go", "extension", 0o644)
							}
						} else if kind == "file" {
							write(t, ws, "weather", "file", 0o644)
						} else {
							symlink(t, ws, "weather", "elsewhere")
						}
					}
					create(!afterDir)
					before := manifest(t, ws)
					s := begin(t, ws)
					removeAll(t, ws, "weather")
					create(afterDir)
					want := cs.Change{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindRemoved}
					if afterDir {
						want.Kind = cs.KindCreated
					}
					if got := changes(t, s); !slices.Equal(got, []cs.Change{want}) {
						t.Fatalf("got %v, want %v", got, want)
					}
					if err := s.Undo(); err != nil {
						t.Fatal(err)
					}
					assertManifest(t, ws, before)
				})
			}
		}
	}
}

func TestSnapshotUndoOpensUnreadableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny access")
	}
	for _, locked := range []string{"", "weather", "weather/server", "new/deep"} {
		t.Run("locked="+locked, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			want := manifest(t, ws)
			s := begin(t, ws)
			write(t, ws, "weather/view/main.go", "turn edit", 0o644)
			mkdir(t, ws, "new/deep", 0o755)
			write(t, ws, "new/deep/file", "created", 0o644)
			chmod(t, ws, locked, 0o000)
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, want)
		})
	}
}

func TestSnapshotUndoRemovesSpecialEntries(t *testing.T) {
	for _, kind := range []string{"fifo", "socket"} {
		for _, target := range []string{"new/deep/entry", "weather/entry", "weather/view/main.go", "weather", "weather/latest"} {
			t.Run(kind+"/"+target, func(t *testing.T) {
				ws := t.TempDir()
				workspaceFixture(t, ws)
				want := manifest(t, ws)
				s := begin(t, ws)
				if target == "new/deep/entry" {
					mkdir(t, ws, "new/deep", 0o755)
				}
				removeAll(t, ws, target)
				p := filepath.Join(ws, target)
				if kind == "fifo" {
					if err := syscall.Mkfifo(p, 0o600); err != nil {
						t.Fatal(err)
					}
				} else {
					t.Chdir(ws)
					listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: target, Net: "unix"})
					if err != nil {
						t.Fatal(err)
					}
					listener.SetUnlinkOnClose(false)
					if err := listener.Close(); err != nil {
						t.Fatal(err)
					}
				}
				wantChange := cs.Change{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}
				if target == "new/deep/entry" {
					wantChange.Name, wantChange.Kind = "new", cs.KindCreated
				} else if target == "weather" {
					wantChange.Kind = cs.KindRemoved
				}
				if got := changes(t, s); !slices.Equal(got, []cs.Change{wantChange}) {
					t.Fatalf("got %v, want %v", got, wantChange)
				}
				if err := s.Undo(); err != nil {
					t.Fatal(err)
				}
				assertManifest(t, ws, want)
			})
		}
	}
}

func TestSnapshotUndoRestoresReplacedWorkspaceRoot(t *testing.T) {
	for _, kind := range []string{"file", "symlink", "fifo", "socket"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			mkdir(t, parent, "workspace", 0o750)
			ws := filepath.Join(parent, "workspace")
			workspaceFixture(t, ws)
			want := manifest(t, ws)
			s := begin(t, ws)
			makeWritable(t, ws)
			removeAll(t, parent, "workspace")
			mkdir(t, parent, "outside", 0o755)
			write(t, parent, "outside/file", "untouched", 0o644)
			outside := manifest(t, filepath.Join(parent, "outside"))
			switch kind {
			case "file":
				write(t, parent, "workspace", "replacement", 0o644)
			case "symlink":
				symlink(t, parent, "workspace", "outside")
			case "fifo":
				if err := syscall.Mkfifo(ws, 0o600); err != nil {
					t.Fatal(err)
				}
			case "socket":
				t.Chdir(parent)
				listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: "workspace", Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				listener.SetUnlinkOnClose(false)
				if err := listener.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, want)
			assertManifest(t, filepath.Join(parent, "outside"), outside)
		})
	}
}

// turn makes every kind of edit a turn can make to the fixture workspace.
func turn(t *testing.T, ws string) {
	t.Helper()
	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "package main // quota\n", 0o644)
	write(t, ws, "weather/view/main.go", "package main // edited\n", 0o644)
	write(t, ws, "weather/server/blob.bin", string([]byte{9, 9, 9}), 0o644)
	chmod(t, ws, "weather/run.sh", 0o644)
	chmod(t, ws, "weather/server", 0o700)
	removeAll(t, ws, "weather/latest")
	symlink(t, ws, "weather/latest", "run.sh")
	removeAll(t, ws, "weather/dangling")
	removeAll(t, ws, "clock")
	write(t, ws, "clock", "now a file\n", 0o644)
	removeAll(t, ws, "layout/main.go")
	mkdir(t, ws, "layout/main.go", 0o755)
	write(t, ws, "layout/main.go/inner.go", "package inner\n", 0o644)
	removeAll(t, ws, "empty")
	symlink(t, ws, "empty", "weather")
	chmod(t, ws, "sdk/view", 0o755)
	write(t, ws, "sdk/view/extra.go", "package view\n", 0o644)
	chmod(t, ws, "sdk/view", 0o555)
	removeAll(t, ws, "recipes")
	mkdir(t, ws, "locked/deep", 0o755)
	write(t, ws, "locked/deep/file", "x", 0o444)
	chmod(t, ws, "locked/deep", 0o555)
	chmod(t, ws, "locked", 0o500)
	write(t, ws, "AGENTS.md", "", 0o600)
}

func TestSnapshotUndoRestoresWorkspace(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	turn(t, ws)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
	if got := changes2(s); !isRefusal(got, cs.ReasonCompleted) {
		t.Fatalf("changes after undo: %v", got)
	}
}

func TestSnapshotUndoRecreatesDeletedWorkspace(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "extensions")
	mkdir(t, filepath.Dir(ws), "extensions", 0o750)
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	makeWritable(t, ws)
	removeAll(t, ws, "")
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

func TestSnapshotUndoKeepsSymlinkedWorkspace(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "extensions")
	mkdir(t, dir, "dotfiles/extensions", 0o755)
	workspaceFixture(t, real)
	ws := filepath.Join(dir, "workspace")
	symlink(t, dir, "workspace", "dotfiles/extensions")
	want := manifest(t, real)

	s := begin(t, ws)
	turn(t, ws)
	if got := changes(t, s); len(got) == 0 {
		t.Fatal("no changes through the symlink")
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(ws)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("workspace is %v, want a symlink", info.Mode())
	}
	if target, err := os.Readlink(ws); err != nil || target != "dotfiles/extensions" {
		t.Fatalf("target %q, err %v", target, err)
	}
	assertManifest(t, real, want)
}

func TestSnapshotLeavesUserGitAlone(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	mkdir(t, ws, ".git/objects", 0o755)
	write(t, ws, ".git/HEAD", "ref: refs/heads/main\n", 0o644)
	write(t, ws, ".git/objects/ab", "object", 0o444)
	write(t, ws, "clock/.git", "gitdir: ../.git/worktrees/clock\n", 0o644)
	s := begin(t, ws)

	// The user's own git work during the turn is not the turn's change.
	write(t, ws, ".git/HEAD", "ref: refs/heads/other\n", 0o644)
	write(t, ws, ".git/index", "index", 0o644)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
	gitBefore := manifest(t, filepath.Join(ws, ".git"))

	// A .git the turn creates is the turn's change.
	mkdir(t, ws, "weather/.git/refs", 0o755)
	write(t, ws, "weather/.git/HEAD", "ref: refs/heads/main\n", 0o644)
	mkdir(t, ws, "quota/.git", 0o755)
	want := []cs.Change{
		{Surface: cs.SurfaceExtension, Name: "quota", Kind: cs.KindCreated},
		{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated},
	}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}

	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, filepath.Join(ws, ".git"), gitBefore)
	if got, err := os.ReadFile(filepath.Join(ws, "clock/.git")); err != nil || string(got) != "gitdir: ../.git/worktrees/clock\n" {
		t.Fatalf("clock/.git %q, err %v", got, err)
	}
	for _, p := range []string{"weather/.git", "quota"} {
		if _, err := os.Lstat(filepath.Join(ws, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s still exists: %v", p, err)
		}
	}
}

func TestSnapshotRefusesMovedUserGit(t *testing.T) {
	entries := map[string]func(*testing.T, string){
		"directory": func(t *testing.T, ws string) {
			mkdir(t, ws, "weather/server/.git/objects", 0o750)
			write(t, ws, "weather/server/.git/objects/ab", "user object", 0o444)
		},
		"file": func(t *testing.T, ws string) {
			write(t, ws, "weather/server/.git", "gitdir: user-repository\n", 0o644)
		},
		"symlink": func(t *testing.T, ws string) {
			symlink(t, ws, "weather/server/.git", "user-repository")
		},
	}
	moves := []struct {
		name, from, to string
		replacement    bool
		alias          bool
	}{
		{name: "extension renamed", from: "weather", to: "forecast"},
		{name: "nested parent moved", from: "weather/server", to: "clock/archive"},
		{name: "git moved", from: "weather/server/.git", to: "clock/.git"},
		{name: "git renamed", from: "weather/server/.git", to: "weather/server/repository"},
		{name: "original path replaced", from: "weather/server/.git", to: "clock/.git", replacement: true},
		{name: "workspace moved", from: "", to: "../moved"},
		{name: "renamed parent with alias", from: "weather", to: "forecast", alias: true},
		{name: "case-only parent rename", from: "weather", to: "WEATHER"},
		{name: "case-only git rename", from: "weather/server/.git", to: "weather/server/.GIT"},
	}
	for kind, create := range entries {
		for _, move := range moves {
			t.Run(kind+"/"+move.name, func(t *testing.T) {
				parent := t.TempDir()
				writableOnCleanup(t, parent)
				mkdir(t, parent, "workspace", 0o755)
				ws := filepath.Join(parent, "workspace")
				workspaceFixture(t, ws)
				create(t, ws)
				baseline := manifest(t, ws)
				s := begin(t, ws)
				write(t, ws, "AGENTS.md", "turn edit", 0o644)
				from, to := filepath.Join(ws, move.from), filepath.Join(ws, move.to)
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
				if move.alias {
					symlink(t, ws, move.from, move.to)
				}
				if move.replacement {
					create(t, ws)
				}
				after := manifest(t, parent)
				if err := changes2(s); !isRefusal(err, cs.ReasonWorkspaceUnusable) {
					t.Fatalf("changes with moved user git: %v", err)
				}
				if err := s.Undo(); !isRefusal(err, cs.ReasonWorkspaceUnusable) {
					t.Fatalf("undo with moved user git: %v", err)
				}
				assertManifest(t, parent, after)
				if move.replacement {
					removeAll(t, ws, "weather/server/.git")
				}
				if move.alias {
					removeAll(t, ws, move.from)
				}
				if err := os.Rename(to, from); err != nil {
					t.Fatal(err)
				}
				if err := s.Undo(); err != nil {
					t.Fatal(err)
				}
				assertManifest(t, ws, baseline)
			})
		}
	}
}

func TestSnapshotRefusesRenamedGitBeforeMutating(t *testing.T) {
	for _, original := range []string{".git", "weather/server/.git"} {
		for _, mode := range []fs.FileMode{0o000, 0o700} {
			t.Run(fmt.Sprintf("%s/mode=%o", original, mode), func(t *testing.T) {
				ws := t.TempDir()
				workspaceFixture(t, ws)
				mkdir(t, ws, original, 0o700)
				write(t, ws, original+"/HEAD", "user repository", 0o600)
				chmod(t, ws, original, mode)
				s := begin(t, ws)
				moved := filepath.Join(filepath.Dir(original), "repository")
				if err := os.Rename(filepath.Join(ws, original), filepath.Join(ws, moved)); err != nil {
					t.Fatal(err)
				}
				mkdir(t, ws, "locked", 0o000)
				for _, op := range []func(cs.Session) error{cs.Session.Undo, changes2} {
					if err := op(s); !isRefusal(err, cs.ReasonWorkspaceUnusable) {
						t.Fatalf("operation with renamed repository: %v", err)
					}
					for path, want := range map[string]fs.FileMode{moved: mode, "locked": 0o000} {
						info, err := os.Lstat(filepath.Join(ws, path))
						if err != nil || info.Mode().Perm() != want {
							t.Fatalf("%s: info %v, err %v, want mode %o", path, info, err, want)
						}
					}
				}
				if err := os.Rename(filepath.Join(ws, moved), filepath.Join(ws, original)); err != nil {
					t.Fatal(err)
				}
				if err := s.Undo(); err != nil {
					t.Fatal(err)
				}
				info, err := os.Lstat(filepath.Join(ws, original))
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("repository after undo: info %v, err %v", info, err)
				}
				chmod(t, ws, original, 0o700)
				data, err := os.ReadFile(filepath.Join(ws, original, "HEAD"))
				if err != nil || string(data) != "user repository" {
					t.Fatalf("repository contents %q, err %v", data, err)
				}
			})
		}
	}
}

func TestSnapshotRefusesInaccessibleRepositoryBeforeMutating(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny access")
	}
	for _, locked := range []string{"", "weather", "weather/server"} {
		t.Run("locked="+locked, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			mkdir(t, ws, "weather/server/.git", 0o700)
			write(t, ws, "weather/server/.git/HEAD", "user repository", 0o600)
			want := manifest(t, ws)
			s := begin(t, ws)
			write(t, ws, "weather/view/main.go", "turn edit", 0o644)
			info, err := os.Lstat(filepath.Join(ws, locked))
			if err != nil {
				t.Fatal(err)
			}
			chmod(t, ws, locked, 0o000)
			if err := s.Undo(); !isRefusal(err, cs.ReasonWorkspaceUnusable) {
				t.Fatalf("undo with inaccessible repository: %v", err)
			}
			lockedInfo, err := os.Lstat(filepath.Join(ws, locked))
			if err != nil || lockedInfo.Mode().Perm() != 0o000 {
				t.Fatalf("locked directory after refusal: info %v, err %v", lockedInfo, err)
			}
			chmod(t, ws, locked, info.Mode().Perm())
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, want)
		})
	}
}

func TestSnapshotCleanupFailureCompletesSession(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny cleanup")
	}
	for name, complete := range map[string]func(cs.Session) error{"keep": cs.Session.Keep, "undo": cs.Session.Undo} {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			want := manifest(t, ws)
			store := t.TempDir()
			writableOnCleanup(t, store)
			s, err := (snapshot.Adapter{Store: store}).Begin(ws)
			if err != nil {
				t.Fatal(err)
			}
			write(t, ws, "weather/view/main.go", "turn edit", 0o644)
			if name == "keep" {
				want = manifest(t, ws)
			}
			chmod(t, store, "", 0o500)
			if err := complete(s); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("cleanup error: %v", err)
			}
			assertManifest(t, ws, want)
			if entries, err := os.ReadDir(store); err != nil || len(entries) != 1 {
				t.Fatalf("snapshot after cleanup failure: %v, err %v", entries, err)
			}
			chmod(t, store, "", 0o700)
			for _, op := range []func(cs.Session) error{cs.Session.Keep, cs.Session.Undo, changes2} {
				if err := op(s); !isRefusal(err, cs.ReasonCompleted) {
					t.Fatalf("call after cleanup failure: %v", err)
				}
			}
			assertManifest(t, ws, want)
		})
	}
}

func TestSnapshotUndoFailureBeforeRestoreRemainsRetryable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny snapshot access")
	}
	ws := t.TempDir()
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	store := t.TempDir()
	writableOnCleanup(t, store)
	s, err := (snapshot.Adapter{Store: store}).Begin(ws)
	if err != nil {
		t.Fatal(err)
	}
	write(t, ws, "weather/view/main.go", "turn edit", 0o644)
	after := manifest(t, ws)
	chmod(t, store, "", 0o000)
	if err := s.Undo(); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("restore error: %v", err)
	}
	assertManifest(t, ws, after)
	chmod(t, store, "", 0o700)
	if got := changes(t, s); len(got) == 0 {
		t.Fatal("session lost changes after restore failure")
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

func TestSnapshotKeep(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	store := filepath.Join(t.TempDir(), "snapshots")
	s, err := snapshot.Adapter{Store: store}.Begin(ws)
	if err != nil {
		t.Fatal(err)
	}
	turn(t, ws)
	want := manifest(t, ws)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
	if entries, err := os.ReadDir(store); err != nil || len(entries) != 0 {
		t.Fatalf("store holds %v, err %v", entries, err)
	}
}

func TestSnapshotRefusesAfterCompletion(t *testing.T) {
	ops := map[string]func(cs.Session) error{
		"keep": cs.Session.Keep,
		"undo": cs.Session.Undo,
	}
	for first, complete := range ops {
		for second, op := range ops {
			t.Run(first+" then "+second, func(t *testing.T) {
				ws := t.TempDir()
				workspaceFixture(t, ws)
				s := begin(t, ws)
				write(t, ws, "weather/view/main.go", "edited", 0o644)
				if err := complete(s); err != nil {
					t.Fatal(err)
				}
				after := manifest(t, ws)
				if err := op(s); !isRefusal(err, cs.ReasonCompleted) {
					t.Fatalf("err %v", err)
				}
				if err := changes2(s); !isRefusal(err, cs.ReasonCompleted) {
					t.Fatalf("changes err %v", err)
				}
				assertManifest(t, ws, after)
			})
		}
	}
}

func TestSnapshotBeginRefusals(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "file", "x", 0o644)
	mkdir(t, dir, "ws", 0o755)
	mkdir(t, dir, "fifo", 0o755)
	mkdir(t, dir, "fifo/ext", 0o755)
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo/ext/pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, workspace, store string
		reason                 cs.Reason
	}{
		{name: "missing", workspace: filepath.Join(dir, "missing"), store: filepath.Join(dir, "s1"), reason: cs.ReasonWorkspaceUnusable},
		{name: "not a directory", workspace: filepath.Join(dir, "file"), store: filepath.Join(dir, "s2"), reason: cs.ReasonWorkspaceUnusable},
		{name: "store inside workspace", workspace: filepath.Join(dir, "ws"), store: filepath.Join(dir, "ws", ".snapshots"), reason: cs.ReasonWorkspaceUnusable},
		{name: "workspace inside store", workspace: filepath.Join(dir, "ws"), store: dir, reason: cs.ReasonWorkspaceUnusable},
		{name: "unsupported entry", workspace: filepath.Join(dir, "fifo"), store: filepath.Join(dir, "s3"), reason: cs.ReasonUnsupportedEntry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := snapshot.Adapter{Store: tt.store}.Begin(tt.workspace)
			if !isRefusal(err, tt.reason) {
				t.Fatalf("session %v, err %v", s, err)
			}
		})
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "s3")); err != nil || len(entries) != 0 {
		t.Fatalf("refused begin left %v, err %v", entries, err)
	}
}

func TestSnapshotStorePaths(t *testing.T) {
	dir := t.TempDir()
	writableOnCleanup(t, dir)
	mkdir(t, dir, "workspace", 0o755)
	ws := filepath.Join(dir, "workspace")
	workspaceFixture(t, ws)
	symlink(t, dir, "workspace-alias", "workspace")
	symlink(t, dir, "parent-alias", dir)
	t.Chdir(dir)
	tests := []struct {
		name, workspace, store string
		refused                bool
	}{
		{name: "relative descendant", workspace: "workspace", store: "workspace/.snapshots", refused: true},
		{name: "absolute descendant", workspace: ws, store: filepath.Join(ws, "new", "snapshots"), refused: true},
		{name: "relative ancestor", workspace: "workspace", store: ".", refused: true},
		{name: "absolute ancestor", workspace: ws, store: dir, refused: true},
		{name: "filesystem root", workspace: ws, store: string(filepath.Separator), refused: true},
		{name: "equal paths", workspace: ws, store: "workspace", refused: true},
		{name: "symlinked workspace", workspace: "workspace-alias", store: "workspace/new/snapshots", refused: true},
		{name: "symlinked store ancestor", workspace: ws, store: "workspace-alias/new/snapshots", refused: true},
		{name: "symlinked equal paths", workspace: ws, store: "workspace-alias", refused: true},
		{name: "symlinked parent", workspace: "parent-alias/workspace", store: "parent-alias/workspace/new/snapshots", refused: true},
		{name: "symlinked ancestor", workspace: ws, store: "parent-alias", refused: true},
		{name: "relative sibling with shared prefix", workspace: "workspace-alias", store: "workspace-store/nested"},
		{name: "absolute sibling", workspace: ws, store: filepath.Join(dir, "snapshots", "nested")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := manifest(t, dir)
			s, err := (snapshot.Adapter{Store: tt.store}).Begin(tt.workspace)
			if tt.refused {
				if s != nil || !isRefusal(err, cs.ReasonWorkspaceUnusable) {
					t.Fatalf("session %v, error %v", s, err)
				}
				assertManifest(t, dir, before)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			storePath, err := filepath.Abs(tt.store)
			if err != nil {
				t.Fatal(err)
			}
			want := manifest(t, ws)
			t.Chdir(ws)
			write(t, ws, "weather/view/main.go", "turn edit", 0o644)
			if got := changes(t, s); !slices.Equal(got, []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}}) {
				t.Fatalf("changes after changing directory: %v", got)
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, want)
			if entries, err := os.ReadDir(storePath); err != nil || len(entries) != 0 {
				t.Fatalf("store holds %v, err %v", entries, err)
			}
		})
	}
}

func TestSnapshotRefusesCaseAliasedStoreOverlap(t *testing.T) {
	dir := t.TempDir()
	writableOnCleanup(t, dir)
	mkdir(t, dir, "workspace/existing", 0o755)
	mkdir(t, dir, "storage/workspace", 0o755)
	info, err := os.Stat(filepath.Join(dir, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	alias, err := os.Stat(filepath.Join(dir, "WORKSPACE"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("requires a case-insensitive filesystem")
	}
	if err != nil || !os.SameFile(info, alias) {
		t.Fatalf("case alias: info %v, err %v", alias, err)
	}
	write(t, dir, "workspace/file", "baseline", 0o644)
	t.Chdir(dir)
	for _, tt := range []struct{ workspace, store string }{
		{workspace: "workspace", store: "WORKSPACE/new/deep/snapshots"},
		{workspace: "workspace", store: "WORKSPACE/existing"},
		{workspace: "workspace", store: "WORKSPACE"},
		{workspace: "WORKSPACE", store: "workspace/new/snapshots"},
		{workspace: "storage/workspace", store: "STORAGE"},
		{workspace: filepath.Join(dir, "workspace"), store: filepath.Join(dir, "WORKSPACE", "new", "snapshots")},
	} {
		t.Run(tt.workspace+"/"+tt.store, func(t *testing.T) {
			before := manifest(t, dir)
			s, err := (snapshot.Adapter{Store: tt.store}).Begin(tt.workspace)
			if s != nil || !isRefusal(err, cs.ReasonWorkspaceUnusable) {
				t.Fatalf("session %v, error %v", s, err)
			}
			assertManifest(t, dir, before)
		})
	}
}

func TestSnapshotBeginRefusesSocket(t *testing.T) {
	ws := t.TempDir()
	t.Chdir(ws)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: "socket", Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	store := t.TempDir()
	s, err := (snapshot.Adapter{Store: store}).Begin(ws)
	if s != nil || !isRefusal(err, cs.ReasonUnsupportedEntry) {
		t.Fatalf("session %v, error %v", s, err)
	}
	if entries, err := os.ReadDir(store); err != nil || len(entries) != 0 {
		t.Fatalf("refused begin left %v, err %v", entries, err)
	}
}

func TestSnapshotBeginRejectsInvalidStore(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, dir, "workspace", 0o755)
	write(t, dir, "file", "unchanged", 0o644)
	symlink(t, dir, "dangling", "missing")
	symlink(t, dir, "loop", "loop")
	t.Chdir(dir)
	for _, store := range []string{"", "file", "file/child", "dangling/child", "loop/child"} {
		t.Run("store="+store, func(t *testing.T) {
			before := manifest(t, dir)
			s, err := (snapshot.Adapter{Store: store}).Begin("workspace")
			if s != nil || err == nil {
				t.Fatalf("session %v, error %v", s, err)
			}
			assertManifest(t, dir, before)
		})
	}
}

func changes2(s cs.Session) error {
	_, err := s.Changes()
	return err
}

func isRefusal(err error, reason cs.Reason) bool {
	var refused *cs.RefusedError
	return errors.As(err, &refused) && refused.Reason == reason
}

// manifest describes entries under root by type, mode, and contents or link target,
// skipping excluded relative paths before reading their metadata or contents.
func manifest(t *testing.T, root string, exclude ...string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if slices.Contains(exclude, rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			m[rel] = fmt.Sprintf("symlink %v %s", info.Mode(), target)
		case d.IsDir():
			m[rel] = fmt.Sprintf("dir %v", info.Mode())
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			m[rel] = fmt.Sprintf("file %v %x", info.Mode(), sha256.Sum256(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func assertManifest(t *testing.T, root string, want map[string]string, exclude ...string) {
	t.Helper()
	got := manifest(t, root, exclude...)
	for _, p := range slices.Sorted(maps.Keys(want)) {
		if got[p] != want[p] {
			t.Errorf("%s: got %q, want %q", p, got[p], want[p])
		}
	}
	for _, p := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: unexpected %q", p, got[p])
		}
	}
}

// writableOnCleanup opens up read-only directories under root before t.TempDir removes it.
func writableOnCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() { makeWritable(t, root) })
}

func makeWritable(t *testing.T, root string) {
	t.Helper()
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o755)
		}
		return nil
	})
}

func mkdir(t *testing.T, root, rel string, mode fs.FileMode) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	chmod(t, root, rel, mode)
}

func write(t *testing.T, root, rel, data string, mode fs.FileMode) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.Remove(p)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	chmod(t, root, rel, mode)
}

func chmod(t *testing.T, root, rel string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(filepath.Join(root, rel), mode); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, root, rel, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, rel)); err != nil {
		t.Fatal(err)
	}
}

func removeAll(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(root, rel)); err != nil {
		t.Fatal(err)
	}
}
