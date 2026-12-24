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
	"strings"
	"syscall"
	"testing"

	cs "github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/gitrepo"
)

// workspaceFixture writes a workspace with two extensions, a layout, the SDK, instructions, recipes, and an empty extension.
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
	mkdir(t, root, "recipes/shared", 0o755)
	write(t, root, "recipes/shared/base.md", "# base\n", 0o444)
	chmod(t, root, "recipes/shared", 0o555)
	mkdir(t, root, "empty", 0o700)
}

func begin(t *testing.T, workspace string) cs.Session {
	t.Helper()
	s, err := gitrepo.Adapter{}.Begin(workspace)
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

func weatherUpdated() []cs.Change {
	return []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}}
}

func TestGitNoChange(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
}

// Every widget folder is its own repository, inside the folder.
func TestGitEachFolderHasItsOwnRepositoryInsideIt(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	begin(t, ws)
	for _, name := range []string{"weather", "clock", "layout", "recipes", "empty"} {
		if out := gitIn(t, ws, name, "rev-list", "--count", "HEAD"); out != "1\n" {
			t.Errorf("%s has %q commits", name, out)
		}
	}
	if _, err := os.Lstat(filepath.Join(ws, ".git")); err == nil {
		t.Error("the workspace itself got a repository")
	}
	if out := gitIn(t, ws, "weather", "ls-tree", "-r", "--name-only", "HEAD"); !strings.Contains(out, "view/main.go") || strings.Contains(out, "AGENTS") {
		t.Errorf("weather records:\n%s", out)
	}
}

// The SDK and the starter are host-owned and reseeded on every launch, so they are not extensions: they have no repository,
// Changes does not report them, Keep does not record them, and Undo leaves the turn's edits to them in place.
func TestGitHostOwnedFoldersAreNotExtensionFolders(t *testing.T) {
	for _, tc := range []string{"keep", "undo"} {
		t.Run(tc, func(t *testing.T) {
			ws := t.TempDir()
			writableOnCleanup(t, ws)
			mkdir(t, ws, "weather/view", 0o755)
			write(t, ws, "weather/view/main.go", "package main\n", 0o644)
			mkdir(t, ws, "sdk/view", 0o755)
			write(t, ws, "sdk/view/view.go", "package view\n", 0o644)
			mkdir(t, ws, "starter", 0o755)
			write(t, ws, "starter/main.go", "package main\n", 0o644)
			s := begin(t, ws)
			for _, name := range []string{"sdk", "starter"} {
				if _, err := os.Lstat(filepath.Join(ws, name, ".git")); err == nil {
					t.Fatalf("%s got a repository", name)
				}
			}
			write(t, ws, "weather/view/main.go", "package main // edited\n", 0o644)
			write(t, ws, "sdk/view/view.go", "package view // reseeded\n", 0o644)
			write(t, ws, "sdk/view/new.go", "package view\n", 0o644)
			write(t, ws, "starter/main.go", "package main // reseeded\n", 0o644)
			write(t, ws, "starter/new.go", "package main\n", 0o644)
			if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
				t.Fatalf("changes %v", got)
			}
			if tc == "keep" {
				if err := s.Keep(); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"sdk", "starter"} {
				if _, err := os.Lstat(filepath.Join(ws, name, ".git")); err == nil {
					t.Errorf("%s got a repository", name)
				}
			}
			if got, err := os.ReadFile(filepath.Join(ws, "sdk/view/view.go")); err != nil || string(got) != "package view // reseeded\n" {
				t.Errorf("sdk/view/view.go is %q, err %v", got, err)
			}
			for rel, want := range map[string]string{"starter/main.go": "package main // reseeded\n", "starter/new.go": "package main\n", "sdk/view/new.go": "package view\n"} {
				if got, err := os.ReadFile(filepath.Join(ws, rel)); err != nil || string(got) != want {
					t.Errorf("%s is %q, err %v", rel, got, err)
				}
			}
		})
	}
}

func TestGitEmptyWorkspace(t *testing.T) {
	ws := t.TempDir()
	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
	write(t, ws, "AGENTS.md", "x", 0o644)
	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "x", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(ws); err != nil || len(entries) != 0 {
		t.Fatalf("entries %v, err %v", entries, err)
	}
}

func TestGitClassifiesChanges(t *testing.T) {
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

func TestGitDetectsEveryKindOfEdit(t *testing.T) {
	edits := map[string]func(t *testing.T, ws string){
		"same size contents": func(t *testing.T, ws string) { write(t, ws, "weather/view/main.go", "package mian\n", 0o644) },
		"executable bit":     func(t *testing.T, ws string) { chmod(t, ws, "weather/view/main.go", 0o755) },
		"symlink target": func(t *testing.T, ws string) {
			removeAll(t, ws, "weather/latest")
			symlink(t, ws, "weather/latest", "run.sh")
		},
		"symlink to file": func(t *testing.T, ws string) {
			removeAll(t, ws, "weather/latest")
			write(t, ws, "weather/latest", "package main // server\n", 0o644)
		},
		"binary byte": func(t *testing.T, ws string) {
			write(t, ws, "weather/server/blob.bin", string([]byte{0, 1, 2, 0xff, 0xfe, 1}), 0o644)
		},
		"new file":     func(t *testing.T, ws string) { write(t, ws, "weather/view/new.go", "package main\n", 0o644) },
		"deleted file": func(t *testing.T, ws string) { removeAll(t, ws, "weather/view/main.go") },
		"renamed file": func(t *testing.T, ws string) {
			if err := os.Rename(filepath.Join(ws, "weather/view/main.go"), filepath.Join(ws, "weather/view/renamed.go")); err != nil {
				t.Fatal(err)
			}
		},
		"deleted symlink":  func(t *testing.T, ws string) { removeAll(t, ws, "weather/dangling") },
		"whole subtree":    func(t *testing.T, ws string) { removeAll(t, ws, "weather/server") },
		"new nested files": func(t *testing.T, ws string) { write(t, ws, "weather/server/deep.go", "x", 0o644) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			workspaceFixture(t, ws)
			before := manifest(t, ws)
			s := begin(t, ws)
			edit(t, ws)
			if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
				t.Fatalf("got %v", got)
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, before)
		})
	}
}

