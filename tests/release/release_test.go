package release_test

import (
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
	dev := filepath.Join(dir, "Dev.app")
	mustRun(t, "make", "bundle", "BUNDLE="+dev)
	dmg := filepath.Join(dir, "dev.dmg")
	mustRun(t, "hdiutil", "create", "-volname", "Daddy Menu", "-srcfolder", dev, "-ov", "-format", "UDZO", dmg)
	if out, err := run(t, "make", "verify-release", "VERSION="+version, "RELEASE_DMG="+dmg); err == nil {
		t.Fatalf("a dev bundle passed release verification:\n%s", out)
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
	for _, want := range []string{
		`cask "daddy-menu" do`,
		`version "` + version + `"`,
		`sha256 "` + sha + `"`,
		`releases/download/v#{version}/Daddy-Menu-#{version}-arm64.dmg`,
		`depends_on arch: :arm64`,
		`depends_on macos: ">= :tahoe"`,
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

func TestCaskRequirementFollowsTheMakefile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repo(t), "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	min := regexp.MustCompile(`(?m)^MACOS_MIN := (\S+)$`).FindSubmatch(data)
	if min == nil || string(min[1]) != "26.0" {
		t.Fatalf("MACOS_MIN changed to %q: update release/cask.sh's macOS name and this test", min)
	}
}

const tapReadme = "# homebrew-tap\n\nHomebrew casks for [Baby Menu](https://github.com/vicolby/baby-menu).\n\n```sh\nbrew install --cask vicolby/tap/baby-menu\n```\n\n`Casks/baby-menu.rb` is updated automatically by the Baby Menu release workflow.\n"

func TestTapUpdateWritesTheCaskAndReadmeOnce(t *testing.T) {
	tap := t.TempDir()
	if err := os.WriteFile(filepath.Join(tap, "README.md"), []byte(tapReadme), 0o644); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("cd", 32)
	mustRun(t, "release/update-tap.sh", tap, version, sha)
	first, err := os.ReadFile(filepath.Join(tap, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[Daddy Menu](https://github.com/vicolby/daddy-menu)",
		"brew install --cask vicolby/tap/daddy-menu",
		"brew install --cask vicolby/tap/baby-menu",
		"`Casks/daddy-menu.rb` is updated automatically",
		"`Casks/baby-menu.rb` is updated automatically",
	} {
		if !strings.Contains(string(first), want) {
			t.Errorf("README lacks %q:\n%s", want, first)
		}
	}
	if _, err := os.Stat(filepath.Join(tap, "Casks", "daddy-menu.rb")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tap, "Casks", "baby-menu.rb")); err == nil {
		t.Fatal("the update touched another cask")
	}
	mustRun(t, "release/update-tap.sh", tap, "0.0.2", sha)
	second, _ := os.ReadFile(filepath.Join(tap, "README.md"))
	if string(first) != string(second) {
		t.Fatalf("a second update changed the README:\n%s", second)
	}
	cask, _ := os.ReadFile(filepath.Join(tap, "Casks", "daddy-menu.rb"))
	if !strings.Contains(string(cask), `version "0.0.2"`) {
		t.Fatalf("the second update did not write the new version:\n%s", cask)
	}
}

func TestTapUpdateKeepsADivergedReadmeAndAddsASection(t *testing.T) {
	tap := t.TempDir()
	if err := os.WriteFile(filepath.Join(tap, "README.md"), []byte("# tap\n\nSomething else.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "release/update-tap.sh", tap, version, strings.Repeat("ef", 32))
	readme, _ := os.ReadFile(filepath.Join(tap, "README.md"))
	if !strings.Contains(string(readme), "Something else.") || !strings.Contains(string(readme), "vicolby/tap/daddy-menu") {
		t.Fatalf("README:\n%s", readme)
	}
}

func workflow(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReleaseWorkflowIsTagOrDispatchOnlyAndPinned(t *testing.T) {
	w := workflow(t)
	if strings.Contains(w, "pull_request") {
		t.Error("the release workflow must never run on a pull request")
	}
	for _, want := range []string{"tags:", "- 'v*'", "workflow_dispatch:", "version:", "HOMEBREW_TAP_TOKEN", "make release-dmg", "make verify-release", "release/update-tap.sh"} {
		if !strings.Contains(w, want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
	if strings.Contains(w, "release-please") {
		t.Error("releases are not automatic")
	}
	pinned := regexp.MustCompile(`^\s*(- )?uses: \S+@[0-9a-f]{40} # v\d+\.\d+\.\d+$`)
	for _, line := range strings.Split(w, "\n") {
		if strings.Contains(line, "uses:") && !pinned.MatchString(line) {
			t.Errorf("action not pinned to a full sha with its version: %q", line)
		}
	}
	// The pins match ci.yml, the reference for which versions are current.
	ci, err := os.ReadFile(filepath.Join(repo(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(w, "\n") {
		if strings.Contains(line, "uses:") && !strings.Contains(string(ci), strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))) {
			t.Errorf("%q is not a pin ci.yml uses", line)
		}
	}
}
