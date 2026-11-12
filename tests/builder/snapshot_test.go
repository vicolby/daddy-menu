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

func TestBuildRejectsSymlinkInputs(t *testing.T) {
	for _, location := range []string{"module", "replacement", "manifest", "directory", "broken", "replacement root", "replacement parent"} {
		t.Run(location, func(t *testing.T) {
			_, log := fakeToolchain(t, fake{})
			src, root, sdk := moduleWorkspace(t, true, false)
			secretDir := t.TempDir()
			secret := filepath.Join(secretDir, "credentials")
			writeFile(t, secret, "private credentials", 0o600)
			link := filepath.Join(src, "secret.txt")
			target := secret
			switch location {
			case "replacement":
				link = filepath.Join(sdk, "secret.txt")
			case "manifest":
				manifest, err := os.ReadFile(filepath.Join(root, "go.mod"))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, secret, string(manifest), 0o600)
				link = filepath.Join(root, "go.mod")
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			case "directory":
				target = secretDir
			case "broken":
				target = secret + "-missing"
			case "replacement parent":
				link = filepath.Join(filepath.Dir(sdk), "alias")
				target = filepath.Dir(sdk)
				writeFile(t, filepath.Join(root, "go.mod"), "module fixture\ngo 1.25\nreplace example.com/sdk => ../alias/sdk\n", 0o644)
			case "replacement root":
				link = filepath.Join(filepath.Dir(sdk), "sdk-link")
				target = sdk
				writeFile(t, filepath.Join(root, "go.mod"), "module fixture\ngo 1.25\nreplace example.com/sdk => ../sdk-link\n", 0o644)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(src, link)
			if err != nil {
				t.Fatal(err)
			}
			state := t.TempDir()
			_, err = builder.New(state).Build(context.Background(), src)
			be := buildError(t, err, builder.Failed)
			if !strings.Contains(be.Message, rel) || !strings.Contains(be.Message, "symlink") {
				t.Fatalf("symlink error = %q, want relative path %q", be.Message, rel)
			}
			assertNoHome(t, be.Message)
			if builds(t, log) != 0 || len(cachedModules(t, state)) != 0 {
				t.Fatal("symlink inputs reached the compiler or cache")
			}
		})
	}
}

func TestBuildPinsCompilerEnvironment(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(t.TempDir(), "goenv")
	writeFile(t, settings, "GOFLAGS=-modfile=/missing/environment.mod\n", 0o644)
	t.Setenv("GOENV", settings)
	t.Setenv("GOFLAGS", "-modfile=/missing/direct.mod")
	t.Setenv("GO111MODULE", "off")
	for _, name := range []string{"CGO_CPPFLAGS", "CGO_CFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS"} {
		t.Setenv(name, "-DVALUE=1")
	}
	bin, log := fakeToolchain(t, fake{build: `test "${CGO_CPPFLAGS+x}" != x || exit 1
test "${CGO_CFLAGS+x}" != x || exit 1
test "${CGO_CXXFLAGS+x}" != x || exit 1
test "${CGO_LDFLAGS+x}" != x || exit 1
test "$GOENV" = off || exit 1
test "$GOFLAGS" = '' || exit 1
test "$GO111MODULE" = on || exit 1
test "$(go env GOFLAGS)" = '' || exit 1
` + fakeBuildOK})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	src := fixture(t, "ok")
	state := t.TempDir()
	first, err := builder.New(state).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CGO_CPPFLAGS", "CGO_CFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS"} {
		t.Setenv(name, "-DVALUE=2")
	}
	second, err := builder.New(state).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash != second.Hash || !bytes.Equal(first.Wasm, second.Wasm) || builds(t, log) != 1 {
		t.Fatal("ignored caller settings changed build inputs")
	}
}

func TestSnapshotPreservesVendoredReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, root, sdk := moduleWorkspace(t, true, false)
	cmd := exec.Command(realGo, "mod", "vendor")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v\n%s", err, out)
	}
	want := bytes.Clone(wasmMagic)
	for _, path := range []string{filepath.Join(root, "go.mod"), filepath.Join(root, "vendor", "modules.txt"), filepath.Join(root, "vendor", "example.com", "sdk", "value.go")} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, data...)
	}
	writeFile(t, filepath.Join(sdk, "value.go"), "package sdk\nconst Value = 2\n", 0o644)
	bin, log := fakeToolchain(t, fake{build: `go list -deps . >/dev/null || exit 1
printf '\000asm' > "$out"
/bin/cat ../go.mod ../vendor/modules.txt ../vendor/example.com/sdk/value.go >> "$out"`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	m, err := builder.New(t.TempDir()).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m.Wasm, want) || builds(t, log) != 1 {
		t.Fatal("build did not preserve manifests and original vendored dependency contents")
	}
}

func TestSnapshotRelativeDependencyDiagnostics(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin, _ := fakeToolchain(t, fake{build: `sdk=$(go list -m -f '{{.Replace.Path}}' example.com/sdk) || exit 1
echo 'main.go:3:2: undefined: x' >&2
echo "../$sdk/value.go:2:1: syntax error" >&2
echo '../shared/value.go:2:1: syntax error' >&2
exit 1`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	src, _, _ := moduleWorkspace(t, true, false)
	_, err = builder.New(t.TempDir()).Build(context.Background(), src)
	be := buildError(t, err, builder.CompileFailed)
	want := "main.go:3:2: undefined: x\n../../sdk/value.go:2:1: syntax error\n../shared/value.go:2:1: syntax error"
	if be.Message != want {
		t.Fatalf("relative diagnostics = %q, want %q", be.Message, want)
	}
}

func TestBuildRejectsAbsoluteLocalReplacement(t *testing.T) {
	_, log := fakeToolchain(t, fake{})
	src, _, _ := moduleWorkspace(t, true, true)
	_, err := builder.New(t.TempDir()).Build(context.Background(), src)
	be := buildError(t, err, builder.Failed)
	if !strings.Contains(be.Message, "relative") || !strings.Contains(be.Message, "example.com/sdk") || builds(t, log) != 0 {
		t.Fatalf("absolute local replacement = %v", err)
	}
}

func TestSnapshotOverlappingReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, location := range []string{"nested", "ancestor"} {
		t.Run(location, func(t *testing.T) {
			src, root, _ := moduleWorkspace(t, true, false)
			sdk := filepath.Join(root, "deps", "sdk")
			replacement := "./deps/sdk"
			if location == "ancestor" {
				sdk = filepath.Dir(root)
				replacement = ".."
			}
			if err := os.MkdirAll(sdk, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(sdk, "go.mod"), "module example.com/sdk\ngo 1.25\n", 0o644)
			writeFile(t, filepath.Join(sdk, "value.go"), "package sdk\nconst Value = 1\n", 0o644)
			writeFile(t, filepath.Join(root, "go.mod"), "module fixture\ngo 1.25\nrequire example.com/sdk v0.0.0\nreplace (\nexample.com/sdk => "+replacement+"\nexample.com/alias => "+replacement+"\n)\n", 0o644)
			bin, log := fakeToolchain(t, fake{build: `GOOS=wasip1 GOARCH=wasm go build -o "$out" .`})
			writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
			b := builder.New(t.TempDir())
			first, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			second, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if first.Hash != second.Hash || builds(t, log) != 1 {
				t.Fatal("overlapping replacements were not stable build inputs")
			}
		})
	}
}
