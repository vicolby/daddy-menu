package snapshot

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/vicolby/daddy-menu/core/changesession"
)

const gitName = ".git"

type entryType uint8

const (
	typeDir entryType = iota + 1
	typeFile
	typeSymlink
	typeOther
)

type entry struct {
	typ    entryType
	mode   fs.FileMode
	size   int64
	target string
}

// tree maps each path under a root, relative and slash-separated, to its entry; "" is the root.
type tree map[string]entry

type treeMode uint8

const (
	snapshotTree treeMode = iota
	workspaceTree
	restoreTree
)

// readTree walks root without following symlinks.
// It skips every .git entry and returns their paths and file metadata.
func readTree(root string, mode treeMode) (tree, map[string]fs.FileInfo, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		if mode == snapshotTree {
			return nil, nil, fmt.Errorf("%s is not a directory", root)
		}
		return tree{"": {typ: typeOther}}, map[string]fs.FileInfo{}, nil
	}
	t := tree{"": {typ: typeDir, mode: modeOf(info)}}
	gits := map[string]fs.FileInfo{}
	var walk func(rel string) error
	walk = func(rel string) error {
		if e := t[rel]; mode == restoreTree && e.mode&0o500 != 0o500 {
			if err := os.Chmod(filepath.Join(root, filepath.FromSlash(rel)), e.mode|0o500); err != nil {
				return err
			}
		}
		dirents, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		for _, d := range dirents {
			p := path.Join(rel, d.Name())
			info, err := d.Info()
			if err != nil {
				return err
			}
			if d.Name() == gitName {
				gits[p] = info
				continue
			}
			full := filepath.Join(root, filepath.FromSlash(p))
			switch {
			case info.Mode().IsDir():
				t[p] = entry{typ: typeDir, mode: modeOf(info)}
				if err := walk(p); err != nil {
					return err
				}
			case info.Mode().IsRegular():
				t[p] = entry{typ: typeFile, mode: modeOf(info), size: info.Size()}
			case info.Mode()&fs.ModeSymlink != 0:
				var target string
				if mode != restoreTree {
					target, err = os.Readlink(full)
					if err != nil {
						return err
					}
				}
				t[p] = entry{typ: typeSymlink, mode: modeOf(info), target: target}
			default:
				if mode == snapshotTree {
					return changesession.Refuse(changesession.ReasonUnsupportedEntry,
						fmt.Sprintf("%s is a %s, which a change session cannot record", full, info.Mode().Type()))
				}
				t[p] = entry{typ: typeOther}
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return nil, nil, err
	}
	return t, gits, nil
}

func modeOf(info fs.FileInfo) fs.FileMode {
	return info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
}

// sortedPaths lists the paths of t in order; a directory sorts before everything under it.
func sortedPaths(t tree) []string {
	paths := make([]string, 0, len(t))
	for p := range t {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

// sameEntry reports whether two entries match in type, mode, link target, and contents.
func sameEntry(a entry, aPath string, b entry, bPath string) (bool, error) {
	if a.typ != b.typ || a.mode != b.mode || a.target != b.target || a.size != b.size {
		return false, nil
	}
	if a.typ != typeFile {
		return true, nil
	}
	return sameContents(aPath, bPath)
}

func sameContents(aPath, bPath string) (bool, error) {
	fa, err := os.Open(aPath)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(bPath)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(fa, bufA)
		nb, errB := io.ReadFull(fb, bufB)
		if !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		doneA, doneB := isEOF(errA), isEOF(errB)
		if errA != nil && !doneA {
			return false, errA
		}
		if errB != nil && !doneB {
			return false, errB
		}
		if doneA || doneB {
			return doneA == doneB, nil
		}
	}
}

func isEOF(err error) bool {
	return err == io.EOF || err == io.ErrUnexpectedEOF
}

// copyTree copies every entry of t from src into the existing directory dst, then applies directory and symlink modes.
func copyTree(t tree, src, dst string) error {
	for _, p := range sortedPaths(t) {
		e := t[p]
		from, to := filepath.Join(src, filepath.FromSlash(p)), filepath.Join(dst, filepath.FromSlash(p))
		var err error
		switch {
		case p == "":
		case e.typ == typeDir:
			err = os.Mkdir(to, 0o700)
		case e.typ == typeFile:
			err = copyFile(from, to, e.mode)
		case e.typ == typeSymlink:
			err = os.Symlink(e.target, to)
		}
		if err != nil {
			return err
		}
	}
	return applyModes(t, dst, 0o700)
}

// applyModes sets directory and symlink modes under root, children before parents, and root to rootMode.
func applyModes(t tree, root string, rootMode fs.FileMode) error {
	paths := sortedPaths(t)
	for _, p := range slices.Backward(paths) {
		e := t[p]
		if e.typ == typeDir && p != "" {
			if err := os.Chmod(filepath.Join(root, filepath.FromSlash(p)), e.mode); err != nil {
				return err
			}
		} else if e.typ == typeSymlink {
			link, err := os.OpenFile(filepath.Join(root, filepath.FromSlash(p)), os.O_RDONLY|syscall.O_SYMLINK, 0)
			if err != nil {
				return err
			}
			if err := errors.Join(link.Chmod(e.mode), link.Close()); err != nil {
				return err
			}
		}
	}
	return os.Chmod(root, rootMode)
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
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
