package builder_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vicolby/daddy-menu/core/builder"
)

func TestVendoredBuildIgnoresExternalReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, root, sdk := moduleWorkspace(t, true, false)
	cmd := exec.Command(realGo, "mod", "vendor")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOFLAGS=", "GO111MODULE=on", "GOTOOLCHAIN=local")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v\n%s", err, output)
	}
	bin, log := fakeToolchain(t, fake{build: "go list -deps . >/dev/null || exit 1\n" + fakeBuildOK})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	b := builder.New(t.TempDir())
	first, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	assertCached := func() {
		t.Helper()
		m, err := b.Build(context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		if m.Hash != first.Hash || !bytes.Equal(m.Wasm, first.Wasm) || builds(t, log) != 1 {
			t.Fatal("inactive replacement changed the vendored cache entry")
		}
	}
	writeFile(t, filepath.Join(sdk, "value.go"), "package sdk\nconst Value = 2\n", 0o644)
	assertCached()
	if err := os.RemoveAll(sdk); err != nil {
		t.Fatal(err)
	}
	assertCached()
	renamed := sdk + "-elsewhere"
	if err := os.Mkdir(renamed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(renamed, sdk); err != nil {
		t.Fatal(err)
	}
	assertCached()
	if err := os.Remove(sdk); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "vendor", "example.com", "sdk", "value.go"), "package sdk\nconst Value = 3\n", 0o644)
	edited, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if edited.Hash == first.Hash || builds(t, log) != 2 {
		t.Fatal("editing a vendored dependency did not rebuild")
	}
	if err := os.RemoveAll(filepath.Join(root, "vendor")); err != nil {
		t.Fatal(err)
	}
	_, err = b.Build(context.Background(), src)
	buildError(t, err, builder.CompileFailed)
	if builds(t, log) != 3 {
		t.Fatal("the compiler did not report the missing active replacement")
	}
}

func TestVendorDirectoryBeforeGo114DoesNotHideReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := fakeToolchain(t, fake{build: `sdk=$(go list -f '{{.Dir}}' example.com/sdk) || exit 1
printf '\000asm' > "$out"
/bin/cat "$sdk/value.go" >> "$out"`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	src, root, sdk := moduleWorkspace(t, true, false)
	writeFile(t, filepath.Join(root, "go.mod"), "module fixture\ngo 1.13\nrequire example.com/sdk v0.0.0\nreplace example.com/sdk => ../sdk\n", 0o644)
	writeFile(t, filepath.Join(sdk, "go.mod"), "module example.com/sdk\ngo 1.13\n", 0o644)
	if err := os.Mkdir(filepath.Join(root, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := builder.New(t.TempDir())
	first, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(sdk, "value.go"), "package sdk\nconst Value = 2\n", 0o644)
	edited, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash == edited.Hash || bytes.Equal(first.Wasm, edited.Wasm) || builds(t, log) != 2 {
		t.Fatal("inactive vendor directory hid a required replacement")
	}
}

func TestSnapshotExternalRelativeDiagnostics(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Keep Go's background telemetry writer from racing temporary-home cleanup.
	if out, err := exec.Command(realGo, "telemetry", "off").CombinedOutput(); err != nil {
		t.Fatalf("disable telemetry in temporary home: %v\n%s", err, out)
	}
	dependency := filepath.Join(home, "go", "pkg", "mod", "example.com", "lib@v1.0.0")
	if err := os.MkdirAll(dependency, 0o755); err != nil {
		t.Fatal(err)
	}
	goFile := filepath.Join(dependency, "lib.go")
	header := filepath.Join(dependency, "include", "file with spaces.h")
	helper := filepath.Join(t.TempDir(), "diagnostic.go")
	writeFile(t, helper, `package main
import (
 "fmt"
 "os"
 "path/filepath"
)
func main() {
 cwd, err := os.Getwd()
 if err != nil { panic(err) }
 fmt.Fprintln(os.Stderr, "main.go:3:2: undefined: x")
 for _, file := range os.Args[2:] {
  rel, err := filepath.Rel(cwd, file)
  if err != nil { panic(err) }
  fmt.Fprintf(os.Stderr, "%s:2:1: invalid dependency\n", rel)
 }
 os.Exit(1)
}
`, 0o644)
	bin, _ := fakeToolchain(t, fake{build: fmt.Sprintf("exec go run %q -- %q %q", helper, goFile, header)})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	_, err = builder.New(t.TempDir()).Build(context.Background(), fixture(t, "ok"))
	be := buildError(t, err, builder.CompileFailed)
	want := "main.go:3:2: undefined: x\n~/go/pkg/mod/example.com/lib@v1.0.0/lib.go:2:1: invalid dependency\n~/go/pkg/mod/example.com/lib@v1.0.0/include/file with spaces.h:2:1: invalid dependency"
	if be.Message != want {
		t.Fatalf("external diagnostics = %q, want %q", be.Message, want)
	}
	assertNoHome(t, be.Message)
}

func TestWorkspaceVendorMetadataDoesNotHideReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, root, _ := moduleWorkspace(t, true, false)
	if err := os.Mkdir(filepath.Join(root, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "vendor", "modules.txt"), "## workspace\n", 0o644)
	bin, _ := fakeToolchain(t, fake{build: "go list -deps . >/dev/null || exit 1\n" + fakeBuildOK})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	if _, err := builder.New(t.TempDir()).Build(context.Background(), src); err != nil {
		t.Fatalf("workspace vendor metadata hid an active local replacement: %v", err)
	}
}
