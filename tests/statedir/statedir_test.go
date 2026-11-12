package statedir_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/statedir"
)

func noEnv(string) string { return "" }

func TestDirIsUnderHomeForAPackagedCore(t *testing.T) {
	home := t.TempDir()
	exe := "/Applications/DaddyMenu.app/Contents/MacOS/core"
	dir, err := statedir.Dir(exe, noEnv, home)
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
	dir, err := statedir.Dir(filepath.Join(repo, "build", "core"), noEnv, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(repo, ".daddy-menu"); dir != want {
		t.Fatalf("dir %s, want %s", dir, want)
	}
	ignore, err := os.ReadFile(filepath.Join(repo, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains("\n"+string(ignore), "\n/.daddy-menu/\n") {
		t.Fatal(".gitignore does not ignore the dev copy")
	}
}

func TestDirHonorsTheEnvironmentOverride(t *testing.T) {
	override := t.TempDir()
	env := func(key string) string {
		if key == statedir.EnvHome {
			return override
		}
		return ""
	}
	dir, err := statedir.Dir("/Applications/DaddyMenu.app/Contents/MacOS/core", env, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if dir != override {
		t.Fatalf("dir %s, want %s", dir, override)
	}
}

func TestDirRefusesASourceCoreOutsideTheRepository(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "core")
	_, err := statedir.Dir(exe, noEnv, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), statedir.EnvHome) {
		t.Fatalf("err %v does not name %s", err, statedir.EnvHome)
	}
}

func TestDirRefusesAPackagedCoreWithoutAHome(t *testing.T) {
	_, err := statedir.Dir("/Applications/DaddyMenu.app/Contents/MacOS/core", noEnv, "")
	if err == nil || !strings.Contains(err.Error(), statedir.EnvHome) {
		t.Fatalf("err %v does not name %s", err, statedir.EnvHome)
	}
}
