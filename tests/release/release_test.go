package release_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/runtimedeps"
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
	if !strings.Contains(out, "the bundled toolchain runs from the DMG and builds a module") {
		t.Fatalf("verification did not run the bundled toolchain:\n%s", out)
	}
	// Every tool the app declares as bundled is in the bundle, as the executable the builder looks for.
	for _, tool := range runtimedeps.BundledTools() {
		path := filepath.Join(dir, "Daddy Menu.app", "Contents", "Resources", "toolchain", filepath.FromSlash(tool.Bundle))
		if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o111 == 0 {
			t.Errorf("bundled %s is not an executable at %s: %v", tool.Name, path, err)
		}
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
	mustRun(t, "release/make-dmg.sh", dev, "Daddy Menu", dmg)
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

type rubySymbol struct {
	Symbol string
}

type caskDependency struct {
	Arch    *rubySymbol
	MacOS   *rubySymbol
	Formula string
	Cask    string
}

type caskCommand struct {
	Command     string
	Args        []string
	MustSucceed *bool `json:"must_succeed"`
}

type caskModel struct {
	Token, Version, SHA256, URL, Name, Desc, Homepage string
	Dependencies                                      []caskDependency
	Apps                                              []string
	Uninstall                                         []struct{ Quit string }
	Postflight                                        []caskCommand
	Caveats                                           string
}

func assertCask(t *testing.T, cask, releaseVersion, sha string) {
	t.Helper()
	if !strings.Contains(cask, `depends_on macos: :tahoe`) {
		t.Error("cask must emit exactly depends_on macos: :tahoe")
	}
	cmd := exec.Command("ruby", "tests/release/cask_model.rb")
	cmd.Dir = repo(t)
	cmd.Stdin = strings.NewReader(cask)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("evaluate generated cask: %v\n%s", err, out)
	}
	var got caskModel
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode cask semantics: %v\n%s", err, out)
	}
	mustSucceed := false
	want := caskModel{
		Token: "daddy-menu", Version: releaseVersion, SHA256: sha,
		URL:      "https://github.com/vicolby/daddy-menu/releases/download/v" + releaseVersion + "/Daddy-Menu-" + releaseVersion + "-arm64.dmg",
		Name:     "Daddy Menu",
		Desc:     "Menu-bar app that builds its own widgets",
		Homepage: "https://github.com/vicolby/daddy-menu",
		Dependencies: []caskDependency{
			{Arch: &rubySymbol{Symbol: "arm64"}},
			{MacOS: &rubySymbol{Symbol: "tahoe"}},
		},
		Apps:      []string{"Daddy Menu.app"},
		Uninstall: []struct{ Quit string }{{Quit: bundleID}},
		Postflight: []caskCommand{{
			Command: "/usr/bin/xattr", Args: []string{"-cr", "/Applications/Daddy Menu.app"}, MustSucceed: &mustSucceed,
		}},
	}
	// The app's required programs come from the code that runs them, so a new one cannot ship without a cask dependency
	// unless the bundle carries it (TinyGo, Go, and wasm-opt, which TestReleaseDMGBuildsSignsAndVerifies finds in the bundle).
	for _, tool := range runtimedeps.CaskDependencies() {
		dep := caskDependency{Formula: tool.Package}
		if tool.Kind == runtimedeps.Cask {
			dep = caskDependency{Cask: tool.Package}
		}
		want.Dependencies = append(want.Dependencies, dep)
	}
	slices.SortFunc(want.Dependencies[2:], compareDependencies)
	if len(got.Dependencies) > 2 {
		slices.SortFunc(got.Dependencies[2:], compareDependencies)
	}
	if !strings.Contains(got.Caveats, "claude") || !strings.Contains(got.Caveats, "sign in") {
		t.Errorf("caveats = %q, want the Claude Code sign-in note", got.Caveats)
	}
	// Independent of the list above: the Claude Code CLI is the one Homebrew dependency, and the bundled toolchain is not one.
	if !slices.Contains(got.Dependencies, caskDependency{Cask: "claude-code"}) {
		t.Errorf("cask dependencies %+v lack the claude-code cask", got.Dependencies)
	}
	for _, dep := range got.Dependencies {
		if slices.Contains([]string{"tinygo", "tinygo-org/tools/tinygo", "go", "binaryen"}, dep.Formula) {
			t.Errorf("cask depends on %q, which ships inside the app", dep.Formula)
		}
	}
	want.Caveats = got.Caveats
	if !reflect.DeepEqual(got, want) {
		t.Errorf("cask semantics = %+v, want %+v", got, want)
	}
}

