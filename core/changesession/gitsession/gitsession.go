// Package gitsession is the change session adapter for a workspace that is tracked source.
// Begin records HEAD and refuses a repository with uncommitted changes, Changes classifies workspace differences against that commit,
// Keep commits the workspace's changes, and Undo resets the repository to the recorded HEAD and removes untracked files.
//
// Undo runs git reset --hard and git clean -fd over the whole repository, which is acceptable only because
// the repository was clean at Begin and HEAD has not moved since. Keep and Undo refuse otherwise.
// Untracked files matched by Git ignore rules are excluded from Changes and Keep.
package gitsession

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/vicolby/daddy-menu/core/changesession"
)

// Adapter opens git change sessions.
type Adapter struct{}

var _ changesession.Adapter = Adapter{}

// Begin records the repository's HEAD for a workspace inside a git work tree.
// It refuses a workspace that is not in a work tree, a repository with no commits,
// and a repository with uncommitted or untracked changes anywhere, not only inside the workspace,
// because Undo resets the whole repository.
func (Adapter) Begin(workspace string) (changesession.Session, error) {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}
	dir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("workspace %s: %v", workspace, err))
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("workspace %s is not a directory", workspace))
	}

	out, err := git(dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable,
			fmt.Sprintf("workspace %s is not inside a git work tree: %v", workspace, err))
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 {
		return nil, fmt.Errorf("unexpected git rev-parse output %q", out)
	}
	root, err := filepath.EvalSymlinks(lines[0])
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	s := &session{root: root, prefix: lines[1]}

	head, err := s.head()
	if err != nil {
		return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable,
			fmt.Sprintf("repository %s has no commits; make an initial commit first", root))
	}
	entries, err := s.status()
	if err != nil {
		return nil, err
	}
	if len(entries) > 0 {
		return nil, changesession.Refuse(changesession.ReasonDirtyTree, dirtyMessage(root, entries))
	}
	s.base = head
	return s, nil
}

func dirtyMessage(root string, entries []statusEntry) string {
	const shown = 5
	var names []string
	for i, e := range entries {
		if i == shown {
			names = append(names, fmt.Sprintf("and %d more", len(entries)-shown))
			break
		}
		names = append(names, e.path)
	}
	return fmt.Sprintf("repository %s has uncommitted changes (%s); commit or stash them before the turn, because Undo resets the whole repository",
		root, strings.Join(names, ", "))
}

type session struct {
	mu        sync.Mutex
	root      string
	prefix    string // workspace path relative to root, with a trailing slash, empty at the root
	base      string
	completed bool
}

func (s *session) Changes() ([]changesession.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return nil, refuseCompleted("report changes")
	}
	if err := s.checkHead("report changes"); err != nil {
		return nil, err
	}
	entries, err := s.status()
	if err != nil {
		return nil, err
	}
	paths, err := s.pathChanges(entries)
	if err != nil {
		return nil, err
	}
	return changesession.Classify(paths), nil
}

func (s *session) Keep() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return refuseCompleted("keep")
	}
	if err := s.checkHead("keep"); err != nil {
		return err
	}
	// Stage and commit only the workspace, the part of the repository the session reports.
	pathspec := strings.TrimSuffix(s.prefix, "/")
	if pathspec == "" {
		pathspec = "."
	}
	stageable, err := git(s.root, "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", pathspec)
	if err != nil {
		return fmt.Errorf("keep: list workspace files: %w", err)
	}
	if len(stageable) > 0 {
		if _, err := git(s.root, "add", "-A", "--", pathspec); err != nil {
			return fmt.Errorf("keep: stage changes: %w", err)
		}
	}
	if _, err := git(s.root, "diff", "--cached", "--quiet", "--", pathspec); err == nil {
		s.completed = true
		return nil
	} else if !isExit(err, 1) {
		return fmt.Errorf("keep: check staged changes: %w", err)
	}
	if _, err := git(s.root, "commit", "-m", "daddy-menu: keep turn changes", "--", pathspec); err != nil {
		return fmt.Errorf("keep: commit: %w", err)
	}
	s.completed = true
	return nil
}

