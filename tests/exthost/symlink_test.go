package exthost_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestFileCreationPreservesSymlinkTargetTraversal(t *testing.T) {
	for _, absoluteJump := range []bool{false, true} {
		for _, absoluteCache := range []bool{false, true} {
			t.Run(strconv.FormatBool(absoluteJump)+"-"+strconv.FormatBool(absoluteCache), func(t *testing.T) {
				root := t.TempDir()
				other := filepath.Join(root, "other")
				if err := os.MkdirAll(filepath.Join(other, "deep"), 0o755); err != nil {
					t.Fatal(err)
				}
				jump := "other/deep"
				if absoluteJump {
					jump = root + "/" + jump
				}
				if err := os.Symlink(jump, filepath.Join(root, "jump")); err != nil {
					t.Fatal(err)
				}
				cache := "jump/../cache.json"
				if absoluteCache {
					cache = root + "/" + cache
				}
				if err := os.Symlink(cache, filepath.Join(root, "cache")); err != nil {
					t.Fatal(err)
				}
				unrelated := filepath.Join(root, "cache.json")
				if err := os.WriteFile(unrelated, []byte("unrelated"), 0o644); err != nil {
					t.Fatal(err)
				}
				bundle := filepath.Join(root, "Protected.app")
				if err := os.Mkdir(bundle, 0o755); err != nil {
					t.Fatal(err)
				}
				in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
				for _, data := range []string{"created", "replaced", ""} {
					status, out, err := action(t, in, "write", root+"/missing/../cache\x00"+data)
					if err != nil || status != abi.MessageOK {
						t.Fatalf("write = %v %q %v", status, out, err)
					}
					if got, err := os.ReadFile(unrelated); err != nil || string(got) != "unrelated" {
						t.Errorf("unrelated file changed: %q %v", got, err)
					}
					if got, err := os.ReadFile(filepath.Join(other, "cache.json")); err != nil || string(got) != data {
						t.Fatalf("target = %q %v; want %q", got, err, data)
					}
					if status, out, err := action(t, in, "read", filepath.Join(root, "cache")); err != nil || status != abi.MessageOK || out != data {
						t.Fatalf("read through link = %v %q %v", status, out, err)
					}
				}
			})
		}
	}
}

func TestSymlinkTargetTraversalRejectsInvalidParents(t *testing.T) {
	for _, parent := range []string{"missing", "file", "loop"} {
		t.Run(parent, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "other", "deep"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "other", "file"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("loop", filepath.Join(root, "other", "loop")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("other/deep", filepath.Join(root, "jump")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("jump/../"+parent+"/../cache.json", filepath.Join(root, "cache")); err != nil {
				t.Fatal(err)
			}
			unrelated := filepath.Join(root, "cache.json")
			if err := os.WriteFile(unrelated, []byte("unrelated"), 0o644); err != nil {
				t.Fatal(err)
			}
			bundle := filepath.Join(root, "Protected.app")
			if err := os.Mkdir(bundle, 0o755); err != nil {
				t.Fatal(err)
			}
			in := serverHost(t, exthost.ServerConfig{AppBundle: bundle})
			kind := "notexist"
			if parent == "loop" {
				kind = "other"
			}
			failed(t, in, "write", filepath.Join(root, "cache")+"\x00changed", kind)
			if got, err := os.ReadFile(unrelated); err != nil || string(got) != "unrelated" {
				t.Fatalf("unrelated file = %q %v", got, err)
			}
		})
	}
}

func TestBundleProtectionPreservesSymlinkTargetTraversal(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(filepath.Join(other, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(other, "Protected.app")
	decoy := filepath.Join(root, "Protected.app")
	for _, dir := range []string{bundle, decoy} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("other/deep", filepath.Join(root, "jump")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "bundle")
	if err := os.Symlink("jump/../Protected.app", alias); err != nil {
		t.Fatal(err)
	}
	in := serverHost(t, exthost.ServerConfig{AppBundle: alias})
	path := filepath.Join(decoy, "cache.json")
	if status, out, err := action(t, in, "write", path+"\x00allowed"); err != nil || status != abi.MessageOK {
		t.Fatalf("write beside actual bundle = %v %q %v", status, out, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "allowed" {
		t.Fatalf("outside file = %q %v", got, err)
	}
	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other/Protected.app/Contents/deep", filepath.Join(root, "into-bundle")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "cache")
	if err := os.Symlink("into-bundle/../cache.json", link); err != nil {
		t.Fatal(err)
	}
	failed(t, in, "write", link+"\x00blocked", "permission")
	for _, path := range []string{filepath.Join(bundle, "Contents", "cache.json"), filepath.Join(root, "cache.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("refused write created %s: %v", path, err)
		}
	}
}
