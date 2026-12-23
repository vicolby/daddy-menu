package makefile_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCIJobsCoverEverySlowAndRacedPackage(t *testing.T) {
	cmd := exec.Command("ruby", "-ryaml", "-rjson", "-e", "puts JSON.generate(YAML.load_file(ARGV[0]))", filepath.Join(".github", "workflows", "ci.yml"))
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var ci struct {
		Jobs map[string]struct {
			RunsOn   string `json:"runs-on"`
			Strategy struct {
				Matrix struct {
					Include []struct{ ID, Run string }
				}
			}
			Steps []struct {
				Run string
			}
		}
	}
	if err := json.Unmarshal(out, &ci); err != nil {
		t.Fatal(err)
	}
	job := ci.Jobs["ci"]
	if job.RunsOn != "macos-26" || len(job.Strategy.Matrix.Include) != 5 || len(ci.Jobs) != 2 {
		t.Fatalf("want five macOS jobs and a gate, got %+v", ci.Jobs)
	}
	var covered, raced []string
	counts := make(map[string]int)
	for _, entry := range job.Strategy.Matrix.Include {
		f := newMakeFixture(t)
		for _, tool := range []string{"make", "staticcheck", "tinygo", "wasm-opt", "shellcheck"} {
			f.recordTool(t, tool)
		}
		f.env = append(f.env, "PATH="+filepath.Join(f.dir, "bin")+":"+os.Getenv("PATH"), "GITHUB_PATH="+filepath.Join(f.dir, "github-path"))
		for _, step := range job.Steps {
			if step.Run == "" {
				continue
			}
			script := strings.ReplaceAll(step.Run, "${{ matrix.run }}", entry.Run)
			out, err := f.command("bash", "-e", "-o", "pipefail", "-c", script).CombinedOutput()
			if err != nil {
				t.Fatalf("CI job %s: %v\n%s", entry.ID, err, out)
			}
		}
		for _, call := range f.calls(t) {
			if len(call) < 2 || call[0] != "make" {
				continue
			}
			counts[call[1]]++
			values := make(map[string][]string)
			for _, arg := range call[2:] {
				name, value, ok := strings.Cut(arg, "=")
				if !ok {
					t.Fatalf("unexpected CI make argument: %q", arg)
				}
				values[name] = strings.Fields(value)
			}
			switch call[1] {
			case "test-pkgs":
				if len(values["PKGS"]) == 0 {
					t.Fatal("CI test-pkgs did not select any packages")
				}
				covered = append(covered, values["PKGS"]...)
			case "test-race":
				if len(values["RACE_PKGS"]) == 0 {
					t.Fatal("CI test-race did not select any packages")
				}
				raced = append(raced, values["RACE_PKGS"]...)
			}
		}
	}
	for target, want := range map[string]int{"lint": 1, "build": 1, "test-rest": 1, "test-pkgs": 2, "test-race": 2} {
		if counts[target] != want {
			t.Errorf("CI executed %s %d times, want %d", target, counts[target], want)
		}
	}
	for _, check := range []struct {
		name string
		got  []string
	}{{"SLOW_TEST_PKGS", covered}, {"RACE_PKGS", raced}} {
		want := makeVariable(t, check.name)
		slices.Sort(want)
		slices.Sort(check.got)
		if len(want) == 0 || !slices.Equal(check.got, want) {
			t.Errorf("CI executed %v, want %s %v", check.got, check.name, want)
		}
	}
}
