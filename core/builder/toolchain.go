package builder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vicolby/daddy-menu/core/runtimedeps"
)

// The pinned toolchain. TinyGo 0.44.0 accepts Go 1.25 through 1.27
// (MinimumGoMinorVersion and MaximumGoMinorVersion in its compileopts/config.go).
const (
	tinygoVersion  = "0.44.0"
	goMinorMin     = 25
	goMinorMax     = 27
	requiredSuffix = "Module builds need TinyGo " + tinygoVersion + ", Go 1.25 through 1.27, and wasm-opt from Binaryen, all on PATH or in a standard Homebrew or Go install location."
)

// defaultToolDirs are searched after PATH, so an app opened from Finder or the Dock, which gets a minimal PATH
// rather than the shell's, still finds a Homebrew or standard Go install.
var defaultToolDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/opt/homebrew/opt/go/libexec/bin",
	"/usr/local/go/bin",
}

// buildArgs are the TinyGo flags every module is built with; they are part of the input hash.
// c-shared makes a reactor, whose exports the host can call after `_initialize`; a command module closes when `_start` returns.
var buildArgs = []string{"build", "-target=wasip1", "-buildmode=c-shared", "-no-debug"}

const (
	maxOutput = 256 << 10
	waitDelay = 5 * time.Second
)

// toolchainPaths identifies the toolchain binaries on disk, so a reinstall is noticed without rerunning them.
type toolchainPaths struct {
	tinygo, goCmd, wasmOpt stamp
	pathEnv                string
}

type stamp struct {
	path    string
	size    int64
	modTime int64
}

// toolchain is a verified toolchain and the identity string that enters the input hash.
type toolchain struct {
	paths    toolchainPaths
	identity string
}

// locateToolchain finds the toolchain on PATH, then in extraDirs. PATH wins when it has the tool.
// The PATH the toolchain runs with is the caller's followed by extraDirs, so TinyGo finds go and wasm-opt wherever
// the lookup found them.
func locateToolchain(extraDirs []string) (toolchainPaths, error) {
	entries := filepath.SplitList(os.Getenv("PATH"))
	for i, entry := range entries {
		absolute, err := filepath.Abs(entry)
		if err != nil {
			return toolchainPaths{}, err
		}
		entries[i] = absolute
	}
	tinygo, err := locate(runtimedeps.TinyGo, extraDirs)
	if err != nil {
		return toolchainPaths{}, err
	}
	goCmd, err := locate(runtimedeps.Go, extraDirs)
	if err != nil {
		return toolchainPaths{}, err
	}
	wasmOpt, err := locate(runtimedeps.WasmOpt, extraDirs)
	if err != nil {
		return toolchainPaths{}, err
	}
	entries = append(entries, extraDirs...)
	return toolchainPaths{tinygo: tinygo, goCmd: goCmd, wasmOpt: wasmOpt, pathEnv: strings.Join(entries, string(os.PathListSeparator))}, nil
}

