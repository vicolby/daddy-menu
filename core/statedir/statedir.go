// Package statedir locates the core's runtime state: the extension workspace and everything else it keeps on disk.
package statedir

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnvHome names a runtime state directory that overrides the one the core would choose.
const EnvHome = "DADDY_MENU_HOME"

// Dir returns the runtime state directory for a core whose executable is exe.
// A packaged core keeps its state in home's .daddy-menu, never in the app bundle.
// A core built in a source checkout keeps it in the checkout's gitignored .daddy-menu dev copy.
func Dir(exe string, getenv func(string) string, home string) (string, error) {
	if dir := getenv(EnvHome); dir != "" {
		return filepath.Abs(dir)
	}
	if strings.Contains(filepath.ToSlash(exe), ".app/Contents/MacOS/") {
		if home == "" {
			return "", fmt.Errorf("packaged core at %s has no home directory; set %s", exe, EnvHome)
		}
		return filepath.Join(home, ".daddy-menu"), nil
	}
	for dir := filepath.Dir(exe); ; {
		if isCheckout(dir) {
			return filepath.Join(dir, ".daddy-menu"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("core at %s is neither in an app bundle nor in a source checkout; set %s", exe, EnvHome)
		}
		dir = parent
	}
}

// Workspace returns the extension workspace inside the runtime state directory dir.
func Workspace(dir string) string { return filepath.Join(dir, "extensions") }

func isCheckout(dir string) bool {
	for _, marker := range []string{"core/go.mod", "sdk/go.mod"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err != nil {
			return false
		}
	}
	return true
}