func compareDependencies(a, b caskDependency) int {
	return strings.Compare(a.Cask+"/"+a.Formula, b.Cask+"/"+b.Formula)
}

func TestCaskInstallsTheAppAndKeepsTheGatekeeperCaveat(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	assertCask(t, mustRun(t, "release/cask.sh", version, sha), version, sha)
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
	caskPath := filepath.Join(tap, "Casks", "daddy-menu.rb")
	cask, err := os.ReadFile(caskPath)
	if err != nil {
		t.Fatal(err)
	}
	assertCask(t, string(cask), version, sha)
	if _, err := os.Stat(filepath.Join(tap, "Casks", "baby-menu.rb")); err == nil {
		t.Fatal("the update touched another cask")
	}
	sha = strings.Repeat("ef", 32)
	mustRun(t, "release/update-tap.sh", tap, "0.0.2", sha)
	cask, err = os.ReadFile(caskPath)
	if err != nil {
		t.Fatal(err)
	}
	assertCask(t, string(cask), "0.0.2", sha)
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

// hdiutil create intermittently fails with "Resource busy" (issue 92). Packaging retries a bounded number of times,
// says why, and gives up with the hdiutil error when it keeps failing.
func TestDMGPackagingRetriesABusyCreateBoundedly(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "Daddy Menu.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Fails the first FAILS creates, counted in a file, then behaves.
	shim := `#!/bin/bash
case "$1" in
create)
  n=$(cat "$DMG_ATTEMPTS" 2>/dev/null || echo 0)
  echo $((n+1)) > "$DMG_ATTEMPTS"
  if [ "$n" -lt "$FAILS" ]; then
    echo 'hdiutil: create failed - Resource busy' >&2
    echo 'hdiutil: test diagnostic is deprecated' >&2
    exit 1
  fi
  printf 'fixture image\n' > "${!#}" ;;
info) exit 0 ;;
*) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "hdiutil"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	// The backoff between tries is recorded rather than slept, so the test checks the schedule without waiting it out.
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte("#!/bin/sh\necho \"$1\" >> \"$DMG_SLEEPS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DMG_ATTEMPTS", filepath.Join(dir, "n"))
	t.Setenv("DMG_SLEEPS", filepath.Join(dir, "sleeps"))
	dmg := filepath.Join(dir, "out.dmg")
	assertBackoff := func() {
		t.Helper()
		if sleeps, err := os.ReadFile(filepath.Join(dir, "sleeps")); err != nil || string(sleeps) != "2\n4\n6\n" {
			t.Fatalf("backoff = %q, err=%v; want 2, 4, and 6 seconds between the four tries", sleeps, err)
		}
		if err := os.Remove(filepath.Join(dir, "sleeps")); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("FAILS", "3")
	out := mustRun(t, "release/make-dmg.sh", app, "Daddy Menu", dmg)
	if !strings.Contains(out, "Resource busy") || !strings.Contains(out, "retrying") || !strings.Contains(out, "hdiutil: test diagnostic is deprecated") {
		t.Fatalf("the retry did not say why:\n%s", out)
	}
	if image, err := os.ReadFile(dmg); err != nil || string(image) != "fixture image\n" {
		t.Fatalf("packaging output = %q, err=%v; want the successful create's image", image, err)
	}
	if attempts, err := os.ReadFile(filepath.Join(dir, "n")); err != nil || string(attempts) != "4\n" {
		t.Fatalf("create attempts = %q, err=%v; want recovery on attempt 4", attempts, err)
	}
	assertBackoff()

	if err := os.Remove(filepath.Join(dir, "n")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAILS", "99")
	out, err := run(t, "release/make-dmg.sh", app, "Daddy Menu", filepath.Join(dir, "never.dmg"))
	if err == nil || !strings.Contains(out, "giving up") || !strings.Contains(out, "Resource busy") || !strings.Contains(out, "hdiutil: test diagnostic is deprecated") {
		t.Fatalf("a create that keeps failing must stop after the bound and report why: err=%v\n%s", err, out)
	}
	if attempts, err := os.ReadFile(filepath.Join(dir, "n")); err != nil || string(attempts) != "4\n" {
		t.Fatalf("create attempts = %q, err=%v; want the fixed budget of 4", attempts, err)
	}
	assertBackoff()
}

func TestVerificationDetachesRejectedImages(t *testing.T) {
	for _, image := range []string{"missing-app", "missing-shell"} {
		t.Run(image, func(t *testing.T) {
			for _, state := range []struct {
				name       string
				busy       string
				wantNormal int
				wantForced bool
			}{
				{"immediate", "0", 1, false},
				{"delayed", "2", 3, false},
				{"exhausted", "99", 5, true},
			} {
				t.Run(state.name, func(t *testing.T) {
					dir := t.TempDir()
					bin := filepath.Join(dir, "bin")
					if err := os.Mkdir(bin, 0o755); err != nil {
						t.Fatal(err)
					}
					for name, script := range map[string]string{
						"hdiutil": `#!/bin/sh
case "$1" in
attach)
  while [ "$#" -gt 0 ]; do
    if [ "$1" = -mountpoint ]; then
      if [ "$IMAGE_CONTENTS" = missing-shell ]; then mkdir "$2/Daddy Menu.app"; fi
      exit 0
    fi
    shift
  done
  exit 1 ;;
detach)
  case " $* " in
    *" -force "*) echo force >> "$DETACH_LOG"; exit 0 ;;
  esac
  echo normal >> "$DETACH_LOG"
  if [ "$(wc -l < "$DETACH_LOG")" -le "$BUSY_DETACHES" ]; then exit 1; fi
  exit 0 ;;
