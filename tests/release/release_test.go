package release_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	version  = "0.0.1"
	bundleID = "com.github.vicolby.daddy-menu"
)

func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func run(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = repo(t)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRun(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := run(t, name, args...)
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return out
}

func TestReleaseDMGBuildsSignsAndVerifies(t *testing.T) {
	dir := t.TempDir()
	dmg := filepath.Join(dir, "Daddy-Menu.dmg")
	mustRun(t, "make", "release-dmg", "VERSION="+version, "RELEASE_BUNDLE="+filepath.Join(dir, "Daddy Menu.app"), "RELEASE_DMG="+dmg)
	out := mustRun(t, "make", "verify-release", "VERSION="+version, "RELEASE_DMG="+dmg)
	if !strings.Contains(out, "launched and connected to its core") {
		t.Fatalf("verification did not launch the packaged app:\n%s", out)
	}
	// The same DMG is not the release of another version.
	if out, err := run(t, "make", "verify-release", "VERSION=0.0.2", "RELEASE_DMG="+dmg); err == nil {
		t.Fatalf("a 0.0.1 DMG verified as 0.0.2:\n%s", out)
	}
}

func TestVerificationRefusesADevBundle(t *testing.T) {
	dir := t.TempDir()
	dev := filepath.Join(dir, "Daddy Menu.app")
	mustRun(t, "make", "bundle", "BUNDLE="+dev)
	dmg := filepath.Join(dir, "dev.dmg")
	mustRun(t, "hdiutil", "create", "-volname", "Daddy Menu", "-srcfolder", dev, "-ov", "-format", "UDZO", dmg)
	out, err := run(t, "make", "verify-release", "VERSION="+version, "RELEASE_DMG="+dmg)
	if err == nil {
		t.Fatalf("a dev bundle passed release verification:\n%s", out)
	}
	if !strings.Contains(out, "bundle id is "+bundleID+".dev, want "+bundleID) {
		t.Fatalf("verification did not reject the dev identity:\n%s", out)
	}
}

func TestReleaseBundleNeedsAVersion(t *testing.T) {
	for _, v := range []string{"", "v0.0.1", "1.2", "1.2.3-rc1"} {
		out, err := run(t, "make", "release-bundle", "VERSION="+v, "RELEASE_BUNDLE="+filepath.Join(t.TempDir(), "X.app"))
		if err == nil {
			t.Fatalf("release-bundle accepted VERSION=%q:\n%s", v, out)
		}
	}
}

func TestCaskInstallsTheAppAndKeepsTheGatekeeperCaveat(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	cask := mustRun(t, "release/cask.sh", version, sha)
	if strings.Contains(cask, `">= :`) {
		t.Errorf("cask uses the deprecated string form of depends_on macos:\n%s", cask)
	}
	for _, want := range []string{
		`cask "daddy-menu" do`,
		`version "` + version + `"`,
		`sha256 "` + sha + `"`,
		`releases/download/v#{version}/Daddy-Menu-#{version}-arm64.dmg`,
		`depends_on arch: :arm64`,
		`depends_on macos: :tahoe`,
		`depends_on formula: "binaryen"`,
		`depends_on formula: "go"`,
		`depends_on formula: "tinygo"`,
		`app "Daddy Menu.app"`,
		`uninstall quit: "` + bundleID + `"`,
		`"/usr/bin/xattr"`,
	} {
		if !strings.Contains(cask, want) {
			t.Errorf("cask lacks %q:\n%s", want, cask)
		}
	}
	file := filepath.Join(t.TempDir(), "daddy-menu.rb")
	if err := os.WriteFile(file, []byte(cask), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "ruby", "-c", file)
	if out, err := run(t, "release/cask.sh", version, "nothex"); err == nil {
		t.Fatalf("cask.sh accepted a bad sha256:\n%s", out)
	}
	if out, err := run(t, "release/cask.sh", "v"+version, sha); err == nil {
		t.Fatalf("cask.sh accepted a version with a leading v:\n%s", out)
	}
}

func TestTapUpdateWritesTheCask(t *testing.T) {
	tap := t.TempDir()
	sha := strings.Repeat("cd", 32)
	mustRun(t, "release/update-tap.sh", tap, version, sha)
	if _, err := os.Stat(filepath.Join(tap, "Casks", "daddy-menu.rb")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tap, "Casks", "baby-menu.rb")); err == nil {
		t.Fatal("the update touched another cask")
	}
	mustRun(t, "release/update-tap.sh", tap, "0.0.2", sha)
	cask, err := os.ReadFile(filepath.Join(tap, "Casks", "daddy-menu.rb"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cask), `version "0.0.2"`) {
		t.Fatalf("the second update did not write the new version:\n%s", cask)
	}
}

