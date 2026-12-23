package makefile_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type makeFixture struct {
	dir string
	env []string
}

func writeFixture(t *testing.T, dir, name, body string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func newMakeFixture(t *testing.T) makeFixture {
	t.Helper()
	dir := t.TempDir()
	body, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, "Makefile", string(body), 0644)
	writeFixture(t, dir, "toolchain/toolchain.sh", `#!/bin/sh
if [ "$1" = bin ]; then
    printf '%s\n' "$FIXTURE_BIN"
else
    { printf '%s\000' toolchain "$@"; printf '\n'; } >> "$FIXTURE_CALLS"
fi
`, 0755)
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	f := makeFixture{dir: dir, env: append(os.Environ(),
		"FIXTURE_BIN="+filepath.Join(dir, "bin"),
		"FIXTURE_CALLS="+filepath.Join(dir, "calls"),
		"FIXTURE_GO="+goPath, "GOTOOLCHAIN=local", "GOWORK=off")}
	for _, name := range []string{"go", "odin"} {
		f.recordTool(t, name)
	}
	return f
}

func (f makeFixture) recordTool(t *testing.T, name string) {
	t.Helper()
	writeFixture(t, f.dir, "bin/"+name, `#!/bin/sh
name=${0##*/}
{ printf '%s\000' "$name" "$@"; printf '\n'; } >> "$FIXTURE_CALLS"
if [ "$name" = go ] && [ "$1" = list ]; then exec "$FIXTURE_GO" "$@"; fi
`, 0755)
}

func (f makeFixture) module(t *testing.T, name string, packages ...string) {
	t.Helper()
	writeFixture(t, f.dir, name+"/go.mod", "module example.com/"+name+"\n\ngo 1.26.0\n", 0644)
	for _, pkg := range packages {
		writeFixture(t, f.dir, filepath.Join(name, pkg, "doc.go"), "package fixture\n", 0644)
	}
}

func (f makeFixture) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = f.dir
	cmd.Env = f.env
	return cmd
}

func (f makeFixture) calls(t *testing.T) [][]string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSuffix(string(body), "\n"), "\n") {
		calls = append(calls, strings.Split(strings.TrimSuffix(line, "\x00"), "\x00"))
	}
	return calls
}

func makeVariable(t *testing.T, name string) []string {
	t.Helper()
	cmd := exec.Command("make", "-s", "--no-print-directory", "-f", "Makefile", "-f", "-", "review-variable")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Stdin = strings.NewReader(".PHONY: review-variable\nreview-variable:\n\t@printf '%s\\n' '$(" + name + ")'\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("read make variable %s: %v", name, err)
	}
	return strings.Fields(string(out))
}
