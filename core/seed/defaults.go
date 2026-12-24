package seed

import (
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/vicolby/daddy-menu/extensions"
	"github.com/vicolby/daddy-menu/sdk"
)

// sdkDirPlaceholder and sdkReplacePlaceholder stand for the SDK directory in the workspace instructions.
// The first is the path as prose, the second as go.mod writes it.
const (
	sdkDirPlaceholder     = "{{SDK_DIR}}"
	sdkReplacePlaceholder = "{{SDK_REPLACE}}"
)

// Defaults returns the managed defaults of the extension workspace: its agent instructions, which name sdkDir, the
// absolute directory the SDK source is read from. The workspace ships no extension.
func Defaults(sdkDir string) (Set, error) {
	files := map[string][]byte{}
	if err := add(files, extensions.Defaults, ""); err != nil {
		return Set{}, err
	}
	text := strings.NewReplacer(sdkDirPlaceholder, sdkDir, sdkReplacePlaceholder, goModPath(sdkDir)).Replace(string(files["AGENTS.md"]))
	if strings.Contains(text, "{{") {
		return Set{}, fmt.Errorf("seed: the workspace instructions leave a placeholder unfilled")
	}
	files["AGENTS.md"] = []byte(text)
	return Set{Files: files}, nil
}

// SDK returns the managed side of the SDK directory: the SDK's own source, owned whole.
func SDK() (Set, error) {
	files := map[string][]byte{}
	if err := add(files, sdk.Source, ""); err != nil {
		return Set{}, err
	}
	return Set{Files: files, Owned: []string{"."}}, nil
}

// goModPath returns p as a go.mod file writes a path: bare, or quoted when it holds a character that would end the token.
func goModPath(p string) string {
	if strings.ContainsAny(p, " \t\"'`\\") {
		return strconv.Quote(p)
	}
	return p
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
