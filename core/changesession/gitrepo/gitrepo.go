// Package gitrepo is the change session adapter for the extension workspace.
// A widget is one folder, and each widget folder is its own git repository: a .git created inside the folder on first use,
// owned by Daddy Menu. Begin commits what is on disk, so the last commit is the state before the turn; Changes compares the
// folder with that commit; Keep commits the turn's changes; and Undo resets the folder to its Begin commit and removes the
// files git does not record.
//
// Every top-level directory of the workspace is a widget folder, the SDK and the layout included. Only build artifacts
// and the workspace-root .git are excluded. The workspace's own top-level files, such as its instructions file, are not
// widgets and have no repository. Begin reads them into memory, and the session reports and restores them from that copy.
//
// Every command runs against one folder through GIT_DIR and GIT_WORK_TREE, with no user or system configuration, hooks,
// filters, or signing, and a fixed commit identity. Commands name the host's artifact exclusions themselves, and Begin
// also writes them to info/exclude; a .gitignore in the workspace has no say, so it cannot hide a source file
// from Changes or bring an artifact back. A .git the user puts in a folder is used as it is and gets no special handling:
// a repository nested deeper is git's own business, which can make Begin or Keep fail with git's message.
//
// A turn that deletes a whole widget folder deletes its .git with it. Undo cannot restore that folder, because the history
// it restores from is gone. Undo restores everything else and then says plainly which folders it could not restore.
//
// The session does not defend against an agent that deliberately works around it, by rewriting a .git, staging files by hand,
// or swapping the workspace root for a link. That risk is accepted, and so is git's default file permissions in the repository.
//
// Git records files, symlinks, and the executable bit, and nothing else. These are outside what Undo restores:
//   - Directory modes below a widget folder's top level, and empty directories at Begin. Undo removes every directory
//     git does not record once it holds nothing, empty ones included, and leaves one that still holds a socket or an artifact.
//   - File permission bits other than the executable bit.
//   - Sockets, named pipes, and device nodes. Git skips them, so Changes never reports one, Keep never records one, and Undo
//     neither restores nor removes one, whether it existed at Begin or the turn created it. The same holds at the workspace
//     top level, where RecordableMode decides, except when Undo restores a recorded file that a special entry replaced.
//
// Files matched by the repository's exclude patterns are build artifacts: Changes does not report them, Keep does not
// record them, and Undo does not remove them from a folder that existed at Begin. A folder the turn created is removed whole.
package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/vicolby/daddy-menu/core/changesession"
)

// systemGit is where macOS keeps git, whatever PATH the app was launched with.
const systemGit = "/usr/bin/git"

// Adapter opens git change sessions.
type Adapter struct{}

var _ changesession.Adapter = Adapter{}

// RecordableMode reports whether an entry of this type is something a change session records: a regular file, a directory,
// or a symlink. Sockets, named pipes, and device nodes are not, and a session never reports, keeps, restores, or removes one.
func RecordableMode(mode fs.FileMode) bool {
	return mode.IsRegular() || mode.IsDir() || mode&fs.ModeSymlink != 0
}

