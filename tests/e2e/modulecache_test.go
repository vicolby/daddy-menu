package e2e_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
)

// Most tests are about what a running core does with a widget, not about building it. Building starter and fixture
// extensions from an empty module cache in every disposable HOME costs about ten seconds each, so the package builds each
// distinct module once, with the core's own builder, into a cache shared by the run, and every launch starts from a copy
// of it in its HOME's .daddy-menu/cache/modules. A module is addressed by the hash of its inputs, so a seeded module is
// used exactly when the core would have built the same one.
//
// A test about a real first build calls coldModuleCache for its HOME before launching, and the core builds from scratch.

var (
	prebuiltMu sync.Mutex
	// prebuiltTried holds the inputs already offered to the builder, so a module that does not build is tried once.
	prebuiltTried = map[[32]byte]bool{}
	cold          sync.Map
)

// coldModuleCache keeps home's launch from being seeded, so its first builds run for real.
func coldModuleCache(home string) { cold.Store(home, true) }

// prebuiltCache is the run's shared module cache. It lives beside the dev bundle and is removed with it.
func prebuiltCache(t *testing.T) *builder.Builder {
	t.Helper()
	binaries(t)
	return builder.New(filepath.Join(buildDir, "prebuilt"))
}

func prebuiltPath() string { return filepath.Join(buildDir, "prebuilt", "cache", "modules") }

// seedModuleCache puts every module built so far, and those of home's workspace and of the shipped defaults, into home's
// module cache.
func seedModuleCache(t *testing.T, home string) {
	t.Helper()
	if _, isCold := cold.Load(home); isCold {
		return
	}
	prebuiltMu.Lock()
	defer prebuiltMu.Unlock()
	b := prebuiltCache(t)
	defaults, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(buildDir, "prebuilt", "defaults")
	if _, err := os.Stat(scratch); errors.Is(err, fs.ErrNotExist) {
		if _, err := seed.Seed(scratch, defaults); err != nil {
			t.Fatal(err)
		}
	}
	prebuild(t, b, scratch)
	prebuild(t, b, statedir.Workspace(filepath.Join(home, ".daddy-menu")))

	dst := filepath.Join(home, ".daddy-menu", "cache", "modules")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(prebuiltPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".wasm") {
			continue
		}
		linkOrCopy(t, filepath.Join(prebuiltPath(), e.Name()), filepath.Join(dst, e.Name()))
	}
}

// prebuild builds every view and server module under a workspace once. A module that does not compile is left for the
// core to report.
func prebuild(t *testing.T, b *builder.Builder, workspace string) {
	t.Helper()
	extensions, err := os.ReadDir(workspace)
	if err != nil {
		return
	}
	for _, ext := range extensions {
		if !ext.IsDir() || ext.Name() == seed.SDKDir {
			continue
		}
		for _, module := range []string{"view", "server"} {
			dir := filepath.Join(workspace, ext.Name(), module)
			source, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				continue
			}
			gomod, _ := os.ReadFile(filepath.Join(workspace, ext.Name(), "go.mod"))
			key := sha256.Sum256(append(append([]byte(module+"\x00"), gomod...), source...))
			if prebuiltTried[key] {
				continue
			}
			prebuiltTried[key] = true
			if _, err := b.Build(context.Background(), dir); err != nil {
				t.Logf("prebuild %s/%s: %v", ext.Name(), module, err)
			}
		}
	}
}

func linkOrCopy(t *testing.T, src, dst string) {
	t.Helper()
	if _, err := os.Lstat(dst); err == nil {
		return
	}
	if err := os.Link(src, dst); err == nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// homeOf is the HOME an environment names.
func homeOf(env []string) string {
	home := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "HOME="); ok {
			home = value
		}
	}
	return home
}

// prepareHome readies a disposable HOME for a launch: it shares the compiler cache and seeds the module cache.
func prepareHome(t *testing.T, env []string) {
	t.Helper()
	shareCompilerCache(t, env)
	seedModuleCache(t, homeOf(env))
}
