package e2e_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
)

// These tests drive the dev bundle's shell and core. The oracle for a cache hit is the core's own TinyGo:
// a wrapper records every invocation and then runs the real compiler, so a seeded module is accepted only
// when the running core does not compile it and still draws the widget that module renders. A plausible
// wrong behavior is the core compiling anyway, or drawing a module whose source no longer matches the cache.

func TestSeededHomeDrawsTheStarterFromThePrebuiltModule(t *testing.T) {
	logPath, env := tinygoShim(t)
	home := shortTemp(t)
	_, l, d := startDriverIn(t, home, env...)
	l.waitFor(`shell: connected to core`)
	waitForStarter(t, d)
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover answered %q", reply)
	}
	list := strings.Join(d.query("draw-list"), "\n")
	if !strings.Contains(list, `"Ask for a widget"`) {
		t.Fatalf("seeded launch did not draw the starter:\n%s", list)
	}
	versions, builds := readTinygoLog(t, logPath)
	if versions < 1 {
		t.Fatal("the core never asked TinyGo for its version, so the wrapper did not see the launch")
	}
	if len(builds) != 0 {
		t.Fatalf("seeded launch compiled, builds: %+v", builds)
	}
	linked := linkedModuleCount(t, home)
	if linked < 1 {
		t.Fatal("the home module cache has no hard link to the prebuilt module")
	}
	target := cacheSymlinkTarget(t, home)
	t.Logf("seeded starter: draw has the starter card, tinygo builds=0 versions=%d linked modules=%d compiler cache=%s", versions, linked, target)
	t.Logf("draw-list:\n%s", list)
}

func TestColdHomesCompileIntoTheSharedCompilerCache(t *testing.T) {
	var resolved []string
	var targets []string
	for range 2 {
		logPath, env := tinygoShim(t)
		home := shortTemp(t)
		coldModuleCache(home)
		_, l, d := startDriverIn(t, home, env...)
		l.waitFor(`shell: connected to core`)
		waitForStarter(t, d)
		if reply := d.do("open-popover"); reply != "ok" {
			t.Fatalf("open-popover answered %q", reply)
		}
		list := strings.Join(d.query("draw-list"), "\n")
		if !strings.Contains(list, `"Ask for a widget"`) {
			t.Fatalf("cold launch did not draw the starter:\n%s", list)
		}
		versions, builds := readTinygoLog(t, logPath)
		if versions < 1 || len(builds) != 1 {
			t.Fatalf("cold launch versions=%d builds=%+v, want one real starter build", versions, builds)
		}
		if !strings.Contains(builds[0].pwd, "/starter/view") {
			t.Fatalf("cold build ran in %q, want the starter view", builds[0].pwd)
		}
		for _, name := range wasmNames(t, filepath.Join(home, ".daddy-menu", "cache", "modules")) {
			_, nlink := fileID(t, filepath.Join(home, ".daddy-menu", "cache", "modules", name))
			if nlink != 1 {
				t.Fatalf("cold module %s has link count %d; a seeded hard link would be shared", name, nlink)
			}
		}
		got, err := filepath.EvalSymlinks(builds[0].gocache)
		if err != nil {
			t.Fatal(err)
		}
		resolved = append(resolved, got)
		targets = append(targets, cacheSymlinkTarget(t, home))
		entries := cacheEntries(t, got)
		if entries < 1 {
			t.Fatalf("GOCACHE %s has no compiler output after a cold build", got)
		}
		t.Logf("cold starter: builds=1 gocache=%s entries=%d compiler cache=%s", got, entries, targets[len(targets)-1])
	}
	if resolved[0] != resolved[1] {
		t.Fatalf("cold launches used different GOCACHEs: %s and %s", resolved[0], resolved[1])
	}
	if targets[0] != targets[1] {
		t.Fatalf("cold launches used different compiler caches: %s and %s", targets[0], targets[1])
	}
	if os.Getenv("GOCACHE") == "" && !strings.HasPrefix(resolved[0], targets[0]+string(os.PathSeparator)) {
		t.Fatalf("GOCACHE %s is outside the shared compiler cache %s", resolved[0], targets[0])
	}
}

