package builder_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk"
)

// sdkRig is a state directory that holds the SDK beside a workspace whose extension builds against it.
type sdkRig struct {
	state, sdkDir, src, manifest string
	log                          string
}

// newSDKRig places an SDK at state/sdk and an extension at workspace/ext whose go.mod replaces the SDK with replace,
// which is given the SDK directory. The fake build writes the SDK's value.go into the module, so a test sees which
// SDK the compiler was handed.
func newSDKRig(t *testing.T, replace func(sdkDir string) string) *sdkRig {
	t.Helper()
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	r := &sdkRig{state: filepath.Join(root, "state"), sdkDir: filepath.Join(root, "state", "sdk")}
	ext := filepath.Join(root, "state", "extensions", "ext")
	r.src = filepath.Join(ext, "view")
	for _, dir := range []string{r.sdkDir, r.src} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(r.sdkDir, "go.mod"), "module "+sdk.Module+"\n\ngo 1.25\n", 0o644)
	writeFile(t, filepath.Join(r.sdkDir, "value.go"), "package sdk\nconst Value = 1\n", 0o644)
	r.manifest = filepath.Join(ext, "go.mod")
	writeFile(t, r.manifest, "module ext\n\ngo 1.25\n\nrequire "+sdk.Module+" v0.0.0\n\nreplace "+sdk.Module+" => "+replace(r.sdkDir)+"\n", 0o644)
	writeFile(t, filepath.Join(r.src, "main.go"), "package main\nimport _ \""+sdk.Module+"\"\nfunc main() {}\n", 0o644)
	var bin string
	bin, r.log = fakeToolchain(t, fake{build: `dir=$(go list -m -f '{{.Dir}}' ` + sdk.Module + `) || exit 1
printf '\000asm' > "$out"
/bin/cat "$dir/value.go" >> "$out"`})
	writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
	return r
}

func (r *sdkRig) build(t *testing.T, opts ...builder.Option) (builder.Module, error) {
	t.Helper()
	return builder.New(r.state, opts...).Build(context.Background(), r.src)
}

func wantSDK(t *testing.T, m builder.Module, value string) {
	t.Helper()
	if want := append(bytes.Clone(wasmMagic), "package sdk\nconst Value = "+value+"\n"...); !bytes.Equal(m.Wasm, want) {
		t.Fatalf("the compiler was handed %q, want the SDK with Value = %s", m.Wasm[len(wasmMagic):], value)
	}
}

// An extension's go.mod names the SDK as the extension author or an earlier build wrote it. The builder hands the
// compiler the SDK directory it was given whatever the manifest says, so none of those is a build failure.
func TestBuildUsesTheSDKDirectoryWhateverTheManifestReplacesItWith(t *testing.T) {
	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, "go.mod"), "module "+sdk.Module+"\n\ngo 1.25\n", 0o644)
	writeFile(t, filepath.Join(elsewhere, "value.go"), "package sdk\nconst Value = 99\n", 0o644)
	for name, replace := range map[string]func(string) string{
		"the SDK directory by absolute path":                           func(dir string) string { return dir },
		"a quoted absolute path":                                       func(dir string) string { return fmt.Sprintf("%q", dir) },
		"a stale sibling an earlier build seeded and a launch removed": func(string) string { return "../sdk" },
		"another SDK":                     func(string) string { return elsewhere },
		"a directory that does not exist": func(dir string) string { return dir + "-gone" },
		"the SDK directory by a relative path": func(dir string) string {
			return "../../sdk"
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSDKRig(t, replace)
			m, err := r.build(t, builder.WithSDK(r.sdkDir))
			if err != nil {
				t.Fatal(err)
			}
			wantSDK(t, m, "1")
		})
	}
}

func TestBuildLeavesTheManifestOnDiskAsItWas(t *testing.T) {
	r := newSDKRig(t, func(dir string) string { return dir })
	before, err := os.ReadFile(r.manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.build(t, builder.WithSDK(r.sdkDir)); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(r.manifest)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the build rewrote the extension's go.mod: %q %v", after, err)
	}
}

