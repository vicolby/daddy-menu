package seed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/vicolby/daddy-menu/sdk"
)

// legacySDKReplacement is where an earlier build had every extension's go.mod point the SDK: at the sdk directory it
// seeded beside the extensions.
const legacySDKReplacement = "../sdk"

// Migrate retires what an earlier build placed in the workspace and returns the slash paths it changed, sorted.
// That build seeded the SDK into the workspace as sdk/ and a starter widget as starter/, and had each extension's
// go.mod replace the SDK with ../sdk. Migrate removes both directories and points each such replace at sdkDir unless
// the extension has a vendor directory. Those manifests stay unchanged so their replacement records remain consistent
// with vendor/modules.txt. It touches nothing else, and a directory that only has one of those names is a person's own
// extension, which Migrate leaves alone. A failure on one path is joined into the error, naming the path, and the rest
// are still migrated. A missing workspace has nothing to migrate.
func Migrate(workspace, sdkDir string) ([]string, error) {
	root, err := filepath.EvalSymlinks(workspace)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve workspace %s: %w", workspace, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var changed []string
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(root, name)
		mod, err := readGoMod(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch {
		case mod == nil:
		case name == "sdk" && mod.Module != nil && mod.Module.Mod.Path == sdk.Module,
			name == "starter" && mod.Module != nil && mod.Module.Mod.Path == "starter" && replacesLegacy(mod):
			if err := os.RemoveAll(dir); err != nil {
				errs = append(errs, err)
			} else {
				changed = append(changed, name)
			}
		case replacesLegacy(mod):
			vendor, err := os.Stat(filepath.Join(dir, "vendor"))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
				continue
			}
			if err == nil && vendor.IsDir() {
				continue
			}
			if err := repoint(dir, mod, sdkDir); err != nil {
				errs = append(errs, err)
			} else {
				changed = append(changed, name+"/go.mod")
			}
		}
	}
	slices.Sort(changed)
	return changed, errors.Join(errs...)
}

// readGoMod parses dir's go.mod. It returns nil for a directory with none, or whose go.mod does not parse: that is not
// something the seeder wrote, so it is not the seeder's to repair.
func readGoMod(dir string) (*modfile.File, error) {
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse(path, data, nil)
	if err != nil {
		return nil, nil
	}
	return mod, nil
}

// replacesLegacy reports whether mod replaces the SDK with the directory an earlier build seeded.
func replacesLegacy(mod *modfile.File) bool {
	return slices.ContainsFunc(mod.Replace, func(r *modfile.Replace) bool {
		return r.Old.Path == sdk.Module && r.New.Version == "" && r.New.Path == legacySDKReplacement
	})
}

// repoint rewrites dir's go.mod so its replace of the SDK names sdkDir, keeping the rest of the file as it was.
func repoint(dir string, mod *modfile.File, sdkDir string) error {
	for _, r := range mod.Replace {
		if r.Old.Path == sdk.Module && r.New.Version == "" && r.New.Path == legacySDKReplacement {
			if err := mod.AddReplace(sdk.Module, r.Old.Version, sdkDir, ""); err != nil {
				return err
			}
		}
	}
	data, err := mod.Format()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "go.mod")
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := writeAtomic(path, data); err != nil {
		return err
	}
	return os.Chmod(path, info.Mode().Perm())
}
