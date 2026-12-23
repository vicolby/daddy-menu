package builder_test

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/builder"
)

// pinnedVersion returns the "version command prints" column of a tool's row in toolchain/pins.txt.
func pinnedVersion(t *testing.T, tool string) string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "toolchain", "pins.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		cols := strings.Fields(s.Text())
		if len(cols) >= 3 && cols[0] == tool && !strings.HasPrefix(cols[0], "#") {
			return cols[2]
		}
	}
	t.Fatalf("toolchain/pins.txt has no %s row", tool)
	return ""
}

// The builder accepts exactly one TinyGo, and CI installs the one in toolchain/pins.txt.
// This fails when a pin moves without the builder's constant, or the other way round.
func TestBuilderAcceptsThePinnedToolchain(t *testing.T) {
	fakeToolchain(t, fake{tinygoVersion: pinnedVersion(t, "tinygo"), goVersion: pinnedVersion(t, "go")})
	if _, err := builder.New(t.TempDir(), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok")); err != nil {
		t.Fatalf("the pinned TinyGo and Go were refused: %v", err)
	}
}
