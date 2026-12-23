package makefile_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// makeOutput runs make in the repository and returns what it prints.
func makeOutput(t *testing.T, args ...string) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", args...)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// makeVariable reads a simply expanded variable of the Makefile.
func makeVariable(t *testing.T, name string) []string {
	t.Helper()
	for _, line := range strings.Split(makeOutput(t, "-pn"), "\n") {
		if rest, ok := strings.CutPrefix(line, name+" := "); ok {
			return strings.Fields(rest)
		}
	}
	t.Fatalf("the Makefile does not define %s", name)
	return nil
}

// A package that test-rest skips must have a job of its own and exist, and the race jobs must run RACE_PKGS between them, or tests would run nowhere.
func TestCIJobsCoverEverySlowAndRacedPackage(t *testing.T) {
	slow := makeVariable(t, "SLOW_TEST_PKGS")
	if len(slow) == 0 {
		t.Fatal("SLOW_TEST_PKGS is empty")
	}
	rest := makeOutput(t, "-n", "test-rest")
	for _, pkg := range slow {
		if _, err := os.Stat(filepath.Join("..", pkg)); err != nil {
			t.Errorf("SLOW_TEST_PKGS names %s, which is not a package of the tests module", pkg)
		}
		if !strings.Contains(rest, "/tests/(") || !strings.Contains(rest, pkg) {
			t.Errorf("make test-rest does not skip %s", pkg)
		}
	}
	if strings.Contains(makeOutput(t, "-n", "test"), "/tests/(") {
		t.Error("make test skips packages")
	}

	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ruby", "-ryaml", "-rjson", "-e", "puts JSON.generate(YAML.load_file(ARGV[0]))", filepath.Join(".github", "workflows", "ci.yml"))
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var ci struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct {
					Include []struct{ Run string }
				}
			}
		}
	}
	if err := json.Unmarshal(out, &ci); err != nil {
		t.Fatal(err)
	}
	var covered []string
	commands := regexp.MustCompile(`make test-pkgs PKGS="?([^"\n]+)"?`)
	for _, entry := range ci.Jobs["ci"].Strategy.Matrix.Include {
		for _, m := range commands.FindAllStringSubmatch(entry.Run, -1) {
			covered = append(covered, strings.Fields(m[1])...)
		}
		if strings.Contains(entry.Run, "make test-rest") {
			covered = append(covered, "rest")
		}
	}
	races := regexp.MustCompile(`make test-race RACE_PKGS="?([^"\n]+)"?`)
	var raced []string
	for _, entry := range ci.Jobs["ci"].Strategy.Matrix.Include {
		for _, m := range races.FindAllStringSubmatch(entry.Run, -1) {
			raced = append(raced, strings.Fields(m[1])...)
		}
	}
	wantRaced := makeVariable(t, "RACE_PKGS")
	slices.Sort(raced)
	slices.Sort(wantRaced)
	if !slices.Equal(raced, wantRaced) {
		t.Errorf("the race jobs of ci.yml run %v, want RACE_PKGS %v", raced, wantRaced)
	}
	want := append(slices.Clone(slow), "rest")
	slices.Sort(want)
	slices.Sort(covered)
	if !slices.Equal(covered, want) {
		t.Errorf("ci.yml runs %v, want one job each for %v", covered, want)
	}
}
