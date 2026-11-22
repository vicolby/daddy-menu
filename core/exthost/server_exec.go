package exthost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vicolby/daddy-menu/core/shellpath"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"golang.org/x/sys/unix"
)

// execPATH is the PATH processes run with; caching follows ServerConfig.ExecPATH.
func (h *Host) execPATH(ctx context.Context) string {
	s := h.server
	select {
	case s.pathGate <- struct{}{}:
		defer func() { <-s.pathGate }()
	case <-ctx.Done():
		return ""
	}
	if ctx.Err() != nil {
		return ""
	}
	if s.pathReady {
		return s.path
	}
	path := ""
	if s.ExecPATH != nil {
		path = s.ExecPATH()
	}
	if path == "" {
		path = shellpath.Resolve(ctx, "")
	}
	if ctx.Err() == nil {
		s.path, s.pathReady = path, true
	}
	return path
}

// exec runs one process to its exit and returns the exec response. The process runs in its own process group, and the
// group is killed when the process passes its time limit, passes an output cap, or the call's deadline passes.
func (h *Host) exec(ctx context.Context, req abi.ExecRequest) (abi.HostStatus, []byte) {
	if len(req.Argv) == 0 || req.Argv[0] == "" {
		return failure(abi.HostInvalid, "exec needs a program to run")
	}
	for _, a := range req.Argv {
		if strings.ContainsRune(a, 0) {
			return failure(abi.HostInvalid, "an argument contains a NUL byte")
		}
	}
	if ctx.Err() != nil {
		return failure(abi.HostFailed, "the call's deadline passed")
	}
	env := append(os.Environ(), "PATH="+h.execPATH(ctx))
	if ctx.Err() != nil {
		return failure(abi.HostFailed, "the call's deadline passed")
	}
	for index, kv := range req.Env {
		if i := strings.IndexByte(kv, '='); i < 1 || strings.ContainsRune(kv, 0) {
			return failure(abi.HostInvalid, "environment entry %d is not KEY=value", index)
		}
		env = append(env, kv)
	}
	program, status, msg := lookProgram(ctx, req.Argv[0], lastEnv(env, "PATH"))
	if status != 0 {
		return status, []byte(msg)
	}

	limit := h.server.limits
	stdout, stderr := newCapped(abi.MaxExecOutput), newCapped(abi.MaxExecOutput)
	cmd := exec.Command(program)
	cmd.Args = req.Argv
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	outReader, outWriter, err := os.Pipe()
	if err != nil {
		return startFailure(req.Argv[0], err)
	}
	defer outReader.Close()
	defer outWriter.Close()
	errReader, errWriter, err := os.Pipe()
	if err != nil {
		return startFailure(req.Argv[0], err)
	}
	defer errReader.Close()
	defer errWriter.Close()
	cmd.Stdout, cmd.Stderr = outWriter, errWriter
	cmd.WaitDelay = time.Second
	if ctx.Err() != nil {
		return failure(abi.HostFailed, "the call's deadline passed")
	}
	if err := cmd.Start(); err != nil {
		return startFailure(req.Argv[0], err)
	}
	defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	done := make(chan error, 1)
	outWriter.Close()
	errWriter.Close()
	copied := make(chan struct{}, 2)
	go func() { io.Copy(stdout, outReader); copied <- struct{}{} }()
	go func() { io.Copy(stderr, errReader); copied <- struct{}{} }()
	go func() {
		err := cmd.Wait()
		drain := time.NewTimer(time.Second)
		defer drain.Stop()
		for range 2 {
			select {
			case <-copied:
			case <-drain.C:
				outReader.Close()
				errReader.Close()
				done <- exec.ErrWaitDelay
				return
			}
		}
		done <- err
	}()
	timer := time.NewTimer(limit.ExecTimeout)
	defer timer.Stop()

	kill := func() {
		// The process is its own group leader, so its pid names the group, children included.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		wait := time.NewTimer(time.Second)
		defer wait.Stop()
		select {
		case <-done:
		case <-wait.C:
		}
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return failure(abi.HostFailed, "%s: %v", req.Argv[0], err)
		}
		if stdout.over || stderr.over {
			return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to %s", req.Argv[0], abi.MaxExecOutput, overStream(stdout))
		}
		return abi.HostOK, abi.EncodeExecResult(abi.ExecResult{ExitCode: int32(cmd.ProcessState.ExitCode()), Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()})
	case <-stdout.overflow:
		kill()
		return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to stdout", req.Argv[0], abi.MaxExecOutput)
	case <-stderr.overflow:
		kill()
		return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to stderr", req.Argv[0], abi.MaxExecOutput)
	case <-timer.C:
		kill()
		return failure(abi.HostLimitTime, "%s ran past %v and was killed with its process group", req.Argv[0], limit.ExecTimeout)
	case <-ctx.Done():
		kill()
		return failure(abi.HostFailed, "%s was killed because the call's deadline passed", req.Argv[0])
	}
}

