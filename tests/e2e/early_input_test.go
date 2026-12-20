package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestInputBeforeTheLaunchRenderIsDoneIsStillDelivered(t *testing.T) {
	t.Parallel()
	bin := buildCore(t, "devtrigger")
	for _, presses := range []int{1, 128} {
		t.Run(fmt.Sprint(presses), func(t *testing.T) {
			home := shortTemp(t)
			// Hold a user widget's first build while input reaches another widget.
			// The held module must not come from the seeded module cache.
			coldModuleCache(home)
			installUserView(t, home, "launchblock", "Launch barrier")
			installFixture(t, home, "counter")
			tinygo, err := exec.LookPath("tinygo")
			if err != nil {
				t.Fatal(err)
			}
			shim := shortTemp(t)
			started, release := filepath.Join(shim, "started"), filepath.Join(shim, "release")
			finished := filepath.Join(shim, "finished")
			for _, path := range []string{started, release} {
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			script := `#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */launchblock/view)
   : > "$DM_BUILD_STARTED"
   : < "$DM_BUILD_RELEASE"
   : > "$DM_BUILD_FINISHED"
   ;;
 esac
fi
exec "$DM_REAL_TINYGO" "$@"
`
			if err := os.WriteFile(filepath.Join(shim, "tinygo"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			_, logs, client, _ := startStartupCore(t, bin, home,
				"PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
				"DM_REAL_TINYGO="+tinygo, "DM_BUILD_STARTED="+started, "DM_BUILD_RELEASE="+release, "DM_BUILD_FINISHED="+finished)
			buildStarted := make(chan error, 1)
			go func() { _, err := os.ReadFile(started); buildStarted <- err }()
			select {
			case err := <-buildStarted:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(hangGuard()):
				t.Fatal("launchblock build never reached the barrier")
			}
			var got []string
			receive := func() {
				msg := startupReceive(t, client)
				if stopped, ok := msg.(wire.WidgetStopped); ok {
					t.Fatalf("startup widget stopped: %s", stopped.ExtensionID)
				}
				if tree, ok := msg.(wire.WidgetTree); ok {
					if tree.ExtensionID == "launchblock" {
						t.Fatal("launchblock completed before releasing the build barrier")
					}
					if tree.ExtensionID == "counter" {
						got = append(got, earlyCounterState(t, tree.Tree))
					}
				}
			}
			for len(got) < 2 {
				receive()
			}
			if err := client.Send(wire.Visibility{Visible: true}); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= presses; i++ {
				if err := client.Send(wire.Input{ExtensionID: "counter", Handler: 1, Payload: []byte(fmt.Sprint(i))}); err != nil {
					t.Fatal(err)
				}
			}
			for range presses {
				logs.waitFor(`^core: input counter handler=1$`)
			}
			if _, err := os.Stat(finished); !os.IsNotExist(err) {
				t.Fatalf("build barrier released early: %v", err)
			}
			buildReleased := make(chan error, 1)
			go func() {
				// Opening pairs with the shell's reader and releases the barrier.
				// Writing, even zero bytes, can race the reader's close and fail with EPIPE.
				f, err := os.OpenFile(release, os.O_WRONLY, 0)
				if err == nil {
					err = f.Close()
				}
				buildReleased <- err
			}()
			select {
			case err := <-buildReleased:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(hangGuard()):
				t.Fatal("launchblock stopped waiting at the release barrier")
			}
			want := []string{"count=0 shown=0 last=", "count=0 shown=1 last=", "count=0 shown=2 last="}
			for i := 1; i <= presses; i++ {
				want = append(want, fmt.Sprintf("count=%d shown=2 last=%d", i, i))
			}
			for len(got) < len(want) {
				msg := startupReceive(t, client)
				if stopped, ok := msg.(wire.WidgetStopped); ok {
					t.Fatalf("startup widget stopped: %s", stopped.ExtensionID)
				}
				if tree, ok := msg.(wire.WidgetTree); ok && tree.ExtensionID == "counter" {
					got = append(got, earlyCounterState(t, tree.Tree))
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("startup event sequence %q, want %q", got, want)
			}
		})
	}
}

func earlyCounterState(t *testing.T, raw []byte) string {
	t.Helper()
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range tree.Nodes {
		for _, prop := range node.Props {
			if prop.ID == abi.PropText && node.Kind == abi.KindText {
				return prop.Str
			}
		}
	}
	t.Fatal("counter tree has no status text")
	return ""
}
