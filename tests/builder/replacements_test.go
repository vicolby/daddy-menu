package builder_test

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vicolby/daddy-menu/core/builder"
)

func TestBuildIgnoresUnavailableInactiveReplacements(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"unrequired", "unselected version"} {
		t.Run(kind, func(t *testing.T) {
			src := fixture(t, "ok")
			root := src
			manifest := "module fixture\ngo 1.25\nreplace example.com/old => ../deleted\n"
			if kind == "unselected version" {
				src, root, _ = moduleWorkspace(t, true, false)
				manifest = "module fixture\ngo 1.25\nrequire example.com/sdk v0.0.0\nreplace (\nexample.com/sdk v0.0.0 => ../sdk\nexample.com/sdk v0.1.0 => ../deleted\n)\n"
			}
			writeFile(t, filepath.Join(root, "go.mod"), manifest, 0o644)
			bin, log := fakeToolchain(t, fake{build: "go list -deps . >/dev/null || exit 1\n" + fakeBuildOK})
			writeFile(t, filepath.Join(bin, "go"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", realGo), 0o755)
			b := builder.New(t.TempDir())
			first, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			again, err := b.Build(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if first.Hash != again.Hash || !bytes.Equal(first.Wasm, again.Wasm) || builds(t, log) != 1 {
				t.Fatal("inactive replacements prevented a stable cached build")
			}
		})
	}
}
