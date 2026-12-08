package e2e_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The oracle is ARCHITECTURE.md's swap contract: failed replacements retain
// serving state, effective dependencies determine swaps, and a cut-off fails old
// queued requests while the replacement's shown request survives.
func TestWatchedInstantiationFailureAndFirstBuildRecoveryThroughShell(t *testing.T) {
	t.Parallel()
	r := startWatched(t, "watched")
	pressServerWidget(t, r.d, "watched", "Count")
	waitWidget(t, r.d, "watched", "watch ", "presses=1")
	failed := strings.Replace(watched("initfail"), "func init() {", `func init() { panic("private init failure");`, 1)
	writeSource(t, filepath.Join(r.dir, "view/main.go"), failed)
	waitWidget(t, r.d, "watched", "Could not start", "Could not start")
	probeDrawing(t, r.d, "Status_Unavailable")
	pressServerWidget(t, r.d, "watched", "Count")
	waitWidget(t, r.d, "watched", "watch ", "watch v1 shown=2 presses=2")
	dir := installServerProbe(t, r.home, "newbroken", brokenWatched, "")
	waitWidget(t, r.d, "newbroken", "Build failed", "undefinedName")
	writeSource(t, filepath.Join(dir, "view/main.go"), watched("recovered"))
	waitWidget(t, r.d, "newbroken", "watch ", "watch recovered shown=1 presses=0")
}

func TestWatchedRelativeAndVendoredDependenciesThroughShell(t *testing.T) {
	t.Parallel()
	for _, vendored := range []bool{false, true} {
		t.Run(fmt.Sprintf("vendor=%t", vendored), func(t *testing.T) {
			home := shortTemp(t)
			coldModuleCache(home)
			source := strings.Replace(probeView(`ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("echo", []byte("press"))`, "", ""), `"fmt"`, `"fmt"; "example.com/common"`, 1)
			source = strings.Replace(source, `"probe clicks=%d msgs=%s"`, `"probe " + common.Value + " clicks=%d msgs=%s"`, 1)
			server := strings.Replace(serverProbeServer, `"errors"`, `"errors"; "example.com/common"`, 1)
			server = strings.Replace(server, `[]byte("echo:")`, `[]byte(common.Value+":")`, 1)
			dir := installServerProbe(t, home, "probe", source, server)
			common := filepath.Join(home, ".daddy-menu/extensions/common")
			writeSource(t, filepath.Join(common, "go.mod"), "module example.com/common\ngo 1.26\n")
			writeSource(t, filepath.Join(common, "value.go"), "package common\nconst Value = \"v1\"\n")
			mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			writeSource(t, filepath.Join(dir, "go.mod"), string(mod)+"\nrequire example.com/common v0.0.0\nreplace example.com/common => ../common\n")
			if vendored {
				cmd := exec.Command("go", "mod", "vendor")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("vendor: %v\n%s", err, out)
				}
			}
			l, d := startBoundaryProbe(t, home)
			waitProbe(t, d, "2:ok:v1:shown")
			pressProbe(t, d, "Ping")
			waitProbe(t, d, "probe v1 clicks=1")
			cache := filepath.Join(home, ".daddy-menu/cache/modules")
			before := countModules(t, cache)
			writeSource(t, filepath.Join(common, "value.go"), "package common\nconst Value = \"v2\"\n")
			if vendored {
				l.waitFor(`^core: workspace changed: common/view common/server$`)
				got := waitProbe(t, d, "probe v1 clicks=1")
				if strings.Contains(got, "v2") || countModules(t, cache) != before {
					t.Fatalf("inactive replacement rebuilt: %s", got)
				}
				writeSource(t, filepath.Join(dir, "vendor/example.com/common/value.go"), "package common\nconst Value = \"v3\"\n")
				waitProbe(t, d, "probe v3 clicks=0 msgs=1:ok:v3:shown")
			} else {
				waitProbe(t, d, "probe v2 clicks=0 msgs=1:ok:v2:shown")
			}
			probeDrawing(t, d, "probe v")
		})
	}
}

