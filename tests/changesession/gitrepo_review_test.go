package changesession_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// Undo removes every directory the turn created inside a folder, empty ones and everything in them included, as
// git clean -ffd does: a server directory left behind would make the registry build a server module from an empty tree.
// A created directory that holds a build artifact stays with the artifact, because Undo never removes one.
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
	artifact := manifest(t, ws)["clock/built/sub/view.wasm"]
	if artifact == "" {
		t.Fatal("Undo removed a build artifact")
	}
	want["clock/built"], want["clock/built/sub"], want["clock/built/sub/view.wasm"] = "dir", "dir", artifact
	assertManifest(t, ws, want)
}

// A turn that clones a repository into a widget, or initializes one there, is an ordinary turn: Changes reports it,
// Undo removes it as it removes any directory the turn created, and Keep records a clone the way git records a nested
// repository, as a gitlink, mode 160000, naming its checked-out commit.
func TestGitNestedRepositoryTheTurnCreated(t *testing.T) {
	lib := filepath.Join(t.TempDir(), "lib")
	mkdir(t, lib, "", 0o755)
	write(t, lib, "lib.go", "package lib\n", 0o644)
	gitAt(t, lib, "init", "--quiet")
	gitAt(t, lib, "add", "lib.go")
	gitAt(t, lib, "commit", "--quiet", "--message", "lib")
	nest := func(ws string) {
		mkdir(t, ws, "weather/vendor", 0o755)
		gitAt(t, filepath.Join(ws, "weather/vendor"), "clone", "--quiet", lib, "lib")
		mkdir(t, ws, "weather/scratch", 0o755)
		gitAt(t, filepath.Join(ws, "weather/scratch"), "init", "--quiet")
		write(t, ws, "weather/scratch/notes.md", "notes", 0o644)
		gitAt(t, filepath.Join(ws, "weather/scratch"), "add", "notes.md")
		gitAt(t, filepath.Join(ws, "weather/scratch"), "commit", "--quiet", "--message", "notes")
	}

	t.Run("undo", func(t *testing.T) {
		ws := t.TempDir()
		workspaceFixture(t, ws)
		want := manifest(t, ws)
		s := begin(t, ws)
		nest(ws)
		if got := changes(t, s); !slices.Equal(got, weatherUpdated()) {
			t.Fatalf("changes %v, want %v", got, weatherUpdated())
		}
		if err := s.Undo(); err != nil {
			t.Fatal(err)
		}
		assertManifest(t, ws, want)
	})

	t.Run("keep", func(t *testing.T) {
		ws := t.TempDir()
		workspaceFixture(t, ws)
		s := begin(t, ws)
		nest(ws)
		if err := s.Keep(); err != nil {
			t.Fatal(err)
		}
		libHead := gitAt(t, filepath.Join(ws, "weather/vendor/lib"), "rev-parse", "HEAD")
		if got := gitIn(t, ws, "weather", "ls-tree", "HEAD", "vendor/lib"); !strings.HasPrefix(got, "160000 commit "+strings.TrimSpace(libHead)+"\t") {
			t.Fatalf("vendor/lib recorded as %q, want a gitlink to %s", got, libHead)
		}
		if _, err := os.Lstat(filepath.Join(ws, "weather/vendor/lib/lib.go")); err != nil {
			t.Fatalf("Keep touched the clone: %v", err)
		}
	})
}

// gitAt runs git in dir with no user configuration and a fixed identity, and returns its output.
func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return string(out)
}