func TestBuildPreservesSDKReplacementVersionsAfterMigration(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, wildcard := range []bool{false, true} {
		t.Run(fmt.Sprintf("wildcard=%t", wildcard), func(t *testing.T) {
			r := newSDKRig(t, func(string) string { return "../sdk" })
			if err := os.Rename(r.sdkDir, r.sdkDir+" with spaces"); err != nil {
				t.Fatal(err)
			}
			r.sdkDir += " with spaces"
			ext := filepath.Dir(r.manifest)
			replacements := sdk.Module + " v0.0.0 => ../sdk\n" + sdk.Module + " v0.1.0 => ../sdk\n"
			wantVersions := map[string]bool{"v0.0.0": true, "v0.1.0": true}
			if wildcard {
				replacements += sdk.Module + " => ../sdk\n"
				wantVersions[""] = true
			}
			writeFile(t, r.manifest, "module ext\n\ngo 1.25\n\nrequire "+sdk.Module+" v0.0.0\n\nreplace (\n"+replacements+")\n", 0o644)
			if _, err := seed.Migrate(filepath.Dir(ext), r.sdkDir); err != nil {
				t.Fatal(err)
			}
			manifest, err := os.ReadFile(r.manifest)
			if err != nil {
				t.Fatal(err)
			}
			installFake(t, filepath.Dir(r.log), fake{build: "go list -deps . >/dev/null || exit 1\nprintf '\\000asm' > \"$out\"\ngo mod edit -json >> \"$out\""})
			writeFile(t, filepath.Join(filepath.Dir(r.log), "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
			for _, target := range []string{"view", "server"} {
				src := filepath.Join(ext, target)
				if err := os.MkdirAll(src, 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(src, "main.go"), "package main\nimport _ \""+sdk.Module+"\"\nfunc main() {}\n", 0o644)
				m, err := builder.New(r.state, builder.WithSDK(r.sdkDir)).Build(context.Background(), src)
				if err != nil {
					t.Fatalf("%s build after migration: %v", target, err)
				}
				var captured struct {
					Replace []struct {
						Old, New struct{ Path, Version string }
					}
				}
				if err := json.Unmarshal(m.Wasm[len(wasmMagic):], &captured); err != nil {
					t.Fatal(err)
				}
				if len(captured.Replace) != len(wantVersions) {
					t.Fatalf("%s capture changed the replacement count: %+v", target, captured.Replace)
				}
				seen := map[string]bool{}
				for _, replacement := range captured.Replace {
					if replacement.Old.Path != sdk.Module || !wantVersions[replacement.Old.Version] || seen[replacement.Old.Version] || replacement.New.Version != "" || filepath.IsAbs(replacement.New.Path) {
						t.Fatalf("%s capture changed the replacement selector or missed its local target: %+v", target, replacement)
					}
					seen[replacement.Old.Version] = true
				}
			}
			if after, err := os.ReadFile(r.manifest); err != nil || !bytes.Equal(after, manifest) {
				t.Fatalf("build changed the migrated manifest: %q, %v", after, err)
			}
		})
	}
}

func TestBuildRebuildsWhenTheSDKChangesAndReusesTheCacheWhenItIsRestored(t *testing.T) {
	r := newSDKRig(t, func(dir string) string { return dir })
	first, err := r.build(t, builder.WithSDK(r.sdkDir))
	if err != nil {
		t.Fatal(err)
	}
	value := filepath.Join(r.sdkDir, "value.go")
	writeFile(t, value, "package sdk\nconst Value = 2\n", 0o644)
	edited, err := r.build(t, builder.WithSDK(r.sdkDir))
	if err != nil {
		t.Fatal(err)
	}
	if edited.Hash == first.Hash {
		t.Fatal("editing the SDK reused the stale cache")
	}
	wantSDK(t, edited, "2")
	writeFile(t, value, "package sdk\nconst Value = 1\n", 0o644)
	restored, err := r.build(t, builder.WithSDK(r.sdkDir))
	if err != nil {
		t.Fatal(err)
	}
	if restored.Hash != first.Hash || builds(t, r.log) != 2 {
		t.Fatalf("restoring the SDK did not reuse the first build (%d builds)", builds(t, r.log))
	}
}

// The module hash is the same wherever the state directory is, or a cache would never survive a move of the home.
func TestBuildHashIsTheSameForTheSameSDKInAnotherDirectory(t *testing.T) {
	a := newSDKRig(t, func(dir string) string { return dir })
	b := newSDKRig(t, func(string) string { return "../sdk" })
	ma, err := a.build(t, builder.WithSDK(a.sdkDir))
	if err != nil {
		t.Fatal(err)
	}
	mb, err := b.build(t, builder.WithSDK(b.sdkDir))
	if err != nil {
		t.Fatal(err)
	}
	if ma.Hash != mb.Hash {
		t.Fatal("the same source built against the same SDK hashed differently")
	}
}

func TestBuildNamesAMissingSDKDirectory(t *testing.T) {
	r := newSDKRig(t, func(dir string) string { return dir })
	if err := os.RemoveAll(r.sdkDir); err != nil {
		t.Fatal(err)
	}
	_, err := r.build(t, builder.WithSDK(r.sdkDir))
	be := buildError(t, err, builder.Failed)
	if !strings.Contains(be.Message, "SDK") {
		t.Fatalf("the failure does not say the SDK is missing: %s", be.Message)
	}
	assertNoHome(t, be.Message)
}

// Without an SDK directory the builder keeps its one rule for replacements: a local one is a relative path.
func TestBuildWithoutAnSDKDirectoryStillRefusesAnAbsoluteReplacement(t *testing.T) {
	r := newSDKRig(t, func(dir string) string { return dir })
	_, err := r.build(t)
	be := buildError(t, err, builder.Failed)
	if !strings.Contains(be.Message, "relative path") {
		t.Fatalf("unexpected failure: %s", be.Message)
	}
}
