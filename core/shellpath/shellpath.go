package shellpath

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func Resolve(ctx context.Context, shell string) string {
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/zsh"
	}
	return mergePATH(loginPATH(ctx, shell), os.Getenv("PATH"))
}

const (
	pathStart = "__DM_PATH_START__"
	pathEnd   = "__DM_PATH_END__"
	// shellDeadline bounds the login shell, so a slow rc file cannot hold up a turn for long.
	shellDeadline = 10 * time.Second
)

// loginPATH asks the user's login shell for its PATH.
// A GUI launch inherits launchd's minimal PATH, which has neither Homebrew nor npm global directories, so the CLI is not found there.
// The markers let the answer survive banners that rc files print.
// It returns "" when the shell cannot answer.
func loginPATH(ctx context.Context, shell string) string {
	ctx, cancel := context.WithTimeout(ctx, shellDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf '%s%s%s' `+pathStart+` "$PATH" `+pathEnd)
	cmd.Stdin = nil
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var output bytes.Buffer
	cmd.Stdout = &output
	if err := cmd.Start(); err != nil {
		return ""
	}
	defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil || ctx.Err() != nil {
			return ""
		}
	case <-ctx.Done():
		cmd.Cancel()
		wait := time.NewTimer(time.Second)
		defer wait.Stop()
		select {
		case <-done:
		case <-wait.C:
		}
		return ""
	}
	out := output.Bytes()
	_, rest, ok := bytes.Cut(out, []byte(pathStart))
	if !ok {
		return ""
	}
	path, _, ok := bytes.Cut(rest, []byte(pathEnd))
	if !ok {
		return ""
	}
	return string(path)
}

// mergePATH puts the login shell's directories first, then the process's own, without repeats.
func mergePATH(login, current string) string {
	seen := map[string]bool{}
	var dirs []string
	for _, list := range []string{login, current} {
		for _, d := range filepath.SplitList(list) {
			if d != "" && !seen[d] {
				seen[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}