func (s *session) Undo() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return refuseCompleted("undo")
	}
	if err := s.checkHead("undo"); err != nil {
		return err
	}
	if _, err := git(s.root, "reset", "--hard", s.base); err != nil {
		return fmt.Errorf("undo: reset to %s: %w", s.base, err)
	}
	if _, err := git(s.root, "clean", "-fd"); err != nil {
		return fmt.Errorf("undo: remove untracked files: %w", err)
	}
	left, err := s.status()
	if err != nil {
		return fmt.Errorf("undo: verify repository: %w", err)
	}
	if len(left) > 0 {
		return fmt.Errorf("undo: repository still differs from %s at %s", s.base, left[0].path)
	}
	s.completed = true
	return nil
}

func refuseCompleted(op string) error {
	return changesession.Refuse(changesession.ReasonCompleted, fmt.Sprintf("cannot %s: change session already completed", op))
}

// checkHead refuses op when HEAD is not the commit recorded at Begin.
func (s *session) checkHead(op string) error {
	head, err := s.head()
	if err != nil {
		return fmt.Errorf("%s: read HEAD: %w", op, err)
	}
	if head != s.base {
		return changesession.Refuse(changesession.ReasonHeadMoved,
			fmt.Sprintf("cannot %s: HEAD moved from %s to %s since the turn began", op, s.base, head))
	}
	return nil
}

