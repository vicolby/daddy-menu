package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Commit identity and messages. The identity is fixed so a commit never depends on, or fails for want of, the user's git configuration.
const (
	authorName  = "Daddy Menu"
	authorEmail = "daddy-menu@localhost"

	baselineMessage = "daddy-menu: record state before turn"
	keepMessage     = "daddy-menu: keep turn changes"
)

// artifactGlobs are the build artifacts no folder records, so a build is never a change. They also name the files at the
// workspace top level that are not recorded.
var artifactGlobs = []string{"*.wasm", "*.test"}

// excludePatterns are the build artifacts and noise no folder records, so a build or a Finder visit is never a change,
// in gitignore syntax.
//
// They are the host's alone. Every command that decides what a folder holds names them on its own command line, and none
// reads a .gitignore: git's own exclude files, the folder's .gitignore among them, are never consulted. A turn that writes
// a .gitignore cannot hide a source file from Changes, and one that negates a pattern cannot bring an artifact back.
// Begin also writes them to the repository's info/exclude, inside .git, for anyone who looks at the repository by hand.
var excludePatterns = append(slices.Clone(artifactGlobs), ".cache/", ".DS_Store")

// excludeArgs are excludePatterns as arguments to ls-files, which then applies them and no ignore file.
func excludeArgs() []string {
	var args []string
	for _, p := range excludePatterns {
		args = append(args, "--exclude="+p)
	}
	return args
}

// excludePathspecs are excludePatterns as pathspecs for add, which with --force records everything they do not exclude,
// whatever a .gitignore says.
func excludePathspecs() []string {
	specs := []string{"."}
	for _, p := range excludePatterns {
		if dir, ok := strings.CutSuffix(p, "/"); ok {
			specs = append(specs, ":(exclude,glob)**/"+dir+"/**")
		} else {
			specs = append(specs, ":(exclude,glob)**/"+p)
		}
	}
	return specs
}

// attributes switches off every conversion git can apply to a file, whatever the folder's own .gitattributes asks for,
// so the bytes recorded and restored are the bytes on disk. info/attributes has the highest precedence.
const attributes = "* -text -filter -ident -working-tree-encoding\n"

// configArgs isolate every git command from the user's configuration and from anything in the work tree that git would run.
// Hooks and filters need configuration or a hooks directory the repository does not have, and signing is off.
var configArgs = []string{
	"-c", "core.bare=false",
	"-c", "core.hooksPath=/dev/null",
	"-c", "core.fsmonitor=false",
	"-c", "core.untrackedCache=false",
	"-c", "core.attributesFile=/dev/null",
	"-c", "core.excludesFile=/dev/null",
	"-c", "core.autocrlf=false",
	"-c", "core.safecrlf=false",
	"-c", "core.quotePath=false",
	"-c", "commit.gpgSign=false",
	"-c", "tag.gpgSign=false",
	"-c", "gc.auto=0",
	"-c", "maintenance.auto=false",
	"-c", "user.useConfigOnly=false",
	"-c", "user.name=" + authorName,
	"-c", "user.email=" + authorEmail,
}

// git runs the git binary for one session's repositories.
type git struct {
	bin string
	// home is a directory that exists and holds no configuration, standing in for the user's home.
	home string
}

// env is the complete environment of a git command.
// Nothing is inherited but PATH and the temporary directory, so no GIT_* variable, user or system configuration,
// or global ignore file reaches git, and only the repository named in repo selects what it works on.
func (g git) env(r repo) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + g.home,
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_AUTHOR_NAME=" + authorName,
		"GIT_AUTHOR_EMAIL=" + authorEmail,
		"GIT_COMMITTER_NAME=" + authorName,
		"GIT_COMMITTER_EMAIL=" + authorEmail,
	}
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		env = append(env, "TMPDIR="+tmp)
	}
	if r.gitdir != "" {
		env = append(env, "GIT_DIR="+r.gitdir)
	}
	if r.tree != "" {
		env = append(env, "GIT_WORK_TREE="+r.tree)
	}
	if r.index != "" {
		env = append(env, "GIT_INDEX_FILE="+r.index)
	}
	return env
}

// run runs git with args against r, from r's work tree if it has one, and returns its standard output.
// A command that prints anything to standard error fails, because git reports an entry it could not read there
// and exits successfully.
func (g git) run(r repo, args ...string) ([]byte, error) {
	out, stderr, err := g.exec(r, args...)
	if err == nil && len(stderr) > 0 {
		return nil, &gitError{msg: stderr}
	}
	return out, err
}

// exec is run without the standard error check, returning the standard error text.
func (g git) exec(r repo, args ...string) (out []byte, stderr string, err error) {
	cmd := exec.Command(g.bin, append(append([]string{}, configArgs...), args...)...)
	cmd.Dir = r.tree
	if r.tree == "" {
		cmd.Dir = g.home
	}
	cmd.Env = g.env(r)
	var stdout, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &errOut
	err = cmd.Run()
	stderr = strings.TrimSpace(errOut.String())
	if err != nil && stderr != "" {
		err = &gitError{err: err, msg: stderr}
	}
	return stdout.Bytes(), stderr, err
}

type gitError struct {
	err error
	msg string
}

func (e *gitError) Error() string { return e.msg }
func (e *gitError) Unwrap() error { return e.err }

func isExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// repo is one git repository: the .git inside a widget folder, recording the work tree at tree.
type repo struct {
	gitdir string
	tree   string
	index  string
}

// history is r without its work tree, for commands that read only the repository and so work however the folder is.
func (r repo) history() repo { return repo{gitdir: r.gitdir} }

