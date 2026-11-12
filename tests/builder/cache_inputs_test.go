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

	"github.com/vicolby/daddy-menu/core/builder"
)

func TestBuildPinsModuleMode(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, _, sdk := moduleWorkspace(t, true, false)
	gopath := t.TempDir()
	live := filepath.Join(gopath, "src", "example.com", "sdk")
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(live, "value.go"), "package sdk\nconst Value = 99\n", 0o644)
	t.Setenv("GO111MODULE", "off")
	t.Setenv("GOPATH", gopath)
	bin, log := fakeToolchain(t, fake{build: `sdk=$(go list -f '{{.Dir}}' example.com/sdk) || exit 1
printf '\000asm' > "$out"
/bin/cat "$sdk/value.go" >> "$out"`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	state := t.TempDir()
	first, err := builder.New(state).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := os.ReadFile(filepath.Join(sdk, "value.go"))
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Clone(wasmMagic), captured...)
	if !bytes.Equal(first.Wasm, want) {
		t.Fatalf("compiler selected live GOPATH dependency: %q", first.Wasm)
	}
	writeFile(t, filepath.Join(live, "value.go"), "package sdk\nconst Value = 100\n", 0o644)
	t.Setenv("GO111MODULE", "on")
	again, err := builder.New(state).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash != again.Hash || !bytes.Equal(again.Wasm, want) || builds(t, log) != 1 {
		t.Fatal("module-mode changes altered the cached module")
	}
}

func TestBuildInvalidatesCacheForEmptyEmbedDirectories(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, location := range []string{"module", "replacement"} {
		t.Run(location, func(t *testing.T) {
			src, _, sdk := moduleWorkspace(t, true, false)
			owner := src
			file := "main.go"
			code := "package main\nimport _ \"embed\"\n//go:embed assets/*\nvar data string\nfunc main() {}\n"
			if location == "replacement" {
				owner = sdk
				file = "value.go"
				code = "package sdk\nimport _ \"embed\"\n//go:embed assets/*\nvar data string\nconst Value = 1\n"
			}
			assets := filepath.Join(owner, "assets")
			if err := os.Mkdir(assets, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(assets, "a.txt"), "first", 0o644)
			writeFile(t, filepath.Join(owner, file), code, 0o644)
			bin, log := fakeToolchain(t, fake{build: "go list -deps . >/dev/null || exit 1\n" + fakeBuildOK})
			writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
			b := builder.New(t.TempDir())
			first, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Build(context.Background(), src); err != nil || builds(t, log) != 1 {
				t.Fatalf("unchanged embedded assets missed cache: %v", err)
			}
			empty := filepath.Join(assets, "new")
			if err := os.Mkdir(empty, 0o755); err != nil {
				t.Fatal(err)
			}
			_, err = b.Build(context.Background(), src)
			be := buildError(t, err, builder.CompileFailed)
			if !strings.Contains(be.Message, "assets/new") || builds(t, log) != 2 {
				t.Fatalf("new empty embed directory reused cached success: %v", err)
			}
			if err := os.Remove(empty); err != nil {
				t.Fatal(err)
			}
			restored, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if restored.Hash != first.Hash || !bytes.Equal(restored.Wasm, first.Wasm) || builds(t, log) != 2 {
				t.Fatal("undo of directory creation did not restore the original cache entry")
			}
		})
	}
}

func TestBuildHashesDirectoryAndFileKinds(t *testing.T) {
	for _, location := range []string{"module", "replacement"} {
		t.Run(location, func(t *testing.T) {
			_, log := fakeToolchain(t, fake{})
			src, _, sdk := moduleWorkspace(t, true, false)
			owner := src
			if location == "replacement" {
				owner = sdk
			}
			path := filepath.Join(owner, "empty")
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			b := builder.New(t.TempDir())
			directory, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, "", 0o644)
			file, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if directory.Hash == file.Hash || builds(t, log) != 2 {
				t.Fatal("an empty directory and an empty file shared a cache key")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			restored, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if restored.Hash != directory.Hash || builds(t, log) != 2 {
				t.Fatal("restoring the original entry kind did not reuse its cache")
			}
		})
	}
}