type step struct {
	Name string            `json:"name"`
	Uses string            `json:"uses"`
	Env  map[string]string `json:"env"`
}

type workflowFile struct {
	// Ruby's YAML reads the bare key on as true, so the triggers arrive under either spelling.
	On   map[string]any `json:"on"`
	True map[string]any `json:"true"`
	Jobs map[string]struct {
		Steps []step `json:"steps"`
	} `json:"jobs"`
}

// parseWorkflow reads a workflow with Ruby's YAML parser, the same kind of consumer the workflow runner uses for its syntax.
func parseWorkflow(t *testing.T, name string) workflowFile {
	t.Helper()
	out := mustRun(t, "ruby", "-ryaml", "-rjson", "-e", "puts JSON.generate(YAML.load_file(ARGV[0]))", filepath.Join(".github", "workflows", name))
	var w workflowFile
	if err := json.Unmarshal([]byte(out), &w); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	if w.On == nil {
		w.On = w.True
	}
	return w
}

func (w workflowFile) steps() []step {
	var all []step
	for _, job := range w.Jobs {
		all = append(all, job.Steps...)
	}
	return all
}

func TestReleaseWorkflowRunsOnlyForDispatch(t *testing.T) {
	w := parseWorkflow(t, "release.yml")
	if _, ok := w.On["pull_request"]; ok {
		t.Error("the release workflow must never run on a pull request")
	}
	if len(w.On) != 1 || w.On["workflow_dispatch"] == nil {
		t.Errorf("triggers are %v, want only workflow_dispatch", w.On)
	}
	dispatch, _ := w.On["workflow_dispatch"].(map[string]any)
	inputs, _ := dispatch["inputs"].(map[string]any)
	if _, ok := inputs["version"]; !ok {
		t.Errorf("dispatch needs a version input, got %v", dispatch)
	}
}

func TestReleaseWorkflowActionsMatchCIPins(t *testing.T) {
	pinned := regexp.MustCompile(`^\S+@[0-9a-f]{40}$`)
	ci := map[string]bool{}
	for _, s := range parseWorkflow(t, "ci.yml").steps() {
		if s.Uses != "" {
			ci[s.Uses] = true
		}
	}
	found := 0
	for _, s := range parseWorkflow(t, "release.yml").steps() {
		if s.Uses == "" {
			continue
		}
		found++
		if !pinned.MatchString(s.Uses) {
			t.Errorf("%s is not pinned to a full sha", s.Uses)
		}
		if !ci[s.Uses] {
			t.Errorf("%s is not a pin ci.yml uses", s.Uses)
		}
	}
	if found == 0 {
		t.Fatal("no actions found")
	}
}

func TestReleaseWorkflowUsesTheTapSecret(t *testing.T) {
	var tapToken string
	for _, s := range parseWorkflow(t, "release.yml").steps() {
		if v, ok := s.Env["HOMEBREW_TAP_TOKEN"]; ok {
			tapToken = v
		}
	}
	if tapToken != "${{ secrets.HOMEBREW_TAP_TOKEN }}" {
		t.Errorf("the tap token comes from %q", tapToken)
	}
}
