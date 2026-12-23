package changesession_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	cs "github.com/vicolby/daddy-menu/core/changesession"
)

func TestGitBeginComparisonIgnoresTheIndex(t *testing.T) {
	for _, staged := range []string{"edits", "restored edits", "restored deletion", "failed commit"} {
		t.Run(staged, func(t *testing.T) {
			ws := t.TempDir()
			workspaceFixture(t, ws)
			want := manifest(t, ws)
			s := begin(t, ws)
			base := gitIn(t, ws, "weather", "rev-parse", "HEAD")
			write(t, ws, "weather/view/main.go", "turn edit", 0o644)
			write(t, ws, "weather/view/new.go", "new", 0o644)
			removeAll(t, ws, "weather/run.sh")
			if staged == "failed commit" {
				write(t, ws, "weather/.git/refs/heads/main.lock", "", 0o644)
				if err := s.Keep(); err == nil {
					t.Fatal("Keep succeeded with the branch locked")
				}
				removeAll(t, ws, "weather/.git/refs/heads/main.lock")
			} else {
				gitIn(t, ws, "weather", "--work-tree="+filepath.Join(ws, "weather"), "add", "--all")
			}
			index := gitIn(t, ws, "weather", "ls-files", "--stage", "-z")
			if staged == "restored edits" || staged == "restored deletion" {
				write(t, ws, "weather/view/main.go", "package main\n", 0o644)
				write(t, ws, "weather/run.sh", "#!/bin/sh\n", 0o755)
				removeAll(t, ws, "weather/view/new.go")
				if staged == "restored deletion" {
					gitIn(t, ws, "weather", "update-index", "--force-remove", "view/main.go")
					index = gitIn(t, ws, "weather", "ls-files", "--stage", "-z")
				}
				if got := changes(t, s); len(got) != 0 {
					t.Fatalf("unchanged disk reported as changed: %v", got)
				}
			} else if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
				t.Fatalf("staged disk changes: %v", got)
			}
			if got := gitIn(t, ws, "weather", "ls-files", "--stage", "-z"); got != index {
				t.Fatal("Changes modified the repository index")
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			assertManifest(t, ws, want)
			if got := gitIn(t, ws, "weather", "rev-parse", "HEAD"); got != base {
				t.Fatalf("Undo HEAD %q, want %q", got, base)
			}
			if got := gitIn(t, ws, "weather", "diff", "--cached", "--name-only", "HEAD"); got != "" {
				t.Fatalf("Undo left staged changes: %s", got)
			}
		})
	}
}

func TestGitPartialKeepReportsBeginChanges(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	write(t, ws, "clock/view/main.go", "clock edit", 0o644)
	write(t, ws, "weather/view/main.go", "weather edit", 0o644)
	write(t, ws, "weather/.git/refs/heads/main.lock", "", 0o644)
	if err := s.Keep(); err == nil {
		t.Fatal("Keep succeeded with the branch locked")
	}
	removeAll(t, ws, "weather/.git/refs/heads/main.lock")
	if out := gitIn(t, ws, "clock", "rev-list", "--count", "HEAD"); out != "2\n" {
		t.Fatalf("clock was not committed: %q", out)
	}
	expected := []cs.Change{
		{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindUpdated},
		{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated},
	}
	if got := changes(t, s); !slices.Equal(got, expected) {
		t.Fatalf("changes after partial Keep: %v", got)
	}
	write(t, ws, "weather/.git/index.lock", "", 0o644)
	if err := s.Undo(); err == nil {
		t.Fatal("Undo succeeded with the index locked")
	}
	removeAll(t, ws, "weather/.git/index.lock")
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, ws, want)
}

func TestGitUndoRestoresWorkspaceFilesReplacedBySpecialEntries(t *testing.T) {
	for _, kind := range []string{"fifo", "socket"} {
		t.Run(kind, func(t *testing.T) {
			ws := t.TempDir()
			write(t, ws, "AGENTS.md", "original", 0o644)
			s := begin(t, ws)
			removeAll(t, ws, "AGENTS.md")
			makeSpecial(t, ws, kind, "AGENTS.md")
			done := make(chan error, 1)
			go func() { done <- s.Undo() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				fd, err := syscall.Open(filepath.Join(ws, "AGENTS.md"), syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
				if err == nil {
					syscall.Close(fd)
				}
				select {
				case <-done:
				case <-time.After(time.Second):
				}
				t.Fatal("Undo blocked reading a special file")
			}
			if got, err := os.ReadFile(filepath.Join(ws, "AGENTS.md")); err != nil || string(got) != "original" {
				t.Fatalf("restored instructions: %q, %v", got, err)
			}
		})
	}
}

func TestGitUndoRestoresWorkspaceRootMode(t *testing.T) {
	for _, mode := range []fs.FileMode{0o777, 0o500, 0o000} {
		t.Run(mode.String(), func(t *testing.T) {
			ws := t.TempDir()
			writableOnCleanup(t, ws)
			chmod(t, ws, "", 0o750)
			write(t, ws, "AGENTS.md", "original", 0o644)
			s := begin(t, ws)
			write(t, ws, "AGENTS.md", "edit", 0o644)
			chmod(t, ws, "", mode)
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(ws)
			if err != nil || info.Mode().Perm() != 0o750 {
				t.Fatalf("root permissions after Undo: %v, %v", info, err)
			}
		})
	}
}

// Undo removes every directory the turn created inside a folder, empty ones included, as git clean -d does: a server
// directory left behind would make the registry build a server module from an empty tree. A created directory that still
// holds a socket or a build artifact stays, because Undo touches neither.
func TestGitUndoRemovesDirectoriesTheTurnCreated(t *testing.T) {
	ws := t.TempDir()
	workspaceFixture(t, ws)
	want := manifest(t, ws)
	s := begin(t, ws)
	mkdir(t, ws, "clock/server/assets", 0o755)
	write(t, ws, "clock/server/main.go", "package main // server\n", 0o644)
	mkdir(t, ws, "clock/view/empty/deeper", 0o755)
	mkdir(t, ws, "empty/new", 0o755)
	mkdir(t, ws, "clock/built/sub", 0o755)
	write(t, ws, "clock/built/sub/view.wasm", "built", 0o644)
	write(t, ws, "clock/built/notes.md", "source", 0o644)
	mkdir(t, ws, "clock/sockets", 0o755)
	makeSpecial(t, ws, "socket", "clock/sockets/sock")
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"clock/built", "clock/built/sub", "clock/built/sub/view.wasm", "clock/sockets"} {
		if _, ok := want[p]; ok {
			t.Fatalf("%s existed at Begin", p)
		}
	}
	got := manifest(t, ws)
	for _, p := range []string{"clock/built", "clock/built/sub", "clock/built/sub/view.wasm", "clock/sockets"} {
		want[p] = got[p]
	}
	assertManifest(t, ws, want, "clock/sockets/sock")
	if info, err := os.Lstat(filepath.Join(ws, "clock/sockets/sock")); err != nil || info.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("socket after Undo: %v, err %v", info, err)
	}
	if got["clock/built/sub/view.wasm"] == "" {
		t.Fatal("Undo removed a build artifact")
	}
}
