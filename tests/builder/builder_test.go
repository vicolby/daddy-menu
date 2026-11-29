package builder_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/builder"
)

var wasmMagic = []byte{0x00, 'a', 's', 'm'}

// fixture copies testdata/<name> into a fresh directory, so a test can edit it.
func fixture(t *testing.T, name string) string {
	t.Helper()
	return copyFixture(t, name, t.TempDir())
}

func copyFixture(t *testing.T, name, parent string) string {
	t.Helper()
	src := filepath.Join("testdata", name)
	dst := filepath.Join(parent, name)
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return dst
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// builds counts the TinyGo build runs recorded in a toolchain log.
func builds(t *testing.T, log string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "build ") {
			n++
		}
	}
	return n
}

func cachedModules(t *testing.T, stateDir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(stateDir, "cache", "modules", "*.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func buildError(t *testing.T, err error, kind builder.Kind) *builder.Error {
	t.Helper()
	var be *builder.Error
	if !errors.As(err, &be) {
		t.Fatalf("Build error = %v (%T), want *builder.Error", err, err)
	}
	if be.Kind != kind {
		t.Fatalf("Build error kind = %d, want %d: %s", be.Kind, kind, be.Message)
	}
	return be
}

func assertNoHome(t *testing.T, msg string) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, home) {
		t.Fatalf("message carries the absolute home path %s:\n%s", home, msg)
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil && strings.Contains(msg, resolved) {
		t.Fatalf("message carries the absolute home path %s:\n%s", resolved, msg)
	}
}

