package changesession_test

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	cs "github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/gitsession"
)

// runGit runs git in dir with an isolated identity and returns its trimmed output.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitFixture is the workspace fixture as a repository with one commit.
// The workspace is root itself, or the subdirectory sub of root when sub is set.
func gitFixture(t *testing.T, sub string) (root, workspace string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "init", "-q", "-b", "main")
	runGit(t, root, "config", "user.name", "t")
	runGit(t, root, "config", "user.email", "t@example.com")
	runGit(t, root, "config", "commit.gpgSign", "false")
	workspace = filepath.Join(root, sub)
	if sub != "" {
		mkdir(t, root, sub, 0o755)
		write(t, root, "outside.txt", "outside\n", 0o644)
	}
	trackedFixture(t, workspace)
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-q", "-m", "initial")
	return root, workspace
}

// trackedFixture writes the files git can hold: the workspace fixture without symlinks, empty directories, and special modes.
func trackedFixture(t *testing.T, ws string) {
	t.Helper()
	write(t, ws, "AGENTS.md", "# workspace\n", 0o644)
	for _, f := range []string{"weather/view/main.go", "weather/server/main.go", "clock/view/main.go", "layout/main.go", "sdk/view/view.go", "recipes/quota.md", "notes.txt"} {
		mkdir(t, ws, filepath.Dir(f), 0o755)
		write(t, ws, f, "original "+f+"\n", 0o644)
	}
}

