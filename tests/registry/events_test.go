package registry_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/wire"
)

// recorderSource renders the last input event it received: its kind, handler, payload, and value.
const recorderSource = `package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out  []byte
	last = "none"
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text(last)))
	if err != nil {
		panic(err)
	}
	return pack(tree)
}

//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	ev, ok := view.DecodeEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n))
	if !ok {
		panic("bad event")
	}
	if ev.Kind != view.EventShown {
		last = fmt.Sprintf("kind=%d handler=%d payload=%s value=%s", ev.Kind, ev.Handler, ev.Payload, ev.Value)
	}
	return pack([]byte{0})
}
`

// recorded returns the text of each WidgetTree for id, in arrival order.
func recorded(t *testing.T, msgs []any, id string) []string {
	t.Helper()
	var out []string
	for _, m := range msgs {
		if w, ok := m.(wire.WidgetTree); ok && w.ExtensionID == id {
			out = append(out, texts(t, w.Tree)[0])
		}
	}
	return out
}

func pressInput(id string, handler uint32) wire.Input {
	return wire.Input{ExtensionID: id, Handler: handler, Payload: []byte("p"), Action: wire.InputPress}
}

func TestInputDeliversEachShellActionAsItsEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modRecorder)
	reg := r.start()
	r.drain()
	ctx := context.Background()

	reg.Input(ctx, wire.Input{ExtensionID: "recorder", Handler: 3, Payload: []byte("b"), Action: wire.InputPress})
	reg.Input(ctx, wire.Input{ExtensionID: "recorder", Handler: 4, Payload: []byte("f"), Action: wire.InputText, Value: []byte("typed")})
	reg.Input(ctx, wire.Input{ExtensionID: "recorder", Handler: 5, Payload: []byte("s"), Action: wire.InputChoice, Value: []byte("two")})
	// An action this core does not know is dropped, since delivering it as a press would run a handler never pressed.
	reg.Input(ctx, wire.Input{ExtensionID: "recorder", Handler: 6, Action: 99})
	reg.Settle()

	want := []string{
		"kind=2 handler=3 payload=b value=",
		"kind=3 handler=4 payload=f value=typed",
		"kind=4 handler=5 payload=s value=two",
	}
	if got := recorded(t, r.drain(), "recorder"); !slices.Equal(got, want) {
		t.Fatalf("trees %q, want %q", got, want)
	}
}

func TestShownAndInputReachAWidgetInTheOrderTheyArrived(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()
	ctx := context.Background()

	reg.Input(ctx, pressInput("counter", 1))
	reg.Shown(ctx)
	reg.Input(ctx, pressInput("counter", 1))
	reg.Shown(ctx)
	reg.Settle()

	want := []string{"count=1 shown=1 last=p", "count=1 shown=2 last=p", "count=2 shown=2 last=p", "count=2 shown=3 last=p"}
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, want) {
		t.Fatalf("trees %q, want %q", got, want)
	}
}

// A widget whose handler spins until it is cut off holds up neither the caller nor a sibling's shown; its own later
// events wait their turn behind it.
func TestASlowWidgetHoldsUpNeitherTheCallerNorItsSiblings(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	r.install(modSibling)
	reg := r.start()
	r.drain()
	ctx := context.Background()

	queued := make(chan struct{})
	go func() {
		defer close(queued)
		reg.Input(ctx, pressInput("counter", 2))
		reg.Shown(ctx)
		reg.Input(ctx, pressInput("sibling", 1))
	}()
	select {
	case <-queued:
	case <-time.After(wasmCallGuard / 2):
		t.Fatal("queueing events waited for a spinning handler")
	}
	reg.Settle()

	got := r.drain()
	stopped := slices.Index(got, any(wire.WidgetStopped{ExtensionID: "counter"}))
	if stopped < 0 {
		t.Fatalf("the spinning widget was not cut off: %v", got)
	}
	if s := states(t, got[:stopped], "sibling"); !slices.Equal(s, []string{"count=0 shown=2 last=", "count=1 shown=2 last=p"}) {
		t.Fatalf("sibling trees before the cut-off %q, want its shown and press", s)
	}
	// The open that queued behind the spin restarts the cut-off widget on a fresh instance.
	if s := states(t, got[stopped:], "counter"); !slices.Equal(s, []string{"count=0 shown=1 last="}) {
		t.Fatalf("counter trees after the cut-off %q, want a fresh instance's shown", s)
	}
}

