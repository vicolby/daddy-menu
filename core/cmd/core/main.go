// Command core is the host process the shell spawns as a helper.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/vicolby/daddy-menu/core/agent"
	"github.com/vicolby/daddy-menu/core/changesession/snapshot"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/turn"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/core/wireserver"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

const shellDeadline = 15 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("core", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "Unix domain socket path the shell named")
	lifetimeStdin := fs.Bool("shell-lifetime-stdin", false, "watch the inherited shell lifetime pipe on stdin")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *socket == "" {
		fmt.Fprintln(stderr, "core: --socket is required")
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if *lifetimeStdin {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
	}
	dir, workspace, store := seedWorkspace(stderr)
	if err := serve(ctx, *socket, dir, workspace, store, stderr); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(stderr, "core: shell gone, exiting")
			return 0
		}
		fmt.Fprintf(stderr, "core: %v\n", err)
		return 1
	}
	return 0
}

// seedWorkspace restores the managed defaults and returns the state directory, the extension workspace,
// and the change session snapshot store.
// A failure is logged with its path and never stops launch; the paths are empty when the state directory is unknown.
func seedWorkspace(stderr io.Writer) (dir, workspace, store string) {
	logErr := func(err error) { logSeedErr(stderr, err) }
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		logErr(err)
		return "", "", ""
	}
	home, _ := os.UserHomeDir()
	dir, err = statedir.Dir(exe, home)
	if err != nil {
		logErr(err)
		return "", "", ""
	}
	workspace, store = statedir.Workspace(dir), statedir.Snapshots(dir)
	set, err := seed.Defaults()
	if err != nil {
		logErr(err)
		return dir, workspace, store
	}
	report, err := seed.Seed(workspace, set)
	if report.Workspace != "" {
		fmt.Fprintf(stderr, "core: seeded workspace %s: wrote %d, removed %d\n", report.Workspace, len(report.Written), len(report.Removed))
	}
	if err != nil {
		logErr(err)
	}
	return dir, workspace, store
}

// logSeedErr logs each failure joined into err on its own line.
func logSeedErr(stderr io.Writer, err error) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			logSeedErr(stderr, e)
		}
		return
	}
	fmt.Fprintf(stderr, "core: seed: %v\n", err)
}

func serve(ctx context.Context, socket, dir, workspace, store string, stderr io.Writer) error {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	// The path stays bound after the first accept so that a second shell is refused instead of finding nothing.
	ln.SetUnlinkOnClose(false)
	defer os.Remove(socket)
	fmt.Fprintf(stderr, "core: listening pid=%d\n", os.Getpid())

	handshakeCtx, cancel := context.WithTimeout(ctx, shellDeadline)
	defer cancel()
	srv, err := wireserver.Serve(handshakeCtx, ln)
	if err != nil {
		return err
	}
	ctx, stopWork := context.WithCancel(ctx)
	stopLifetime := context.AfterFunc(ctx, func() { srv.Close() })
	defer stopLifetime()
	fmt.Fprintf(stderr, "core: negotiated protocol %s\n", srv.Version())

	// No agent adapter ships yet, so a turn is accepted, fails, and says so.
	runner := turn.New(turn.Config{
		Workspace: workspace,
		Sessions:  snapshot.Adapter{Store: store},
		Agent:     agent.Missing{},
		Out:       srv,
	})
	// live is the registry once its launch render is done. Input and visibility before that are ignored: nothing is
	// drawn yet to press, and the launch render delivers shown itself.
	var live atomic.Pointer[registry.Registry]
	messagesDone := make(chan struct{})
	go func() {
		defer close(messagesDone)
		defer stopWork()
		for msg := range srv.Messages() {
			if runner.Handle(ctx, msg) {
				continue
			}
			switch m := msg.(type) {
			case wire.Visibility:
				fmt.Fprintf(stderr, "core: popover visible=%t\n", m.Visible)
				if reg := live.Load(); reg != nil && m.Visible {
					logDeliver(stderr, reg.Shown(ctx))
				}
			case wire.Input:
				if reg := live.Load(); reg != nil {
					fmt.Fprintf(stderr, "core: input %s handler=%d\n", m.ExtensionID, m.Handler)
					event := abi.Event{Kind: abi.EventPress, Handler: m.Handler, Payload: m.Payload}
					logDeliver(stderr, reg.Deliver(ctx, m.ExtensionID, event))
				}
			default:
				fmt.Fprintf(stderr, "core: ignoring unexpected %T\n", msg)
			}
		}
	}()
	var reg *registry.Registry
	defer func() {
		stopWork()
		srv.Close()
		<-messagesDone
		runner.Wait()
		if reg != nil {
			reg.Close()
		}
	}()

	out, armDevTrigger := devTrigger(ctx, srv, stderr)

	// Every widget's first tree goes out now, before the shell asks for anything.
	// devTrigger holds those trees until SIGUSR1 when it is armed.
	// Without a state directory there is no workspace to discover, so no widgets.
	if dir != "" {
		reg, err = registry.Start(ctx, registry.Config{Workspace: workspace, StateDir: dir, Out: out, Log: stderr})
		if err != nil {
			var unavailable *registry.UnavailableError
			if ctx.Err() != nil || errors.Is(err, wire.ErrClosed) {
				stopWork()
			} else if !errors.As(err, &unavailable) {
				return fmt.Errorf("launch render: %w", err)
			} else {
				fmt.Fprintf(stderr, "core: launch render: %v\n", err)
			}
		}
	}
	if reg != nil {
		live.Store(reg)
		armDevTrigger(reg)
	}
	<-messagesDone
	if err := srv.Err(); err != nil {
		return err
	}
	fmt.Fprintln(stderr, "core: shell gone, exiting")
	return nil
}

// logDeliver logs a failed delivery. The registry reports a failure only when the wire or the core is going away.
func logDeliver(stderr io.Writer, err error) {
	if err != nil {
		fmt.Fprintf(stderr, "core: deliver: %v\n", err)
	}
}
