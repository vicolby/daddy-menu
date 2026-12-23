package gitrepo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/vicolby/daddy-menu/core/changesession"
)

var errNotDir = syscall.ENOTDIR

func resolveWorkspace(workspace string) (string, error) {
	// An empty path would resolve to the current directory, which is nobody's workspace.
	if workspace == "" {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, "there is no workspace")
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, "workspace "+workspace+": "+err.Error())
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, "workspace "+workspace+": "+err.Error())
	}
	if !info.IsDir() {
		return "", changesession.Refuse(changesession.ReasonWorkspaceUnusable, "workspace "+workspace+" is not a directory")
	}
	return root, nil
}

// openDir gives the owner access to a directory the turn locked.
func openDir(path string, info fs.FileInfo) error {
	if info.Mode().Perm()&0o700 == 0o700 {
		return nil
	}
	return os.Chmod(path, info.Mode().Perm()|0o700)
}

// openTree gives the owner access to every directory under root that a turn locked, without following symlinks.
func openTree(root string) error {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return err
	}
	if err := openDir(root, info); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type().IsDir() {
			if err := openTree(filepath.Join(root, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeTree removes p and everything under it without following symlinks, first opening up read-only directories.
func removeTree(p string) error {
	err := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0o700)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.RemoveAll(p)
}

// removeEmptyDirs removes root and every directory under it that holds nothing, deepest first, without following symlinks.
// A directory that still holds something stays, and a .git is not entered.
func removeEmptyDirs(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case !d.IsDir():
			return nil
		case d.Name() == ".git":
			return filepath.SkipDir
		}
		dirs = append(dirs, path)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, dir := range slices.Backward(dirs) {
		if err := os.Remove(dir); err != nil && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// isPermission reports whether err is a refusal of access, from the operating system or reported by git.
func isPermission(err error) bool {
	return err != nil && (errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "Permission denied"))
}