func TestShownReachesEveryWidgetTheRegistryRuns(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modAlphaCounter)
	r.install(modBetaCounter)
	reg := r.start()
	r.drain()

	reg.Shown(context.Background())
	reg.Settle()
	got := r.drain()
	for _, id := range []string{"alpha", "beta"} {
		if s := states(t, got, id); !slices.Equal(s, []string{"count=0 shown=2 last="}) {
			t.Fatalf("%s trees %q", id, s)
		}
	}
}

func TestEventsQueuedAfterCloseAreDropped(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()

	reg.Close()
	reg.Shown(context.Background())
	reg.Input(context.Background(), pressInput("counter", 1))
	reg.Settle()
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("a closed registry sent %v", got)
	}
}

func TestEventsWhoseContextEndedAreDropped(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	reg.Input(ctx, pressInput("counter", 1))
	reg.Shown(ctx)
	reg.Settle()
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("events with an ended context sent %v", got)
	}
}

func TestGateReplaysEarlyEventsInArrivalOrderOnceTheRegistryIsUp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	g := registry.NewGate(context.Background())
	g.Input(pressInput("counter", 1))
	g.Shown()
	g.Input(pressInput("counter", 1))

	reg := r.start()
	// The launch render delivers its own shown; nothing that arrived early has reached the widget yet.
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, []string{"count=0 shown=0 last=", "count=0 shown=1 last="}) {
		t.Fatalf("launch trees %q", got)
	}
	g.Open(reg)
	g.Shown()
	reg.Settle()

	want := []string{"count=1 shown=1 last=p", "count=1 shown=2 last=p", "count=2 shown=2 last=p", "count=2 shown=3 last=p"}
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, want) {
		t.Fatalf("trees %q, want %q", got, want)
	}
}

func TestGateWithoutARegistryDropsEventsAndLetsTurnsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := registry.NewGate(ctx)
	g.Shown()
	g.Input(pressInput("counter", 1))
	g.Open(nil)
	g.Shown()
	g.Input(pressInput("counter", 1))

	if err := g.BeginTurn(ctx); err != nil {
		t.Fatalf("begin turn: %v", err)
	}
	if err := g.EndTurn(ctx); err != nil {
		t.Fatalf("end turn: %v", err)
	}
	if got := g.Titles(ctx, []string{"counter"}); len(got) != 0 {
		t.Fatalf("titles %v", got)
	}
	if got := g.Known(); len(got) != 0 {
		t.Fatalf("known %v", got)
	}
}

func TestGateHoldsATurnUntilTheRegistryIsUp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	ctx := context.Background()
	g := registry.NewGate(ctx)

	if got := g.Known(); len(got) != 0 {
		t.Fatalf("known before launch %v", got)
	}
	begun := make(chan error, 1)
	go func() { begun <- g.BeginTurn(ctx) }()
	titled := make(chan map[string]string, 1)
	go func() { titled <- g.Titles(ctx, []string{"counter"}) }()
	select {
	case err := <-begun:
		t.Fatalf("a turn began before the launch render: %v", err)
	case got := <-titled:
		t.Fatalf("titles answered before the launch render: %v", got)
	case <-time.After(100 * time.Millisecond):
	}

	reg := r.start()
	g.Open(reg)
	if err := <-begun; err != nil {
		t.Fatalf("begin turn: %v", err)
	}
	if got := <-titled; len(got) != 0 {
		t.Fatalf("titles %v for a widget with no card", got)
	}
	if err := g.EndTurn(ctx); err != nil {
		t.Fatalf("end turn: %v", err)
	}
}

func TestGateWaitEndsWithTheTurnOrTheGate(t *testing.T) {
	t.Parallel()
	for _, which := range []string{"turn", "gate"} {
		t.Run(which, func(t *testing.T) {
			t.Parallel()
			life, stop := context.WithCancel(context.Background())
			defer stop()
			turn, cancel := context.WithCancel(context.Background())
			defer cancel()
			g := registry.NewGate(life)
			begun := make(chan error, 1)
			go func() { begun <- g.BeginTurn(turn) }()
			titled := make(chan map[string]string, 1)
			go func() { titled <- g.Titles(turn, []string{"counter"}) }()
			if which == "turn" {
				cancel()
			} else {
				stop()
			}
			select {
			case err := <-begun:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("begin turn returned %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("begin turn kept waiting")
			}
			select {
			case got := <-titled:
				if len(got) != 0 {
					t.Fatalf("titles %v", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("titles kept waiting")
			}
			if which == "gate" {
				if err := g.EndTurn(context.Background()); !errors.Is(err, context.Canceled) {
					t.Fatalf("end turn after the gate ended returned %v", err)
				}
			}
		})
	}
}