// Begin commits every widget folder of the workspace into its own repository, creating each on first use, and records the
// commit of each. A symlinked workspace is recorded through its link, and the link itself is left alone.
// It refuses a workspace that is missing or not a directory, a machine with no git, and a folder git cannot record,
// such as one holding an unreadable file or one that cannot be written to.
func (Adapter) Begin(workspace string) (changesession.Session, error) {
	root, err := resolveWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		bin, err = exec.LookPath(systemGit)
	}
	if err != nil {
		return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable,
			"git is required to record a turn's changes, and was not found: install the Command Line Tools with xcode-select --install")
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	s := &session{
		git:      git{bin: bin, home: os.TempDir()},
		root:     root,
		rootMode: info.Mode().Perm(),
		folders:  map[string]*folder{},
		files:    map[string]topFile{},
	}
	top, err := s.listTop()
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(top)) {
		if top[name].IsDir() {
			info, err := os.Lstat(filepath.Join(root, name))
			if err != nil {
				return nil, fmt.Errorf("read workspace: %w", err)
			}
			s.folders[name] = &folder{repo: s.repoOf(name), mode: info.Mode().Perm()}
			continue
		}
		rec, err := readTopFile(filepath.Join(root, name))
		if err != nil {
			return nil, changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("cannot record %s: %v", name, err))
		}
		s.files[name] = rec
	}
	err = forEach(s.recorded(), func(f *folder) error {
		if err := s.git.ensure(f.repo); err != nil {
			return unusable(f, err)
		}
		base, err := s.git.baseline(f.repo)
		if err != nil {
			return unusable(f, err)
		}
		f.base = base
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// unusable is the refusal for a folder git could not record, naming what it was asked about.
func unusable(f *folder, err error) error {
	return changesession.Refuse(changesession.ReasonWorkspaceUnusable, fmt.Sprintf("cannot record %s: %v", f.repo.tree, err))
}

// folder is one widget folder and its repository.
type folder struct {
	repo repo
	// base is the commit at Begin, the state Undo returns to.
	base string
	// kept is the commit Keep made here, when it did and a later folder failed, so a retry and Undo accept that HEAD.
	kept string
	// mode is the folder's permission bits at Begin.
	mode fs.FileMode
}

// topFile is a file or symlink at the workspace top level as Begin found it.
type topFile struct {
	mode fs.FileMode
	// link is the symlink's target, and data the contents of a regular file.
	link string
	data []byte
	sym  bool
}

func readTopFile(path string) (topFile, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return topFile{}, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return topFile{sym: true, link: target}, err
	}
	if !info.Mode().IsRegular() {
		return topFile{}, fmt.Errorf("not a regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	return topFile{mode: info.Mode().Perm(), data: data}, err
}

func (f topFile) equal(g topFile) bool {
	return f.sym == g.sym && f.link == g.link && f.mode == g.mode && bytes.Equal(f.data, g.data)
}

type session struct {
	mu       sync.Mutex
	git      git
	root     string
	rootMode fs.FileMode
	// folders are the workspace's top-level directories at Begin, by name; files are its recordable top-level files.
	folders   map[string]*folder
	files     map[string]topFile
	completed bool
}

func (s *session) repoOf(name string) repo {
	tree := filepath.Join(s.root, name)
	return repo{gitdir: filepath.Join(tree, ".git"), tree: tree}
}

// recorded lists the folders recorded at Begin in name order.
func (s *session) recorded() []*folder {
	folders := make([]*folder, 0, len(s.folders))
	for _, name := range slices.Sorted(maps.Keys(s.folders)) {
		folders = append(folders, s.folders[name])
	}
	return folders
}

// listTop maps each top-level entry of the workspace that a session records to its type, a symlink being a symlink whatever
// it points at. A workspace that is missing or not a directory has none. The workspace-root .git, build artifacts,
// and entries that are not recordable are left out: they are never reported, kept, restored, or removed.
func (s *session) listTop() (map[string]fs.FileMode, error) {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir) {
		return map[string]fs.FileMode{}, nil
	}
	if err != nil {
		return nil, err
	}
	top := make(map[string]fs.FileMode, len(entries))
	for _, e := range entries {
		name, mode := e.Name(), e.Type()
		if name == ".git" || name == ".DS_Store" || (name == ".cache" && mode.IsDir()) || !RecordableMode(mode) || (!mode.IsDir() && isArtifact(name)) {
			continue
		}
		top[name] = mode
	}
	return top, nil
}

// isArtifact reports whether a top-level file name is a build artifact.
func isArtifact(name string) bool {
	return slices.ContainsFunc(artifactGlobs, func(glob string) bool {
		ok, _ := filepath.Match(glob, name)
		return ok
	})
}

// lost reports whether a folder's repository is gone: the folder was removed or replaced, or its .git was.
// The history Undo restores from is in that .git, so a lost folder cannot be restored.
func lost(f *folder) bool {
	info, err := os.Lstat(f.repo.tree)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir) || (err == nil && !info.IsDir()) {
		return true
	}
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(f.repo.gitdir, "HEAD"))
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir)
}

func (s *session) Changes() ([]changesession.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return nil, changesession.RefuseCompleted("report changes")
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
		return changesession.RefuseCompleted("keep")
	}
	if err := s.checkHeads("keep"); err != nil {
		return err
	}
	top, err := s.listTop()
	if err != nil {
		return fmt.Errorf("keep: read workspace: %w", err)
	}
	// A folder the turn created has no repository yet; its first commit is the turn's.
	// A folder the turn removed has nothing left to record, and one that lost its .git has no history to add to.
	var folders []*folder
	for _, name := range slices.Sorted(maps.Keys(top)) {
		switch f := s.folders[name]; {
		case !top[name].IsDir():
		case f == nil:
			folders = append(folders, &folder{repo: s.repoOf(name)})
		case !lost(f):
			folders = append(folders, f)
		}
	}
	err = forEach(folders, func(f *folder) error {
		if err := s.git.ensure(f.repo); err != nil {
			return fmt.Errorf("keep %s: %w", f.repo.tree, err)
		}
		kept, err := s.git.commitAll(f.repo, keepMessage)
		if err != nil {
			return fmt.Errorf("keep %s: %w", f.repo.tree, err)
		}
		f.kept = kept
		return nil
	})
	if err != nil {
		return err
	}
	s.completed = true
	return nil
}