func TestGitReportsWorkspaceFileEdits(t *testing.T) {
	edits := map[string]struct {
		edit func(t *testing.T, ws string)
		want []cs.Change
	}{
		"edited": {
			func(t *testing.T, ws string) { write(t, ws, "AGENTS.md", "# edited\n", 0o644) },
			[]cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}},
		},
		"mode": {
			func(t *testing.T, ws string) { chmod(t, ws, "AGENTS.md", 0o600) },
			[]cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}},
		},
		"deleted": {
			func(t *testing.T, ws string) { removeAll(t, ws, "AGENTS.md") },
			[]cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindRemoved}},
		},
		"renamed": {
			func(t *testing.T, ws string) {
				if err := os.Rename(filepath.Join(ws, "AGENTS.md"), filepath.Join(ws, "notes.md")); err != nil {
					t.Fatal(err)
				}
			},
			[]cs.Change{
				{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindRemoved},
				{Surface: cs.SurfaceOther, Name: "notes.md", Kind: cs.KindCreated},
			},
		},
		"new": {
			func(t *testing.T, ws string) { write(t, ws, "notes.md", "x", 0o644) },
			[]cs.Change{{Surface: cs.SurfaceOther, Name: "notes.md", Kind: cs.KindCreated}},
		},
		"replaced by a symlink": {
			func(t *testing.T, ws string) {
				removeAll(t, ws, "AGENTS.md")
				symlink(t, ws, "AGENTS.md", "elsewhere.md")
			},
			[]cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}},
		},
		"replaced by a directory": {
			func(t *testing.T, ws string) {
				removeAll(t, ws, "AGENTS.md")
				mkdir(t, ws, "AGENTS.md", 0o755)
				write(t, ws, "AGENTS.md/inner.md", "x", 0o644)
			},
			[]cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}},
		},
	}
	for name, tt := range edits {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			workspaceFixture(t, ws)
			before := manifest(t, ws)
			s := begin(t, ws)
			tt.edit(t, ws)
			if got := changes(t, s); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v\nwant %v", got, tt.want)
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, before)
			if info, err := os.Stat(filepath.Join(ws, "AGENTS.md")); err != nil || info.Mode().Perm() != 0o644 {
				t.Fatalf("AGENTS.md after undo: %v, %v", info, err)
			}
		})
	}
}

// Renaming a folder removes the folder, and its .git goes with it: Undo cannot restore it, and says so.
func TestGitRenamedExtensionCannotBeRestoredAndSaysSo(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	before := manifest(t, ws)
	s := begin(t, ws)
	write(t, ws, "weather/view/main.go", "turn edit", 0o644)
	if err := os.Rename(filepath.Join(ws, "clock"), filepath.Join(ws, "timer")); err != nil {
		t.Fatal(err)
	}
	want := []cs.Change{
		{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved},
		{Surface: cs.SurfaceExtension, Name: "timer", Kind: cs.KindCreated},
		{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated},
	}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	err := s.Undo()
	if err == nil || isRefusal(err, cs.ReasonCompleted) || !strings.Contains(err.Error(), "clock") || !strings.Contains(err.Error(), ".git") {
		t.Fatalf("undo error %v, want one naming clock and its lost .git", err)
	}
	// Everything the history still covers is restored, and the session is over.
	if _, err := os.Lstat(filepath.Join(ws, "timer")); err == nil {
		t.Error("the folder the turn created survived")
	}
	delete(before, "clock")
	delete(before, "clock/view")
	delete(before, "clock/view/main.go")
	assertManifest(t, ws, before)
	if err := changes2(s); !isRefusal(err, cs.ReasonCompleted) {
		t.Fatalf("changes after undo: %v", err)
	}
}

func TestGitSymlinkEdits(t *testing.T) {
	for _, target := range []string{"server/main.go", "missing", "server", "latest", "external"} {
		for _, edit := range []string{"remove", "retarget", "replace with file", "unrelated file"} {
			t.Run(target+"/"+edit, func(t *testing.T) {
				t.Parallel()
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
				before := manifest(t, ws)
				s := begin(t, ws)
				if got := changes(t, s); len(got) != 0 {
					t.Fatalf("unchanged workspace: %v", got)
				}
				switch edit {
				case "remove":
					removeAll(t, ws, "weather/link")
				case "retarget":
					removeAll(t, ws, "weather/link")
					symlink(t, ws, "weather/link", "changed-target")
				case "replace with file":
					removeAll(t, ws, "weather/link")
					write(t, ws, "weather/link", "regular file", 0o600)
				case "unrelated file":
					write(t, ws, "weather/view/main.go", "turn edit", 0o644)
				}
				if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
					t.Fatalf("got %v", got)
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

// A top-level name that was a file or a symlink and becomes a folder is a created extension and Undo puts the entry back.
// One that was a folder and becomes a file or a symlink is a removed extension: its .git is gone.
func TestGitClassifiesExtensionTypeTransitions(t *testing.T) {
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
					err := s.Undo()
					if afterDir {
						if err != nil {
							t.Fatal(err)
						}
						assertManifest(t, ws, before)
						return
					}
					if err == nil || !strings.Contains(err.Error(), "weather") {
						t.Fatalf("undo of a removed folder: %v", err)
					}
				})
			}
		}
	}
}

func TestGitUndoOpensUnreadableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny access")
	}
	for _, locked := range []string{"", "weather", "weather/server", "weather/.git", "new/deep"} {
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

func TestGitChangesReportsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny access")
	}
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	chmod(t, ws, "weather/server", 0o000)
	// A directory git cannot read must not read as unchanged.
	if got, err := s.Changes(); err == nil {
		t.Fatalf("changes %v with an unreadable directory", got)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
}

// A folder's directory mode is part of what a turn can change, so it is reported and Undo puts it back.
func TestGitFolderModeChangesAreReportedAndUndone(t *testing.T) {
	for _, mode := range []fs.FileMode{0o755, 0o500, 0o000} {
		t.Run(fmt.Sprintf("%o", mode), func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			chmod(t, ws, "weather", 0o700)
			s := begin(t, ws)
			chmod(t, ws, "weather", mode)
			if mode&0o500 == 0o500 {
				if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
					t.Fatalf("mode change not reported: %v", got)
				}
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(filepath.Join(ws, "weather")); err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("weather mode %v, err %v", info.Mode().Perm(), err)
			}
		})
	}
}

// TestGitSpecialEntriesAreInvisible is the defined behavior for sockets, named pipes, and anything else that is not a file,
// a directory, or a symlink: git skips them, so Begin accepts a workspace that holds one, Changes never reports one,
// and Keep and Undo neither record, restore, nor remove one in a directory that existed at Begin, whether it was there at
// Begin or the turn created it.
func TestGitSpecialEntriesAreInvisible(t *testing.T) {
	for _, kind := range []string{"fifo", "socket"} {
		for _, place := range []string{"workspace root", "extension", "nested", "new extension"} {
			for _, when := range []string{"before begin", "during the turn"} {
				t.Run(kind+"/"+place+"/"+when, func(t *testing.T) {
					ws := t.TempDir()
					workspaceFixture(t, ws)
					target := map[string]string{
						"workspace root": "entry",
						"extension":      "weather/entry",
						"nested":         "weather/server/entry",
						"new extension":  "quota/entry",
					}[place]
					create := func() {
						if place == "new extension" {
							mkdir(t, ws, "quota", 0o755)
						}
						makeSpecial(t, ws, kind, target)
					}
					if when == "before begin" && place != "new extension" {
						create()
					}
					want := manifest(t, ws)
					s := begin(t, ws)
					if when == "during the turn" || place == "new extension" {
						create()
					}
					wantChanges := []cs.Change(nil)
					if place == "new extension" {
						wantChanges = []cs.Change{{Surface: cs.SurfaceExtension, Name: "quota", Kind: cs.KindCreated}}
					}
					if got := changes(t, s); !slices.Equal(got, wantChanges) {
						t.Fatalf("special entry reported: got %v, want %v", got, wantChanges)
					}

					// A real edit beside it is reported and undone; the special entry stays where it is.
					write(t, ws, "weather/view/main.go", "turn edit", 0o644)
					if err := s.Undo(); err != nil {
						t.Fatal(err)
					}
					if place == "new extension" {
						// The new extension holds only the special entry, so it is removed with the entry inside.
						if _, err := os.Lstat(filepath.Join(ws, "quota")); err == nil {
							t.Fatal("new extension survived Undo")
						}
						return
					}
					info, err := os.Lstat(filepath.Join(ws, target))
					if err != nil || info.Mode()&fs.ModeType == 0 {
						t.Fatalf("special entry after Undo: %v, err %v", info, err)
					}
					if kind == "fifo" && info.Mode()&fs.ModeNamedPipe == 0 || kind == "socket" && info.Mode()&fs.ModeSocket == 0 {
						t.Fatalf("special entry became %v", info.Mode())
					}
					delete(want, target)
					assertManifest(t, ws, want, target)
				})
			}
		}
	}
}

// Device nodes need root to create, so their behavior is pinned through the classification Begin applies to every
// top-level entry, with the real named pipe and socket tests above and below covering what git does inside a folder.
func TestGitRecordableModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fs.FileMode
		want bool
	}{
		{"file", 0o644, true},
		{"directory", fs.ModeDir | 0o755, true},
		{"symlink", fs.ModeSymlink | 0o777, true},
		{"fifo", fs.ModeNamedPipe | 0o600, false},
		{"socket", fs.ModeSocket | 0o600, false},
		{"block device", fs.ModeDevice | 0o600, false},
		{"character device", fs.ModeDevice | fs.ModeCharDevice | 0o600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := gitrepo.RecordableMode(tc.mode); got != tc.want {
				t.Fatalf("recordable %v, want %v", got, tc.want)
			}
		})
	}
}

