package registry

import (
	"context"
	"sync"

	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/wire"
)

// Gate stands in for the registry while the launch render makes it, so that the turn runner and the shell's messages
// can be wired up before there is one. Until Open, shown and input wait on the gate in the order they arrived, a turn
// waits before starting its agent, and titles wait too; Open replays the early events to the registry and releases the
// waits. With no registry, events are dropped, turns run without one, and no extension has a title.
// Every wait, and every delivery, ends with the gate's context. A Gate is safe for concurrent use.
type Gate struct {
	ctx   context.Context
	ready chan struct{}
	once  sync.Once

	// mu guards reg, open, and early, and is held while early events are replayed so that no later event overtakes them.
	mu    sync.Mutex
	reg   *Registry
	open  bool
	early []func(*Registry)
}

// NewGate returns a closed gate whose waits and deliveries end with ctx.
func NewGate(ctx context.Context) *Gate {
	return &Gate{ctx: ctx, ready: make(chan struct{})}
}

// Open makes reg, or no registry when it is nil, what the gate stands in for: it replays the shown and input that
// arrived early, in order, and releases the turns and titles waiting for it. Only the first call has an effect.
func (g *Gate) Open(reg *Registry) {
	g.once.Do(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.reg, g.open = reg, true
		early := g.early
		g.early = nil
		if reg != nil {
			for _, post := range early {
				post(reg)
			}
		}
		close(g.ready)
	})
}

// Shown queues the shown event on every widget's queue as the popover opens; see Registry.Shown.
func (g *Gate) Shown() {
	g.post(func(reg *Registry) { reg.Shown(g.ctx) })
}

// Input queues the shell's input on its widget's queue; see Registry.Input.
func (g *Gate) Input(m wire.Input) {
	g.post(func(reg *Registry) { reg.Input(g.ctx, m) })
}

// post hands an event to the registry, or holds it until Open.
func (g *Gate) post(event func(*Registry)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.open {
		g.early = append(g.early, event)
		return
	}
	if g.reg != nil {
		event(g.reg)
	}
}

// registry waits for Open, and returns the registry, nil when there is none. It returns an error when ctx or the gate's
// context ended first.
func (g *Gate) registry(ctx context.Context) (*Registry, error) {
	select {
	case <-g.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g.ctx.Done():
		return nil, g.ctx.Err()
	}
	return g.reg, nil
}

// BeginTurn waits for the launch render before a turn starts its agent, then begins the turn in the registry.
// Stopping the turn cancels ctx, which ends only that wait.
func (g *Gate) BeginTurn(ctx context.Context) error {
	reg, err := g.registry(ctx)
	if err != nil {
		return err
	}
	if err := g.ctx.Err(); err != nil {
		return err
	}
	if reg == nil {
		return ctx.Err()
	}
	return reg.BeginTurn(ctx)
}

// EndTurn ends the turn in the registry. The rebuild it runs ends with the gate's context rather than the turn's,
// which is never canceled.
func (g *Gate) EndTurn(_ context.Context, changes ...changesession.Change) error {
	if err := g.ctx.Err(); err != nil {
		return err
	}
	reg := g.opened()
	if reg == nil {
		return nil
	}
	return reg.EndTurn(g.ctx, changes...)
}

// Known is the registry's titles without waiting for it, and none before Open.
func (g *Gate) Known() map[string]string {
	if reg := g.opened(); reg != nil {
		return reg.Known()
	}
	return nil
}

// Titles waits for Open, as long as ctx is willing to, and returns the registry's titles for ids.
func (g *Gate) Titles(ctx context.Context, ids []string) map[string]string {
	reg, err := g.registry(ctx)
	if err != nil || reg == nil {
		return nil
	}
	return reg.Titles(ctx, ids)
}

// opened returns the registry without waiting, nil before Open or when there is none.
func (g *Gate) opened() *Registry {
	select {
	case <-g.ready:
		return g.reg
	default:
		return nil
	}
}
