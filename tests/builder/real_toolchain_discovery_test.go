package builder_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/vicolby/daddy-menu/core/builder"
)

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
