//go:build darwin

package budget_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A packaged test can have a deeply nested HOME in a worktree while the runner's temporary root stays short.
func TestValidationPackagedLaunchInLongWorkspace(t *testing.T) {
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("requires the native desktop (make test-budget)")
	}
	work := t.TempDir()
	bundle := packagedBundle(t, work)
	home := isolatedHome(t, filepath.Join(work, strings.Repeat("x", 80)))
	app := launch(t, bundle, home, "long-path.log")
	t.Logf("packaged core started with a %d-byte HOME: pid=%d", len(home), app.corePID(t))
}
