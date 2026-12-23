package makefile_test

import (
	"slices"
	"strings"
	"testing"
)

func TestDefaultGoal(t *testing.T) {
	f := newMakeFixture(t)
	writeFixture(t, f.dir, "probe.mk", "lint:\n\t@echo lint\nsetup:\n\t@echo setup\n", 0644)
	out, err := f.command("make", "-s", "-f", "Makefile", "-f", "probe.mk").Output()
	if err != nil {
		t.Fatalf("bare make: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "lint" {
		t.Fatalf("bare make selected %q, want lint", got)
	}
	for _, call := range f.calls(t) {
		if slices.Equal(call, []string{"toolchain", "install"}) {
			t.Fatal("bare make installed the toolchain")
		}
	}
}
