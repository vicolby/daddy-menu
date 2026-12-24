// Package seed keeps the managed defaults in the extension workspace and the SDK source in its own directory.
// The workspace is shared with the user and the embedded agent; the seeder owns only the managed side of it.
// The SDK directory is the host's alone.
package seed

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Set is the managed side of a directory.
type Set struct {
	// Files maps each managed file's slash-separated path in the directory to its content.
	Files map[string][]byte
	// Owned names top-level directories the host owns whole: a file in one that Files does not list is removed.
	// "." names the directory itself, so it holds nothing but Files.
	Owned []string
}

// Report is what one Seed changed on disk.
type Report struct {
	// Workspace is the directory seeded, with symlinks resolved.
	Workspace string
	// Written and Removed are the slash-separated workspace paths created or replaced, and deleted, sorted.
	Written []string
	Removed []string
}

// Seed makes the directory hold the set's managed files and nothing else in the directories the set owns.
// It creates a missing directory and writes through a symlinked one without replacing the link,
// unless the set owns the directory itself ("."): then a symlink there is replaced by a real directory and never followed.
// A file outside the set and outside its owned directories, such as a user extension, is never touched.
// Each file is replaced atomically, and only when its content differs.
// A failure on one path is joined into the error, naming the path, and the rest are still seeded.
func Seed(workspace string, set Set) (Report, error) {
	var report Report
	if slices.Contains(set.Owned, ".") {
		// The set prunes the whole directory, so a link there must not stand in for it: what it points at is not ours to prune.
		if info, err := os.Lstat(workspace); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			if err := os.Remove(workspace); err != nil {
				return report, fmt.Errorf("replace symlink %s: %w", workspace, err)
			}
		}
	}
	if _, err := os.Lstat(workspace); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			return report, err
		}
	}
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return report, fmt.Errorf("resolve workspace %s: %w", workspace, err)
	}
	if info, err := os.Stat(root); err != nil {
		return report, err
	} else if !info.IsDir() {
		return report, fmt.Errorf("workspace %s is not a directory", root)
	}
	report.Workspace = root

	var errs []error
	for _, dir := range slices.Sorted(slices.Values(set.Owned)) {
		removed, err := prune(root, dir, set.Files)
		report.Removed = append(report.Removed, removed...)
		errs = append(errs, err)
	}
	for _, p := range slices.Sorted(maps.Keys(set.Files)) {
		written, err := place(root, p, set.Files[p])
		if written {
			report.Written = append(report.Written, p)
		}
		errs = append(errs, err)
	}
	slices.Sort(report.Removed)
	return report, errors.Join(errs...)
}

// prune removes from the owned directory dir every entry the set does not list, and the directories that leaves empty.
// The directory "." is root itself, which stays.
// It never follows a symlink: a link at dir or an unlisted path is itself removed.
// A link at a listed file is left for place to replace atomically.
func prune(root, dir string, files map[string][]byte) ([]string, error) {
	top := filepath.Join(root, dir)
	info, err := os.Lstat(top)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if err := os.Remove(top); err != nil {
			return nil, err
		}
		return []string{dir}, nil
	}

	var removed, dirs []string
	var errs []error
	walkErr := filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		_, listed := files[rel]
		switch {
		case d.IsDir() && listed:
			if err := os.RemoveAll(p); err != nil {
				errs = append(errs, err)
			} else {
				removed = append(removed, rel)
			}
			return fs.SkipDir
		case d.IsDir():
			dirs = append(dirs, p)
		case !listed:
			if err := os.Remove(p); err != nil {
				errs = append(errs, err)
			} else {
				removed = append(removed, rel)
			}
		}
		return nil
	})
	// Children come after their parents in walk order, so the reverse empties each directory before its parent.
	// A directory that still holds a file fails to remove and stays.
	for _, d := range slices.Backward(dirs) {
		if d != root {
			_ = os.Remove(d)
		}
	}
	return removed, errors.Join(append(errs, walkErr)...)
}

// place writes data at the slash path p under root unless it is already there, and reports whether it wrote.
func place(root, p string, data []byte) (bool, error) {
	target := filepath.Join(root, filepath.FromSlash(p))
	if err := mkdirs(root, path.Dir(p)); err != nil {
		return false, err
	}
	info, err := os.Lstat(target)
	switch {
	case err == nil && info.IsDir():
		return false, fmt.Errorf("seed %s: a directory is in the way", target)
	case err == nil && info.Mode().IsRegular():
		if current, err := os.ReadFile(target); err == nil && bytes.Equal(current, data) {
			return false, nil
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, err
	}
	// A symlink in the file's place is replaced by the rename, never written through.
	if err := writeAtomic(target, data); err != nil {
		return false, err
	}
	return true, nil
}

// mkdirs creates each missing directory of the slash path dir under root, refusing to pass through anything but a real directory.
func mkdirs(root, dir string) error {
	if dir == "." {
		return nil
	}
	p := root
	for _, part := range strings.Split(dir, "/") {
		p = filepath.Join(p, part)
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(p, 0o755); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("seed %s: not a directory", p)
		}
	}
	return nil
}

// writeAtomic writes data beside target and renames it into place, so a crash never leaves a partial managed file.
func writeAtomic(target string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".seed-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), target)
	}
	return err
}