func beginGit(t *testing.T, workspace string) cs.Session {
	t.Helper()
	s, err := gitsession.Adapter{}.Begin(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// worktree is the manifest of root without its .git entry.
func worktree(t *testing.T, root string) map[string]string {
	t.Helper()
	return manifest(t, root, ".git")
}

func TestWorktreeManifestExcludesGitMetadata(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires permissions to deny metadata access")
	}
	for _, directory := range []bool{false, true} {
		t.Run(fmt.Sprintf("directory=%t", directory), func(t *testing.T) {
			root := t.TempDir()
			trackedFixture(t, root)
			mkdir(t, root, "nested/.git", 0o755)
			write(t, root, "nested/.git/HEAD", "nested metadata\n", 0o644)
			want := manifest(t, root)
			if directory {
				mkdir(t, root, ".git/objects", 0o755)
				write(t, root, ".git/objects/maintenance.lock", "transient\n", 0o644)
				chmod(t, root, ".git", 0o000)
				t.Cleanup(func() { chmod(t, root, ".git", 0o755) })
			} else {
				write(t, root, ".git", "gitdir: elsewhere\n", 0o000)
			}
			if got := worktree(t, root); !maps.Equal(got, want) {
				t.Fatalf("worktree %v, want %v", got, want)
			}
			assertManifest(t, root, want, ".git")
		})
	}
}

func TestGitBeginRefusesDirtyTree(t *testing.T) {
	dirty := map[string]func(t *testing.T, root string){
		"modified tracked file": func(t *testing.T, root string) { write(t, root, "AGENTS.md", "edited\n", 0o644) },
		"untracked file":        func(t *testing.T, root string) { write(t, root, "scratch.txt", "x\n", 0o644) },
		"deleted tracked file":  func(t *testing.T, root string) { removeAll(t, root, ".daddy-menu/extensions/notes.txt") },
		"staged file": func(t *testing.T, root string) {
			write(t, root, "AGENTS.md", "edited\n", 0o644)
			runGit(t, root, "add", "AGENTS.md")
		},
		"change outside the workspace": func(t *testing.T, root string) { write(t, root, "outside.txt", "edited\n", 0o644) },
	}
	for name, edit := range dirty {
		t.Run(name, func(t *testing.T) {
			root, ws := gitFixture(t, ".daddy-menu/extensions")
			edit(t, root)
			before := worktree(t, root)
			_, err := gitsession.Adapter{}.Begin(ws)
			if !isRefusal(err, cs.ReasonDirtyTree) {
				t.Fatalf("err %v", err)
			}
			if !strings.Contains(err.Error(), "commit or stash") {
				t.Fatalf("message is not actionable: %q", err)
			}
			assertManifest(t, root, before, ".git")
		})
	}
}

func TestGitBeginRefusals(t *testing.T) {
	t.Run("not a repository", func(t *testing.T) {
		_, err := gitsession.Adapter{}.Begin(t.TempDir())
		if !isRefusal(err, cs.ReasonWorkspaceUnusable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("missing workspace", func(t *testing.T) {
		_, err := gitsession.Adapter{}.Begin(filepath.Join(t.TempDir(), "nowhere"))
		if !isRefusal(err, cs.ReasonWorkspaceUnusable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("workspace is a file", func(t *testing.T) {
		root, _ := gitFixture(t, "")
		_, err := gitsession.Adapter{}.Begin(filepath.Join(root, "AGENTS.md"))
		if !isRefusal(err, cs.ReasonWorkspaceUnusable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("no commits", func(t *testing.T) {
		root := t.TempDir()
		runGit(t, root, "init", "-q", "-b", "main")
		_, err := gitsession.Adapter{}.Begin(root)
		if !isRefusal(err, cs.ReasonWorkspaceUnusable) || !strings.Contains(err.Error(), "initial commit") {
			t.Fatalf("err %v", err)
		}
	})
}

func TestGitNoChange(t *testing.T) {
	_, ws := gitFixture(t, "")
	s := beginGit(t, ws)
	if got := changes(t, s); len(got) != 0 {
		t.Fatalf("changes %v", got)
	}
}

func TestGitChangesIgnoreRestoredIndexEdits(t *testing.T) {
	for _, sub := range []string{"", "ws"} {
		for _, path := range []string{"notes.txt", "weather/view/main.go"} {
			for _, edit := range []string{"contents", "mode", "deletion", "symlink"} {
				t.Run(sub+"/"+path+"/"+edit, func(t *testing.T) {
					root, ws := gitFixture(t, sub)
					original := "original " + path + "\n"
					if edit == "symlink" {
						removeAll(t, ws, path)
						symlink(t, ws, path, "original-target")
						runGit(t, root, "add", "-A")
						runGit(t, root, "commit", "-q", "-m", "symlink")
					}
					s := beginGit(t, ws)
					snapshot := begin(t, ws)
					switch edit {
					case "contents":
						write(t, ws, path, "staged edit\n", 0o644)
					case "mode":
						chmod(t, ws, path, 0o755)
					case "deletion":
						removeAll(t, ws, path)
					case "symlink":
						removeAll(t, ws, path)
						symlink(t, ws, path, "staged-target")
					}
					runGit(t, ws, "add", "-A", "--", path)
					if edit == "symlink" {
						removeAll(t, ws, path)
						symlink(t, ws, path, "original-target")
					} else {
						write(t, ws, path, original, 0o644)
						chmod(t, ws, path, 0o644)
					}
					if got := changes(t, snapshot); len(got) != 0 {
						t.Fatalf("snapshot changes %v", got)
					}
					if got := changes(t, s); len(got) != 0 {
						t.Fatalf("git changes %v", got)
					}
					write(t, ws, "weather/server/main.go", "real edit\n", 0o644)
					if got, want := changes(t, s), changes(t, snapshot); !slices.Equal(got, want) {
						t.Fatalf("git changes %v, snapshot changes %v", got, want)
					}
				})
			}
		}
	}
}

func TestGitKeepUsesRecordedRepository(t *testing.T) {
	for _, edit := range []string{"nested repository", "removed workspace", "staged workspace removal"} {
		t.Run(edit, func(t *testing.T) {
			root, ws := gitFixture(t, "work [x]")
			base := runGit(t, root, "rev-parse", "HEAD")
			s := beginGit(t, ws)
			write(t, root, "outside.txt", "outside edit\n", 0o644)
			runGit(t, root, "add", "outside.txt")
			if edit == "nested repository" {
				runGit(t, ws, "init", "-q", "-b", "main")
				runGit(t, ws, "add", "-A")
				runGit(t, ws, "commit", "-q", "-m", "nested initial")
				write(t, ws, "notes.txt", "kept edit\n", 0o644)
			} else if edit == "staged workspace removal" {
				runGit(t, root, "rm", "-r", "--", "work [x]")
			} else {
				removeAll(t, root, "work [x]")
			}
			if err := s.Keep(); err != nil {
				t.Fatal(err)
			}
			if parent := runGit(t, root, "rev-parse", "HEAD^"); parent != base {
				t.Fatalf("HEAD^ %s, want %s", parent, base)
			}
			if got := runGit(t, root, "status", "--porcelain", "--", "work [x]"); got != "" {
				t.Fatalf("workspace changes remain: %s", got)
			}
			if got := runGit(t, root, "show", "HEAD:outside.txt"); got != "outside" {
				t.Fatalf("committed outside edit: %s", got)
			}
			if got := runGit(t, root, "diff", "--cached", "--name-only"); got != "outside.txt" {
				t.Fatalf("outside index changed: %s", got)
			}
		})
	}
}

func TestGitKeepCommitsStagedRootDeletion(t *testing.T) {
	root, ws := gitFixture(t, "")
	base := runGit(t, root, "rev-parse", "HEAD")
	s := beginGit(t, ws)
	runGit(t, root, "rm", "-r", "--", ".")
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, root, "rev-parse", "HEAD^"); got != base {
		t.Fatalf("HEAD^ %s, want %s", got, base)
	}
	if got := runGit(t, root, "ls-tree", "HEAD"); got != "" {
		t.Fatalf("committed files remain: %s", got)
	}
	if got := runGit(t, root, "status", "--porcelain"); got != "" {
		t.Fatalf("uncommitted changes remain: %s", got)
	}
}

func TestGitChangesUseCheckoutRepresentation(t *testing.T) {
	for _, sub := range []string{"", "ws"} {
		for _, path := range []string{"notes.txt", "weather/view/main.go"} {
			for _, representation := range []string{"crlf", "ident", "emulated symlink", "ignored executable bit"} {
				t.Run(sub+"/"+path+"/"+representation, func(t *testing.T) {
					root, ws := gitFixture(t, sub)
					var stored, checkout string
					switch representation {
					case "crlf":
						write(t, ws, ".gitattributes", "* text eol=crlf\n", 0o644)
						stored, checkout = "original\n", "original\r\n"
					case "ident":
						write(t, ws, ".gitattributes", "* ident\n", 0o644)
						stored = "$Id$\n"
					case "emulated symlink":
						removeAll(t, ws, path)
						symlink(t, ws, path, "original-target")
					case "ignored executable bit":
						runGit(t, root, "config", "core.fileMode", "false")
						stored, checkout = "original\n", "original\n"
					}
					if representation != "emulated symlink" {
						write(t, ws, path, stored, 0o644)
					}
					runGit(t, root, "add", "-A")
					runGit(t, root, "commit", "-q", "-m", "checkout representation")
					if representation == "ident" {
						oid := runGit(t, ws, "rev-parse", "HEAD:./"+path)
						checkout = "$Id: " + oid + " $\n"
					}
					if representation == "emulated symlink" {
						runGit(t, root, "config", "core.symlinks", "false")
						checkout = "original-target"
					}
					removeAll(t, ws, path)
					runGit(t, ws, "checkout", "--", path)
					if got, err := os.ReadFile(filepath.Join(ws, path)); err != nil || string(got) != checkout {
						t.Fatalf("checkout %q, want %q: %v", got, checkout, err)
					}
					s := beginGit(t, ws)
					snapshot := begin(t, ws)
					write(t, ws, path, "staged\n", 0o644)
					runGit(t, ws, "add", "--", path)
					write(t, ws, path, checkout, 0o644)
					if representation == "ignored executable bit" {
						chmod(t, ws, path, 0o755)
					}
					if got := changes(t, s); len(got) != 0 {
						t.Fatalf("restored checkout changes %v", got)
					}
					if representation != "ignored executable bit" {
						if got := changes(t, snapshot); len(got) != 0 {
							t.Fatalf("snapshot changes %v", got)
						}
					}
					write(t, ws, path, "real edit\n", 0o644)
					if got, want := changes(t, s), changes(t, snapshot); !slices.Equal(got, want) {
						t.Fatalf("git changes %v, snapshot changes %v", got, want)
					}
				})
			}
		}
	}
}

// A file committed together with its eol or ident attribute stays in its stored form on disk until it is checked out again.
func TestGitChangesIgnoreCleanFilesNotYetSmudged(t *testing.T) {
	for _, sub := range []string{"", "ws"} {
		for _, attribute := range []struct{ name, attributes, stored string }{
			{"crlf", "* text eol=crlf\n", "original\n"},
			{"ident", "* ident\n", "$Id$\n"},
		} {
			t.Run(sub+"/"+attribute.name, func(t *testing.T) {
				root, ws := gitFixture(t, sub)
				write(t, ws, ".gitattributes", attribute.attributes, 0o644)
				write(t, ws, "notes.txt", attribute.stored, 0o644)
				runGit(t, root, "add", "-A")
				runGit(t, root, "commit", "-q", "-m", "attribute added with the file")

				s := beginGit(t, ws)
				if got := changes(t, s); len(got) != 0 {
					t.Fatalf("clean tree changes %v", got)
				}
				write(t, ws, "notes.txt", "staged\n", 0o644)
				runGit(t, ws, "add", "--", "notes.txt")
				write(t, ws, "notes.txt", attribute.stored, 0o644)
				if got := changes(t, s); len(got) != 0 {
					t.Fatalf("restored file changes %v", got)
				}
				write(t, ws, "notes.txt", "real edit\n", 0o644)
				want := []cs.Change{{Surface: cs.SurfaceOther, Name: "notes.txt", Kind: cs.KindUpdated}}
				if got := changes(t, s); !slices.Equal(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
			})
		}
	}
}

func TestGitChangesIgnoreRevertedRenamesAndAdditions(t *testing.T) {
	for _, edit := range []string{"addition", "rename within workspace", "rename outside workspace"} {
		t.Run(edit, func(t *testing.T) {
			root, ws := gitFixture(t, "ws")
			s := beginGit(t, ws)
			snapshot := begin(t, ws)
			if edit == "addition" {
				write(t, ws, "scratch.txt", "added\n", 0o644)
				runGit(t, ws, "add", "scratch.txt")
				removeAll(t, ws, "scratch.txt")
			} else {
				dest := "ws/renamed.txt"
				if edit == "rename outside workspace" {
					dest = "renamed.txt"
				}
				runGit(t, root, "mv", "ws/notes.txt", dest)
				if err := os.Rename(filepath.Join(root, dest), filepath.Join(ws, "notes.txt")); err != nil {
					t.Fatal(err)
				}
			}
			if got := changes(t, snapshot); len(got) != 0 {
				t.Fatalf("snapshot changes %v", got)
			}
			if got := changes(t, s); len(got) != 0 {
				t.Fatalf("git changes %v", got)
			}
		})
	}
}

func TestGitUndoRestoresTrackedAndUntracked(t *testing.T) {
	root, ws := gitFixture(t, "")
	want := worktree(t, root)
	s := beginGit(t, ws)

	write(t, ws, "weather/view/main.go", "edited\n", 0o644)
	removeAll(t, ws, "clock")
	write(t, ws, "recipes/quota.md", "staged edit\n", 0o644)
	runGit(t, root, "add", "recipes/quota.md")
	runGit(t, root, "mv", "layout/main.go", "layout/moved.go")
	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "new\n", 0o644)
	write(t, ws, "scratch.txt", "new\n", 0o644)
	chmod(t, ws, "AGENTS.md", 0o755)
	if got := changes(t, s); len(got) == 0 {
		t.Fatal("no changes reported")
	}

	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, root, want, ".git")
	if out := runGit(t, root, "status", "--porcelain"); out != "" {
		t.Fatalf("status after undo:\n%s", out)
	}
}

func TestGitUndoRestoresWholeRepositoryFromSubdirectory(t *testing.T) {
	root, ws := gitFixture(t, ".daddy-menu/extensions")
	want := worktree(t, root)
	s := beginGit(t, ws)

	write(t, root, "outside.txt", "edited\n", 0o644)
	write(t, root, "stray.txt", "new\n", 0o644)
	write(t, ws, "weather/view/main.go", "edited\n", 0o644)

	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	assertManifest(t, root, want, ".git")
}

func TestGitKeepCommitsWorkspaceChanges(t *testing.T) {
	root, ws := gitFixture(t, ".daddy-menu/extensions")
	base := runGit(t, root, "rev-parse", "HEAD")
	s := beginGit(t, ws)

	write(t, ws, "weather/view/main.go", "edited\n", 0o644)
	mkdir(t, ws, "quota/view", 0o755)
	write(t, ws, "quota/view/main.go", "new\n", 0o644)
	removeAll(t, ws, "clock")
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}

	if parent := runGit(t, root, "rev-parse", "HEAD^"); parent != base {
		t.Fatalf("HEAD^ %s, want %s", parent, base)
	}
	if out := runGit(t, root, "status", "--porcelain"); out != "" {
		t.Fatalf("status after keep:\n%s", out)
	}
	files := runGit(t, root, "show", "--name-status", "--format=", "HEAD")
	for _, want := range []string{
		"M\t.daddy-menu/extensions/weather/view/main.go",
		"A\t.daddy-menu/extensions/quota/view/main.go",
		"D\t.daddy-menu/extensions/clock/view/main.go",
	} {
		if !strings.Contains(files, want) {
			t.Errorf("commit lacks %q:\n%s", want, files)
		}
	}
}

func TestGitKeepWithoutChangesMakesNoCommit(t *testing.T) {
	root, ws := gitFixture(t, "")
	base := runGit(t, root, "rev-parse", "HEAD")
	s := beginGit(t, ws)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if head := runGit(t, root, "rev-parse", "HEAD"); head != base {
		t.Fatalf("HEAD moved to %s", head)
	}
	if err := s.Keep(); !isRefusal(err, cs.ReasonCompleted) {
		t.Fatalf("second keep: %v", err)
	}
}

func TestGitKeepUsesFixtureIdentity(t *testing.T) {
	root, ws := gitFixture(t, "")
	runGit(t, root, "config", "user.useConfigOnly", "true")
	s := beginGit(t, ws)
	write(t, ws, "notes.txt", "kept\n", 0o644)
	if err := s.Keep(); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, root, "show", "-s", "--format=%an <%ae>|%cn <%ce>"); got != "t <t@example.com>|t <t@example.com>" {
		t.Fatalf("commit identity %q", got)
	}
}

func TestGitKeepFailureLeavesSessionOpen(t *testing.T) {
	root, ws := gitFixture(t, "")
	hook := filepath.Join(root, ".git/hooks/pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := beginGit(t, ws)
	write(t, ws, "AGENTS.md", "edited\n", 0o644)
	if err := s.Keep(); err == nil || isRefusal(err, cs.ReasonCompleted) {
		t.Fatalf("keep: %v", err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(); err != nil {
		t.Fatalf("retry keep: %v", err)
	}
}

func TestGitRefusesWhenHeadMoved(t *testing.T) {
	moves := map[string]func(t *testing.T, root string){
		"new commit": func(t *testing.T, root string) {
			write(t, root, "AGENTS.md", "committed by someone else\n", 0o644)
			runGit(t, root, "commit", "-q", "-am", "elsewhere")
		},
		"amend": func(t *testing.T, root string) { runGit(t, root, "commit", "-q", "--amend", "-m", "reworded") },
		"checkout": func(t *testing.T, root string) {
			runGit(t, root, "checkout", "-q", "-b", "other")
			write(t, root, "AGENTS.md", "on other\n", 0o644)
			runGit(t, root, "commit", "-q", "-am", "other")
			runGit(t, root, "checkout", "-q", "main")
			runGit(t, root, "reset", "-q", "--hard", "other")
		},
	}
	for name, move := range moves {
		for op, call := range map[string]func(cs.Session) error{
			"keep":    cs.Session.Keep,
			"undo":    cs.Session.Undo,
			"changes": changes2,
		} {
			t.Run(name+"/"+op, func(t *testing.T) {
				root, ws := gitFixture(t, "")
				s := beginGit(t, ws)
				move(t, root)
				write(t, ws, "scratch.txt", "turn output\n", 0o644)
				head := runGit(t, root, "rev-parse", "HEAD")
				before := worktree(t, root)

				if err := call(s); !isRefusal(err, cs.ReasonHeadMoved) {
					t.Fatalf("err %v", err)
				}
				if got := runGit(t, root, "rev-parse", "HEAD"); got != head {
					t.Fatalf("HEAD changed to %s", got)
				}
				assertManifest(t, root, before, ".git")
			})
		}
	}
}

func TestGitRefusesAfterCompletion(t *testing.T) {
	for _, finish := range []string{"keep", "undo"} {
		t.Run(finish, func(t *testing.T) {
			root, ws := gitFixture(t, "")
			s := beginGit(t, ws)
			write(t, ws, "AGENTS.md", "edited\n", 0o644)
			var err error
			if finish == "keep" {
				err = s.Keep()
			} else {
				err = s.Undo()
			}
			if err != nil {
				t.Fatal(err)
			}
			write(t, ws, "scratch.txt", "after completion\n", 0o644)
			before := worktree(t, root)
			head := runGit(t, root, "rev-parse", "HEAD")

			if err := s.Keep(); !isRefusal(err, cs.ReasonCompleted) {
				t.Fatalf("keep: %v", err)
			}
			if err := s.Undo(); !isRefusal(err, cs.ReasonCompleted) {
				t.Fatalf("undo: %v", err)
			}
			if err := changes2(s); !isRefusal(err, cs.ReasonCompleted) {
				t.Fatalf("changes: %v", err)
			}
			if got := runGit(t, root, "rev-parse", "HEAD"); got != head {
				t.Fatalf("HEAD changed to %s", got)
			}
			assertManifest(t, root, before, ".git")
		})
	}
}

func TestGitWorkspaceInSubdirectoryClassifiesOnlyWorkspacePaths(t *testing.T) {
	root, ws := gitFixture(t, ".daddy-menu/extensions")
	s := beginGit(t, ws)

	write(t, root, "outside.txt", "edited\n", 0o644)
	mkdir(t, root, "src", 0o755)
	write(t, root, "src/main.go", "package main\n", 0o644)
	write(t, ws, "weather/view/main.go", "edited\n", 0o644)
	if got, want := changes(t, s), []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	write(t, root, "src/main.go", "package main // two\n", 0o644)
	if got := changes(t, s); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestGitWorkspaceDirectoryThroughSymlink(t *testing.T) {
	root, ws := gitFixture(t, "work")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	s := beginGit(t, link)
	write(t, ws, "AGENTS.md", "edited\n", 0o644)
	want := []cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
	if out := runGit(t, root, "status", "--porcelain"); out != "" {
		t.Fatalf("status:\n%s", out)
	}
}

func TestGitRenamesClassifyByDestination(t *testing.T) {
	tests := []struct {
		name string
		mv   [2]string
		sub  string
		want []cs.Change
	}{
		{
			name: "between extensions",
			mv:   [2]string{"weather/view/main.go", "clock/view/moved.go"},
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindUpdated}},
		},
		{
			name: "into a new extension",
			mv:   [2]string{"weather/view/main.go", "quota/view/main.go"},
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "quota", Kind: cs.KindCreated}},
		},
		{
			name: "top-level file",
			mv:   [2]string{"notes.txt", "renamed.txt"},
			want: []cs.Change{{Surface: cs.SurfaceOther, Name: "renamed.txt", Kind: cs.KindCreated}},
		},
		{
			name: "within a subdirectory workspace",
			sub:  "ws",
			mv:   [2]string{"weather/view/main.go", "clock/view/moved.go"},
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindUpdated}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, ws := gitFixture(t, tt.sub)
			s := beginGit(t, ws)
			mkdir(t, ws, filepath.Dir(tt.mv[1]), 0o755)
			runGit(t, ws, "mv", tt.mv[0], tt.mv[1])
			if got := changes(t, s); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			if err := s.Undo(); err != nil {
				t.Fatal(err)
			}
			if out := runGit(t, root, "status", "--porcelain"); out != "" {
				t.Fatalf("status:\n%s", out)
			}
		})
	}
}

func TestGitRenameOutOfWorkspaceReportsTheSource(t *testing.T) {
	root, ws := gitFixture(t, "ws")
	s := beginGit(t, ws)
	runGit(t, root, "mv", "ws/clock/view/main.go", "outside-moved.go")
	removeAll(t, ws, "clock")
	want := []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved}}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGitDeletedRenameDestinationReportsTheSource(t *testing.T) {
	cases := []struct {
		name   string
		from   string
		to     string
		remove string
		want   []cs.Change
	}{
		{
			name: "top-level file", from: "notes.txt", to: "renamed.txt",
			want: []cs.Change{{Surface: cs.SurfaceOther, Name: "notes.txt", Kind: cs.KindRemoved}},
		},
		{
			name: "same surface", from: "weather/view/main.go", to: "weather/server/moved.go",
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}},
		},
		{
			name: "between surfaces", from: "weather/view/main.go", to: "clock/view/moved.go",
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}},
		},
		{
			name: "removed source surface", from: "clock/view/main.go", to: "weather/view/moved.go", remove: "clock",
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved}},
		},
	}
	for _, sub := range []string{"", "ws"} {
		for _, tt := range cases {
			t.Run(sub+"/"+tt.name, func(t *testing.T) {
				_, ws := gitFixture(t, sub)
				s := beginGit(t, ws)
				snapshot := begin(t, ws)
				runGit(t, ws, "mv", tt.from, tt.to)
				removeAll(t, ws, tt.to)
				if tt.remove != "" {
					removeAll(t, ws, tt.remove)
				}
				if got := changes(t, s); !slices.Equal(got, tt.want) {
					t.Fatalf("git changes %v, want %v", got, tt.want)
				}
				if got := changes(t, snapshot); !slices.Equal(got, tt.want) {
					t.Fatalf("snapshot changes %v, want %v", got, tt.want)
				}
			})
		}
	}
	for _, into := range []bool{false, true} {
		t.Run(fmt.Sprintf("across boundary/into=%t", into), func(t *testing.T) {
			root, ws := gitFixture(t, "ws")
			s := beginGit(t, ws)
			from, to := "ws/notes.txt", "moved.txt"
			want := []cs.Change{{Surface: cs.SurfaceOther, Name: "notes.txt", Kind: cs.KindRemoved}}
			if into {
				from, to = "outside.txt", "ws/moved.txt"
				want = nil
			}
			runGit(t, root, "mv", from, to)
			removeAll(t, root, to)
			if got := changes(t, s); !slices.Equal(got, want) {
				t.Fatalf("changes %v, want %v", got, want)
			}
		})
	}
}

