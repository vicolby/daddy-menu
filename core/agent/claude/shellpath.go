package claude

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// lookPath finds name in the directories of path. A name with a slash is used as given.
func lookPath(name, path string) (string, error) {
	if strings.ContainsRune(name, filepath.Separator) {
		return exec.LookPath(name)
	}
	for _, d := range filepath.SplitList(path) {
		candidate := filepath.Join(d, name)
		if found, err := exec.LookPath(candidate); err == nil {
			return found, nil
		}
	}
	return "", exec.ErrNotFound
}
