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
)

// The pinned toolchain. TinyGo 0.44.0 accepts Go 1.25 through 1.27
// (MinimumGoMinorVersion and MaximumGoMinorVersion in its compileopts/config.go).
const (
	tinygoVersion  = "0.44.0"
	goMinorMin     = 25
	goMinorMax     = 27
	requiredSuffix = "Module builds need TinyGo " + tinygoVersion + ", Go 1.25 through 1.27, and wasm-opt from Binaryen, all on PATH."
)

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

func locateToolchain() (toolchainPaths, error) {
	entries := filepath.SplitList(os.Getenv("PATH"))
	for i, entry := range entries {
		absolute, err := filepath.Abs(entry)
		if err != nil {
			return toolchainPaths{}, err
		}
		entries[i] = absolute
	}
	tinygo, err := locate("tinygo", "TinyGo")
	if err != nil {
		return toolchainPaths{}, err
	}
	goCmd, err := locate("go", "Go (TinyGo needs a Go toolchain)")
	if err != nil {
		return toolchainPaths{}, err
	}
	wasmOpt, err := locate("wasm-opt", "wasm-opt (TinyGo runs it on every Wasm build)")
	if err != nil {
		return toolchainPaths{}, err
	}
	return toolchainPaths{tinygo: tinygo, goCmd: goCmd, wasmOpt: wasmOpt, pathEnv: strings.Join(entries, string(os.PathListSeparator))}, nil
}

func locate(name, what string) (stamp, error) {
	path, err := exec.LookPath(name)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return stamp{}, toolchainError("%s was not found on PATH.", what)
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
