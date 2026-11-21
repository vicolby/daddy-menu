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

func moduleWorkspace(t *testing.T, enclosing, absolute bool) (src, root, sdk string) {
	t.Helper()
	workspace := t.TempDir()
	root = filepath.Join(workspace, "extension")
	sdk = filepath.Join(workspace, "sdk")
	src = root
	if enclosing {
		src = filepath.Join(root, "view")
	}
	for _, dir := range []string{src, sdk, filepath.Join(root, "shared")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	replacement := "../sdk"
	if absolute {
		replacement = fmt.Sprintf("%q", sdk)
	}
	writeFile(t, filepath.Join(root, "go.mod"), "module fixture\n\ngo 1.25\n\nrequire example.com/sdk v0.0.0\n\nreplace example.com/sdk => "+replacement+"\n", 0o644)
	writeFile(t, filepath.Join(src, "main.go"), "package main\nimport (\"example.com/sdk\"; \"fixture/shared\")\nfunc main() { println(sdk.Value, shared.Value) }\n", 0o644)
	writeFile(t, filepath.Join(root, "shared", "value.go"), "package shared\nconst Value = 1\n", 0o644)
	writeFile(t, filepath.Join(sdk, "go.mod"), "module example.com/sdk\n\ngo 1.25\n", 0o644)
	writeFile(t, filepath.Join(sdk, "value.go"), "package sdk\nconst Value = 1\n", 0o644)
	writeFile(t, filepath.Join(sdk, "data.txt"), "first\n", 0o644)
	return src, root, sdk
}

func TestBuildHashesEffectiveModuleInputs(t *testing.T) {
	for _, enclosing := range []bool{false, true} {
		t.Run(fmt.Sprintf("enclosing=%t", enclosing), func(t *testing.T) {
			_, log := fakeToolchain(t, fake{})
			src, root, sdk := moduleWorkspace(t, enclosing, false)
			b := builder.New(t.TempDir())
			build := func() builder.Module {
				t.Helper()
				m, err := b.Build(context.Background(), src)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			first := build()
			if again := build(); again.Hash != first.Hash || builds(t, log) != 1 {
				t.Fatal("unchanged workspace missed cache")
			}
			for _, path := range []string{
				filepath.Join(root, "go.mod"), filepath.Join(root, "go.sum"),
				filepath.Join(root, "shared", "value.go"), filepath.Join(sdk, "value.go"),
				filepath.Join(sdk, "go.mod"), filepath.Join(sdk, "data.txt"),
			} {
				original, err := os.ReadFile(path)
				missing := os.IsNotExist(err)
				if err != nil && !missing {
					t.Fatal(err)
				}
				writeFile(t, path, string(original)+"\n", 0o644)
				before := builds(t, log)
				if edited := build(); edited.Hash == first.Hash || builds(t, log) != before+1 {
					t.Fatalf("editing %s reused stale cache", path)
				}
				if missing {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				} else {
					writeFile(t, path, string(original), 0o644)
				}
				if restored := build(); restored.Hash != first.Hash || builds(t, log) != before+1 {
					t.Fatalf("restoring %s did not reuse the original cache", path)
				}
			}
		})
	}
}

func TestBuildCompilesCapturedInputs(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, root, sdk := moduleWorkspace(t, true, false)
	manifest, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	original := "package sdk\nconst Value = 1\n"
	bin, log := fakeToolchain(t, fake{build: fmt.Sprintf(`printf 'package sdk\nconst Value = 2\n' > %q
printf 'invalid live manifest\n' > %q
printf 'package main\nfunc main() { panic("edited") }\n' > %q
sdk=$(go list -m -f '{{.Dir}}' example.com/sdk) || exit 1
printf '\000asm' > "$out"
/bin/cat "$sdk/value.go" main.go >> "$out"`, filepath.Join(sdk, "value.go"), filepath.Join(root, "go.mod"), filepath.Join(src, "main.go"))})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	main, err := os.ReadFile(filepath.Join(src, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	b := builder.New(t.TempDir())
	first, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append(bytes.Clone(wasmMagic), original...), main...)
	if !bytes.Equal(first.Wasm, want) {
		t.Fatalf("compiler read live inputs: %q, want %q", first.Wasm, want)
	}
	writeFile(t, filepath.Join(sdk, "value.go"), original, 0o644)
	writeFile(t, filepath.Join(root, "go.mod"), string(manifest), 0o644)
	writeFile(t, filepath.Join(src, "main.go"), string(main), 0o644)
	again, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if again.Hash != first.Hash || !bytes.Equal(again.Wasm, want) || builds(t, log) != 1 {
		t.Fatal("undo returned content from edited live inputs")
	}
}

func TestBuildWithRelativeStateAndToolchainPaths(t *testing.T) {
	workspace := t.TempDir()
	bin := filepath.Join(workspace, "tools")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	installFake(t, bin, fake{build: `go version >/dev/null || exit 1
"$WASMOPT" --version >/dev/null || exit 1
probe || exit 1
` + fakeBuildOK})
	extra := filepath.Join(workspace, "extra")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(extra, "probe"), "#!/bin/sh\nexit 0\n", 0o755)
	src := copyFixture(t, "ok", workspace)
	t.Chdir(workspace)
	t.Setenv("PATH", "tools:extra")
	b := builder.New("state")
	m, err := b.Build(context.Background(), "ok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "state", "cache", "modules", m.Hash+".wasm")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(src)
	t.Setenv("PATH", bin+":"+extra)
	if _, err := b.Build(context.Background(), "."); err != nil {
		t.Fatal(err)
	}
	if builds(t, filepath.Join(bin, "tinygo.log")) != 1 {
		t.Fatal("changing working directory moved the state cache")
	}
}

func TestSnapshotDependencyDiagnosticPaths(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, _, sdk := moduleWorkspace(t, true, false)
	bin, _ := fakeToolchain(t, fake{build: `sdk=$(go list -m -f '{{.Dir}}' example.com/sdk) || exit 1
echo "$PWD/main.go:3:2: undefined: x" >&2
echo "$sdk/value.go:2:1: syntax error" >&2
exit 1`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	t.Setenv("HOME", filepath.Dir(sdk))
	// Keep Go's background telemetry writer from racing temporary-home cleanup.
	if out, err := exec.Command(realGo, "telemetry", "off").CombinedOutput(); err != nil {
		t.Fatalf("disable telemetry in temporary home: %v\n%s", err, out)
	}
	_, err = builder.New(t.TempDir()).Build(context.Background(), src)
	be := buildError(t, err, builder.CompileFailed)
	if be.Message != "main.go:3:2: undefined: x\n~/sdk/value.go:2:1: syntax error" {
		t.Fatalf("snapshot diagnostics = %q", be.Message)
	}
	assertNoHome(t, be.Message)
}

func TestBuildReportsUnavailableRequiredReplacement(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := fakeToolchain(t, fake{build: "go list -deps . >/dev/null || exit 1\n" + fakeBuildOK})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	src, root, _ := moduleWorkspace(t, true, false)
	writeFile(t, filepath.Join(root, "go.mod"), "module fixture\ngo 1.25\nrequire example.com/sdk v0.0.0\nreplace example.com/sdk => ../missing\n", 0o644)
	_, err = builder.New(t.TempDir()).Build(context.Background(), src)
	be := buildError(t, err, builder.CompileFailed)
	if !strings.Contains(be.Message, "missing") || builds(t, log) != 1 {
		t.Fatalf("missing replacement: %v, builds %d", err, builds(t, log))
	}
}

func TestStateCacheInsideModuleDoesNotBecomeAnInput(t *testing.T) {
	_, log := fakeToolchain(t, fake{})
	src := fixture(t, "ok")
	b := builder.New(filepath.Join(src, ".state"))
	first, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	again, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash != again.Hash || builds(t, log) != 1 {
		t.Fatal("builder cache became a source input")
	}
}

func TestBuildDistinguishesTargetsInOneModule(t *testing.T) {
	_, log := fakeToolchain(t, fake{build: `printf '\000asm' > "$out"; /bin/cat main.go >> "$out"`})
	view, root, _ := moduleWorkspace(t, true, false)
	server := filepath.Join(root, "server")
	if err := os.Mkdir(server, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(server, "main.go"), "package main\nfunc main() { println(2) }\n", 0o644)
	b := builder.New(t.TempDir())
	v, err := b.Build(context.Background(), view)
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Build(context.Background(), server)
	if err != nil {
		t.Fatal(err)
	}
	if v.Hash == s.Hash || bytes.Equal(v.Wasm, s.Wasm) || builds(t, log) != 2 {
		t.Fatal("view and server targets shared a cache entry")
	}
}

func TestSnapshotBuildsEnclosingModuleWithGo(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	src, _, _ := moduleWorkspace(t, true, false)
	bin, _ := fakeToolchain(t, fake{build: `GOOS=wasip1 GOARCH=wasm go build -o "$out" .`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	m, err := builder.New(t.TempDir()).Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(m.Wasm, wasmMagic) {
		t.Fatal("Go could not compile the captured dependency graph")
	}
}
