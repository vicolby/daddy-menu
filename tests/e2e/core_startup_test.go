package e2e_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

func startupCoreBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "DaddyMenu.app", "Contents", "MacOS", "core")
	build := exec.Command("go", "build", "-tags", "devtrigger", "-o", bin, "github.com/vicolby/daddy-menu/core/cmd/core")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build core: %v\n%s", err, out)
	}
	return bin
}

func startStartupCore(t *testing.T, bin, home string, env ...string) (*exec.Cmd, *logs, *wireclient.Client, string) {
	t.Helper()
	socket := filepath.Join(shortTemp(t), "s")
	cmd := exec.Command(bin, "--socket", socket)
	cmd.Env = append(os.Environ(), "HOME="+home)
	cmd.Env = append(cmd.Env, env...)
	cmd.Env = prepareHome(t, cmd.Env)
	l, closeWrite := capture(t, cmd)
	if err := cmd.Start(); err != nil {
		closeWrite()
		t.Fatal(err)
	}
	closeWrite()
	var client *wireclient.Client
	t.Cleanup(func() {
		if client != nil {
			client.Close()
		}
		if cmd.ProcessState != nil {
			return
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
			// Some tests deliberately kill the core or provoke a protocol error.
			// They own the exit-status assertion; cleanup only waits for reaping.
		case <-time.After(hangGuard()):
			cmd.Process.Kill()
			<-done
			t.Error("core did not exit after closing its wire")
		}
	})
	l.waitFor(`^core: listening `)
	var err error
	client, err = wireclient.Dial(socket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	return cmd, l, client, socket
}

func startupReceive(t *testing.T, client *wireclient.Client) any {
	t.Helper()
	type result struct {
		msg any
		err error
	}
	done := make(chan result, 1)
	go func() {
		msg, err := client.Receive()
		done <- result{msg: msg, err: err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.msg
	case <-time.After(hangGuard()):
		client.Close()
		<-done
		t.Fatal("core did not send a launch message")
		return nil
	}
}

func TestCoreStartupKeepsWireAfterLocalFailure(t *testing.T) {
	t.Parallel()
	bin := startupCoreBinary(t)
	for _, blocked := range []string{"state", "workspace"} {
		t.Run(blocked, func(t *testing.T) {
			home := shortTemp(t)
			// The state directory is blocked on purpose, so there is no module cache to seed.
			coldModuleCache(home)
			state := filepath.Join(home, ".daddy-menu")
			path := state
			if blocked == "workspace" {
				if err := os.MkdirAll(state, 0o755); err != nil {
					t.Fatal(err)
				}
				path = statedir.Workspace(state)
			}
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd, l, client, _ := startStartupCore(t, bin, home)
			l.waitFor(`^core: launch render: `)
			for _, visible := range []bool{true, false} {
				if err := client.Send(wire.Visibility{Visible: visible}); err != nil {
					t.Fatal(err)
				}
				l.waitFor(fmt.Sprintf(`^core: popover visible=%t$`, visible))
			}
			client.Close()
			l.waitEnd(5 * time.Second)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("core exit after local failure: %v", err)
			}
		})
	}
}

func TestCoreStartupCancelsBuildsWhenWireEnds(t *testing.T) {
	t.Parallel()
	bin := startupCoreBinary(t)
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	shim := shortTemp(t)
	script := `#!/bin/sh
if [ "$1" = build ]; then
	printf '%s\n' "$$" > "$DM_BUILD_STARTED"
	exec sleep 300
fi
exec "$DM_REAL_TINYGO" "$@"
`
	if err := os.WriteFile(filepath.Join(shim, "tinygo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"handshake", "build", "visibility", "protocol"} {
		t.Run(stage, func(t *testing.T) {
			started := filepath.Join(shortTemp(t), "build-started")
			t.Cleanup(func() {
				if data, err := os.ReadFile(started); err == nil {
					if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
						syscall.Kill(-pid, syscall.SIGKILL)
					}
				}
			})
			home := shortTemp(t)
			coldModuleCache(home)
			cmd, l, client, socket := startStartupCore(t, bin, home,
				"PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
				"DM_REAL_TINYGO="+tinygo, "DM_BUILD_STARTED="+started)
			pid := 0
			if stage != "handshake" {
				if _, ok := startupReceive(t, client).(wire.WidgetList); !ok {
					t.Fatal("first launch message was not the widget list")
				}
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				guard := time.After(hangGuard())
				for pid == 0 {
					data, err := os.ReadFile(started)
					if err == nil {
						pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
					} else if !errors.Is(err, os.ErrNotExist) {
						t.Fatal(err)
					}
					if pid != 0 {
						break
					}
					select {
					case <-ticker.C:
					case <-guard:
						t.Fatal("TinyGo did not start its blocked build")
					}
				}
			}
			if stage == "visibility" || stage == "protocol" {
				for _, visible := range []bool{true, false} {
					if err := client.Send(wire.Visibility{Visible: visible}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if stage == "protocol" {
				if err := client.WriteRaw([]byte{0xff, 0xff, 0xff, 0xff}); err != nil {
					t.Fatal(err)
				}
			} else {
				client.Close()
			}
			l.waitEnd(5 * time.Second)
			err := cmd.Wait()
			if stage == "protocol" {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 1 {
					t.Fatalf("protocol failure exit = %v, want 1", err)
				}
			} else if err != nil {
				t.Fatalf("clean disconnect exit = %v", err)
			}
			if pid != 0 && !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				t.Fatal("TinyGo outlived the disconnected core")
			}
			if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("socket left behind: %v", err)
			}
		})
	}
}

func TestCoreStartupRendersStarterWhileHandlingInput(t *testing.T) {
	t.Parallel()
	cmd, l, client, _ := startStartupCore(t, startupCoreBinary(t), shortTemp(t))
	if err := client.Send(wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}
	list, ok := startupReceive(t, client).(wire.WidgetList)
	if !ok || len(list.Widgets) != 1 || list.Widgets[0].ExtensionID != "starter" {
		t.Fatalf("launch widget list = %v", list)
	}
	widget, ok := startupReceive(t, client).(wire.WidgetTree)
	if !ok || widget.ExtensionID != "starter" {
		t.Fatalf("launch widget tree = %v", widget)
	}
	tree, err := abi.Decode(widget.Tree)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Nodes[0].Kind != abi.KindCard || !slices.ContainsFunc(tree.Nodes[0].Props, func(p abi.Prop) bool {
		return p.Str == "Ask for a widget"
	}) {
		t.Fatalf("starter root = %v", tree.Nodes[0])
	}
	l.waitFor(`^core: popover visible=true$`)
	client.Close()
	l.waitEnd(5 * time.Second)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("core exit after launch: %v", err)
	}
}
