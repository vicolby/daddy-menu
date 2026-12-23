package makefile_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testPackages(t *testing.T, f makeFixture) []string {
	t.Helper()
	var packages []string
	for _, call := range f.calls(t) {
		if len(call) < 2 || call[0] != "go" || call[1] != "test" {
			continue
		}
		if len(call) <= 4 || !slices.Equal(call[2:4], []string{"-timeout", "30m"}) {
			t.Fatalf("unexpected go test invocation: %q", call)
		}
		packages = append(packages, call[4:]...)
	}
	slices.Sort(packages)
	return packages
}

func TestTestTargetsSelectPackages(t *testing.T) {
	for _, target := range []string{"test", "test-rest"} {
		t.Run(target, func(t *testing.T) {
			f := newMakeFixture(t)
			f.module(t, "core", ".")
			f.module(t, "sdk", ".")
			f.module(t, "extensions", ".")
			f.module(t, "tests", ".", "e2e", "registry", "new-package", "e2e/child", "registry-extra")
			writeFixture(t, f.dir, "shell/probe.odin", "package probe\n", 0644)
			out, err := f.command("make", target).CombinedOutput()
			if err != nil {
				t.Fatalf("make %s: %v\n%s", target, err, out)
			}
			want := []string{"example.com/core", "example.com/sdk", "example.com/extensions", "example.com/tests", "example.com/tests/new-package", "example.com/tests/e2e/child", "example.com/tests/registry-extra"}
			if target == "test" {
				want = append(want, "example.com/tests/e2e", "example.com/tests/registry")
			}
			slices.Sort(want)
			if got := testPackages(t, f); !slices.Equal(got, want) {
				t.Errorf("tested %v, want %v", got, want)
			}
			var odin bool
			for _, call := range f.calls(t) {
				if len(call) >= 3 && slices.Equal(call[:3], []string{"odin", "test", "shell"}) {
					odin = true
				}
			}
			if !odin {
				t.Error("Odin tests did not run")
			}
		})
	}
}

func TestDiscoveryFailureFailsTestTargets(t *testing.T) {
	for _, target := range []string{"test", "test-rest"} {
		t.Run(target, func(t *testing.T) {
			f := newMakeFixture(t)
			f.module(t, "core", ".")
			f.module(t, "tests", "good", "broken")
			writeFixture(t, f.dir, "tests/broken/conflict.go", "package conflict\n", 0644)
			writeFixture(t, f.dir, "shell/probe.odin", "package probe\n", 0644)
			out, err := f.command("make", target, "GO_DIRS=tests core").CombinedOutput()
			if err == nil {
				t.Fatalf("make %s accepted conflicting package declarations:\n%s", target, out)
			}
			if got := testPackages(t, f); !slices.Equal(got, []string{"example.com/core"}) {
				t.Errorf("tested %v after discovery failure, want only the healthy module", got)
			}
			var odin bool
			for _, call := range f.calls(t) {
				if len(call) >= 2 && slices.Equal(call[:2], []string{"odin", "test"}) {
					odin = true
				}
			}
			if !odin {
				t.Error("discovery failure prevented the remaining language's tests")
			}
		})
	}
}

func TestEmptySelectionDoesNotTestCurrentDirectory(t *testing.T) {
	for _, target := range []string{"test", "test-rest"} {
		t.Run(target, func(t *testing.T) {
			f := newMakeFixture(t)
			if target == "test" {
				f.module(t, "tests", "testdata/ignored")
			} else {
				f.module(t, "tests", "e2e", "registry")
			}
			out, err := f.command("make", target).CombinedOutput()
			if err != nil {
				t.Fatalf("make %s with an empty selection: %v\n%s", target, err, out)
			}
			if got := testPackages(t, f); len(got) != 0 {
				t.Errorf("tested %v, want no packages", got)
			}
		})
	}
}

func TestRestAndSlowPackagesPartitionTestsModule(t *testing.T) {
	const module = "github.com/vicolby/daddy-menu/tests"
	cmd := exec.Command("go", "list", "./...")
	cmd.Dir = ".."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("discover independent tests-module inventory: %v", err)
	}
	inventory := strings.Fields(string(out))
	if len(inventory) == 0 {
		t.Fatal("tests module has no packages")
	}
	f := newMakeFixture(t)
	var packages []string
	for _, pkg := range inventory {
		if pkg != module && !strings.HasPrefix(pkg, module+"/") {
			t.Fatalf("package %s is outside the tests module", pkg)
		}
		packages = append(packages, "."+strings.TrimPrefix(pkg, module))
	}
	f.module(t, "tests", packages...)
	writeFixture(t, f.dir, "tests/go.mod", "module "+module+"\n\ngo 1.26.0\n", 0644)
	out, err = f.command("make", "test-rest").CombinedOutput()
	if err != nil {
		t.Fatalf("make test-rest: %v\n%s", err, out)
	}
	selected := testPackages(t, f)
	if err := os.Remove(filepath.Join(f.dir, "calls")); err != nil {
		t.Fatal(err)
	}
	slow := makeVariable(t, "SLOW_TEST_PKGS")
	out, err = f.command("make", "test-pkgs", "PKGS="+strings.Join(slow, " ")).CombinedOutput()
	if err != nil {
		t.Fatalf("make test-pkgs: %v\n%s", err, out)
	}
	for _, pkg := range testPackages(t, f) {
		selected = append(selected, module+strings.TrimPrefix(pkg, "."))
	}
	slices.Sort(selected)
	slices.Sort(inventory)
	if !slices.Equal(selected, inventory) {
		t.Errorf("rest and slow jobs selected %v, want every package exactly once: %v", selected, inventory)
	}
}
