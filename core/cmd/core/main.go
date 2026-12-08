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
	"sync"
	"time"

	"github.com/vicolby/daddy-menu/core/agent/claude"
	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/changesession/snapshot"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/turn"
	"github.com/vicolby/daddy-menu/core/watcher"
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
	// The runner exists before the registry does, so it asks for titles through a holder the registry is put in once it is up.
	titles := newTitleSource()
	defer titles.set(nil)
	widgets := &turnWidgets{ctx: ctx, ready: make(chan struct{})}
	runner := turn.New(turn.Config{
		Widgets:   widgets,
		Workspace: workspace,
		Titles:    titles,
		Sessions:  devSessions(snapshot.Adapter{Store: store}, stderr),
		Agent:     devAgent(claude.New(claude.Config{StateDir: claudeState}), stderr),
		Out:       srv,
	})
	// Input and visibility that arrive before the launch render is done wait in order and are replayed once the registry
	// is ready, so an early press or open is not lost. The launch render delivers shown to each widget itself.
	events := &earlyEvents{stderr: stderr}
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
					events.handle(ctx, m)
				}
			case wire.Input:
				fmt.Fprintf(stderr, "core: input %s handler=%d\n", m.ExtensionID, m.Handler)
				events.handle(ctx, m)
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
		events.wait()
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
	titles.set(reg)
	events.ready(ctx, reg)
	widgets.attach(reg)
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

// turnWidgets hands the turn runner's start and end to the registry, which exists only once the launch render is
// done. A pre-launch turn waits here before starting its agent; stopping it cancels only that wait.
type turnWidgets struct {
	ctx   context.Context
	ready chan struct{}
	reg   *registry.Registry
}

func (t *turnWidgets) BeginTurn(ctx context.Context) error {
	select {
	case <-t.ready:
		if err := t.ctx.Err(); err != nil {
			return err
		}
		if t.reg != nil {
			return t.reg.BeginTurn(ctx)
		}
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-t.ctx.Done():
		return t.ctx.Err()
	}
}

func (t *turnWidgets) EndTurn(_ context.Context, changes ...changesession.Change) error {
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.reg == nil {
		return nil
	}
	return t.reg.EndTurn(t.ctx, changes...)
}

func (t *turnWidgets) attach(reg *registry.Registry) {
	t.reg = reg
	close(t.ready)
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

// logDeliver logs a failed delivery. The registry reports a failure only when the wire or the core is going away.
func logDeliver(stderr io.Writer, err error) {
	if err != nil {
		fmt.Fprintf(stderr, "core: deliver: %v\n", err)
	}
}

// earlyEvents routes the shell's input and visibility to the registry, holding them until it exists.
// Each widget has its own queue and worker, so events for one widget run in wire order while a slow widget holds up
// neither the others nor the message loop.
type earlyEvents struct {
	stderr io.Writer

	mu      sync.Mutex
	reg     *registry.Registry
	started bool
	queue   []any
	workers map[string]*eventQueue
	wg      sync.WaitGroup
}

type eventQueue struct {
	events []abi.Event
}

// handle delivers m to the registry, or queues it until ready is called.
func (e *earlyEvents) handle(ctx context.Context, m any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.started {
		e.queue = append(e.queue, m)
		return
	}
	e.dispatch(ctx, m)
}

// ready makes reg the destination, or none when there is no registry, and replays what arrived before it in order.
func (e *earlyEvents) ready(ctx context.Context, reg *registry.Registry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reg, e.started = reg, true
	queue := e.queue
	e.queue = nil
	for _, m := range queue {
		e.dispatch(ctx, m)
	}
}

// wait returns when every queued delivery has finished; call it after the context is canceled.
func (e *earlyEvents) wait() {
	e.wg.Wait()
}

// dispatch is handle with e.mu held.
func (e *earlyEvents) dispatch(ctx context.Context, m any) {
	if e.reg == nil {
		return
	}
	switch m := m.(type) {
	case wire.Visibility:
		for _, id := range e.reg.Extensions() {
			e.enqueue(ctx, id, abi.Event{Kind: abi.EventShown})
		}
	case wire.Input:
		if event, ok := inputEvent(m); ok {
			e.enqueue(ctx, m.ExtensionID, event)
		}
	}
}

// inputEvent is the event a widget receives for the shell's input: a press, the text of a field, or the option a select
// chose. The value is the shell's to carry and the widget's to read, so it is never logged. An action this core does
// not know is dropped, since delivering it as a press would run a handler the user never pressed.
func inputEvent(m wire.Input) (abi.Event, bool) {
	event := abi.Event{Handler: m.Handler, Payload: m.Payload}
	switch m.Action {
	case wire.InputPress:
		event.Kind = abi.EventPress
	case wire.InputText:
		event.Kind, event.Value = abi.EventInput, m.Value
	case wire.InputChoice:
		event.Kind, event.Value = abi.EventChange, m.Value
	default:
		return abi.Event{}, false
	}
	return event, true
}

// enqueue appends event to the widget's queue, starting its worker on first use.
func (e *earlyEvents) enqueue(ctx context.Context, id string, event abi.Event) {
	q, ok := e.workers[id]
	if ok {
		q.events = append(q.events, event)
		return
	}
	if e.workers == nil {
		e.workers = map[string]*eventQueue{}
	}
	q = &eventQueue{events: []abi.Event{event}}
	e.workers[id] = q
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		for {
			e.mu.Lock()
			if len(q.events) == 0 || ctx.Err() != nil {
				delete(e.workers, id)
				e.mu.Unlock()
				return
			}
			event := q.events[0]
			q.events[0] = abi.Event{}
			q.events = q.events[1:]
			e.mu.Unlock()
			logDeliver(e.stderr, e.reg.Deliver(ctx, id, event))
		}
	}()
}

// titleSource is the turn runner's view of the registry, which does not exist until the launch render has run. A turn
// can end before that, so Titles waits for set, as long as the turn result is willing to wait. When there is no registry
// no extension has a title and the turn result names the slug alone.
type titleSource struct {
	once  sync.Once
	ready chan struct{}
	reg   *registry.Registry
}

func newTitleSource() *titleSource { return &titleSource{ready: make(chan struct{})} }

// set makes reg, or no registry when it is nil, the source of titles, and releases the turns waiting for it.
func (t *titleSource) set(reg *registry.Registry) {
	t.once.Do(func() {
		t.reg = reg
		close(t.ready)
	})
}

// Known is the registry's titles without waiting for it, and none before the launch render has made it.
func (t *titleSource) Known() map[string]string {
	select {
	case <-t.ready:
	default:
		return nil
	}
	if t.reg == nil {
		return nil
	}
	return t.reg.Known()
}

func (t *titleSource) Titles(ctx context.Context, ids []string) map[string]string {
	select {
	case <-t.ready:
	case <-ctx.Done():
		return nil
	}
	if t.reg == nil {
		return nil
	}
	return t.reg.Titles(ctx, ids)
}
