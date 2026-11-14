package seed

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/vicolby/daddy-menu/extensions"
	"github.com/vicolby/daddy-menu/sdk"
)

// SDKDir is where the workspace holds the SDK, beside the extensions that build against it.
const SDKDir = "sdk"

// Defaults returns the managed defaults the host ships: the SDK, the workspace agent instructions, and the starter widget.
// The host owns the SDK and every shipped extension whole.
func Defaults() (Set, error) {
	set := Set{Files: map[string][]byte{}, Owned: []string{SDKDir}}
	if err := add(set.Files, sdk.Source, SDKDir+"/"); err != nil {
		return Set{}, err
	}
	if err := add(set.Files, extensions.Defaults, ""); err != nil {
		return Set{}, err
	}
	sdkModule, goLine, err := moduleHeader(set.Files[SDKDir+"/go.mod"])
	if err != nil {
		return Set{}, err
	}
	entries, err := fs.ReadDir(extensions.Defaults, ".")
	if err != nil {
		return Set{}, err
	}
	for _, e := range entries {
		if e.IsDir() {
			set.Extensions = append(set.Extensions, e.Name())
		}
	}
	for _, id := range set.Extensions {
		set.Owned = append(set.Owned, id)
		set.Files[id+"/go.mod"] = fmt.Appendf(nil, "module %s\n\n%s\n\nrequire %s v0.0.0\n\nreplace %s => ../%s\n",
			id, goLine, sdkModule, sdkModule, SDKDir)
	}
	return set, nil
}

// add copies every file of fsys into files under prefix.
func add(files map[string][]byte, fsys fs.FS, prefix string) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		files[prefix+p] = data
		return err
	})
}

// moduleHeader returns the SDK's module path and its go directive line, which each shipped extension's go.mod repeats.
func moduleHeader(goMod []byte) (module, goLine string, err error) {
	for _, line := range strings.Split(string(goMod), "\n") {
		line = strings.TrimSpace(line)
		if m, ok := strings.CutPrefix(line, "module "); ok {
			module = m
		}
		if strings.HasPrefix(line, "go ") {
			goLine = line
		}
	}
	if module == "" || goLine == "" {
		return "", "", fmt.Errorf("seed: the SDK go.mod lacks a module path or go directive")
	}
	return module, goLine, nil
}