func overStream(stdout *capped) string {
	if stdout.over {
		return "stdout"
	}
	return "stderr"
}

// lastEnv is the value of the last entry for key, which is the one a process sees.
func lastEnv(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], key+"="); ok {
			return v
		}
	}
	return ""
}

// lookProgram finds the file to run. A name with a slash is used as given; any other is looked up on path, as a shell
// does. A zero status means program is the file.
func lookProgram(ctx context.Context, name, path string) (program string, status abi.HostStatus, msg string) {
	if strings.ContainsRune(name, filepath.Separator) {
		program, status, msg, _ = checkProgram(ctx, name)
		return program, status, msg
	}
	denied, failed := "", ""
	for _, dir := range strings.Split(path, string(os.PathListSeparator)) {
		if dir == "" {
			dir = "."
		}
		p, status, msg, cause := checkProgram(ctx, programCandidate(dir, name))
		switch status {
		case 0:
			return p, 0, ""
		case abi.HostFailed:
			if ctx.Err() != nil {
				return "", abi.HostFailed, "the call's deadline passed"
			}
			if errors.Is(cause, syscall.ENOTDIR) {
				break
			}
			if failed == "" {
				failed = msg
			}
		case abi.HostPermission:
			if denied == "" {
				denied = msg
			}
		}
	}
	if denied != "" {
		return "", abi.HostPermission, denied
	}
	if failed != "" {
		return "", abi.HostFailed, failed
	}
	return "", abi.HostNotFound, name + ": not found on PATH"
}

func programCandidate(dir, name string) string {
	if strings.HasSuffix(dir, string(filepath.Separator)) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

func absoluteProgram(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return programCandidate(wd, path), nil
}

func checkProgram(ctx context.Context, path string) (string, abi.HostStatus, string, error) {
	if ctx.Err() != nil {
		return "", abi.HostFailed, "the call's deadline passed", ctx.Err()
	}
	absolute, err := absoluteProgram(path)
	if err != nil {
		return "", abi.HostFailed, "cannot resolve executable path", err
	}
	path = absolute
	fi, err := os.Stat(path)
	if err != nil {
		status, msg := programError(path, err)
		return "", status, msg, err
	}
	if ctx.Err() != nil {
		return "", abi.HostFailed, "the call's deadline passed", ctx.Err()
	}
	if !fi.Mode().IsRegular() {
		return "", abi.HostPermission, path + ": permission denied", nil
	}
	if err := unix.Access(path, unix.X_OK); err != nil {
		status, msg := programError(path, err)
		return "", status, msg, err
	}
	return path, 0, "", nil
}

func programError(path string, err error) (abi.HostStatus, string) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return abi.HostNotFound, path + ": no such file"
	case errors.Is(err, fs.ErrPermission):
		return abi.HostPermission, path + ": permission denied"
	}
	return abi.HostFailed, path + ": " + err.Error()
}

func startFailure(name string, err error) (abi.HostStatus, []byte) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return failure(abi.HostNotFound, "%s: no such file", name)
	case errors.Is(err, fs.ErrPermission):
		return failure(abi.HostPermission, "%s: permission denied", name)
	}
	return failure(abi.HostFailed, "%s: %v", name, err)
}

// capped collects up to max bytes and signals once when more arrive, dropping the rest.
type capped struct {
	max      int
	buf      bytes.Buffer
	over     bool
	overflow chan struct{}
	once     sync.Once
}

func newCapped(max int) *capped { return &capped{max: max, overflow: make(chan struct{})} }

// Write never fails, so a process is never slowed by its own flood before the group is killed.
func (c *capped) Write(p []byte) (int, error) {
	if c.over {
		return len(p), nil
	}
	if room := c.max - c.buf.Len(); len(p) > room {
		c.over = true
		c.once.Do(func() { close(c.overflow) })
		return len(p), nil
	}
	return c.buf.Write(p)
}
