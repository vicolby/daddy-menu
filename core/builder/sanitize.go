package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const maxDiagnostics = 30

var diagnosticLine = regexp.MustCompile(`^(\S.*?)(:\d+(?::\d+)?: )`)

// diagnostics reduces TinyGo's output to the compiler's file:line messages.
// Package headers, blank lines, and wrapper lines go; indented continuation lines of a kept message stay.
// Output with no file:line message is kept whole, since it is then the only explanation there is.
func diagnostics(output []byte, exit *exec.ExitError) string {
	var lines []string
	for line := range strings.SplitSeq(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "# ") {
			continue
		}
		lines = append(lines, strings.TrimRight(line, " \t"))
	}

	var kept []string
	keeping := false
	for _, line := range lines {
		switch {
		case diagnosticLine.MatchString(line):
			keeping = true
			kept = append(kept, line)
		case keeping && (strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ")):
			kept = append(kept, line)
		default:
			keeping = false
		}
	}
	if len(kept) == 0 {
		kept = lines
	}
	if len(kept) == 0 {
		return fmt.Sprintf("tinygo build failed (%v) without diagnostics", exit)
	}
	if len(kept) > maxDiagnostics {
		more := len(kept) - maxDiagnostics
		kept = append(kept[:maxDiagnostics], fmt.Sprintf("(%d more lines)", more))
	}
	return strings.Join(kept, "\n")
}

// sanitize makes paths under the module directory relative to it and writes the home directory as ~,
// so no absolute home path reaches the user.
func sanitize(msg, dir string) string {
	for _, d := range withResolved(dir) {
		msg = strings.ReplaceAll(msg, d+string(filepath.Separator), "")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return msg
	}
	for _, h := range withResolved(home) {
		if h == "" || h == string(filepath.Separator) {
			continue
		}
		msg = regexp.MustCompile(regexp.QuoteMeta(h)+`([/\s:'"(),;`+"`"+`]|$)`).ReplaceAllString(msg, "~$1")
	}
	return msg
}

// withResolved returns path and, when it differs, its symlink-resolved form, longest first.
func withResolved(path string) []string {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	paths := []string{path}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != path {
		paths = append(paths, resolved)
	}
	if len(paths) == 2 && len(paths[1]) > len(paths[0]) {
		paths[0], paths[1] = paths[1], paths[0]
	}
	return paths
}
