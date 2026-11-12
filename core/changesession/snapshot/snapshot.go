// Package snapshot is the change session adapter for the packaged and dev workspaces.
// Begin copies the workspace into a snapshot, Changes compares the snapshot with the workspace on disk,
// Keep discards the snapshot, and Undo restores the workspace in place from it.
//
// A .git entry present at Begin belongs to the user: its contents are never copied,
// compared, or touched. If its original path and identity cannot be verified,
// Changes and Undo refuse with changesession.ReasonWorkspaceUnusable before modifying
// the workspace. Restoring that entry's original path, identity, and accessibility allows a retry.
// A .git the turn created is reported and removed by Undo.
package snapshot

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/vicolby/daddy-menu/core/changesession"
)

// Adapter opens snapshot change sessions, keeping each snapshot in its own directory under Store.
type Adapter struct {
	Store string
}

var _ changesession.Adapter = Adapter{}

// Begin copies workspace into a new snapshot under the adapter's store.
// A symlinked workspace is recorded through its link, and the link itself is left alone.
// It refuses a workspace that is missing or not a directory, a store that overlaps the workspace,
// and a workspace holding an entry other than a directory, regular file, or symlink.
func (a Adapter) Begin(workspace string) (changesession.Session, error) {
	root, err := resolveWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	store, err := resolveStore(a.Store)
	if err != nil {
		return nil, fmt.Errorf("resolve snapshot store: %w", err)
	}
	for _, pair := range [2][2]string{{store, root}, {root, store}} {
		overlaps, err := within(pair[0], pair[1])
		if err != nil {
			return nil, fmt.Errorf("check snapshot store: %w", err)
		}
		if overlaps {
			return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable,
				fmt.Sprintf("snapshot store %s overlaps workspace %s", store, root))
		}
	}
	if err := os.MkdirAll(store, 0o700); err != nil {
		return nil, fmt.Errorf("create snapshot store: %w", err)
	}

	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	t, gits, err := readTree(root, snapshotTree)
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	dir, err := os.MkdirTemp(store, "session-")
	if err != nil {
		return nil, fmt.Errorf("create snapshot: %w", err)
	}
	if err := copyTree(t, root, dir); err != nil {
		return nil, errors.Join(fmt.Errorf("copy workspace into snapshot: %w", err), removeTree(dir))
	}
	return &session{
		workspace: root,
		snapshot:  dir,
		rootMode:  modeOf(info),
		gits:      gits,
	}, nil
}

type session struct {
	mu        sync.Mutex
	workspace string
	snapshot  string
	rootMode  fs.FileMode
	gits      map[string]fs.FileInfo
	completed bool
}

func (s *session) Changes() ([]changesession.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return nil, refuseCompleted("report changes")
	}
	paths, err := s.diff()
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
	s.completed = true
	if err := removeTree(s.snapshot); err != nil {
		return fmt.Errorf("discard snapshot: %w", err)
	}
	return nil
}

func (s *session) Undo() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return refuseCompleted("undo")
	}
	if err := s.restore(); err != nil {
		return fmt.Errorf("undo: %w", err)
	}
	left, err := s.diff()
	if err != nil {
		return fmt.Errorf("undo: verify workspace: %w", err)
	}
	if len(left) > 0 {
		return fmt.Errorf("undo: workspace still differs from its snapshot at %s", left[0].Path)
	}
	s.completed = true
	if err := removeTree(s.snapshot); err != nil {
		return fmt.Errorf("discard snapshot: %w", err)
	}
	return nil
}

func refuseCompleted(op string) error {
	return changesession.Refuse(changesession.ReasonCompleted, fmt.Sprintf("cannot %s: change session already completed", op))
}

// diff compares the snapshot with the workspace on disk.
// The workspace root itself is not a change; a missing workspace reads as empty.
func (s *session) diff() ([]changesession.PathChange, error) {
	before, _, err := readTree(s.snapshot, snapshotTree)
	if err != nil {
		return nil, fmt.Errorf("read snapshot: %w", err)
	}
	after, gits, err := s.readWorkspace(workspaceTree)
	if err != nil {
		return nil, err
	}

	var paths []changesession.PathChange
	for _, p := range sortedPaths(after) {
		a := after[p]
		b, ok := before[p]
		switch {
		case p == "":
		case !ok:
			paths = append(paths, changesession.PathChange{Path: p, Kind: changesession.KindCreated, AfterDir: a.typ == typeDir})
		default:
			same, err := sameEntry(b, filepath.Join(s.snapshot, p), a, filepath.Join(s.workspace, p))
			if err != nil {
				return nil, err
			}
			if !same {
				paths = append(paths, changesession.PathChange{Path: p, Kind: changesession.KindUpdated, BeforeDir: b.typ == typeDir, AfterDir: a.typ == typeDir})
			}
		}
	}
	for _, p := range sortedPaths(before) {
		if _, ok := after[p]; !ok && p != "" {
			paths = append(paths, changesession.PathChange{Path: p, Kind: changesession.KindRemoved, BeforeDir: before[p].typ == typeDir})
		}
	}
	for _, g := range s.createdGits(gits) {
		paths = append(paths, changesession.PathChange{Path: g, Kind: changesession.KindCreated, AfterDir: gits[g].IsDir()})
	}
	return paths, nil
}