func TestWatchedServerCutOffFailsOldQueueButPreservesReplacementShownThroughShell(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	once := sync.OnceFunc(func() { close(release) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer once()
	home := shortTemp(t)
	source := probeView(`clicks++; ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("hang",nil); ctx.Invoke("count",nil); ctx.Invoke("count",nil)`, "", "")
	server := strings.Replace(serverProbeServer, `server.Log("hang started"); for {}`, fmt.Sprintf(`server.Get(%q); panic("old server failed")`, srv.URL), 1)
	dir := installServerProbe(t, home, "probe", source, server)
	_, d := startBoundaryProbe(t, home)
	waitProbe(t, d, "probe clicks=2 msgs=1:ok:echo:shown|2:ok:echo:shown")
	pressProbe(t, d, "Run")
	select {
	case <-started:
	case <-time.After(hangGuard()):
		t.Fatal("old action did not reach local HTTP")
	}
	writeSource(t, filepath.Join(dir, "server/main.go"), strings.Replace(serverProbeServer, `[]byte("echo:")`, `[]byte("new:")`, 1))
	waitProbe(t, d, "probe clicks=3")
	once()
	got := waitProbe(t, d, `6:ok:new:shown`)
	if strings.Count(got, `stopped responding`) != 3 || strings.Contains(got, "4:ok:") || strings.Contains(got, "5:ok:") {
		t.Fatalf("wrong queue outcome: %s", got)
	}
	pressProbe(t, d, "Ping")
	waitProbe(t, d, "probe clicks=4")
	probeDrawing(t, d, "probe clicks=4")
}

func startBoundaryProbe(t *testing.T, home string, env ...string) (*logs, *driver) {
	t.Helper()
	cmd, l, d := startDriverIn(t, home, env...)
	t.Cleanup(func() {
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
		t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
	})
	l.waitFor(`shell: connected to core`)
	waitWidget(t, d, "probe", "probe ", "probe ")
	d.do("open-popover")
	return l, d
}

// The compiler is the real TinyGo executable. This boundary wrapper only holds
// its first server compilation, making overlapping user actions deterministic.
// env puts the wrapper in front of TinyGo for an app launched with it.
func holdFirstWatchedServerBuild(t *testing.T) (wait, release func(), builds string, env []string) {
	t.Helper()
	real, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	gate, bin := t.TempDir(), t.TempDir()
	wrapper := `#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */probe/server)
   printf 'build\n' >> "$DM_WATCH_GATE/builds"
   if mkdir "$DM_WATCH_GATE/claimed" 2>/dev/null; then
    touch "$DM_WATCH_GATE/started"
    while [ ! -f "$DM_WATCH_GATE/release" ]; do sleep 0.01; done
   fi
   ;;
 esac
fi
exec "$DM_WATCH_REAL_TINYGO" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "tinygo"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	env = []string{"DM_WATCH_REAL_TINYGO=" + real, "DM_WATCH_GATE=" + gate, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	release = func() { writeSource(t, filepath.Join(gate, "release"), "") }
	t.Cleanup(release)
	wait = func() {
		t.Helper()
		deadline := time.Now().Add(hangGuard())
		for {
			if _, err := os.Stat(filepath.Join(gate, "started")); err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("saved server never compiled")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return wait, release, filepath.Join(gate, "builds"), env
}

func TestWatchedFirstServerBuildSharesCompilationAndQuitCancelsIt(t *testing.T) {
	t.Parallel()
	for _, quit := range []bool{false, true} {
		t.Run(fmt.Sprintf("quit=%t", quit), func(t *testing.T) {
			wait, release, builds, buildEnv := holdFirstWatchedServerBuild(t)
			home := shortTemp(t)
			coldModuleCache(home)
			source := probeView(`clicks++; if clicks > 2 {ctx.Invoke("echo", []byte("shown"))}`, `ctx.Invoke("echo", []byte("press"))`, "", "")
			dir := installServerProbe(t, home, "probe", source, serverProbeServer)
			cmd, l, d := startDriverIn(t, home, buildEnv...)
			t.Cleanup(func() {
				cmd.Process.Kill()
				l.waitEnd(hangGuard())
				t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
			})
			l.waitFor(`shell: connected to core`)
			waitProbe(t, d, "probe clicks=1 msgs=")
			d.do("open-popover")
			waitProbe(t, d, "probe clicks=2 msgs=")
			writeSource(t, filepath.Join(dir, "server/main.go"), strings.Replace(serverProbeServer, `[]byte("echo:")`, `[]byte("new:")`, 1))
			wait()
			if quit {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				l.waitEnd(5 * time.Second)
				if err := cmd.Wait(); err == nil {
					t.Fatal("killed shell exited successfully")
				}
				t.Log("shell quit canceled the blocked real compiler process group and core exited")
				return
			}
			pressProbe(t, d, "Run")
			time.Sleep(300 * time.Millisecond)
			assertOneCompilation(t, builds)
			release()
			waitProbe(t, d, "1:ok:new:press")
			waitProbe(t, d, "2:ok:new:shown")
			assertOneCompilation(t, builds)
		})
	}
}

func assertOneCompilation(t *testing.T, path string) {
	t.Helper()
	builds, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(builds) != "build\n" {
		t.Fatalf("save and first press compiled multiple times: %q", builds)
	}
	t.Log("one real TinyGo compilation served the save and concurrent first press")
}

func TestWatchedObsoleteFirstBuildCannotReplaceOrFailTheNewServer(t *testing.T) {
	t.Parallel()
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprintf("broken=%t", broken), func(t *testing.T) {
			wait, release, _, buildEnv := holdFirstWatchedServerBuild(t)
			home := shortTemp(t)
			coldModuleCache(home)
			source := probeView(`clicks++; if clicks > 2 {ctx.Invoke("echo", []byte("shown"))}`, `ctx.Invoke("echo", []byte("press"))`, "", "")
			server := serverProbeServer
			if broken {
				server = brokenWatched
			}
			dir := installServerProbe(t, home, "probe", source, server)
			_, d := startBoundaryProbe(t, home, buildEnv...)
			waitProbe(t, d, "probe clicks=2 msgs=")
			pressProbe(t, d, "Run")
			wait()
			writeSource(t, filepath.Join(dir, "server/main.go"), strings.Replace(serverProbeServer, `[]byte("echo:")`, `[]byte("new:")`, 1))
			waitProbe(t, d, "probe clicks=3")
			release()
			got := waitProbe(t, d, "2:ok:new:shown")
			want := "1:ok:new:press"
			if !strings.Contains(got, want) || strings.Contains(got, "ok:echo:") {
				t.Fatalf("obsolete first build affected replacement: %s", got)
			}
			probeDrawing(t, d, "new:shown")
		})
	}
}
