package builder_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/vicolby/daddy-menu/core/builder"
)

func bundleOfRealTools(t *testing.T) string {
	t.Helper()
	bundle := t.TempDir()
	for _, tool := range []struct{ command, root string }{{"go", "GOROOT"}, {"tinygo", "TINYGOROOT"}} {
		out, err := exec.Command(tool.command, "env", tool.root).Output()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(strings.TrimSpace(string(out)), filepath.Join(bundle, tool.command)); err != nil {
			t.Fatal(err)
		}
	}
	path, err := exec.LookPath("wasm-opt")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(bundle, "binaryen", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(bin, "wasm-opt")); err != nil {
		t.Fatal(err)
	}
	return bundle
}

// A packaged app is launched with a minimal PATH and has no Homebrew directories to search: it must build the starter-style
// module with only the tools in its bundle, and must not write into the bundle.
func TestRealBundledToolchainBuildsWithMinimalPathAndNoOtherTools(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrapped=%t", wrapped), func(t *testing.T) {
			if wrapped {
				bin := t.TempDir()
				for i, name := range []string{"go", "tinygo", "wasm-opt"} {
					path, err := exec.LookPath(name)
					if err != nil {
						t.Fatal(err)
					}
					key := fmt.Sprintf("REAL_TOOL_%d", i)
					t.Setenv(key, path)
					writeFile(t, filepath.Join(bin, name), "#!/bin/sh\nexec \"$"+key+"\" \"$@\"\n", 0o755)
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			testRealBundledToolchainBuild(t)
		})
	}
}

func testRealBundledToolchainBuild(t *testing.T) {
	t.Helper()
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
