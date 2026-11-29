package release_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundledMachOSigningAndVerificationWithUnequalPaths(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	tools := filepath.Join(dir, "tools")
	for _, path := range []string{bin, tools} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	compile := func(name string, flags ...string) {
		t.Helper()
		args := append([]string{"-arch", "arm64", "-mmacosx-version-min=26.0", "-x", "c", "-", "-o", filepath.Join(tools, name)}, flags...)
		cmd := exec.Command("clang", args...)
		cmd.Stdin = strings.NewReader("int main(void) { return 0; }\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("clang: %v\n%s", err, out)
		}
		mustRun(t, "codesign", "--remove-signature", filepath.Join(tools, name))
	}
	compile("a")
	compile("longer-executable")
	compile("library.dylib", "-dynamiclib")
	write(filepath.Join(tools, "a-text-file-with-a-much-longer-name-than-the-mach-o-files"), "data\n")

	write(filepath.Join(bin, "toolchain"), `#!/bin/sh
case "$1" in
bin) echo "$FIXTURE_BIN" ;;
check) exit 0 ;;
bundle) mkdir -p "$2"; cp -R "$FIXTURE_TOOLS/." "$2" ;;
*) exit 1 ;;
esac
`)
	write(filepath.Join(bin, "go"), `#!/bin/sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = -o ]; then cp "$FIXTURE_TOOLS/a" "$2"; exit; fi
  shift
done
exit 1
`)
	write(filepath.Join(bin, "odin"), `#!/bin/sh
for arg do
  case "$arg" in -out:*) cp "$FIXTURE_TOOLS/a" "${arg#-out:}"; exit ;; esac
done
exit 1
`)
	t.Setenv("FIXTURE_BIN", bin)
	t.Setenv("FIXTURE_TOOLS", tools)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	app := filepath.Join(dir, "Daddy Menu.app")
	mustRun(t, "make", "release-bundle", "VERSION="+version, "TOOLCHAIN="+filepath.Join(bin, "toolchain"), "RELEASE_BUNDLE="+app)
	for _, name := range []string{"a", "longer-executable", "library.dylib"} {
		mustRun(t, "codesign", "--verify", "--strict", filepath.Join(app, "Contents", "Resources", "toolchain", name))
	}

	write(filepath.Join(bin, "hdiutil"), `#!/bin/sh
case "$1" in
attach)
  while [ "$#" -gt 0 ]; do
    if [ "$1" = -mountpoint ]; then ln -s "$FIXTURE_APP" "$2/Daddy Menu.app"; exit; fi
    shift
  done
  exit 1 ;;
detach) exit 0 ;;
*) exit 1 ;;
esac
`)
	write(filepath.Join(bin, "pkill"), "#!/bin/sh\nexit 0\n")
	realCodesign, err := exec.LookPath("codesign")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_CODESIGN", realCodesign)
	t.Setenv("FIXTURE_APP", app)
	t.Setenv("TMPDIR", dir)
	dmg := filepath.Join(dir, "fixture.dmg")
	write(dmg, "fixture")
	for _, check := range []string{"signature", "architecture"} {
		t.Run(check, func(t *testing.T) {
			write(filepath.Join(bin, "codesign"), `#!/bin/bash
if [ "$FAIL_CHECK" = signature ] && [ "$1" = --verify ] && [[ "${!#}" = */toolchain/a ]]; then exit 1; fi
exec "$REAL_CODESIGN" "$@"
`)
			write(filepath.Join(bin, "lipo"), `#!/bin/sh
case "$2" in */toolchain/a) if [ "$FAIL_CHECK" = architecture ]; then echo x86_64; exit; fi ;; esac
echo arm64
`)
			t.Setenv("FAIL_CHECK", check)
			out, err := run(t, "release/verify.sh", dmg, version, bundleID, "26.0")
			want := "toolchain/a is not validly signed"
			if check == "architecture" {
				want = "toolchain/a is x86_64, want arm64"
			}
			if err == nil || !strings.Contains(out, want) {
				t.Fatalf("verify-release = %v\n%s\nwant %q", err, out, want)
			}
		})
	}
}
