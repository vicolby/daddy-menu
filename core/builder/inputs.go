package builder

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

type inputTree struct {
	source string
	copy   string
}

type inputSnapshot struct {
	root       string
	dir        string
	sourceRoot string
}

func snapshotInputs(ctx context.Context, dir, dst, cacheDir string) (*inputSnapshot, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("read module source %s: %w", dir, err)
	}
	dir = resolved
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("module source %s is not a directory", dir)
	}
	moduleDir := dir
	for {
		_, err := os.Stat(filepath.Join(moduleDir, "go.mod"))
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
		parent := filepath.Dir(moduleDir)
		if parent == moduleDir {
			return nil, fmt.Errorf("module source %s has no enclosing go.mod", dir)
		}
		moduleDir = parent
	}
	cacheDir, err = filepath.EvalSymlinks(cacheDir)
	if err != nil {
		return nil, err
	}
	mainTree := inputTree{source: moduleDir, copy: dst + "-module"}
	if err := copyInputTree(ctx, mainTree, cacheDir, dir, nil); err != nil {
		return nil, err
	}
	target, err := filepath.Rel(moduleDir, dir)
	if err != nil {
		return nil, err
	}
	for path := filepath.Join(mainTree.copy, target); path != mainTree.copy; path = filepath.Dir(path) {
		_, err := os.Stat(filepath.Join(path, "go.mod"))
		if err == nil {
			return nil, fmt.Errorf("module manifest changed while reading source %s", dir)
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
	}
	manifest, err := os.ReadFile(filepath.Join(mainTree.copy, "go.mod"))
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse(filepath.Join(moduleDir, "go.mod"), manifest, nil)
	if err != nil {
		return nil, err
	}
	ancestor := moduleDir
	sources := []string{moduleDir}
	for _, replacement := range mod.Replace {
		if replacement.New.Version != "" {
			continue
		}
		if filepath.IsAbs(replacement.New.Path) {
			return nil, fmt.Errorf("local replacement %s must use a relative path for snapshot builds", replacement.Old.Path)
		}
		source := filepath.Join(moduleDir, replacement.New.Path)
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil {
			return nil, fmt.Errorf("read local replacement %s: %w", replacement.Old.Path, err)
		}
		if resolved != source {
			rel, err := filepath.Rel(dir, source)
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("module source %s: symlinks are not supported", rel)
		}
		sources = append(sources, source)
		for {
			rel, err := filepath.Rel(ancestor, source)
			if err != nil {
				return nil, err
			}
			if filepath.IsLocal(rel) {
				break
			}
			ancestor = filepath.Dir(ancestor)
		}
	}
	moduleRel, err := filepath.Rel(ancestor, moduleDir)
	if err != nil {
		return nil, err
	}
	moduleCopy := filepath.Join(dst, moduleRel)
	if err := os.MkdirAll(filepath.Dir(moduleCopy), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(mainTree.copy, moduleCopy); err != nil {
		return nil, err
	}
	for i, source := range sources[1:] {
		rel, err := filepath.Rel(ancestor, source)
		if err != nil {
			return nil, err
		}
		if err := copyInputTree(ctx, inputTree{source: source, copy: filepath.Join(dst, rel)}, cacheDir, dir, sources[:i+1]); err != nil {
			return nil, err
		}
	}
	return &inputSnapshot{root: dst, dir: filepath.Join(moduleCopy, target), sourceRoot: ancestor}, nil
}

func copyInputTree(ctx context.Context, tree inputTree, cacheDir, dir string, captured []string) error {
	return filepath.WalkDir(tree.source, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("read module source: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, source := range captured {
			rel, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			if filepath.IsLocal(rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if path == cacheDir || d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(tree.source, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(tree.copy, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			return fmt.Errorf("module source %s: symlinks are not supported", rel)
		}
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("module source %s: not a regular file", path)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, content, 0o644)
	})
}

func (s *inputSnapshot) originalPaths(message string) string {
	for _, path := range withResolved(s.root) {
		message = strings.ReplaceAll(message, path+string(filepath.Separator), strings.TrimSuffix(s.sourceRoot, string(filepath.Separator))+string(filepath.Separator))
	}
	return message
}