// TestGitKeepDoesNotRecordSpecialEntries keeps a turn that created special entries beside real changes,
// and the next session's Undo leaves both the kept files and the entries alone.
func TestGitKeepDoesNotRecordSpecialEntries(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	makeSpecial(t, ws, "fifo", "weather/pipe")
	makeSpecial(t, ws, "socket", "weather/sock")
	write(t, ws, "weather/view/main.go", "kept", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	tracked := gitIn(t, ws, "weather", "ls-tree", "-r", "--name-only", "HEAD")
	if strings.Contains(tracked, "pipe") || strings.Contains(tracked, "sock") {
		t.Fatalf("special entry recorded:\n%s", tracked)
	}
	s = begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
	write(t, ws, "weather/view/main.go", "turn two", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "weather/view/main.go")); string(got) != "kept" {
		t.Fatalf("kept file %q", got)
	}
	for _, p := range []string{"weather/pipe", "weather/sock"} {
		if _, err := os.Lstat(filepath.Join(ws, p)); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

// A workspace the turn removed has no folders left: each .git went with its folder. Undo makes the workspace directory
// again, restores the top-level files it read, and says which folders it could not restore.
func TestGitUndoAfterTheWorkspaceIsRemoved(t *testing.T) {
	parent := t.TempDir()
	mkdir(t, parent, "workspace", 0o750)
	ws := filepath.Join(parent, "workspace")
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	makeWritable(t, ws)
	removeAll(t, parent, "workspace")
	for _, c := range changes(t, s) {
		if c.Kind != cs.KindRemoved {
			t.Fatalf("a removed workspace reports %v", c)
		}
	}
	err := s.Undo()
	if err == nil || !strings.Contains(err.Error(), "weather") {
		t.Fatalf("undo error %v, want one naming the folders it could not restore", err)
	}
	assertManifest(t, ws, map[string]string{".": "dir", "AGENTS.md": want["AGENTS.md"]})
}

// turn makes every kind of edit a turn can make to the fixture workspace that Undo can reverse.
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
	removeAll(t, ws, "clock/view")
	write(t, ws, "clock/view", "now a file\n", 0o644)
	removeAll(t, ws, "layout/main.go")
	mkdir(t, ws, "layout/main.go", 0o755)
	write(t, ws, "layout/main.go/inner.go", "package inner\n", 0o644)
	write(t, ws, "empty/new.go", "package empty\n", 0o644)
	removeAll(t, ws, "recipes/quota.md")
	chmod(t, ws, "recipes/shared", 0o755)
	write(t, ws, "recipes/shared/extra.md", "# extra\n", 0o644)
	chmod(t, ws, "recipes/shared", 0o555)
	mkdir(t, ws, "locked/deep", 0o755)
	write(t, ws, "locked/deep/file", "x", 0o444)
	chmod(t, ws, "locked/deep", 0o555)
	chmod(t, ws, "locked", 0o500)
	write(t, ws, "AGENTS.md", "", 0o600)
	write(t, ws, "notes.md", "new", 0o644)
	symlink(t, ws, "link.md", "notes.md")
}

func TestGitUndoRestoresWorkspace(t *testing.T) {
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

func TestGitUndoKeepsSymlinkedWorkspace(t *testing.T) {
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

// A .git the user keeps in a folder is used as it is. History on its own branch stays reachable, nothing of the user's
// configuration is read, and the turn's commits land on top.
func TestGitUserRepositoryInAFolderGetsNoSpecialHandling(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	weather := filepath.Join(ws, "weather")
	for _, args := range [][]string{
		{"init", "-q", "-b", "trunk"},
		{"add", "-A"},
		{"-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "mine"},
	} {
		if out, err := cleanGit(weather, args...); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write(t, ws, "weather/view/main.go", "edited by hand\n", 0o644)
	want := manifest(t, ws)
	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("hand edit reported as the turn's: %v", got)
	}
	write(t, ws, "weather/view/main.go", "turn edit", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
	if out := gitIn(t, ws, "weather", "log", "--format=%s"); !strings.HasSuffix(out, "mine\n") || !strings.Contains(out, "record state before turn") {
		t.Fatalf("history:\n%s", out)
	}
}

// Top-level entries named with a dot are recorded, reported, kept, and undone like any other entry. Only the host
// exclusions are skipped: the workspace's own .git, a .cache, and a .DS_Store are never reported, kept, or removed.
func TestGitDotEntriesUseOnlyTheHostExclusions(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	mkdir(t, ws, ".git/objects", 0o755)
	write(t, ws, ".git/HEAD", "ref: refs/heads/main\n", 0o644)
	write(t, ws, ".DS_Store", "finder", 0o644)
	mkdir(t, ws, ".claude", 0o755)
	write(t, ws, ".claude/settings.local.json", "{}", 0o644)
	write(t, ws, ".env", "original", 0o600)
	s := begin(t, ws)

	write(t, ws, ".git/HEAD", "ref: refs/heads/other\n", 0o644)
	mkdir(t, ws, ".cache/deep", 0o755)
	write(t, ws, ".cache/deep/entry", "cached", 0o644)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("excluded entries reported: %v", got)
	}
	mkdir(t, ws, ".hidden", 0o755)
	write(t, ws, ".hidden/file", "x", 0o644)
	write(t, ws, ".claude/settings.local.json", "{\"edited\":true}", 0o644)
	write(t, ws, ".env", "edited", 0o600)
	want := []cs.Change{
		{Surface: cs.SurfaceOther, Name: ".claude", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceOther, Name: ".env", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceOther, Name: ".hidden", Kind: cs.KindCreated},
	}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("dot entry changes: %v", got)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{".git/HEAD": "ref: refs/heads/other\n", ".cache/deep/entry": "cached", ".claude/settings.local.json": "{}", ".env": "original", ".DS_Store": "finder"} {
		if got, err := os.ReadFile(filepath.Join(ws, p)); err != nil || string(got) != want {
			t.Fatalf("%s after undo: %q, %v", p, got, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(ws, ".hidden")); !os.IsNotExist(err) {
		t.Fatalf("Undo retained a new dot directory: %v", err)
	}
	for _, p := range []string{".cache", ".git", ".git/objects"} {
		if _, err := os.Stat(filepath.Join(ws, p, ".git")); err == nil {
			t.Fatalf("%s got a repository", p)
		}
	}

	s = begin(t, ws)
	write(t, ws, ".claude/settings.local.json", "{\"kept\":true}", 0o644)
	mkdir(t, ws, ".hidden", 0o755)
	write(t, ws, ".hidden/file", "kept", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, ".cache", ".git")); err == nil {
		t.Fatal("Keep made a repository of .cache")
	}
	if got := gitIn(t, ws, ".claude", "show", "HEAD:settings.local.json"); got != "{\"kept\":true}" {
		t.Fatalf("Keep did not commit existing dot directory: %q", got)
	}
	if got := gitIn(t, ws, ".hidden", "show", "HEAD:file"); got != "kept" {
		t.Fatalf("Keep did not commit new dot directory: %q", got)
	}
}

// A failed Undo leaves the session open, and a retry finishes the job.
func TestGitUndoFailureRemainsRetryable(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	write(t, ws, "weather/view/main.go", "turn edit", 0o644)
	// git refuses to reset a repository another process holds the index of.
	write(t, ws, "weather/.git/index.lock", "", 0o644)
	if err := s.Undo(); err == nil || isRefusal(err, cs.ReasonCompleted) {
		t.Fatalf("undo with the index locked: %v", err)
	}
	if got := changes(t, s); len(got) == 0 {
		t.Fatal("session lost changes after the failure")
	}
	removeAll(t, ws, "weather/.git/index.lock")
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

func TestGitKeep(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	turn(t, ws)
	// A folder Keep makes a repository in has to be writable.
	chmod(t, ws, "locked", 0o700)
	want := manifest(t, ws)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)

	// The kept turn is a commit in each folder it touched, and the next session starts from it.
	log := gitIn(t, ws, "weather", "log", "--format=%an <%ae> %s")
	wantLog := "Daddy Menu <daddy-menu@localhost> daddy-menu: keep turn changes\nDaddy Menu <daddy-menu@localhost> daddy-menu: record state before turn\n"
	if log != wantLog {
		t.Fatalf("weather log:\n%s\nwant:\n%s", log, wantLog)
	}
	if out := gitIn(t, ws, "quota", "log", "--format=%s"); out != "daddy-menu: keep turn changes\n" {
		t.Fatalf("quota log %q", out)
	}
	s = begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes after keep: %v", got)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

func TestGitKeepWithNothingChangedAddsNoCommit(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if out := gitIn(t, ws, "weather", "rev-list", "--count", "HEAD"); out != "1\n" {
		t.Fatalf("weather commits %q", out)
	}
}

func TestGitUserEditsBetweenTurnsSurviveUndo(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	first := begin(t, ws)
	if err := first.Keep(); err != nil {
		t.Fatal(err)
	}
	// Edits made by hand, or by the seeder, between turns belong to the next turn's starting state.
	write(t, ws, "weather/view/main.go", "edited by hand\n", 0o644)
	write(t, ws, "AGENTS.md", "# seeded\n", 0o644)
	mkdir(t, ws, "mine/view", 0o755)
	write(t, ws, "mine/view/main.go", "mine", 0o644)
	want := manifest(t, ws)
	second := begin(t, ws)
	if got := changes(t, second); len(got) != 0 {
		t.Fatalf("hand edits reported as the turn's: %v", got)
	}
	turn(t, ws)
	if err := second.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

// A turn that deletes a widget folder takes its history with it. Undo restores every other folder, then reports
// plainly which it could not, and the session is over.
func TestGitUndoCannotRestoreAFolderTheTurnDeleted(t *testing.T) {
	tests := map[string]func(t *testing.T, ws string){
		"folder removed":       func(t *testing.T, ws string) { removeAll(t, ws, "weather") },
		"only the .git gone":   func(t *testing.T, ws string) { removeAll(t, ws, "weather/.git") },
		"folder replaced":      func(t *testing.T, ws string) { removeAll(t, ws, "weather"); write(t, ws, "weather", "file", 0o644) },
		"folder replaced link": func(t *testing.T, ws string) { removeAll(t, ws, "weather"); symlink(t, ws, "weather", "clock") },
	}
	for name, lose := range tests {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			s := begin(t, ws)
			write(t, ws, "clock/view/main.go", "turn edit", 0o644)
			write(t, ws, "AGENTS.md", "edited", 0o644)
			lose(t, ws)
			err := s.Undo()
			if err == nil || isRefusal(err, cs.ReasonCompleted) || !strings.Contains(err.Error(), "weather") || !strings.Contains(err.Error(), ".git") {
				t.Fatalf("undo error %v, want one naming weather and its lost .git", err)
			}
			if got, _ := os.ReadFile(filepath.Join(ws, "clock/view/main.go")); string(got) != "package main // clock\n" {
				t.Fatalf("clock was not restored: %q", got)
			}
			if got, _ := os.ReadFile(filepath.Join(ws, "AGENTS.md")); string(got) != "# workspace\n" {
				t.Fatalf("AGENTS.md was not restored: %q", got)
			}
			if err := changes2(s); !isRefusal(err, cs.ReasonCompleted) {
				t.Fatalf("changes after undo: %v", err)
			}
		})
	}
}

// Changes reports a folder that lost its .git, since it can no longer say what else changed inside.
func TestGitChangesReportsAFolderThatLostItsRepository(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	removeAll(t, ws, "weather/.git")
	if got := changes(t, s); len(got) != 1 || got[0].Name != "weather" {
		t.Fatalf("got %v", got)
	}
}

func TestGitKeepRemovedAndReplacedDirectories(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	removeAll(t, ws, "clock")
	removeAll(t, ws, "layout")
	write(t, ws, "layout", "now a file", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	want := manifest(t, ws)
	s = begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes after keep: %v", got)
	}
	// The recreated clock starts from what was on disk, not from the history of the folder that was removed.
	mkdir(t, ws, "clock/view", 0o755)
	write(t, ws, "clock/view/main.go", "reborn", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

// A Keep that commits some folders and fails on another leaves the session usable: a retry finishes, and Undo undoes
// the folders Keep already committed.
func TestGitPartialKeepRemainsRecoverable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires file permissions to deny access")
	}
	setup := func(t *testing.T) (string, cs.Session, map[string]string) {
		ws := t.TempDir()
		workspaceFixture(t, ws)
		want := manifest(t, ws)
		s := begin(t, ws)
		write(t, ws, "clock/view/main.go", "turn edit", 0o644)
		write(t, ws, "weather/view/secret.go", "unreadable", 0o000)
		if err := s.Keep(); err == nil || isRefusal(err, cs.ReasonCompleted) {
			t.Fatalf("keep with an unreadable file: %v", err)
		}
		if out := gitIn(t, ws, "clock", "log", "--format=%s"); !strings.HasPrefix(out, "daddy-menu: keep turn changes") {
			t.Fatalf("clock was not committed before the failure:\n%s", out)
		}
		return ws, s, want
	}
	t.Run("keep again", func(t *testing.T) {
		ws, s, _ := setup(t)
		chmod(t, ws, "weather/view/secret.go", 0o644)
		if err := s.Keep(); err != nil {
			t.Fatal(err)
		}
		if out := gitIn(t, ws, "weather", "ls-tree", "-r", "--name-only", "HEAD"); !strings.Contains(out, "view/secret.go") {
			t.Fatalf("weather:\n%s", out)
		}
		if out := gitIn(t, ws, "clock", "rev-list", "--count", "HEAD"); out != "2\n" {
			t.Fatalf("clock commits %q, want the one Keep made", out)
		}
	})
	t.Run("undo", func(t *testing.T) {
		ws, s, want := setup(t)
		chmod(t, ws, "weather/view/secret.go", 0o644)
		if err := s.Undo(); err != nil {
			t.Fatal(err)
		}
		assertManifest(t, ws, want)
	})
}

func TestGitRefusesAfterCompletion(t *testing.T) {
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

func TestGitRefusesWhenHeadMoved(t *testing.T) {
	moves := map[string]func(t *testing.T, ws string){
		"someone else committed": func(t *testing.T, ws string) {
			tree := strings.TrimSpace(gitIn(t, ws, "weather", "rev-parse", "HEAD^{tree}"))
			head := strings.TrimSpace(gitIn(t, ws, "weather", "rev-parse", "HEAD"))
			moved := strings.TrimSpace(gitIn(t, ws, "weather", "commit-tree", tree, "-p", head, "-m", "someone else"))
			gitIn(t, ws, "weather", "update-ref", "HEAD", moved)
		},
		"the repository was replaced": func(t *testing.T, ws string) {
			removeAll(t, ws, "weather/.git")
			if out, err := cleanGit(filepath.Join(ws, "weather"), "init", "-q"); err != nil {
				t.Fatalf("git init: %v: %s", err, out)
			}
		},
	}
	for move, do := range moves {
		for name, call := range map[string]func(cs.Session) error{"changes": changes2, "keep": cs.Session.Keep, "undo": cs.Session.Undo} {
			t.Run(move+"/"+name, func(t *testing.T) {
				ws := t.TempDir()
				workspaceFixture(t, ws)
				s := begin(t, ws)
				write(t, ws, "weather/view/main.go", "turn edit", 0o644)
				do(t, ws)
				after := manifest(t, ws)
				if err := call(s); !isRefusal(err, cs.ReasonHeadMoved) {
					t.Fatalf("with HEAD moved: %v", err)
				}
				assertManifest(t, ws, after)
			})
		}
	}
}

func TestGitBeginRefusals(t *testing.T) {
	dir := t.TempDir()
	writableOnCleanup(t, dir)
	write(t, dir, "file", "x", 0o644)
	mkdir(t, dir, "locked/ext", 0o755)
	write(t, dir, "locked/ext/secret", "x", 0o000)
	mkdir(t, dir, "readonly/ext", 0o755)
	chmod(t, dir, "readonly/ext", 0o555)
	tests := []struct{ name, workspace string }{
		{"missing", filepath.Join(dir, "missing")},
		{"not a directory", filepath.Join(dir, "file")},
	}
	if os.Geteuid() != 0 {
		tests = append(tests,
			struct{ name, workspace string }{"unreadable file", filepath.Join(dir, "locked")},
			struct{ name, workspace string }{"folder that cannot hold a repository", filepath.Join(dir, "readonly")})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := gitrepo.Adapter{}.Begin(tt.workspace)
			if !isRefusal(err, cs.ReasonWorkspaceUnusable) {
				t.Fatalf("session %v, err %v", s, err)
			}
		})
	}
}

// An empty path is no workspace. It must not mean the current directory, which no turn is meant to touch.
func TestGitEmptyWorkspacePathIsRefused(t *testing.T) {
	cwd := t.TempDir()
	write(t, cwd, "file", "x", 0o644)
	mkdir(t, cwd, "folder", 0o755)
	t.Chdir(cwd)
	s, err := gitrepo.Adapter{}.Begin("")
	if !isRefusal(err, cs.ReasonWorkspaceUnusable) {
		t.Fatalf("session %v, err %v", s, err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "folder", ".git")); err == nil {
		t.Fatal("the current directory was recorded")
	}
}

// TestGitWorksWithAnEmptyPath checks that an app launched with no PATH still finds the git macOS provides.
func TestGitWorksWithAnEmptyPath(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	before := manifest(t, ws)
	t.Setenv("PATH", "")
	s := begin(t, ws)
	write(t, ws, "weather/view/main.go", "turn edit", 0o644)
	if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
		t.Fatalf("got %v", got)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, before)
}

func TestGitIgnoresBuildArtifacts(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	write(t, ws, "weather/old.wasm", "before", 0o644)
	s := begin(t, ws)
	write(t, ws, "weather/old.wasm", "rebuilt", 0o644)
	write(t, ws, "weather/view.wasm", "built", 0o644)
	write(t, ws, "weather/server.test", "built", 0o755)
	mkdir(t, ws, "weather/.cache/deep", 0o755)
	write(t, ws, "weather/.cache/deep/entry", "cached", 0o644)
	write(t, ws, "weather/.DS_Store", "finder", 0o644)
	write(t, ws, "notes.wasm", "built", 0o644)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("build artifacts reported: %v", got)
	}
	write(t, ws, "weather/view/main.go", "edited", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	tracked := gitIn(t, ws, "weather", "ls-tree", "-r", "--name-only", "HEAD")
	for _, artifact := range []string{".wasm", ".test", ".cache", ".DS_Store"} {
		if strings.Contains(tracked, artifact) {
			t.Fatalf("%s recorded:\n%s", artifact, tracked)
		}
	}
	s = begin(t, ws)
	write(t, ws, "weather/view/main.go", "edited again", 0o644)
	write(t, ws, "weather/other.wasm", "built", 0o644)
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"weather/old.wasm", "weather/view.wasm", "weather/other.wasm", "weather/.cache/deep/entry", "weather/.DS_Store", "notes.wasm"} {
		if _, err := os.Lstat(filepath.Join(ws, p)); err != nil {
			t.Fatalf("Undo removed build artifact %s: %v", p, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "weather/view/main.go")); string(got) != "edited" {
		t.Fatalf("main.go %q", got)
	}
}

// A folder the turn creates is recorded by Keep like any other, artifacts excepted.
func TestGitKeepOfANewFolderIgnoresItsBuildArtifacts(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	s := begin(t, ws)
	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "quota", 0o644)
	write(t, ws, "quota/view.wasm", "built", 0o644)
	mkdir(t, ws, "quota/.cache", 0o755)
	write(t, ws, "quota/.cache/entry", "cached", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if tracked := gitIn(t, ws, "quota", "ls-tree", "-r", "--name-only", "HEAD"); tracked != "view/main.go\n" {
		t.Fatalf("quota records:\n%s", tracked)
	}
}

// Only the host decides what is an artifact. A .gitignore the workspace holds, before the turn or made by it, neither hides
// a source file from the turn's changes nor brings an artifact back.
func TestGitWorkspaceGitignoreHasNoSay(t *testing.T) {
	t.Run("made by the turn", func(t *testing.T) {
		ws := t.TempDir()
		workspaceFixture(t, ws)
		s := begin(t, ws)
		write(t, ws, "weather/.gitignore", "*\n!*.wasm\n!.cache/\n", 0o644)
		write(t, ws, "weather/view/extra.go", "package main\n", 0o644)
		write(t, ws, "weather/out.wasm", "built", 0o644)
		mkdir(t, ws, "weather/.cache", 0o755)
		write(t, ws, "weather/.cache/entry", "cached", 0o644)
		if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
			t.Fatalf("got %v", got)
		}
		if err := s.Undo(); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"weather/.gitignore", "weather/view/extra.go"} {
			if _, err := os.Lstat(filepath.Join(ws, p)); err == nil {
				t.Errorf("Undo left %s", p)
			}
		}
		for _, p := range []string{"weather/out.wasm", "weather/.cache/entry"} {
			if _, err := os.Lstat(filepath.Join(ws, p)); err != nil {
				t.Errorf("Undo removed the artifact %s: %v", p, err)
			}
		}
		if got, _ := os.ReadFile(filepath.Join(ws, "weather/view/main.go")); string(got) != "package main\n" {
			t.Errorf("main.go %q", got)
		}
	})
	t.Run("already there", func(t *testing.T) {
		ws := t.TempDir()
		workspaceFixture(t, ws)
		write(t, ws, ".gitignore", "*\n", 0o644)
		write(t, ws, "weather/.gitignore", "*\n!*.wasm\n!.cache/\n", 0o644)
		write(t, ws, "weather/old.wasm", "built", 0o644)
		mkdir(t, ws, "weather/.cache", 0o755)
		write(t, ws, "weather/.cache/entry", "cached", 0o644)
		s := begin(t, ws)
		write(t, ws, "weather/view/extra.go", "package main\n", 0o644)
		if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
			t.Fatalf("got %v", got)
		}
		if err := s.Keep(); err != nil {
			t.Fatal(err)
		}
		tracked := gitIn(t, ws, "weather", "ls-tree", "-r", "--name-only", "HEAD")
		if !strings.Contains(tracked, "view/extra.go") || !strings.Contains(tracked, "view/main.go") || strings.Contains(tracked, "wasm") || strings.Contains(tracked, ".cache") {
			t.Fatalf("weather records:\n%s", tracked)
		}
	})
}

