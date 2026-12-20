package e2e_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
)

// How launches seed the module cache, and when a test calls coldModuleCache, is documented on the e2e package.

var (
	prebuiltMu sync.Mutex
	// prebuiltTried holds the inputs already offered to the builder, so a module that does not build is tried once.
	// Tests that need the same module wait for the one build, and different modules build side by side.
	prebuiltTried = map[[32]byte]*sync.Once{}
	defaultsOnce  sync.Once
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
	b := prebuiltCache(t)
	scratch := filepath.Join(buildDir, "prebuilt", "defaults")
	defaultsOnce.Do(func() {
		defaults, err := seed.Defaults()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := seed.Seed(scratch, defaults); err != nil {
			t.Fatal(err)
		}
	})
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
			if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
				continue
			}
			key, err := moduleKey(filepath.Join(workspace, ext.Name()), module)
			if err != nil {
				continue
			}
			prebuiltMu.Lock()
			once, tried := prebuiltTried[key]
			if !tried {
				once = &sync.Once{}
				prebuiltTried[key] = once
			}
			prebuiltMu.Unlock()
			once.Do(func() {
				started := time.Now()
				if _, err := b.Build(context.Background(), dir); err != nil {
					t.Logf("prebuild %s/%s: %v", ext.Name(), module, err)
				}
				allowBuildTime(time.Since(started))
			})
		}
	}
}

// moduleKey identifies a module's build inputs. The builder hashes the extension's whole Go module, so a server's
// output also changes with its sibling view, and the key covers every file under the extension directory.
func moduleKey(extension, module string) ([32]byte, error) {
	h := sha256.New()
	io.WriteString(h, filepath.Base(extension)+"\x00"+module+"\x00")
	err := filepath.WalkDir(extension, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(extension, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(content))
		h.Write(content)
		return nil
	})
	return [32]byte(h.Sum(nil)), err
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

// prepareHome readies a disposable HOME and returns the launch environment with its test scheduling allowance.
// It shares the compiler cache and seeds the module cache.
// A HOME outside the process temp directory, such as the real user home, is left unchanged.
func prepareHome(t *testing.T, env []string) []string {
	t.Helper()
	home := homeOf(env)
	if !disposableHome(home) {
		return env
	}
	// The compiler cache lives in the run's build directory, which the bundle build creates.
	binaries(t)
	shareCompilerCache(t, env)
	seedModuleCache(t, home)
	// Explicit settings come last, so tests of the hook can override its default.
	return append([]string{"DM_TEST_WASM_DEADLINE=" + wasmCallGuard().String()}, env...)
}

// disposableHome reports whether home is a directory created under the process temp directory.
// The temp directory itself is not disposable: seeding it would write the shared temp root.
func disposableHome(home string) bool {
	if home == "" {
		return false
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return false
	}
	temp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return false
	}
	// Resolve both or neither. On macOS the temp directory is reached through /var and /private/var.
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		if resolvedTemp, err := filepath.EvalSymlinks(temp); err == nil {
			abs, temp = resolved, resolvedTemp
		}
	}
	rel, err := filepath.Rel(temp, abs)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
