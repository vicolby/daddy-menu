package claude

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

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
func loginPATH(shell string) string {
	ctx, cancel := context.WithTimeout(context.Background(), shellDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf '%s%s%s' `+pathStart+` "$PATH" `+pathEnd)
	cmd.Stdin = nil
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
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

// lookPath finds name in the directories of path. A name with a slash is used as given.
func lookPath(name, path string) (string, error) {
	if strings.ContainsRune(name, filepath.Separator) {
		return exec.LookPath(name)
	}
	for _, d := range filepath.SplitList(path) {
		candidate := filepath.Join(d, name)
		if found, err := exec.LookPath(candidate); err == nil {
			return found, nil
		}
	}
	return "", exec.ErrNotFound
}