func TestAChangedModuleIsCompiledInsteadOfTheSeededOne(t *testing.T) {
	home := shortTemp(t)
	dir := installUserView(t, home, "label", "Original label")
	prepareHome(t, append(os.Environ(), "HOME="+home))
	before := wasmNames(t, filepath.Join(home, ".daddy-menu", "cache", "modules"))
	if len(before) < 1 {
		t.Fatal("seeding left the module cache empty")
	}
	source, err := os.ReadFile(filepath.Join(dir, "view", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.ReplaceAll(string(source), "Original label", "Rebuilt after the seed")
	if updated == string(source) {
		t.Fatal("label source has no title to change")
	}
	if err := os.WriteFile(filepath.Join(dir, "view", "main.go"), []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath, env := tinygoShim(t)
	_, l, d := startDriverUnprepared(t, home, env...)
	l.waitFor(`shell: connected to core`)
	waitForStarter(t, d)
	got := waitWidget(t, d, "label", "Rebuilt after the seed", "Rebuilt after the seed")
	if strings.Contains(got, "Original label") {
		t.Fatalf("the seeded module was served after its source changed: %q", got)
	}
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover answered %q", reply)
	}
	list := strings.Join(d.query("draw-list"), "\n")
	for _, want := range []string{`"Ask for a widget"`, `"Rebuilt after the seed"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("draw-list lacks %s:\n%s", want, list)
		}
	}
	if strings.Contains(list, "Original label") {
		t.Fatalf("draw-list still shows the seeded label:\n%s", list)
	}
	_, builds := readTinygoLog(t, logPath)
	if len(builds) != 1 || !strings.Contains(builds[0].pwd, "/label/view") {
		t.Fatalf("changed module builds=%+v, want one build of label/view", builds)
	}
	t.Logf("changed module: drew %q, compiled %s", got, builds[0].pwd)
	t.Logf("draw-list:\n%s", list)
}

func TestAnUncompilableModuleIsLeftForTheCore(t *testing.T) {
	home := shortTemp(t)
	workspace := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workspace, "broken")
	if err := os.MkdirAll(filepath.Join(dir, "view"), 0o755); err != nil {
		t.Fatal(err)
	}
	gomod := strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module broken", 1)
	for name, content := range map[string]string{
		"go.mod":       gomod,
		"view/main.go": "package main\nfunc main() { undefinedName() }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	logPath, env := tinygoShim(t)
	_, l, d := startDriverIn(t, home, env...)
	l.waitFor(`shell: connected to core`)
	waitForStarter(t, d)
	notice := waitWidget(t, d, "broken", "Build failed", "undefinedName")
	if reply := d.do("open-popover"); reply != "ok" {
		t.Fatalf("open-popover answered %q", reply)
	}
	list := strings.Join(d.query("draw-list"), "\n")
	// The popover ellipsizes a long compiler line; the retained tree above holds the full diagnostic.
	for _, want := range []string{`"Ask for a widget"`, "Build failed", "Status_Unavailable"} {
		if !strings.Contains(list, want) {
			t.Fatalf("draw-list lacks %s:\n%s", want, list)
		}
	}
	_, builds := readTinygoLog(t, logPath)
	if len(builds) != 1 || !strings.Contains(builds[0].pwd, "/broken/view") {
		t.Fatalf("uncompilable module builds=%+v, want one build of broken/view and a cache hit for the starter", builds)
	}
	if linkedModuleCount(t, home) < 1 {
		t.Fatal("the starter was not served from the prebuilt module cache")
	}
	t.Logf("uncompilable module: notice %q, starter stayed seeded", notice)
	t.Logf("draw-list:\n%s", list)
}

// installUserView seeds the shipped starter and adds one extension the host does not own, titled title.
// It returns that extension's directory.
func installUserView(t *testing.T, home, id, title string) string {
	t.Helper()
	workspace := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workspace, id)
	if err := os.MkdirAll(filepath.Join(dir, "view"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(set.Files["starter/view/main.go"]), "Ask for a widget", title)
	gomod := strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module "+id, 1)
	for name, content := range map[string]string{"go.mod": gomod, "view/main.go": source} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// startDriverUnprepared is startDriverIn without seeding again, so a test can change source after the cache was filled.
func startDriverUnprepared(t *testing.T, home string, env ...string) (*exec.Cmd, *logs, *driver) {
	t.Helper()
	cmd := exec.Command(filepath.Join(binaries(t), "shell"), "--test-driver")
	cmd.Env = append(os.Environ(), "TMPDIR="+os.TempDir(), "HOME="+home)
	cmd.Env = append(cmd.Env, env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closeWrite()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	replies := bufio.NewScanner(stdout)
	replies.Buffer(nil, int(^uint(0)>>1))
	return cmd, l, &driver{t: t, stdin: stdin, replies: replies}
}

type tinygoBuild struct {
	pwd     string
	home    string
	gocache string
}

// tinygoShim returns environment that puts a recording TinyGo first on PATH for one launch.
// The wrapper runs the real TinyGo, so a recorded build is a build the core actually performed.
func tinygoShim(t *testing.T) (string, []string) {
	t.Helper()
	real, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	dir := shortTemp(t)
	logPath := filepath.Join(dir, "tinygo.log")
	script := `#!/bin/sh
printf '%s\n' "invoke=$1 pwd=$(pwd) home=$HOME" >> "$DM_TINYGO_LOG"
if [ "$1" = build ]; then
	printf '%s\n' "gocache=$(go env GOCACHE)" >> "$DM_TINYGO_LOG"
fi
exec "$DM_REAL_TINYGO" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "tinygo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"DM_REAL_TINYGO=" + real,
		"DM_TINYGO_LOG=" + logPath,
	}
	return logPath, env
}

func readTinygoLog(t *testing.T, path string) (versions int, builds []tinygoBuild) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := 0; i < len(lines); i++ {
		fields := strings.Split(lines[i], " ")
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "invoke=") {
			t.Fatalf("tinygo log %q", lines[i])
		}
		kind := strings.TrimPrefix(fields[0], "invoke=")
		var pwd, home string
		for _, field := range fields[1:] {
			if value, ok := strings.CutPrefix(field, "pwd="); ok {
				pwd = value
			}
			if value, ok := strings.CutPrefix(field, "home="); ok {
				home = value
			}
		}
		if kind == "version" {
			versions++
			continue
		}
		if kind != "build" {
			continue
		}
		if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "gocache=") {
			t.Fatalf("build invocation has no GOCACHE: %q", lines[i])
		}
		i++
		builds = append(builds, tinygoBuild{pwd: pwd, home: home, gocache: strings.TrimPrefix(lines[i], "gocache=")})
	}
	return versions, builds
}