func (s *session) Undo() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		return changesession.RefuseCompleted("undo")
	}
	// The workspace comes first: a folder's repository cannot be read through a root the turn locked. Recreating a root the
	// turn removed or replaced cannot get ahead of a moved HEAD, because every folder was lost with it.
	if err := s.restoreRoot(); err != nil {
		return fmt.Errorf("undo: %w", err)
	}
	if err := s.checkHeads("undo"); err != nil {
		return err
	}
	top, err := s.listTop()
	if err != nil {
		return fmt.Errorf("undo: read workspace: %w", err)
	}

	// Remove what the turn created, so the workspace holds what it did at Begin.
	// A symlink is removed, never followed. A folder that lost its .git, or whose name now holds a file, is left as it is.
	for _, name := range slices.Sorted(maps.Keys(top)) {
		_, isFolder := s.folders[name]
		_, isFile := s.files[name]
		switch {
		case top[name].IsDir() && !isFolder:
			if err := removeTree(filepath.Join(s.root, name)); err != nil {
				return fmt.Errorf("undo: %w", err)
			}
		case !top[name].IsDir() && !isFolder && !isFile:
			if err := os.Remove(filepath.Join(s.root, name)); err != nil {
				return fmt.Errorf("undo: %w", err)
			}
		}
	}
	var intact []*folder
	var gone []string
	for _, name := range slices.Sorted(maps.Keys(s.folders)) {
		if f := s.folders[name]; lost(f) {
			gone = append(gone, name)
		} else {
			intact = append(intact, f)
		}
	}
	if err := forEach(intact, func(f *folder) error {
		if err := s.restoreFolder(f); err != nil {
			return fmt.Errorf("undo %s: %w", f.repo.tree, err)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := s.restoreFiles(); err != nil {
		return fmt.Errorf("undo workspace files: %w", err)
	}
	if err := os.Chmod(s.root, s.rootMode); err != nil {
		return fmt.Errorf("undo workspace mode: %w", err)
	}
	s.completed = true
	if len(gone) > 0 {
		return fmt.Errorf("undo restored everything it could, but cannot restore %s: the turn removed the folder or its .git, "+
			"and the history Undo restores from was inside it", strings.Join(gone, ", "))
	}
	return nil
}

// restoreRoot makes the workspace directory exist again when a turn removed it, and opens it up if the turn locked it.
func (s *session) restoreRoot() error {
	info, err := os.Lstat(s.root)
	switch {
	case err == nil:
		return openDir(s.root, info)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := os.Mkdir(s.root, 0o700); err != nil {
		return fmt.Errorf("recreate workspace: %w", err)
	}
	return nil
}

// restoreFolder returns one widget folder to its Begin commit, and its directory mode to the one it had.
// A turn can lock directories against even their owner, so access is opened only once something is refused for lack of it.
func (s *session) restoreFolder(f *folder) error {
	if err := unlock(f); err != nil {
		return err
	}
	err := s.resetFolder(f)
	if isPermission(err) {
		if err = openTree(f.repo.tree); err == nil {
			err = s.resetFolder(f)
		}
	}
	if err != nil {
		return err
	}
	if info, err := os.Lstat(f.repo.tree); err != nil {
		return err
	} else if info.Mode().Perm() != f.mode {
		return os.Chmod(f.repo.tree, f.mode)
	}
	return nil
}

func (s *session) resetFolder(f *folder) error {
	if err := s.removeUntracked(f.repo); err != nil {
		return err
	}
	if err := s.git.reset(f.repo, f.base); err != nil {
		return err
	}
	return s.verify(f)
}

// verify fails unless the folder is exactly as its Begin commit records it.
func (s *session) verify(f *folder) error {
	st, err := s.git.state(f)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if st.head != f.base || len(st.entries) > 0 {
		return errors.New("verify: still differs from its commit")
	}
	return nil
}

// restoreFiles returns the workspace's top-level files to what Begin read.
func (s *session) restoreFiles() error {
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		want, path := s.files[name], filepath.Join(s.root, name)
		if have, err := readTopFile(path); err == nil && have.equal(want) {
			continue
		}
		if err := removeTree(path); err != nil {
			return err
		}
		if want.sym {
			if err := os.Symlink(want.link, path); err != nil {
				return err
			}
			continue
		}
		if err := os.WriteFile(path, want.data, 0o600); err != nil {
			return err
		}
		if err := os.Chmod(path, want.mode); err != nil {
			return err
		}
	}
	return nil
}

// removeUntracked deletes the files git does not record and does not ignore, then every directory git does not record that
// this leaves empty, deepest first. A directory still holding anything else, such as a socket or an ignored build artifact,
// stays, and so does a repository nested in one.
func (s *session) removeUntracked(r repo) error {
	paths, err := s.git.untracked(r)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if err := os.Remove(filepath.Join(r.tree, filepath.FromSlash(p))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	dirs, err := s.git.untrackedDirs(r)
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if err := removeEmptyDirs(filepath.Join(r.tree, filepath.FromSlash(d))); err != nil {
			return err
		}
	}
	return nil
}

// checkHeads refuses op when any folder's HEAD is no longer the commit recorded at Begin, or the one Keep made.
// A folder that lost its repository has no HEAD to compare.
func (s *session) checkHeads(op string) error {
	return forEach(s.recorded(), func(f *folder) error {
		if lost(f) {
			return nil
		}
		head, err := s.headOf(f)
		if err != nil {
			return fmt.Errorf("%s: read HEAD of %s: %w", op, f.repo.tree, err)
		}
		return headMoved(op, f, head)
	})
}

// headOf reads a folder's HEAD, opening up a folder the turn locked once that is what stops it.
func (s *session) headOf(f *folder) (string, error) {
	if err := unlock(f); err != nil {
		return "", err
	}
	return s.git.head(f.repo)
}

// unlock opens up a folder the turn locked when that is what keeps its repository out of reach.
func unlock(f *folder) error {
	if _, err := os.Stat(filepath.Join(f.repo.gitdir, "HEAD")); isPermission(err) {
		return openTree(f.repo.tree)
	}
	return nil
}

func headMoved(op string, f *folder, head string) error {
	want := f.base
	if f.kept != "" {
		want = f.kept
	}
	if head == want || (f.base != "" && head == f.base) {
		return nil
	}
	return changesession.Refuse(changesession.ReasonHeadMoved,
		fmt.Sprintf("cannot %s: HEAD of %s moved from %s to %s since the turn began", op, f.repo.tree, want, head))
}

// forEach runs fn on every folder, a few at a time, and returns the first failure in folder order.
// Folders are separate repositories and separate work trees, so their commands do not interact.
func forEach(folders []*folder, fn func(*folder) error) error {
	errs := make([]error, len(folders))
	var wg sync.WaitGroup
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, f := range folders {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			errs[i] = fn(f)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// diff compares the workspace on disk with what Begin recorded, one path per top-level entry that differs.
func (s *session) diff() ([]changesession.PathChange, error) {
	top, err := s.listTop()
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	// Every folder that is still a directory with its repository is read, a few at a time.
	var present []*folder
	for _, name := range slices.Sorted(maps.Keys(s.folders)) {
		if f := s.folders[name]; top[name].IsDir() && !lost(f) {
			present = append(present, f)
		}
	}
	states := map[*folder]state{}
	var mu sync.Mutex
	if err := forEach(present, func(f *folder) error {
		st, err := s.git.state(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f.repo.tree, err)
		}
		mu.Lock()
		states[f] = st
		mu.Unlock()
		return nil
	}); err != nil {
		return nil, err
	}

	var paths []changesession.PathChange
	for _, name := range slices.Sorted(maps.Keys(s.folders)) {
		f := s.folders[name]
		mode, exists := top[name]
		switch {
		case !exists:
			paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindRemoved, BeforeDir: true})
		case !mode.IsDir():
			paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindUpdated, BeforeDir: true})
		case lost(f):
			paths = append(paths, changesession.PathChange{Path: name + "/.git", Kind: changesession.KindRemoved, BeforeDir: true})
		case len(states[f].entries) > 0:
			paths = append(paths, changesession.PathChange{Path: name + "/" + states[f].entries[0], Kind: changesession.KindUpdated, BeforeDir: true, AfterDir: true})
		default:
			if info, err := os.Lstat(f.repo.tree); err == nil && info.Mode().Perm() != f.mode {
				paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindUpdated, BeforeDir: true, AfterDir: true})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(top)) {
		_, isFolder := s.folders[name]
		_, wasFile := s.files[name]
		switch {
		case isFolder:
		case top[name].IsDir():
			p := changesession.PathChange{Path: name, Kind: changesession.KindCreated, AfterDir: true}
			if wasFile {
				p.Kind = changesession.KindUpdated
			}
			paths = append(paths, p)
		case !wasFile:
			paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindCreated})
		default:
			now, err := readTopFile(filepath.Join(s.root, name))
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", name, err)
			}
			if !now.equal(s.files[name]) {
				paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindUpdated})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		if _, present := top[name]; !present {
			paths = append(paths, changesession.PathChange{Path: name, Kind: changesession.KindRemoved})
		}
	}
	return paths, nil
}
