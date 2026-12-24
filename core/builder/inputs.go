package builder

import (
	"context"
	"fmt"
	"go/version"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/vicolby/daddy-menu/sdk"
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

// snapshotInputs copies the inputs of the module at dir into dst. A replace of the SDK module is captured from sdkDir,
// when there is one, wherever the manifest says it points, and the copy's manifest is rewritten to name the captured copy.
func snapshotInputs(ctx context.Context, dir, dst, cacheDir, sdkDir string) (*inputSnapshot, error) {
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
	vendorMode, err := VendorMode(mainTree.copy, mod)
	if err != nil {
		return nil, err
	}
	ancestor := moduleDir
	sources := []string{moduleDir}
	// sdkSource is the captured SDK, once a replace of the SDK module has been mapped to it.
	sdkSource := ""
	for _, replacement := range mod.Replace {
		if replacement.New.Version != "" {
			continue
		}
		var source string
		if sdkDir != "" && replacement.Old.Path == sdk.Module && replacement.Old.Version == "" {
			if vendorMode {
				continue
			}
			resolved, err := filepath.EvalSymlinks(sdkDir)
			if err != nil {
				return nil, fmt.Errorf("the SDK source %s cannot be read: %w", sdkDir, err)
			}
			source, sdkSource = resolved, resolved
			sources = append(sources, source)
		} else {
			if filepath.IsAbs(replacement.New.Path) {
				return nil, fmt.Errorf("local replacement %s must use a relative path for snapshot builds", replacement.Old.Path)
			}
			if vendorMode {
				continue
			}
			source = filepath.Join(moduleDir, replacement.New.Path)
			if resolved, err := filepath.EvalSymlinks(source); err == nil {
				if resolved != source {
					rel, err := filepath.Rel(dir, source)
					if err != nil {
						return nil, err
					}
					return nil, fmt.Errorf("module source %s: symlinks are not supported", rel)
				}
				sources = append(sources, source)
			}
		}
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
	if sdkSource != "" {
		if err := pointSDKAtCapture(mod, moduleCopy, dst, ancestor, sdkSource); err != nil {
			return nil, err
		}
	}
	return &inputSnapshot{root: dst, dir: filepath.Join(moduleCopy, target), sourceRoot: ancestor}, nil
}

// pointSDKAtCapture rewrites the copied manifest of the module in moduleCopy so its replace of the SDK names the copy of
// sdkSource under dst, by a path relative to the module, as every other local replacement is.
func pointSDKAtCapture(mod *modfile.File, moduleCopy, dst, ancestor, sdkSource string) error {
	rel, err := filepath.Rel(ancestor, sdkSource)
	if err != nil {
		return err
	}
	path, err := filepath.Rel(moduleCopy, filepath.Join(dst, rel))
	if err != nil {
		return err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "../") {
		path = "./" + path
	}
	for _, r := range slices.Clone(mod.Replace) {
		if r.Old.Path == sdk.Module && r.Old.Version == "" && r.New.Version == "" {
			if err := mod.DropReplace(r.Old.Path, r.Old.Version); err != nil {
				return err
			}
		}
	}
	if err := mod.AddReplace(sdk.Module, "", path, ""); err != nil {
		return err
	}
	data, err := mod.Format()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(moduleCopy, "go.mod"), data, 0o644)
}

// VendorMode reports whether builds of mod in dir use its vendor directory.
func VendorMode(dir string, mod *modfile.File) (bool, error) {
	if mod.Go == nil || version.Compare("go"+mod.Go.Version, "go1.14") < 0 {
		return false, nil
	}
	info, err := os.Stat(filepath.Join(dir, "vendor"))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err != nil || !info.IsDir() {
		return false, nil
	}
	metadata, err := os.ReadFile(filepath.Join(dir, "vendor", "modules.txt"))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	header, _, _ := strings.Cut(string(metadata), "\n")
	if annotations, ok := strings.CutPrefix(header, "## "); ok {
		for annotation := range strings.SplitSeq(annotations, ";") {
			if strings.TrimSpace(annotation) == "workspace" {
				return false, nil
			}
		}
	}
	return true, nil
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
	roots := withResolved(s.root)
	dir := s.dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		match := diagnosticLine.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		filename := line[match[2]:match[3]]
		if filepath.IsAbs(filename) {
			continue
		}
		mapped := filepath.Join(dir, filename)
		for _, root := range roots {
			rel, err := filepath.Rel(root, mapped)
			if err == nil && filepath.IsLocal(rel) {
				mapped = filepath.Clean(filename)
				break
			}
		}
		lines[i] = mapped + line[match[3]:]
	}
	message = strings.Join(lines, "\n")
	for _, path := range roots {
		message = strings.ReplaceAll(message, path+string(filepath.Separator), strings.TrimSuffix(s.sourceRoot, string(filepath.Separator))+string(filepath.Separator))
	}
	return message
}
