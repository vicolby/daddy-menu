package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// devTriggerEnv is the variable that arms the development trigger in a core built with the devtrigger tag.
const devTriggerEnv = "DM_DEV_TRIGGER"

// hostDemoID is the fixture extension that renders once and then stops responding.
const hostDemoID = "hostdemo"

// buildCore builds the core, with tags when given, into a path inside an app bundle so it keeps its state in home.
func buildCore(t *testing.T, tags string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "DaddyMenu.app", "Contents", "MacOS", "core")
	args := []string{"build", "-o", bin}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	build := exec.Command("go", append(args, "github.com/vicolby/daddy-menu/core/cmd/core")...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build core: %v\n%s", err, out)
	}
	return bin
}

// installHostDemo seeds the workspace under home and adds the fixture extension to it.
func installHostDemo(t *testing.T, home string) {
	t.Helper()
	workspace := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join("testdata", hostDemoID, "view", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	gomod := strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module "+hostDemoID, 1)
	for name, content := range map[string]string{"go.mod": gomod, "view/main.go": string(source)} {
		path := filepath.Join(workspace, hostDemoID, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// treeOf returns the next message, which must be a tree for widget.
func treeOf(t *testing.T, client *wireclient.Client, widget string) {
	t.Helper()
	msg, ok := startupReceive(t, client).(wire.WidgetTree)
	if !ok || msg.ExtensionID != widget {
		t.Fatalf("message = %v, want a tree for %s", msg, widget)
	}
}

// treesOf receives one tree for each widget, in whatever order the renders finish.
func treesOf(t *testing.T, client *wireclient.Client, widgets ...string) {
	t.Helper()
	got := map[string]bool{}
	for range widgets {
		msg, ok := startupReceive(t, client).(wire.WidgetTree)
		if !ok || !slices.Contains(widgets, msg.ExtensionID) || got[msg.ExtensionID] {
			t.Fatalf("message = %v, want one tree for each of %v", msg, widgets)
		}
		got[msg.ExtensionID] = true
	}
}

// The dev core announces every widget without a tree until SIGUSR1, then cuts the fixture off on SIGUSR2 and lets it
// recover on the next one, all through the real core and its wire.
func TestDevTriggerHoldsTreesAndCutsOffAWidgetOnSignals(t *testing.T) {
	bin := buildCore(t, "devtrigger")
	home := shortTemp(t)
	installHostDemo(t, home)
	cmd, l, client, _ := startStartupCore(t, bin, home, devTriggerEnv+"=1")
	l.waitFor(`^core: dev trigger armed`)

	list, ok := startupReceive(t, client).(wire.WidgetList)
	if !ok || len(list.Widgets) != 2 {
		t.Fatalf("first message = %v, want a list of the starter and %s", list, hostDemoID)
	}
	// Both launch trees were held back, not sent: the release counts them.
	signal(t, cmd, syscall.SIGUSR1)
	l.waitFor(`^core: dev trigger: released 2 held trees err=<nil>$`)
	treesOf(t, client, hostDemoID, "starter")

	signal(t, cmd, syscall.SIGUSR2)
	l.waitFor(`^registry: hostdemo: render stopped responding: .*hard deadline`)
	if msg := startupReceive(t, client); msg != any(wire.WidgetStopped{ExtensionID: hostDemoID}) {
		t.Fatalf("after the cut-off message = %v, want stopped for %s", msg, hostDemoID)
	}

	signal(t, cmd, syscall.SIGUSR2)
	treeOf(t, client, hostDemoID)
}

// A re-render that stops or removes a widget while its launch tree is still held must not have that tree restored on
// release. A later render of a stopped widget is held again and does go out.
func TestDevTriggerDropsHeldTreeBeforeRelease(t *testing.T) {
	bin := buildCore(t, "devtrigger")
	t.Run("stopped", func(t *testing.T) {
		cmd, l, client, _ := startHeld(t, bin)
		signal(t, cmd, syscall.SIGUSR2)
		l.waitFor(`^registry: hostdemo: render stopped responding: .*hard deadline`)
		if msg := startupReceive(t, client); msg != any(wire.WidgetStopped{ExtensionID: hostDemoID}) {
			t.Fatalf("message = %v, want stopped for %s", msg, hostDemoID)
		}
		signal(t, cmd, syscall.SIGUSR1)
		awaitRelease(t, l, 1)
		treeOf(t, client, "starter")
	})
	t.Run("removed", func(t *testing.T) {
		cmd, l, client, home := startHeld(t, bin)
		workspace := statedir.Workspace(filepath.Join(home, ".daddy-menu"))
		if err := os.RemoveAll(filepath.Join(workspace, hostDemoID)); err != nil {
			t.Fatal(err)
		}
		signal(t, cmd, syscall.SIGUSR2)
		if msg := startupReceive(t, client); msg != any(wire.WidgetRemoved{ExtensionID: hostDemoID}) {
			t.Fatalf("message = %v, want removed for %s", msg, hostDemoID)
		}
		list, ok := startupReceive(t, client).(wire.WidgetList)
		if !ok || len(list.Widgets) != 1 || list.Widgets[0].ExtensionID != "starter" {
			t.Fatalf("after removal message = %v, want a list of starter", list)
		}
		signal(t, cmd, syscall.SIGUSR1)
		awaitRelease(t, l, 1)
		treeOf(t, client, "starter")
	})
	t.Run("rendered again", func(t *testing.T) {
		cmd, l, client, _ := startHeld(t, bin)
		signal(t, cmd, syscall.SIGUSR2)
		l.waitFor(`^registry: hostdemo: render stopped responding: .*hard deadline`)
		if msg := startupReceive(t, client); msg != any(wire.WidgetStopped{ExtensionID: hostDemoID}) {
			t.Fatalf("message = %v, want stopped for %s", msg, hostDemoID)
		}
		signal(t, cmd, syscall.SIGUSR2)
		l.waitFor(`^core: dev trigger: re-rendering every widget$`)
		signal(t, cmd, syscall.SIGUSR1)
		awaitRelease(t, l, 2)
		treesOf(t, client, hostDemoID, "starter")
	})
}

// startHeld starts a dev core whose launch trees are still held and returns after the widget list.
func startHeld(t *testing.T, bin string) (*exec.Cmd, *logs, *wireclient.Client, string) {
	t.Helper()
	home := shortTemp(t)
	installHostDemo(t, home)
	cmd, l, client, _ := startStartupCore(t, bin, home, devTriggerEnv+"=1")
	l.waitFor(`^core: dev trigger armed`)
	list, ok := startupReceive(t, client).(wire.WidgetList)
	if !ok || len(list.Widgets) != 2 {
		t.Fatalf("first message = %v, want a list of the starter and %s", list, hostDemoID)
	}
	return cmd, l, client, home
}

// awaitRelease waits for the release log and checks how many trees it sent.
func awaitRelease(t *testing.T, l *logs, n int) {
	t.Helper()
	got := l.waitFor(`^core: dev trigger: released (\d+) held trees err=<nil>$`)
	if got[1] != strconv.Itoa(n) {
		t.Fatalf("released %s held trees, want %d", got[1], n)
	}
}

func signal(t *testing.T, cmd *exec.Cmd, sig syscall.Signal) {
	t.Helper()
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

// A core built without the tag ignores the variable: it holds nothing and keeps no trigger.
func TestReleaseCoreIgnoresTheDevTrigger(t *testing.T) {
	bin := buildCore(t, "")
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), devTriggerEnv) || strings.Contains(string(data), "dev trigger") {
		t.Fatal("a core built without the devtrigger tag contains the development trigger")
	}
	home := shortTemp(t)
	installHostDemo(t, home)
	_, _, client, _ := startStartupCore(t, bin, home, devTriggerEnv+"=1")
	if _, ok := startupReceive(t, client).(wire.WidgetList); !ok {
		t.Fatal("first message is not the widget list")
	}
	treesOf(t, client, hostDemoID, "starter")
}

func TestDevCoreCarriesTheTrigger(t *testing.T) {
	data, err := os.ReadFile(buildCore(t, "devtrigger"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), devTriggerEnv) {
		t.Fatal("a core built with the devtrigger tag lacks the development trigger")
	}
}