func linkedModuleCount(t *testing.T, home string) int {
	t.Helper()
	homeDir := filepath.Join(home, ".daddy-menu", "cache", "modules")
	prebuilt := prebuiltPath()
	n := 0
	for _, name := range wasmNames(t, homeDir) {
		pre := filepath.Join(prebuilt, name)
		if _, err := os.Stat(pre); err != nil {
			continue
		}
		homeIno, _ := fileID(t, filepath.Join(homeDir, name))
		preIno, _ := fileID(t, pre)
		if homeIno == preIno {
			n++
		}
	}
	return n
}

func wasmNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".wasm") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func fileID(t *testing.T, path string) (ino uint64, nlink uint64) {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	return uint64(st.Ino), uint64(st.Nlink)
}

func cacheSymlinkTarget(t *testing.T, home string) string {
	t.Helper()
	link := filepath.Join(home, "Library", "Caches")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("compiler cache link: %v", err)
	}
	if !strings.HasSuffix(target, string(os.PathSeparator)+"compiler-cache") && !strings.HasSuffix(target, "/compiler-cache") {
		t.Fatalf("compiler cache link %s does not name the shared compiler-cache", target)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func cacheEntries(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A launch path that runs before any other test has built the bundle must still share the run's compiler cache, not a
// directory relative to the working tree. Run alone with -run to cover the case where nothing built the bundle first.
func TestPrepareHomeSharesTheRunsCompilerCacheWhenItRunsFirst(t *testing.T) {
	home := shortTemp(t)
	prepareHome(t, []string{"HOME=" + home})
	target, err := os.Readlink(filepath.Join(home, "Library", "Caches"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(buildDir, "compiler-cache")
	if !filepath.IsAbs(target) || target != want {
		t.Fatalf("Library/Caches points at %q, want the run's compiler cache %q", target, want)
	}
	if _, err := os.Stat("compiler-cache"); err == nil {
		t.Fatal("a compiler-cache directory was created in the working tree")
	}
}

// The live agent test passes the real user home. prepareHome must not seed that home or replace its compiler cache.
// The stand-in sits in the checkout's build directory, outside the process temp directory. The oracle is that tree:
// afterwards it still holds only the marker file. A wrong prepareHome adds .daddy-menu/cache/modules or Library/Caches.
func TestPrepareHomeLeavesANonTempHomeUntouched(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "build"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(root, "kept-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	rel, err := filepath.Rel(filepath.Clean(os.TempDir()), home)
	if err != nil {
		t.Fatal(err)
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		t.Fatalf("stand-in home %s is inside %s; it cannot stand in for a real user home", home, os.TempDir())
	}
	if err := os.WriteFile(filepath.Join(home, "keep.txt"), []byte("leave me"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := homeTree(t, home)
	prepareHome(t, []string{"HOME=" + home})
	after := homeTree(t, home)
	if before != after {
		t.Fatalf("prepareHome changed a home outside the temp directory:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func homeTree(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		switch {
		case entry.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			lines = append(lines, "symlink "+rel+" -> "+target)
		case entry.IsDir():
			lines = append(lines, "dir "+rel)
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			lines = append(lines, "file "+rel+" "+string(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}
