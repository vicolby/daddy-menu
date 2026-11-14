package makefile_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultGoal(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "-n")
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n: %v\n%s", err, out)
	}
	text := string(out)
	if strings.Contains(text, "toolchain.sh install") {
		t.Fatalf("bare make installs the toolchain:\n%s", text)
	}
	if !strings.Contains(text, "gofmt -l") {
		t.Fatalf("bare make does not lint:\n%s", text)
	}
}
