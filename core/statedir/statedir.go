// Package statedir locates the core's runtime state: the extension workspace, the SDK source, and everything else it keeps on disk.
package statedir

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Dir returns the runtime state directory for a core whose executable is exe.
// A packaged core keeps its state in home's .daddy-menu, never in the app bundle.
// A core built in a source checkout keeps it in the checkout's gitignored .daddy-menu dev copy.
func Dir(exe string, home string) (string, error) {
	if strings.Contains(filepath.ToSlash(exe), ".app/Contents/MacOS/") {
		if home == "" {
			return "", fmt.Errorf("packaged core at %s has no home directory", exe)
		}
		return filepath.Join(home, ".daddy-menu"), nil
	}
	for dir := filepath.Dir(exe); ; {
		if isCheckout(dir) {
			return filepath.Join(dir, ".daddy-menu"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("core at %s is neither in an app bundle nor in a source checkout", exe)
		}
		dir = parent
	}
}

// Workspace returns the extension workspace inside the runtime state directory dir.
func Workspace(dir string) string { return filepath.Join(dir, "extensions") }

// SDK returns where the core keeps the SDK source that extensions build against, inside the runtime state directory dir.
// It sits beside the workspace, never inside it: the agent reads it and the host owns it.
func SDK(dir string) string { return filepath.Join(dir, "sdk") }

// Agent returns where the agent adapter called name keeps its CLI's own state inside the runtime state directory dir,
// such as session transcripts. It sits beside the workspace, never inside it.
func Agent(dir, name string) string { return filepath.Join(dir, "agents", name) }

func isCheckout(dir string) bool {
	for _, marker := range []string{"core/go.mod", "sdk/go.mod"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err != nil {
			return false
		}
	}
	return true
}