// locate finds the executable name on PATH, then in extraDirs.
// A missing tool reports one line short enough for a widget card: the tool and the command that installs it.
func locate(tool runtimedeps.Tool, extraDirs []string) (stamp, error) {
	name, what := tool.Command, tool.Name
	path, err := exec.LookPath(name)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		path = ""
		for _, dir := range extraDirs {
			if candidate := filepath.Join(dir, name); isExecutable(candidate) {
				path = candidate
				break
			}
		}
		if path == "" {
			return stamp{}, &Error{Kind: ToolchainUnavailable, Message: fmt.Sprintf("No %s: %s", what, tool.InstallHint())}
		}
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return stamp{}, toolchainError("%s at %s cannot be resolved: %v.", what, path, err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return stamp{}, toolchainError("%s at %s cannot be read: %v.", what, path, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return stamp{}, toolchainError("%s at %s cannot be read: %v.", what, path, err)
	}
	return stamp{path: path, size: info.Size(), modTime: info.ModTime().UnixNano()}, nil
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

var tinygoVersionLine = regexp.MustCompile(`^tinygo version (\S+) \S+ \(using go version (\S+) and LLVM version \S+\)$`)
var goVersion = regexp.MustCompile(`^go1\.(\d+)(\.\d+)?$`)

func verifyToolchain(ctx context.Context, paths toolchainPaths) (*toolchain, error) {
	out, err := run(ctx, "", paths, paths.tinygo.path, "version")
	if err != nil {
		return nil, toolchainError("TinyGo at %s did not report its version: %v.", paths.tinygo.path, err)
	}
	line := strings.TrimSpace(string(out))
	m := tinygoVersionLine.FindStringSubmatch(line)
	if m == nil {
		return nil, toolchainError("TinyGo at %s reported an unrecognized version %q.", paths.tinygo.path, line)
	}
	if m[1] != tinygoVersion {
		return nil, toolchainError("TinyGo %s at %s is not supported.", m[1], paths.tinygo.path)
	}
	gm := goVersion.FindStringSubmatch(m[2])
	if gm == nil {
		return nil, toolchainError("TinyGo could not use the Go at %s (it reported Go version %s).", paths.goCmd.path, m[2])
	}
	if minor, _ := strconv.Atoi(gm[1]); minor < goMinorMin || minor > goMinorMax {
		return nil, toolchainError("Go %s at %s is not supported by TinyGo %s.", strings.TrimPrefix(m[2], "go"), paths.goCmd.path, tinygoVersion)
	}

	opt, err := run(ctx, "", paths, paths.wasmOpt.path, "--version")
	if err != nil {
		return nil, toolchainError("wasm-opt at %s did not report its version: %v.", paths.wasmOpt.path, err)
	}
	identity := strings.Join([]string{line, strings.TrimSpace(string(opt)), strings.Join(buildArgs, " ")}, "\n")
	return &toolchain{paths: paths, identity: identity}, nil
}

func toolchainError(format string, args ...any) *Error {
	return &Error{Kind: ToolchainUnavailable, Message: fmt.Sprintf(format, args...) + " " + requiredSuffix}
}

// compile builds the module in dir to out, returning the compiler's diagnostics as a CompileFailed error.
func (tc *toolchain) compile(ctx context.Context, dir, out string) error {
	args := append(append([]string{}, buildArgs...), "-o", out, ".")
	output, err := run(ctx, dir, tc.paths, tc.paths.tinygo.path, args...)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("run tinygo: %w", err)
	}
	return &Error{Kind: CompileFailed, Message: diagnostics(output, exit)}
}

// run executes one toolchain command in its own process group, so canceling ctx also stops the
// go and wasm-opt processes TinyGo starts.
func run(ctx context.Context, dir string, paths toolchainPaths, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = buildEnv(paths)
	out := &limitedBuffer{max: maxOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err := cmd.Run()
	return out.buf, err
}

// buildEnv is the caller's environment minus settings that would retarget or replace the verified
// toolchain, plus the ones that pin it.
func buildEnv(paths toolchainPaths) []string {
	drop := map[string]bool{
		"GOOS": true, "GOARCH": true, "GOFLAGS": true, "GOWORK": true, "GOTOOLCHAIN": true, "GO111MODULE": true,
		"GOROOT": true, "GOEXPERIMENT": true, "CGO_ENABLED": true, "TINYGOROOT": true, "WASMOPT": true, "PATH": true,
		"GOENV": true, "CGO_CPPFLAGS": true, "CGO_CFLAGS": true, "CGO_CXXFLAGS": true, "CGO_LDFLAGS": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !drop[k] {
			env = append(env, kv)
		}
	}
	return append(env, "GOTOOLCHAIN=local", "GOWORK=off", "GOENV=off", "GOFLAGS=", "GO111MODULE=on", "WASMOPT="+paths.wasmOpt.path, "PATH="+paths.pathEnv)
}

// limitedBuffer keeps the first max bytes written and discards the rest.
type limitedBuffer struct {
	buf []byte
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - len(b.buf); room > 0 {
		b.buf = append(b.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}
