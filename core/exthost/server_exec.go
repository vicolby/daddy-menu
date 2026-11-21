package exthost

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// execPATH is the PATH processes run with, resolved once.
func (h *Host) execPATH() string {
	s := h.server
	s.pathOnce.Do(func() {
		if s.ExecPATH != nil {
			s.path = s.ExecPATH()
		}
		if s.path == "" {
			s.path = os.Getenv("PATH")
		}
	})
	return s.path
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
	env := append(os.Environ(), "PATH="+h.execPATH())
	for _, kv := range req.Env {
		if i := strings.IndexByte(kv, '='); i < 1 || strings.ContainsRune(kv, 0) {
			return failure(abi.HostInvalid, "environment entry %q is not KEY=value", kv)
		}
		env = append(env, kv)
	}
	program, status, msg := lookProgram(req.Argv[0], lastEnv(env, "PATH"))
	if status != 0 {
		return status, []byte(msg)
	}

	limit := h.server.limits
	stdout, stderr := newCapped(limit.ExecOutput), newCapped(limit.ExecOutput)
	cmd := exec.Command(program)
	cmd.Args = req.Argv
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// A child that outlives its parent can hold the pipes open; the output is complete once the process is gone.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return startFailure(req.Argv[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(limit.ExecTimeout)
	defer timer.Stop()

	kill := func() {
		// The process is its own group leader, so its pid names the group, children included.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
			return failure(abi.HostFailed, "%s: %v", req.Argv[0], err)
		}
		if stdout.over || stderr.over {
			return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to %s", req.Argv[0], limit.ExecOutput, overStream(stdout))
		}
		return abi.HostOK, abi.EncodeExecResult(abi.ExecResult{ExitCode: int32(cmd.ProcessState.ExitCode()), Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()})
	case <-stdout.overflow:
		kill()
		return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to stdout", req.Argv[0], limit.ExecOutput)
	case <-stderr.overflow:
		kill()
		return failure(abi.HostLimitOutput, "%s wrote more than %d bytes to stderr", req.Argv[0], limit.ExecOutput)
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
func lookProgram(name, path string) (program string, status abi.HostStatus, msg string) {
	if strings.ContainsRune(name, filepath.Separator) {
		return checkProgram(name)
	}
	denied := ""
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, name)
		p, status, msg := checkProgram(candidate)
		switch status {
		case 0:
			return p, 0, ""
		case abi.HostPermission:
			if denied == "" {
				denied = msg
			}
		}
	}
	if denied != "" {
		return "", abi.HostPermission, denied
	}
	return "", abi.HostNotFound, name + ": not found on PATH"
}

func checkProgram(path string) (string, abi.HostStatus, string) {
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", abi.HostPermission, path + ": permission denied"
		}
		return "", abi.HostNotFound, path + ": no such file"
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", abi.HostPermission, path + ": permission denied"
	}
	return path, 0, ""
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
