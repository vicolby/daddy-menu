package exthost_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestDefaultAppBundleProtection(t *testing.T) {
	if os.Getenv("DM_TEST_BUNDLE_CHILD") == "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
		wasm, err := os.ReadFile(os.Getenv("DM_TEST_BUNDLE_WASM"))
		if err != nil {
			t.Fatal(err)
		}
		h, _ := newHost(t, exthost.Config{})
		in, err := h.Load(context.Background(), wasm, exthost.KindServer)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { in.Close(context.Background()) })
		protected := os.Getenv("DM_TEST_BUNDLE_PROTECTED") == "true"
		for _, path := range []string{
			filepath.Join(bundle, "Contents", "Info.plist"),
			filepath.Join(bundle, "Contents", "created"),
			filepath.Join(filepath.Dir(bundle), "hardlink"),
		} {
			if protected {
				failed(t, in, "write", path+"\x00changed", "permission")
			} else if status, out, err := action(t, in, "write", path+"\x00changed"); err != nil || status != abi.MessageOK {
				t.Fatalf("write outside an app bundle = %v %q, %v", status, out, err)
			}
		}
		info := filepath.Join(bundle, "Contents", "Info.plist")
		want := "original"
		if !protected {
			want = "changed"
		}
		if status, out, err := action(t, in, "read", info); err != nil || status != abi.MessageOK || out != want {
			t.Fatalf("read = %v %q, %v; want %q", status, out, err, want)
		}
		outside := filepath.Join(filepath.Dir(bundle), "outside")
		if status, out, err := action(t, in, "write", outside+"\x00allowed"); err != nil || status != abi.MessageOK {
			t.Fatalf("write beside the bundle = %v %q, %v", status, out, err)
		}
		return
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	wasm := fixture(t, "serverhost")
	for _, tc := range []struct {
		name      string
		protected bool
	}{
		{"DaddyMenu.app", true},
		{"DaddyMenu.APP", true},
		{"DaddyMenu.ApP", true},
		{"DaddyMenu.app.bak", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bundle := filepath.Join(root, tc.name)
			macos := filepath.Join(bundle, "Contents", "MacOS")
			if err := os.MkdirAll(macos, 0o755); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(macos, "exthost.test")
			if err := os.WriteFile(child, binary, 0o755); err != nil {
				t.Fatal(err)
			}
			info := filepath.Join(bundle, "Contents", "Info.plist")
			if err := os.WriteFile(info, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(info, filepath.Join(root, "hardlink")); err != nil {
				t.Fatal(err)
			}
			wasmPath := filepath.Join(root, "server.wasm")
			if err := os.WriteFile(wasmPath, wasm, 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, child, "-test.run=^TestDefaultAppBundleProtection$", "-test.count=1")
			cmd.Env = append(os.Environ(), "DM_TEST_BUNDLE_CHILD=1", "DM_TEST_BUNDLE_WASM="+wasmPath, "DM_TEST_BUNDLE_PROTECTED="+strconv.FormatBool(tc.protected))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("bundled process: %v\n%s", err, out)
			}
			if tc.protected {
				if data, err := os.ReadFile(info); err != nil || string(data) != "original" {
					t.Errorf("bundle changed: %q, %v", data, err)
				}
				if _, err := os.Stat(filepath.Join(bundle, "Contents", "created")); !os.IsNotExist(err) {
					t.Errorf("refused write created a bundle file: %v", err)
				}
			}
		})
	}
}