func TestGitChangesCostDoesNotGrowWithinConfirmedSurface(t *testing.T) {
	root, ws := gitFixture(t, "")
	for i := range 32 {
		write(t, ws, fmt.Sprintf("sdk/view/file%02d.go", i), "original\n", 0o644)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-q", "-m", "sdk files")
	s := beginGit(t, ws)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "commands")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nprintf '%s\\n' \"$1\" >> \"$DADDY_MENU_TEST_COMMAND_LOG\"\nexec \"$DADDY_MENU_TEST_REAL_GIT\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DADDY_MENU_TEST_REAL_GIT", realGit)
	t.Setenv("DADDY_MENU_TEST_COMMAND_LOG", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var singleCount int
	for _, count := range []int{1, 32} {
		for i := range count {
			write(t, ws, fmt.Sprintf("sdk/view/file%02d.go", i), "edited\n", 0o644)
		}
		if err := os.WriteFile(log, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got, want := changes(t, s), []cs.Change{{Surface: cs.SurfaceSDK, Name: "sdk", Kind: cs.KindUpdated}}; !slices.Equal(got, want) {
			t.Fatalf("changes %v, want %v", got, want)
		}
		commands, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		calls := len(strings.Fields(string(commands)))
		if calls == 0 {
			t.Fatal("no git commands recorded")
		}
		if count == 1 {
			singleCount = calls
		} else if calls > singleCount {
			t.Fatalf("git invocations grew from %d to %d within one surface", singleCount, calls)
		}
	}
}

func TestGitPathsWithSpecialCharacters(t *testing.T) {
	_, ws := gitFixture(t, "")
	s := beginGit(t, ws)
	mkdir(t, ws, "we ather/view", 0o755)
	write(t, ws, "we ather/view/m\u00e4in.go", "x\n", 0o644)
	write(t, ws, "*.txt", "x\n", 0o644)
	want := []cs.Change{
		{Surface: cs.SurfaceExtension, Name: "we ather", Kind: cs.KindCreated},
		{Surface: cs.SurfaceOther, Name: "*.txt", Kind: cs.KindCreated},
	}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if err := s.Undo(); err != nil {
		t.Fatal(err)
	}
}

func TestGitIgnoresInheritedRepositoryEnvironment(t *testing.T) {
	_, ws := gitFixture(t, "")
	other, _ := gitFixture(t, "")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	s := beginGit(t, ws)
	write(t, ws, "AGENTS.md", "edited\n", 0o644)
	want := []cs.Change{{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated}}
	if got := changes(t, s); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// classificationCases are turns whose reported changes must not depend on the adapter.
var classificationCases = []struct {
	name string
	turn func(t *testing.T, ws string)
	want []cs.Change
}{
	{
		name: "nothing",
		turn: func(t *testing.T, ws string) {},
		want: []cs.Change{},
	},
	{
		name: "created extension",
		turn: func(t *testing.T, ws string) {
			mkdir(t, ws, "quota/view", 0o755)
			write(t, ws, "quota/view/main.go", "new\n", 0o644)
		},
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "quota", Kind: cs.KindCreated}},
	},
	{
		name: "updated extension",
		turn: func(t *testing.T, ws string) { write(t, ws, "weather/view/main.go", "edited\n", 0o644) },
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}},
	},
	{
		name: "file created inside an existing extension",
		turn: func(t *testing.T, ws string) { write(t, ws, "weather/server/extra.go", "new\n", 0o644) },
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: cs.KindUpdated}},
	},
	{
		name: "removed extension",
		turn: func(t *testing.T, ws string) { removeAll(t, ws, "clock") },
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved}},
	},
	{
		name: "extension replaced by a file",
		turn: func(t *testing.T, ws string) {
			removeAll(t, ws, "clock")
			write(t, ws, "clock", "now a file\n", 0o644)
		},
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "clock", Kind: cs.KindRemoved}},
	},
	{
		name: "file replaced by an extension",
		turn: func(t *testing.T, ws string) {
			removeAll(t, ws, "notes.txt")
			mkdir(t, ws, "notes.txt/view", 0o755)
			write(t, ws, "notes.txt/view/main.go", "new\n", 0o644)
		},
		want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "notes.txt", Kind: cs.KindCreated}},
	},
	{
		name: "layout, sdk, instructions, and recipes",
		turn: func(t *testing.T, ws string) {
			write(t, ws, "layout/main.go", "edited\n", 0o644)
			write(t, ws, "sdk/view/extra.go", "new\n", 0o644)
			write(t, ws, "AGENTS.md", "edited\n", 0o644)
			removeAll(t, ws, "recipes")
		},
		want: []cs.Change{
			{Surface: cs.SurfaceLayout, Name: "layout", Kind: cs.KindUpdated},
			{Surface: cs.SurfaceSDK, Name: "sdk", Kind: cs.KindUpdated},
			{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: cs.KindUpdated},
			{Surface: cs.SurfaceRecipes, Name: "recipes", Kind: cs.KindRemoved},
		},
	},
	{
		name: "created layout and recipes",
		turn: func(t *testing.T, ws string) {
			removeAll(t, ws, "layout")
			removeAll(t, ws, "recipes")
		},
		want: []cs.Change{
			{Surface: cs.SurfaceLayout, Name: "layout", Kind: cs.KindRemoved},
			{Surface: cs.SurfaceRecipes, Name: "recipes", Kind: cs.KindRemoved},
		},
	},
	{
		name: "root files and dot entries are other",
		turn: func(t *testing.T, ws string) {
			write(t, ws, "scratch.txt", "new\n", 0o644)
			removeAll(t, ws, "notes.txt")
			mkdir(t, ws, ".cache", 0o755)
			write(t, ws, ".cache/x", "new\n", 0o644)
		},
		want: []cs.Change{
			{Surface: cs.SurfaceOther, Name: ".cache", Kind: cs.KindCreated},
			{Surface: cs.SurfaceOther, Name: "notes.txt", Kind: cs.KindRemoved},
			{Surface: cs.SurfaceOther, Name: "scratch.txt", Kind: cs.KindCreated},
		},
	},
}

func TestAdaptersClassifyTheSameChanges(t *testing.T) {
	adapters := map[string]func(t *testing.T) (ws string, s cs.Session){
		"snapshot": func(t *testing.T) (string, cs.Session) {
			ws := t.TempDir()
			trackedFixture(t, ws)
			return ws, begin(t, ws)
		},
		"git": func(t *testing.T) (string, cs.Session) {
			_, ws := gitFixture(t, "")
			return ws, beginGit(t, ws)
		},
		"git in a subdirectory": func(t *testing.T) (string, cs.Session) {
			_, ws := gitFixture(t, ".daddy-menu/extensions")
			return ws, beginGit(t, ws)
		},
	}
	for _, tt := range classificationCases {
		for name, open := range adapters {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				ws, s := open(t)
				tt.turn(t, ws)
				if got := changes(t, s); !slices.Equal(got, tt.want) {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			})
		}
	}
}
