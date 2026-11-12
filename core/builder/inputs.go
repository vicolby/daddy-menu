package builder

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/mod/modfile"
)

type inputTree struct {
	source string
	copy   string
}

type inputSnapshot struct {
	root     string
	dir      string
	manifest []byte
	trees    []inputTree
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
	s := &inputSnapshot{root: dst}
	mainTree := inputTree{source: moduleDir, copy: filepath.Join(dst, "module")}
	if err := copyInputTree(ctx, mainTree, cacheDir); err != nil {
		return nil, err
	}
	s.trees = append(s.trees, mainTree)
	rel, err := filepath.Rel(moduleDir, dir)
	if err != nil {
		return nil, err
	}
	s.dir = filepath.Join(mainTree.copy, rel)
	for path := s.dir; path != mainTree.copy; path = filepath.Dir(path) {
		_, err := os.Stat(filepath.Join(path, "go.mod"))
		if err == nil {
			return nil, fmt.Errorf("module manifest changed while reading source %s", dir)
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
	}
	manifestPath := filepath.Join(mainTree.copy, "go.mod")
	s.manifest, err = os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse(filepath.Join(moduleDir, "go.mod"), s.manifest, nil)
	if err != nil {
		return nil, err
	}
	replacements := append([]*modfile.Replace(nil), mod.Replace...)
	sort.Slice(replacements, func(i, j int) bool {
		if replacements[i].Old.Path == replacements[j].Old.Path {
			return replacements[i].Old.Version < replacements[j].Old.Version
		}
		return replacements[i].Old.Path < replacements[j].Old.Path
	})
	for _, replacement := range replacements {
		if replacement.New.Version != "" {
			continue
		}
		source := replacement.New.Path
		if !filepath.IsAbs(source) {
			source = filepath.Join(moduleDir, source)
		}
		source, err = filepath.EvalSymlinks(source)
		if err != nil {
			return nil, fmt.Errorf("read local replacement %s: %w", replacement.Old.Path, err)
		}
		name := fmt.Sprintf("replace-%d", len(s.trees)-1)
		tree := inputTree{source: source, copy: filepath.Join(dst, name)}
		if err := copyInputTree(ctx, tree, cacheDir); err != nil {
			return nil, err
		}
		s.trees = append(s.trees, tree)
		if err := mod.AddReplace(replacement.Old.Path, replacement.Old.Version, filepath.ToSlash(filepath.Join("..", name)), ""); err != nil {
			return nil, err
		}
	}
	manifest, err := mod.Format()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(manifestPath, manifest, 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

func copyInputTree(ctx context.Context, tree inputTree, cacheDir string) error {
	return filepath.WalkDir(tree.source, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("read module source: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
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
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("module source %s: not a regular file (symlinked directories are not supported)", path)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, content, 0o644)
	})
}

func (s *inputSnapshot) originalPaths(message string) string {
	for _, tree := range s.trees {
		for _, path := range withResolved(tree.copy) {
			message = strings.ReplaceAll(message, path+string(filepath.Separator), tree.source+string(filepath.Separator))
		}
	}
	return message
}
