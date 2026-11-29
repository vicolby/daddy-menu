package builder_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/vicolby/daddy-menu/core/builder"
)

// bundleOfRealTools lays out the pinned tools as the release bundle's Contents/Resources/toolchain does: go/, tinygo/, binaryen/,
// each the root directory of its tool. The roots are symlinks to the real installs, so the test needs no copy.
func bundleOfRealTools(t *testing.T) string {
	t.Helper()
	bundle := t.TempDir()
	for _, tool := range []struct{ command, dir string }{{"go", "go"}, {"tinygo", "tinygo"}, {"wasm-opt", "binaryen"}} {
		path, err := exec.LookPath(tool.command)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		// The executable is <root>/bin/<command>.
		if err := os.Symlink(filepath.Dir(filepath.Dir(resolved)), filepath.Join(bundle, tool.dir)); err != nil {
			t.Fatal(err)
		}
	}
	return bundle
}

// A packaged app is launched with a minimal PATH and has no Homebrew directories to search: it must build the starter-style
// module with only the tools in its bundle, and must not write into the bundle.
func TestRealBundledToolchainBuildsWithMinimalPathAndNoOtherTools(t *testing.T) {
	bundle := bundleOfRealTools(t)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("HOME", t.TempDir())
	src := fixture(t, "ok")
	writeFile(t, filepath.Join(src, "main.go"), "package main\nfunc main() {}\n//go:wasmexport answer\nfunc answer() uint32 { return 42 }\n", 0o644)
	module, err := builder.New(t.TempDir(), builder.WithBundledToolchain(bundle), builder.WithToolDirs()).Build(context.Background(), src)
	if err != nil {
		t.Fatalf("build with only the bundled toolchain: %v", err)
	}
	if !bytes.HasPrefix(module.Wasm, wasmMagic) {
		t.Fatalf("module = %q, want Wasm", module.Wasm[:min(8, len(module.Wasm))])
	}
}

// Exercise actual TinyGo, Go, and Binaryen outside PATH. The disposable prefix
// stands in for a Homebrew installation without modifying the machine's prefix.
func TestRealToolchainBuildsOutsideFinderPath(t *testing.T) {
	prefix := t.TempDir()
	for _, name := range []string{"tinygo", "go", "wasm-opt"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(prefix, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("HOME", t.TempDir())
	src := fixture(t, "ok")
	writeFile(t, filepath.Join(src, "main.go"), "package main\nfunc main() {}\n//go:wasmexport answer\nfunc answer() uint32 { return 42 }\n", 0o644)
	ctx := context.Background()
	module, err := builder.New(t.TempDir(), builder.WithToolDirs(prefix)).Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	// Execute the fixture's exported contract. Empty Wasm, or a compiler that
	// reports success without compiling this source, cannot satisfy it.
	runtime := wazero.NewRuntime(ctx)
	defer runtime.Close(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	instance, err := runtime.InstantiateWithConfig(ctx, module.Wasm, wazero.NewModuleConfig().WithStartFunctions("_initialize"))
	if err != nil {
		t.Fatal(err)
	}
	answer := instance.ExportedFunction("answer")
	if answer == nil {
		t.Fatal("compiled module has no answer export")
	}
	result, err := answer.Call(ctx)
	if err != nil || len(result) != 1 || result[0] != 42 {
		t.Fatalf("compiled answer() = %v, error = %v; want 42", result, err)
	}
	t.Logf("real TinyGo built %d-byte WebAssembly outside Finder PATH; executed answer() = 42", len(module.Wasm))
}