func (s *session) head() (string, error) {
	out, err := git(s.root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// statusEntry is one porcelain status record. Paths are relative to the repository root.
// For a rename or copy, path is the destination and from the source.
type statusEntry struct {
	x, y byte
	path string
	from string
}

// status lists every uncommitted and untracked path in the repository, without ignored files.
func (s *session) status() ([]statusEntry, error) {
	out, err := git(s.root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--renames")
	if err != nil {
		return nil, fmt.Errorf("read git status: %w", err)
	}
	return parseStatus(out)
}

// parseStatus parses git status --porcelain=v1 -z output.
// A rename or copy record is followed by its source path as a separate NUL-terminated field.
func parseStatus(out []byte) ([]statusEntry, error) {
	var entries []statusEntry
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if f == "" {
			continue
		}
		if len(f) < 4 || f[2] != ' ' {
			return nil, fmt.Errorf("unexpected git status record %q", f)
		}
		e := statusEntry{x: f[0], y: f[1], path: f[3:]}
		if e.x == 'R' || e.x == 'C' || e.y == 'R' || e.y == 'C' {
			i++
			if i >= len(fields) || fields[i] == "" {
				return nil, fmt.Errorf("git status rename record %q has no source", f)
			}
			e.from = fields[i]
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// pathChanges reports the workspace's top-level entries that differ between HEAD and the disk.
// Nested paths only name the entry they sit under; once confirmed changed,
// an entry needs no further content comparisons.
// Renames are attributed to their destination unless it was deleted on disk
// or moved outside the workspace, in which case the source is considered.
func (s *session) pathChanges(entries []statusEntry) ([]changesession.PathChange, error) {
	var tops []string
	seen := map[string]bool{}
	add := func(repoPath string) error {
		rel, ok := strings.CutPrefix(repoPath, s.prefix)
		if !ok || rel == "" {
			return nil
		}
		top, _, _ := strings.Cut(rel, "/")
		if seen[top] {
			return nil
		}
		differs, err := s.differsFromHead(repoPath)
		if err != nil {
			return err
		}
		if !differs {
			return nil
		}
		seen[top] = true
		tops = append(tops, top)
		return nil
	}
	for _, e := range entries {
		if err := add(e.path); err != nil {
			return nil, err
		}
		if e.from != "" && (!strings.HasPrefix(e.path, s.prefix) || e.y == 'D') {
			if err := add(e.from); err != nil {
				return nil, err
			}
		}
	}

	var paths []changesession.PathChange
	for _, top := range tops {
		before, beforeDir, err := s.inHead(s.prefix + top)
		if err != nil {
			return nil, err
		}
		info, statErr := os.Lstat(filepath.Join(s.root, filepath.FromSlash(s.prefix+top)))
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("read workspace: %w", statErr)
		}
		after := statErr == nil
		p := changesession.PathChange{Path: top, Kind: changesession.KindUpdated, BeforeDir: beforeDir, AfterDir: after && info.IsDir()}
		switch {
		case !before && after:
			p.Kind = changesession.KindCreated
		case before && !after:
			p.Kind = changesession.KindRemoved
		case !before && !after:
			continue
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func (s *session) differsFromHead(repoPath string) (bool, error) {
	out, err := git(s.root, "ls-tree", "-z", s.base, "--", repoPath)
	if err != nil {
		return false, fmt.Errorf("read HEAD entry: %w", err)
	}
	full := filepath.Join(s.root, filepath.FromSlash(repoPath))
	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return len(out) != 0, nil
	}
	if err != nil {
		return false, fmt.Errorf("read workspace entry: %w", err)
	}
	metadata, _, _ := strings.Cut(string(out), "\t")
	fields := strings.Fields(metadata)
	if len(fields) != 3 || fields[1] != "blob" {
		return true, nil
	}
	switch {
	case fields[0] == "120000" && info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(full)
		if err != nil {
			return false, fmt.Errorf("read workspace contents: %w", err)
		}
		return s.differsFromBlob(fields[2], []byte(target))
	case fields[0] == "120000" && info.Mode().IsRegular():
		symlinks, err := s.boolConfig("core.symlinks")
		if err != nil {
			return false, err
		}
		if symlinks {
			return true, nil
		}
		contents, err := os.ReadFile(full)
		if err != nil {
			return false, fmt.Errorf("read workspace contents: %w", err)
		}
		return s.differsFromBlob(fields[2], contents)
	case (fields[0] == "100644" || fields[0] == "100755") && info.Mode().IsRegular():
		if (fields[0] == "100755") != (info.Mode()&0o111 != 0) {
			fileMode, err := s.boolConfig("core.fileMode")
			if err != nil {
				return false, err
			}
			if fileMode {
				return true, nil
			}
		}
		// Hashing through the clean filters maps the file back to the form HEAD stores,
		// whether or not its checkout was ever smudged by eol or ident conversion.
		out, err := git(s.root, "hash-object", "--path="+repoPath, "--", full)
		if err != nil {
			return false, fmt.Errorf("hash workspace contents: %w", err)
		}
		return strings.TrimSpace(string(out)) != fields[2], nil
	}
	return true, nil
}

// differsFromBlob reports whether contents differ from the blob oid, byte for byte.
func (s *session) differsFromBlob(oid string, contents []byte) (bool, error) {
	before, err := git(s.root, "cat-file", "blob", oid)
	if err != nil {
		return false, fmt.Errorf("read HEAD contents: %w", err)
	}
	return !bytes.Equal(before, contents), nil
}

func (s *session) boolConfig(name string) (bool, error) {
	out, err := git(s.root, "config", "--type=bool", "--default=true", "--get", name)
	if err != nil {
		return false, fmt.Errorf("read git config %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// inHead reports whether repoPath exists in the recorded HEAD, and whether it is a directory there.
func (s *session) inHead(repoPath string) (exists, dir bool, err error) {
	out, err := git(s.root, "ls-tree", s.base, "--", repoPath)
	if err != nil {
		return false, false, fmt.Errorf("read HEAD tree: %w", err)
	}
	fields := strings.Fields(string(out))
	return len(fields) >= 2, len(fields) >= 2 && fields[1] == "tree", nil
}

// git runs git in dir, with the caller's repository-selecting environment removed so only dir picks the repository.
func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_LITERAL_PATHSPECS=1", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "LC_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, &gitError{err: err, msg: msg}
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

type gitError struct {
	err error
	msg string
}

func (e *gitError) Error() string { return e.msg }
func (e *gitError) Unwrap() error { return e.err }

func isExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}
