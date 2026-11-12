package statedir_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/statedir"
)

func TestDirIsUnderHomeForAPackagedCore(t *testing.T) {
	home := t.TempDir()
	exe := "/Applications/DaddyMenu.app/Contents/MacOS/core"
	dir, err := statedir.Dir(exe, home)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".daddy-menu"); dir != want {
		t.Fatalf("dir %s, want %s", dir, want)
	}
	if want := filepath.Join(home, ".daddy-menu", "extensions"); statedir.Workspace(dir) != want {
		t.Fatalf("workspace %s, want %s", statedir.Workspace(dir), want)
	}
}

func TestDirIsAGitignoredDevCopyForASourceCore(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := statedir.Dir(filepath.Join(repo, "build", "core"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(repo, ".daddy-menu"); dir != want {
		t.Fatalf("dir %s, want %s", dir, want)
	}
	check := exec.Command("git", "check-ignore", "--no-index", "--quiet", "--", statedir.Workspace(dir))
	check.Dir = repo
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("dev workspace is not ignored: %v\n%s", err, out)
	}
}

func TestDirRefusesASourceCoreOutsideTheRepository(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "core")
	_, err := statedir.Dir(exe, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), exe) {
		t.Fatalf("err %v does not name %s", err, exe)
	}
}

func TestDirRefusesAPackagedCoreWithoutAHome(t *testing.T) {
	exe := "/Applications/DaddyMenu.app/Contents/MacOS/core"
	_, err := statedir.Dir(exe, "")
	if err == nil || !strings.Contains(err.Error(), exe) {
		t.Fatalf("err %v does not name %s", err, exe)
	}
}