// restore rewrites the workspace in place to match the snapshot, without replacing the workspace directory itself.
func (s *session) restore() error {
	before, _, err := readTree(s.snapshot, snapshotTree)
	if err != nil {
		return fmt.Errorf("read snapshot: %w", err)
	}
	after, gits, err := s.readWorkspace(restoreTree)
	if err != nil {
		return err
	}
	if root, ok := after[""]; ok && root.typ != typeDir {
		if err := removeTree(s.workspace); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(s.workspace, 0o700); err != nil {
		return fmt.Errorf("recreate workspace: %w", err)
	}

	// The turn may have left directories read-only; open them up so their contents can change.
	for _, p := range sortedPaths(after) {
		if a := after[p]; a.typ == typeDir {
			if err := os.Chmod(filepath.Join(s.workspace, p), a.mode|0o700); err != nil {
				return err
			}
		}
	}

	for _, g := range s.createdGits(gits) {
		if err := removeTree(filepath.Join(s.workspace, g)); err != nil {
			return err
		}
	}

	// Remove what the turn created, symlinks, and entries whose type changed so they can be recreated.
	removed := map[string]bool{}
	for _, p := range sortedPaths(after) {
		a := after[p]
		b, ok := before[p]
		if p == "" || ok && b.typ == a.typ && a.typ != typeSymlink {
			continue
		}
		if err := removeTree(filepath.Join(s.workspace, p)); err != nil {
			return err
		}
		removed[p] = true
	}

	// Parents sort before their children, so each entry's directory exists when it is written.
	for _, p := range sortedPaths(before) {
		if p == "" {
			continue
		}
		b := before[p]
		a, ok := after[p]
		present := ok && !removed[p] && !underAny(p, removed)
		src, dst := filepath.Join(s.snapshot, p), filepath.Join(s.workspace, p)
		switch b.typ {
		case typeDir:
			if !present {
				if err := os.Mkdir(dst, 0o700); err != nil {
					return err
				}
			}
		case typeFile:
			if present {
				same, err := sameEntry(b, src, a, dst)
				if err != nil {
					return err
				}
				if same {
					continue
				}
				if err := os.Remove(dst); err != nil {
					return err
				}
			}
			if err := copyFile(src, dst, b.mode); err != nil {
				return err
			}
		case typeSymlink:
			if err := os.Symlink(b.target, dst); err != nil {
				return err
			}
		}
	}

	return applyModes(before, s.workspace, s.rootMode)
}

func (s *session) readWorkspace(mode treeMode) (tree, map[string]fs.FileInfo, error) {
	for p, before := range s.gits {
		refusal := changesession.Refuse(changesession.ReasonWorkspaceUnusable,
			fmt.Sprintf("user .git entry %s was moved, removed, replaced, or is inaccessible", p))
		full := s.workspace
		for _, name := range strings.Split(p, "/") {
			parent, err := os.Lstat(full)
			if err != nil || !parent.IsDir() {
				return nil, nil, refusal
			}
			for _, protected := range s.gits {
				if os.SameFile(parent, protected) {
					return nil, nil, refusal
				}
			}
			entries, err := os.ReadDir(full)
			if err != nil || !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == name }) {
				return nil, nil, refusal
			}
			full = filepath.Join(full, name)
		}
		after, err := os.Lstat(full)
		if err != nil || !os.SameFile(before, after) {
			return nil, nil, refusal
		}
	}
	t, gits, err := readTree(s.workspace, mode)
	if errors.Is(err, fs.ErrNotExist) {
		t, gits, err = tree{}, map[string]fs.FileInfo{}, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read workspace: %w", err)
	}
	return t, gits, nil
}

// createdGits lists the .git entries in gits that did not exist at Begin.
func (s *session) createdGits(gits map[string]fs.FileInfo) []string {
	var created []string
	for g := range gits {
		if _, ok := s.gits[g]; !ok {
			created = append(created, g)
		}
	}
	slices.Sort(created)
	return created
}

func resolveWorkspace(workspace string) (string, error) {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return "", fmt.Errorf("resolve workspace: %w", err)
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("workspace %s: %v", workspace, err))
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("workspace %s: %v", workspace, err))
	}
	if !info.IsDir() {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("workspace %s is not a directory", workspace))
	}
	return root, nil
}

func resolveStore(store string) (string, error) {
	if store == "" {
		return "", fmt.Errorf("snapshot store is empty")
	}
	base, err := filepath.Abs(store)
	if err != nil {
		return "", err
	}
	suffix := ""
	for {
		_, err := os.Lstat(base)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(base)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, suffix), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(base)
		if parent == base {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(base), suffix)
		base = parent
	}
}

// within reports whether path is dir or inside it.
func within(path, dir string) (bool, error) {
	dirInfo, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(path)
		if err == nil && os.SameFile(info, dirInfo) {
			return true, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false, nil
		}
		path = parent
	}
}

func underAny(p string, dirs map[string]bool) bool {
	for i := strings.LastIndexByte(p, '/'); i > 0; i = strings.LastIndexByte(p[:i], '/') {
		if dirs[p[:i]] {
			return true
		}
	}
	return false
}