// ensure creates the repository in the folder on first use, and rewrites its exclude and attributes files every time
// so they cannot drift from what this build expects. A .git the folder already has is used as it is.
func (g git) ensure(r repo) error {
	if _, err := os.Stat(filepath.Join(r.gitdir, "HEAD")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, _, err := g.exec(repo{}, "init", "--quiet", "--template=", "--initial-branch=main", r.tree); err != nil {
			return fmt.Errorf("create repository: %w", err)
		}
	}
	info := filepath.Join(r.gitdir, "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return err
	}
	for name, content := range map[string]string{
		"exclude":    strings.Join(excludePatterns, "\n") + "\n",
		"attributes": attributes,
	} {
		path := filepath.Join(info, name)
		if have, err := os.ReadFile(path); err == nil && string(have) == content {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// baseline commits whatever differs on disk from HEAD, so HEAD is the state on disk, and returns HEAD.
func (g git) baseline(r repo) (string, error) {
	return g.commitAll(r, baselineMessage)
}

// state is a repository's HEAD and what differs from the Begin commit on disk.
type state struct {
	// head is the commit HEAD names, empty before the first commit.
	head string
	// entries are the paths that differ: files that are edited or missing, and files git does not record yet.
	// Build artifacts are not among them, and no ignore file hides one.
	entries []string
}

// state reads HEAD and compares the work tree with the Begin commit.
func (g git) state(f *folder) (state, error) {
	r := f.repo
	head, err := g.head(r)
	if err != nil {
		return state{}, err
	}
	if err := headMoved("read changes", f, head); err != nil {
		return state{}, err
	}
	dir, err := os.MkdirTemp(r.gitdir, "daddy-menu-index-")
	if err != nil {
		return state{}, err
	}
	defer os.RemoveAll(dir)
	r.index = filepath.Join(dir, "index")
	if _, err := g.run(r, "read-tree", f.base); err != nil {
		return state{}, fmt.Errorf("read Begin commit: %w", err)
	}
	out, err := g.run(r, append([]string{"ls-files", "-z", "--modified", "--deleted", "--others"}, excludeArgs()...)...)
	if err != nil {
		return state{}, fmt.Errorf("compare with Begin commit: %w", err)
	}
	var entries []string
	for _, p := range splitZ(out) {
		if dir, ok := strings.CutSuffix(p, "/"); !ok || !slices.Contains(f.nested, dir) {
			entries = append(entries, p)
		}
	}
	return state{head: head, entries: entries}, nil
}

// nested lists the repositories nested in the folder, relative to the work tree. Git lists each one it does not record
// as a single entry ending in a slash.
func (g git) nested(r repo) ([]string, error) {
	out, err := g.run(r, append([]string{"ls-files", "-z", "--others"}, excludeArgs()...)...)
	if err != nil {
		return nil, fmt.Errorf("list nested repositories: %w", err)
	}
	var dirs []string
	for _, p := range splitZ(out) {
		if dir, ok := strings.CutSuffix(p, "/"); ok {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

func splitZ(out []byte) []string {
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// stage records the work tree in the index, additions, edits, and deletions alike, and reports whether it differs from HEAD.
// It forces past any ignore file and names the build artifacts itself. A repository nested in the folder is not recorded.
func (g git) stage(r repo) (differs bool, err error) {
	nested, err := g.nested(r)
	if err != nil {
		return false, err
	}
	args := append([]string{"add", "--all", "--force", "--"}, excludePathspecs()...)
	for _, dir := range nested {
		args = append(args, ":(exclude,literal)"+dir)
	}
	if _, err := g.run(r, args...); err != nil {
		return false, fmt.Errorf("stage changes: %w", err)
	}
	if _, err := g.run(r, "diff", "--cached", "--quiet"); err != nil {
		if isExit(err, 1) {
			return true, nil
		}
		return false, fmt.Errorf("compare with HEAD: %w", err)
	}
	return false, nil
}

// commitAll commits the work tree when it differs from HEAD, or when there is no commit yet, which it creates even if
// the work tree is empty. It returns the commit HEAD names afterward.
func (g git) commitAll(r repo, message string) (string, error) {
	differs, err := g.stage(r)
	if err != nil {
		return "", err
	}
	head, err := g.head(r)
	if err != nil {
		return "", err
	}
	if head == "" || differs {
		if _, err := g.run(r, "commit", "--quiet", "--allow-empty", "--no-verify", "--no-gpg-sign", "--message", message); err != nil {
			return "", fmt.Errorf("commit: %w", err)
		}
		return g.head(r)
	}
	return head, nil
}

// head returns the commit HEAD names, or empty when the repository has no commit.
func (g git) head(r repo) (string, error) {
	out, err := g.run(r.history(), "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if isExit(err, 1) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// clean removes every file and directory git does not record, empty directories and repositories nested in the folder
// included, as git clean -ffd does, except the nested repositories in keep. It names the build artifacts itself and reads
// no ignore file, so a .gitignore cannot keep a source file from removal, and an artifact, with any directory holding one,
// stays.
func (g git) clean(r repo, keep []string) error {
	args := []string{"clean", "-ffdxq"}
	for _, p := range excludePatterns {
		args = append(args, "-e", p)
	}
	for _, dir := range keep {
		args = append(args, "-e", "/"+globEscaper.Replace(dir)+"/")
	}
	if _, err := g.run(r, args...); err != nil {
		return fmt.Errorf("remove untracked files: %w", err)
	}
	return nil
}

// globEscaper makes a path match only itself as an exclude pattern.
var globEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// reset puts every tracked file back as commit records it.
func (g git) reset(r repo, commit string) error {
	if _, err := g.run(r, "reset", "--hard", "--quiet", commit); err != nil {
		return fmt.Errorf("reset to %s: %w", commit, err)
	}
	return nil
}