// TestGitIgnoresUserGitConfiguration runs a session under a hostile git environment and a hostile repository in the folder:
// a hooks directory, a clean filter, forced signing, an identity, line-ending conversion, and a work tree that points elsewhere.
func TestGitIgnoresUserGitConfiguration(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "marker")
	hooks := filepath.Join(home, "hooks")
	mkdir(t, home, "hooks", 0o755)
	hook := "#!/bin/sh\necho \"$0\" >> " + marker + "\nexit 1\n"
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit", "prepare-commit-msg", "reference-transaction", "pre-auto-gc"} {
		write(t, hooks, name, hook, 0o755)
	}
	write(t, home, "filter.sh", "#!/bin/sh\necho filtered >> "+marker+"\ncat\n", 0o755)
	write(t, home, "gpg.sh", "#!/bin/sh\necho gpg >> "+marker+"\nexit 1\n", 0o755)
	write(t, home, "excludes", "*.go\n", 0o644)
	write(t, home, "attributes", "* text eol=crlf\n", 0o644)
	template := filepath.Join(home, "template")
	mkdir(t, template, "hooks", 0o755)
	write(t, template, "hooks/pre-commit", hook, 0o755)
	config := fmt.Sprintf(`[core]
	hooksPath = %s
	excludesFile = %s
	attributesFile = %s
	autocrlf = true
	fsmonitor = true
[filter "x"]
	clean = %s/filter.sh
	smudge = %s/filter.sh
	required = true
[commit]
	gpgsign = true
[gpg]
	program = %s/gpg.sh
[user]
	name = Someone Else
	email = someone@example.com
[init]
	templateDir = %s
	defaultBranch = other
[alias]
	add = !false
	status = !false
`, hooks, filepath.Join(home, "excludes"), filepath.Join(home, "attributes"), home, home, home, template)
	write(t, home, "gitconfig", config, 0o644)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", hooks)
	t.Setenv("GIT_AUTHOR_NAME", "Env Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "env@example.com")
	t.Setenv("GIT_INDEX_FILE", filepath.Join(home, "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(home, "objects"))

	// The workspace sits inside the user's own repository, whose files must stay as they were.
	parent := t.TempDir()
	userRepo := filepath.Join(parent, "repo")
	mkdir(t, parent, "repo", 0o755)
	if out, err := cleanGit(userRepo, "init", "-q"); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	write(t, userRepo, ".gitattributes", "* filter=x text eol=crlf\n", 0o644)
	ws := filepath.Join(userRepo, "extensions")
	mkdir(t, userRepo, "extensions", 0o755)
	workspaceFixture(t, ws)
	write(t, ws, "weather/.gitattributes", "* filter=x text eol=crlf ident\n", 0o644)
	write(t, ws, "weather/view/crlf.go", "one\r\ntwo\nthree\r\n", 0o644)
	write(t, ws, "weather/view/ident.go", "$Id$\n", 0o644)
	// The folder holds the user's own repository, set up to run hooks and filters, sign, and use another work tree.
	if out, err := cleanGit(filepath.Join(ws, "weather"), "init", "-q"); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	write(t, ws, "weather/.git/config", config+"[core]\n\tworktree = /nonexistent\n\tbare = true\n", 0o644)
	mkdir(t, ws, "weather/.git/hooks", 0o755)
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit", "reference-transaction"} {
		write(t, ws, "weather/.git/hooks/"+name, hook, 0o755)
	}
	userGit := manifest(t, filepath.Join(userRepo, ".git"))

	s := begin(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes before the turn: %v", got)
	}
	before := manifest(t, ws)
	write(t, ws, "weather/view/crlf.go", "four\r\nfive\n", 0o644)
	write(t, ws, "weather/view/main.go", "package edited // x\n", 0o644)
	if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
		t.Fatalf("got %v", got)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, before)

	s = begin(t, ws)
	write(t, ws, "weather/view/crlf.go", "kept\r\nlines\n", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "weather/view/crlf.go")); string(got) != "kept\r\nlines\n" {
		t.Fatalf("kept file converted: %q", got)
	}
	if out := gitIn(t, ws, "weather", "log", "--format=%an <%ae> / %cn <%ce>", "-1"); out != "Daddy Menu <daddy-menu@localhost> / Daddy Menu <daddy-menu@localhost>\n" {
		t.Fatalf("identity %q", out)
	}
	if out := gitIn(t, ws, "weather", "show", "HEAD:view/crlf.go"); out != "kept\r\nlines\n" {
		t.Fatalf("recorded bytes %q", out)
	}
	if out := gitIn(t, ws, "weather", "show", "HEAD:view/ident.go"); out != "$Id$\n" {
		t.Fatalf("ident expanded: %q", out)
	}
	if data, err := os.ReadFile(marker); err == nil {
		t.Fatalf("user hooks, filters, or signing ran:\n%s", data)
	}
	if got := manifest(t, filepath.Join(userRepo, ".git")); !maps.Equal(got, userGit) {
		t.Fatalf("the user's repository around the workspace changed")
	}
	if _, err := os.Stat(filepath.Join(ws, "clock", ".git", "hooks")); err == nil {
		t.Fatal("repository was created with hooks from a template")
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

// makeSpecial creates a named pipe or a socket at rel under root.
func makeSpecial(t *testing.T, root, kind, rel string) {
	t.Helper()
	if kind == "fifo" {
		if err := syscall.Mkfifo(filepath.Join(root, rel), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	// A socket path has a short length limit, so bind through a relative path from the entry's directory.
	t.Chdir(filepath.Join(root, filepath.Dir(rel)))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Base(rel), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

// cleanGit runs git in dir with no user configuration, for setting up or inspecting a repository the adapter must not have touched.
func cleanGit(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	return cmd.CombinedOutput()
}

// gitIn runs git against the repository inside one widget folder of ws and returns its output.
func gitIn(t *testing.T, ws, folder string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"--git-dir", filepath.Join(ws, folder, ".git")}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// manifest describes entries under root by type, link target, or contents and executable bit, which is everything the
// git adapter records and restores. Directory modes and permission bits other than the executable bit are not compared.
// The repository inside each top-level folder is the adapter's own, so it is left out. It skips excluded relative paths
// before reading their contents. Special entries are listed by type only.
func manifest(t *testing.T, root string, exclude ...string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if parts := strings.Split(rel, string(filepath.Separator)); len(parts) == 2 && parts[1] == ".git" && root == filepath.Dir(filepath.Dir(path)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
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
			m[rel] = "symlink " + target
		case d.IsDir():
			m[rel] = "dir"
		case !info.Mode().IsRegular():
			m[rel] = "special " + info.Mode().Type().String()
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			exec := "-"
			if info.Mode()&0o111 != 0 {
				exec = "x"
			}
			m[rel] = fmt.Sprintf("file %s %x", exec, sha256.Sum256(data))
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
		if slices.Contains(exclude, p) {
			continue
		}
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
