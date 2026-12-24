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
	"strings"
	"time"

	"github.com/vicolby/daddy-menu/core/agent/claude"
	"github.com/vicolby/daddy-menu/core/changesession/gitrepo"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/turn"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/core/wireserver"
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
	dir, workspace := seedWorkspace(stderr)
	if err := serve(ctx, *socket, dir, workspace, stderr); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(stderr, "core: shell gone, exiting")
			return 0
		}
		fmt.Fprintf(stderr, "core: %v\n", err)
		return 1
	}
	return 0
}

// seedWorkspace restores the managed defaults and returns the state directory and the extension workspace.
// The SDK source is restored beside the workspace, an earlier build's copies of it and of the starter are retired from the
// workspace, and the workspace instructions are restored last, since they name the SDK directory.
// A failure is logged with its path and never stops launch; the paths are empty when the state directory is unknown.
func seedWorkspace(stderr io.Writer) (dir, workspace string) {
	logErr := func(err error) { logSeedErr(stderr, err) }
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		logErr(err)
		return "", ""
	}
	home, _ := os.UserHomeDir()
	dir, err = statedir.Dir(exe, home)
	if err != nil {
		logErr(err)
		return "", ""
	}
	workspace = statedir.Workspace(dir)
	sdkDir := statedir.SDK(dir)
	sdkSet, err := seed.SDK()
	if err != nil {
		logErr(err)
	} else {
		report, err := seed.Seed(sdkDir, sdkSet)
		if report.Workspace != "" {
			fmt.Fprintf(stderr, "core: seeded SDK %s: wrote %d, removed %d\n", report.Workspace, len(report.Written), len(report.Removed))
		}
		if err != nil {
			logErr(err)
		}
	}
	changed, err := seed.Migrate(workspace, sdkDir)
	if len(changed) > 0 {
		fmt.Fprintf(stderr, "core: migrated workspace %s: %s\n", workspace, strings.Join(changed, ", "))
	}
	if err != nil {
		logErr(err)
	}
	set, err := seed.Defaults(sdkDir)
	if err != nil {
		logErr(err)
		return dir, workspace
	}
	report, err := seed.Seed(workspace, set)
	if report.Workspace != "" {
		fmt.Fprintf(stderr, "core: seeded workspace %s: wrote %d, removed %d\n", report.Workspace, len(report.Written), len(report.Removed))
	}
	if err != nil {
		logErr(err)
	}
	return dir, workspace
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

func serve(ctx context.Context, socket, dir, workspace string, stderr io.Writer) error {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	// The path stays bound after the first accept so that a second shell is refused instead of finding nothing.
	ln.SetUnlinkOnClose(false)
	defer os.Remove(socket)
	devProbes(ctx, stderr)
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

	// Without a state directory there is no workspace, so no turn reaches the agent and nothing is left to place.
	var claudeState string
	if dir != "" {
		claudeState = statedir.Agent(dir, "claude")
	}
	// The runner and the message loop exist before the registry does, so they reach it through a gate that is opened
	// once the launch render is done. Input and visibility that arrive before then wait there in order.
	gate := registry.NewGate(ctx)
	defer gate.Open(nil)
	runner := turn.New(turn.Config{
		Widgets:   gate,
		Workspace: workspace,
		Titles:    gate,
		Sessions:  gitrepo.Adapter{},
		Agent:     devAgent(claude.New(claude.Config{StateDir: claudeState}), stderr),
		Out:       srv,
	})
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
				if m.Visible {
					gate.Shown()
				}
			case wire.Input:
				fmt.Fprintf(stderr, "core: input %s handler=%d\n", m.ExtensionID, m.Handler)
				gate.Input(m)
			default:
				fmt.Fprintf(stderr, "core: ignoring unexpected %T\n", msg)
			}
		}
	}()
	var reg *registry.Registry
	var watch *watcher.Watcher
	// swapsDone is closed when the goroutine that applies workspace changes has ended; it is closed from the start
	// while there is none.
	var swapsDone <-chan struct{} = closedChan()
	defer func() {
		stopWork()
		srv.Close()
		<-messagesDone
		runner.Wait()
		if watch != nil {
			watch.Close()
		}
		<-swapsDone
		if reg != nil {
			reg.Close()
		}
	}()

	out, armDevTrigger := devTrigger(ctx, srv, stderr)

	// Every widget's first tree goes out now, before the shell asks for anything.
	// devTrigger holds those trees until SIGUSR1 when it is armed.
	// Without a state directory there is no workspace to discover, so no widgets.
	if dir != "" {
		// The watcher starts first so an edit made while the launch render builds is not missed; it is applied once
		// the registry exists.
		watch, err = watcher.Watch(ctx, workspace, watcher.Config{})
		if err != nil {
			fmt.Fprintf(stderr, "core: workspace watcher: %v\n", err)
			watch = nil
		}
		reg, err = registry.Start(ctx, registry.Config{Workspace: workspace, StateDir: dir, Out: out, Log: stderr, Deadlines: devDeadlines(stderr), BeforeRefresh: runner.WorkspaceChanged})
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
	gate.Open(reg)
	if reg != nil {
		armDevTrigger(reg)
		if watch != nil {
			swapsDone = applyChanges(ctx, reg, watch, stderr)
		}
	}
	<-messagesDone
	if err := srv.Err(); err != nil {
		return err
	}
	fmt.Fprintln(stderr, "core: shell gone, exiting")
	return nil
}

// applyChanges swaps each batch of changed modules the watcher reports into the registry, until the watcher stops. The
// returned channel is closed once it has.
func applyChanges(ctx context.Context, reg *registry.Registry, watch *watcher.Watcher, stderr io.Writer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for mods := range watch.Changes() {
			fmt.Fprintf(stderr, "core: workspace changed: %s\n", describe(mods))
			if err := reg.Swap(ctx, mods); err != nil && ctx.Err() == nil {
				fmt.Fprintf(stderr, "core: swap: %v\n", err)
			}
		}
	}()
	return done
}

func closedChan() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// describe lists the modules of a batch, such as "weather/view weather/server".
func describe(mods []watcher.Module) string {
	parts := make([]string, len(mods))
	for i, m := range mods {
		parts[i] = m.Extension + "/" + m.Kind.String()
	}
	return strings.Join(parts, " ")
}