// realToolchain puts a shim in front of the real TinyGo that logs each run, so a test can see whether
// a build ran. A missing TinyGo fails the test.
func realToolchain(t *testing.T) string {
	t.Helper()
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatalf("the real-TinyGo tests need the pinned TinyGo on PATH: %v", err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "tinygo.log")
	writeFile(t, filepath.Join(bin, "tinygo"), fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", log, tinygo), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

type fake struct {
	tinygoVersion string
	goVersion     string
	wasmOpt       string
	// build is the shell run for "tinygo build", with $out set to the -o path.
	build    string
	noTinygo bool
	noGo     bool
	noOpt    bool
}

const fakeBuildOK = `printf '\000asm\001\000\000\000' > "$out"`

// fakeToolchain installs fake tinygo, go, and wasm-opt executables as the whole PATH and returns
// the log of tinygo runs.
func fakeToolchain(t *testing.T, f fake) (bin, log string) {
	t.Helper()
	bin = t.TempDir()
	installFake(t, bin, f)
	t.Setenv("PATH", bin)
	return bin, filepath.Join(bin, "tinygo.log")
}

func installFake(t *testing.T, bin string, f fake) {
	t.Helper()
	if f.tinygoVersion == "" {
		f.tinygoVersion = "0.44.0"
	}
	if f.goVersion == "" {
		f.goVersion = "go1.27.3"
	}
	if f.wasmOpt == "" {
		f.wasmOpt = "wasm-opt version 133 (version_133)"
	}
	if f.build == "" {
		f.build = fakeBuildOK
	}
	log := filepath.Join(bin, "tinygo.log")
	if !f.noTinygo {
		writeFile(t, filepath.Join(bin, "tinygo"), fmt.Sprintf(`#!/bin/sh
echo "$*" >> %q
case "$1" in
version)
	echo "tinygo version %s darwin/arm64 (using go version %s and LLVM version 20.1.1)"
	;;
build)
	while [ $# -gt 0 ]; do
		if [ "$1" = -o ]; then out=$2; fi
		shift
	done
	%s
	;;
esac
`, log, f.tinygoVersion, f.goVersion, f.build), 0o755)
	}
	if !f.noGo {
		writeFile(t, filepath.Join(bin, "go"), "#!/bin/sh\necho \"go version "+f.goVersion+" darwin/arm64\"\n", 0o755)
	}
	if !f.noOpt {
		writeFile(t, filepath.Join(bin, "wasm-opt"), "#!/bin/sh\necho \""+f.wasmOpt+"\"\n", 0o755)
	}
}

func TestBuildProducesWasmWithTinyGo(t *testing.T) {
	realToolchain(t)
	src := fixture(t, "ok")
	state := t.TempDir()

	m, err := builder.New(state).Build(context.Background(), src)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !bytes.HasPrefix(m.Wasm, wasmMagic) {
		t.Fatalf("module does not start with the Wasm magic: % x", m.Wasm[:min(8, len(m.Wasm))])
	}
	if len(m.Hash) != 64 {
		t.Fatalf("hash = %q, want 64 hex digits", m.Hash)
	}
	cached, err := os.ReadFile(filepath.Join(state, "cache", "modules", m.Hash+".wasm"))
	if err != nil {
		t.Fatalf("module is not cached under the state directory: %v", err)
	}
	if !bytes.Equal(cached, m.Wasm) {
		t.Fatal("cached module differs from the returned one")
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("build wrote into the module source: %v", entries)
	}
}

func TestRepeatBuildIsCachedAndAnEditRebuilds(t *testing.T) {
	log := realToolchain(t)
	src := fixture(t, "ok")
	state := t.TempDir()
	b := builder.New(state)
	ctx := context.Background()

	first, err := b.Build(ctx, src)
	if err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if n := builds(t, log); n != 1 {
		t.Fatalf("first build ran tinygo build %d times, want 1", n)
	}

	again, err := b.Build(ctx, src)
	if err != nil {
		t.Fatalf("repeat Build: %v", err)
	}
	if n := builds(t, log); n != 1 {
		t.Fatalf("repeat build ran tinygo build again (%d runs)", n)
	}
	if again.Hash != first.Hash || !bytes.Equal(again.Wasm, first.Wasm) {
		t.Fatal("repeat build returned a different module")
	}

	// A new builder, as after a core restart, finds the same cache entry.
	restarted, err := builder.New(state).Build(ctx, src)
	if err != nil {
		t.Fatalf("Build after restart: %v", err)
	}
	if n := builds(t, log); n != 1 || restarted.Hash != first.Hash {
		t.Fatalf("build after restart: %d runs, hash %s, want 1 run and hash %s", n, restarted.Hash, first.Hash)
	}

	writeFile(t, filepath.Join(src, "greeting.go"), "package main\n\nfunc greeting() string {\n\treturn \"edited\"\n}\n", 0o644)
	edited, err := b.Build(ctx, src)
	if err != nil {
		t.Fatalf("Build after edit: %v", err)
	}
	if edited.Hash == first.Hash {
		t.Fatal("an edited source kept its hash")
	}
	if n := builds(t, log); n != 2 {
		t.Fatalf("edited source ran tinygo build %d times in total, want 2", n)
	}
	if got := len(cachedModules(t, state)); got != 2 {
		t.Fatalf("cache holds %d modules, want 2", got)
	}
}

func TestBuildErrorIsSanitizedWithFileAndLine(t *testing.T) {
	realToolchain(t)
	state := t.TempDir()
	b := builder.New(state)

	_, err := b.Build(context.Background(), fixture(t, "broken"))
	be := buildError(t, err, builder.CompileFailed)
	if be.Message != "main.go:4:10: undefined: undefinedThing" {
		t.Fatalf("message = %q, want the compiler's file:line message alone", be.Message)
	}

	// TinyGo reports a missing package with the absolute path of its GOROOT under the user's cache directory.
	_, err = b.Build(context.Background(), fixture(t, "missing_import"))
	be = buildError(t, err, builder.CompileFailed)
	if !strings.HasPrefix(be.Message, "main.go:3:8: package nope/missing is not in std (~/") {
		t.Fatalf("message = %q, want file:line and a home-relative path", be.Message)
	}
	assertNoHome(t, be.Message)

	if got := cachedModules(t, state); len(got) != 0 {
		t.Fatalf("a failed build left cache entries: %v", got)
	}
}

func TestCompilerOutputLosesHomePathsAndNoise(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeToolchain(t, fake{build: `echo "# fixture" >&2
echo "$PWD/main.go:3:2: undefined: x" >&2
echo "	have () want (int)" >&2
echo "$HOME/go/pkg/mod/example.com/lib@v1.0.0/lib.go:7:1: syntax error" >&2
echo "tinygo: compilation failed" >&2
exit 1`})
	src := copyFixture(t, "ok", home)

	_, err := builder.New(t.TempDir()).Build(context.Background(), src)
	be := buildError(t, err, builder.CompileFailed)
	want := "main.go:3:2: undefined: x\n\thave () want (int)\n~/go/pkg/mod/example.com/lib@v1.0.0/lib.go:7:1: syntax error"
	if be.Message != want {
		t.Fatalf("message =\n%s\nwant\n%s", be.Message, want)
	}
}

func TestBuildFailureWithoutDiagnosticsKeepsTheOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeToolchain(t, fake{build: `echo "error: could not link $HOME/Library/Caches/tinygo/x.o" >&2; exit 1`})

	_, err := builder.New(t.TempDir()).Build(context.Background(), fixture(t, "ok"))
	be := buildError(t, err, builder.CompileFailed)
	if be.Message != "error: could not link ~/Library/Caches/tinygo/x.o" {
		t.Fatalf("message = %q", be.Message)
	}
}

func TestMissingOrUnsupportedToolchainIsActionable(t *testing.T) {
	const required = "Module builds need TinyGo 0.44.0, Go 1.25 through 1.27, and wasm-opt from Binaryen, all on PATH or in a standard Homebrew or Go install location."
	cases := []struct {
		name string
		fake fake
		says string
		// exact is a missing tool's whole message: one short line, so a widget card shows it uncut.
		exact bool
	}{
		{"no tinygo", fake{noTinygo: true}, "No TinyGo: brew install tinygo-org/tools/tinygo", true},
		{"no go", fake{noGo: true}, "No Go: brew install go", true},
		{"no wasm-opt", fake{noOpt: true}, "No wasm-opt: brew install binaryen", true},
		{"old tinygo", fake{tinygoVersion: "0.40.1"}, "TinyGo 0.40.1 at ", false},
		{"old go", fake{goVersion: "go1.24.9"}, "Go 1.24.9 at ", false},
		{"new go", fake{goVersion: "go1.28.0"}, "Go 1.28.0 at ", false},
		{"unusable go", fake{goVersion: "<unknown>"}, "TinyGo could not use the Go at ", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, log := fakeToolchain(t, c.fake)
			state := t.TempDir()
			_, err := builder.New(state, builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok"))
			be := buildError(t, err, builder.ToolchainUnavailable)
			if c.exact && be.Message != c.says {
				t.Fatalf("message = %q, want %q", be.Message, c.says)
			}
			if !c.exact && (!strings.Contains(be.Message, c.says) || !strings.HasSuffix(be.Message, required)) {
				t.Fatalf("message = %q, want it to say %q and end with the required versions", be.Message, c.says)
			}
			if n := builds(t, log); n != 0 {
				t.Fatalf("tinygo build ran %d times on an unusable toolchain", n)
			}
			if got := cachedModules(t, state); len(got) != 0 {
				t.Fatalf("cache entries written: %v", got)
			}
		})
	}
}

func TestEmptyPathIsActionable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := builder.New(t.TempDir(), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok"))
	be := buildError(t, err, builder.ToolchainUnavailable)
	if be.Message != "No TinyGo: brew install tinygo-org/tools/tinygo" {
		t.Fatalf("message = %q, want the tool and how to install it", be.Message)
	}
}

// A packaged app opened from Finder or the Dock gets a minimal PATH, not the shell's, so the toolchain Homebrew
// installed is found in its standard directory instead. The fake prefix stands in for /opt/homebrew/bin.
func TestMinimalPathFindsToolchainInHomebrewPrefix(t *testing.T) {
	prefix := t.TempDir()
	installFake(t, prefix, fake{build: `go version >/dev/null || exit 1
"$WASMOPT" --version >/dev/null || exit 1
` + fakeBuildOK})
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	m, err := builder.New(t.TempDir(), builder.WithToolDirs(prefix)).Build(context.Background(), fixture(t, "ok"))
	if err != nil {
		t.Fatalf("build under a minimal PATH: %v", err)
	}
	if !bytes.HasPrefix(m.Wasm, wasmMagic) {
		t.Fatalf("module = %q, want Wasm", m.Wasm)
	}
	if n := builds(t, filepath.Join(prefix, "tinygo.log")); n != 1 {
		t.Fatalf("prefix tinygo ran %d builds, want 1", n)
	}
}

func TestMinimalPathFindsEachToolIndependently(t *testing.T) {
	for _, missing := range []string{"tinygo", "go", "wasm-opt"} {
		t.Run("no "+missing, func(t *testing.T) {
			prefix := t.TempDir()
			installFake(t, prefix, fake{noTinygo: missing == "tinygo", noGo: missing == "go", noOpt: missing == "wasm-opt"})
			t.Setenv("PATH", "/usr/bin:/bin")
			_, err := builder.New(t.TempDir(), builder.WithToolDirs(prefix)).Build(context.Background(), fixture(t, "ok"))
			be := buildError(t, err, builder.ToolchainUnavailable)
			if !strings.HasPrefix(be.Message, "No ") || !strings.Contains(be.Message, ": brew install ") {
				t.Fatalf("message = %q", be.Message)
			}
		})
	}
}

func TestPathWinsOverHomebrewPrefix(t *testing.T) {
	onPath, _ := fakeToolchain(t, fake{})
	prefix := t.TempDir()
	installFake(t, prefix, fake{tinygoVersion: "0.40.1"})
	if _, err := builder.New(t.TempDir(), builder.WithToolDirs(prefix)).Build(context.Background(), fixture(t, "ok")); err != nil {
		t.Fatalf("PATH has the toolchain but the prefix's older TinyGo was used: %v", err)
	}
	if n := builds(t, filepath.Join(onPath, "tinygo.log")); n != 1 {
		t.Fatalf("PATH tinygo ran %d builds, want 1", n)
	}
	if n := builds(t, filepath.Join(prefix, "tinygo.log")); n != 0 {
		t.Fatalf("prefix tinygo ran %d builds, want 0", n)
	}
}

// Without a TinyGo on PATH for TinyGo's own children, go and wasm-opt are found through the PATH the builder passes.
func TestToolchainChildSeesPrefixOnPath(t *testing.T) {
	prefix := t.TempDir()
	installFake(t, prefix, fake{build: `go version >/dev/null || exit 1
command -v wasm-opt >/dev/null || exit 1
` + fakeBuildOK})
	t.Setenv("PATH", "/usr/bin:/bin")
	if _, err := builder.New(t.TempDir(), builder.WithToolDirs(prefix)).Build(context.Background(), fixture(t, "ok")); err != nil {
		t.Fatalf("TinyGo's children could not find go or wasm-opt: %v", err)
	}
}

func TestToolchainChangeRebuilds(t *testing.T) {
	bin, log := fakeToolchain(t, fake{})
	src := fixture(t, "ok")
	b := builder.New(t.TempDir())
	ctx := context.Background()

	first, err := b.Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Build(ctx, src); err != nil {
		t.Fatal(err)
	}
	if n := builds(t, log); n != 1 {
		t.Fatalf("unchanged inputs ran %d builds, want 1", n)
	}

	installFake(t, bin, fake{wasmOpt: "wasm-opt version 134 (version_134)"})
	upgraded, err := b.Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Hash == first.Hash {
		t.Fatal("a toolchain upgrade kept the hash")
	}
	if n := builds(t, log); n != 2 {
		t.Fatalf("toolchain upgrade ran %d builds in total, want 2", n)
	}

	installFake(t, bin, fake{tinygoVersion: "0.45.0"})
	_, err = b.Build(ctx, src)
	buildError(t, err, builder.ToolchainUnavailable)
}

func TestCorruptCacheEntryIsRebuilt(t *testing.T) {
	_, log := fakeToolchain(t, fake{})
	src := fixture(t, "ok")
	state := t.TempDir()
	b := builder.New(state)

	first, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(state, "cache", "modules", first.Hash+".wasm"), "", 0o644)

	again, err := b.Build(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if n := builds(t, log); n != 2 || !bytes.HasPrefix(again.Wasm, wasmMagic) {
		t.Fatalf("corrupt entry: %d builds and module % x, want a rebuild", n, again.Wasm)
	}
}

func TestOutputThatIsNotWasmIsNotCached(t *testing.T) {
	fakeToolchain(t, fake{build: `echo "not wasm" > "$out"`})
	state := t.TempDir()

	_, err := builder.New(state).Build(context.Background(), fixture(t, "ok"))
	buildError(t, err, builder.CompileFailed)
	if got := cachedModules(t, state); len(got) != 0 {
		t.Fatalf("cache entries written: %v", got)
	}
}

func TestCanceledBuildStopsTinyGo(t *testing.T) {
	fakeToolchain(t, fake{build: `exec /bin/sleep 30`})
	state := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := builder.New(state).Build(ctx, fixture(t, "ok"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Build error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("canceled build returned after %v", elapsed)
	}
	if got := cachedModules(t, state); len(got) != 0 {
		t.Fatalf("cache entries written: %v", got)
	}
}

func TestMissingSourceIsSanitized(t *testing.T) {
	fakeToolchain(t, fake{})
	home := t.TempDir()
	t.Setenv("HOME", home)

	_, err := builder.New(t.TempDir()).Build(context.Background(), filepath.Join(home, "extensions", "gone", "view"))
	be := buildError(t, err, builder.Failed)
	if !strings.Contains(be.Message, "~/extensions/gone/view") || strings.Contains(be.Message, home) {
		t.Fatalf("message = %q, want a home-relative path", be.Message)
	}
}

// fakeBundle installs fake tools in the layout of the release bundle's Contents/Resources/toolchain.
func fakeBundle(t *testing.T, f fake) (bundle, log string) {
	t.Helper()
	flat := t.TempDir()
	installFake(t, flat, f)
	bundle = t.TempDir()
	for _, tool := range []struct{ dir, command string }{{"tinygo", "tinygo"}, {"go", "go"}, {"binaryen", "wasm-opt"}} {
		bin := filepath.Join(bundle, tool.dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(flat, tool.command)); err != nil {
			continue
		}
		if err := os.Rename(filepath.Join(flat, tool.command), filepath.Join(bin, tool.command)); err != nil {
			t.Fatal(err)
		}
	}
	return bundle, filepath.Join(flat, "tinygo.log")
}

// The bundled tools win over whatever PATH has, and TinyGo is told where its bundled Go and TinyGo roots are, with the
// bundled tools first on PATH, so it uses them and nothing else.
func TestBundledToolsWinAndTinyGoIsToldTheirRoots(t *testing.T) {
	envLog := filepath.Join(t.TempDir(), "env.log")
	bundle, log := fakeBundle(t, fake{build: `echo "$GOROOT|$TINYGOROOT|$PATH|$WASMOPT" > ` + envLog + "\n" + fakeBuildOK})
	_, pathLog := fakeToolchain(t, fake{tinygoVersion: "0.40.1"})
	if _, err := builder.New(t.TempDir(), builder.WithBundledToolchain(bundle), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok")); err != nil {
		t.Fatalf("build with a bundled toolchain and an unsupported TinyGo on PATH: %v", err)
	}
	if n := builds(t, log); n != 1 {
		t.Fatalf("bundled tinygo ran %d builds, want 1", n)
	}
	if n := builds(t, pathLog); n != 0 {
		t.Fatalf("PATH tinygo ran %d builds, want 0", n)
	}
	got, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := strings.Join([]string{
		filepath.Join(bundle, "go"),
		filepath.Join(bundle, "tinygo"),
		strings.Join([]string{filepath.Join(bundle, "tinygo", "bin"), filepath.Join(bundle, "go", "bin"), filepath.Join(bundle, "binaryen", "bin")}, ":"),
	}, "|")
	if !strings.HasPrefix(strings.TrimSpace(string(got)), wantPrefix) || !strings.HasSuffix(strings.TrimSpace(string(got)), "|"+filepath.Join(bundle, "binaryen", "bin", "wasm-opt")) {
		t.Fatalf("TinyGo saw GOROOT|TINYGOROOT|PATH|WASMOPT = %q, want it to start with %q and end with the bundled wasm-opt", got, wantPrefix)
	}
}

// A tool missing from the bundle falls back to PATH, so a source checkout and a partial bundle still build.
func TestToolMissingFromTheBundleFallsBackToPath(t *testing.T) {
	bundle, log := fakeBundle(t, fake{noOpt: true})
	pathBin := t.TempDir()
	installFake(t, pathBin, fake{noTinygo: true, noGo: true})
	t.Setenv("PATH", pathBin)
	if _, err := builder.New(t.TempDir(), builder.WithBundledToolchain(bundle), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok")); err != nil {
		t.Fatalf("build with wasm-opt only on PATH: %v", err)
	}
	if n := builds(t, log); n != 1 {
		t.Fatalf("bundled tinygo ran %d builds, want 1", n)
	}
}

// A packaged app with a tool missing everywhere is a damaged install, and its card says what to do about it.
func TestMissingBundledToolSaysToReinstall(t *testing.T) {
	cases := []struct {
		name string
		fake fake
		says string
	}{
		{"tinygo", fake{noTinygo: true}, "No TinyGo: reinstall Daddy Menu"},
		{"go", fake{noGo: true}, "No Go: reinstall Daddy Menu"},
		{"wasm-opt", fake{noOpt: true}, "No wasm-opt: reinstall Daddy Menu"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bundle, log := fakeBundle(t, c.fake)
			t.Setenv("PATH", t.TempDir())
			_, err := builder.New(t.TempDir(), builder.WithBundledToolchain(bundle), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok"))
			be := buildError(t, err, builder.ToolchainUnavailable)
			if be.Message != c.says {
				t.Fatalf("message = %q, want %q", be.Message, c.says)
			}
			if n := builds(t, log); n != 0 {
				t.Fatalf("tinygo build ran %d times on an incomplete bundle", n)
			}
		})
	}
}

// A bundled tool that is present but broken is reported, not hidden by a working tool elsewhere.
func TestCorruptBundledToolIsNotReplacedByPath(t *testing.T) {
	bundle, _ := fakeBundle(t, fake{})
	writeFile(t, filepath.Join(bundle, "tinygo", "bin", "tinygo"), "#!/bin/sh\nexit 1\n", 0o755)
	_, pathLog := fakeToolchain(t, fake{})
	_, err := builder.New(t.TempDir(), builder.WithBundledToolchain(bundle), builder.WithToolDirs()).Build(context.Background(), fixture(t, "ok"))
	be := buildError(t, err, builder.ToolchainUnavailable)
	if !strings.Contains(be.Message, "TinyGo at ") || !strings.Contains(be.Message, "did not report its version") {
		t.Fatalf("message = %q, want the bundled TinyGo reported as broken", be.Message)
	}
	if n := builds(t, pathLog); n != 0 {
		t.Fatalf("PATH tinygo ran %d builds, want 0", n)
	}
}