*) exit 1 ;;
esac
`,
						"pkill": "#!/bin/sh\nexit 0\n",
						"sleep": "#!/bin/sh\nexit 0\n",
					} {
						if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
							t.Fatal(err)
						}
					}
					log := filepath.Join(dir, "detach.log")
					t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
					t.Setenv("TMPDIR", dir)
					t.Setenv("DETACH_LOG", log)
					t.Setenv("BUSY_DETACHES", state.busy)
					t.Setenv("IMAGE_CONTENTS", image)
					dmg := filepath.Join(dir, "fixture.dmg")
					if err := os.WriteFile(dmg, nil, 0o644); err != nil {
						t.Fatal(err)
					}
					out, err := run(t, "release/verify.sh", dmg, version, bundleID, "26.0")
					wantFailure := "the DMG holds no Daddy Menu.app"
					if image == "missing-shell" {
						wantFailure = "no shell executable"
					}
					if err == nil || !strings.Contains(out, wantFailure) {
						t.Fatalf("verify-release = %v\n%s\nwant %q", err, out, wantFailure)
					}
					want := strings.Repeat("normal\n", state.wantNormal)
					if state.wantForced {
						want += "force\n"
					}
					if got, err := os.ReadFile(log); err != nil || string(got) != want {
						t.Fatalf("detach calls = %q, err=%v; want %q", got, err, want)
					}
				})
			}
		})
	}
}
