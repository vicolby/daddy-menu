package registry_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// hungShownSource renders text and never returns from its shown handler.
const hungShownSource = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text("hung")))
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
	if ev.Kind == view.EventShown {
		for {
		}
	}
	return pack([]byte{0})
}
`

// gate holds the delivery of one widget's WidgetStopped until released, as a slow wire would, and forwards everything
// else.
type gate struct {
	r       *rig
	id      string
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGate(r *rig, id string) *gate {
	return &gate{r: r, id: id, reached: make(chan struct{}), release: make(chan struct{})}
}

func (g *gate) Send(msg any) error {
	switch m := msg.(type) {
	case wire.WidgetStopped:
		if m.ExtensionID == g.id {
			g.once.Do(func() { close(g.reached) })
			<-g.release
		}
	}
	return g.r.srv.Send(msg)
}

func (g *gate) open() { close(g.release) }

func waitFor(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A hung shown handler in one widget must not delay a sibling's first tree, nor the launch render's return, so the
// sibling takes input at once.
func TestHungShownHandlerDoesNotDelayASiblingAtLaunch(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modHung)
	r.install(modSibling)
	g := newGate(r, "hung")
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	started := make(chan struct{})
	var reg *registry.Registry
	var startErr error
	go func() {
		defer close(started)
		reg, startErr = registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: g})
	}()
	waitFor(t, "the hung widget's cut-off", g.reached)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the launch render waited for a hung shown handler")
	}
	if startErr != nil {
		t.Fatal(startErr)
	}
	t.Cleanup(reg.Close)
	// The sibling's first tree is out and its input is served while the hung widget is still being cut off.
	press := abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}
	delivered := make(chan error, 1)
	go func() { delivered <- reg.Deliver(ctx, "sibling", press) }()
	select {
	case err := <-delivered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a hung shown handler delayed a sibling's input")
	}
	// Hold the hung widget's cut-off for ten times the 50 ms hard cutoff: the sibling's whole sequence must already be
	// on the wire, and the hung widget not yet reported stopped, so no part of its progress waited for the cut-off.
	time.Sleep(500 * time.Millisecond)
	held := r.drain()
	want := []string{"count=0 shown=0 last=", "count=0 shown=1 last=", "count=1 shown=1 last=p"}
	if s := states(t, held, "sibling"); !slices.Equal(s, want) {
		t.Fatalf("sibling trees while the hung widget was held %q, want %q", s, want)
	}
	if slices.Contains(held, any(wire.WidgetStopped{ExtensionID: "hung"})) {
		t.Fatal("the hung widget was reported stopped while its cut-off was held")
	}
	g.open()
	if err := reg.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	got = append(held, got...)
	// Per-widget order: the launch render, then shown, then the press.
	if s := states(t, got, "sibling"); !slices.Equal(s, want) {
		t.Fatalf("sibling trees %q, want %q", s, want)
	}
	if s := states(t, got, "hung"); !slices.Equal(s, []string{"hung"}) {
		t.Fatalf("hung widget trees %q, want its first tree only", s)
	}
	stopped := 0
	for _, m := range got {
		if m == any(wire.WidgetStopped{ExtensionID: "hung"}) {
			stopped++
		}
	}
	if stopped != 1 {
		t.Fatalf("hung widget reported stopped %d times, want once", stopped)
	}
}

// A later Sync runs a new hung widget beside a new healthy one without holding the registry for either: the healthy
// tree arrives, a running widget keeps taking input and visibility, and another Sync is not blocked behind it.
func TestHungShownHandlerDuringSyncBlocksNeitherSiblingsNorTheRegistry(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modRunning)
	g := newGate(r, "hung")
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: g})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reg.Close)
	if err := reg.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	r.drain()
	r.install(modHung)
	r.install(modFreshWidget)
	synced := make(chan error, 1)
	go func() { synced <- reg.Sync(ctx) }()
	waitFor(t, "the hung widget's cut-off", g.reached)
	select {
	case err := <-synced:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Sync waited for a hung shown handler")
	}
	for _, step := range []struct {
		name string
		call func() error
	}{
		{"input", func() error {
			return reg.Deliver(ctx, "running", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")})
		}},
		{"visibility", func() error { return reg.Deliver(ctx, "fresh", abi.Event{Kind: abi.EventShown}) }},
		{"another sync", func() error { return reg.Sync(ctx) }},
	} {
		done := make(chan error, 1)
		go func() { done <- step.call() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s was blocked by a hung shown handler in another widget", step.name)
		}
	}
	g.open()
	if err := reg.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	if s := states(t, got, "fresh"); len(s) == 0 || s[0] != "fresh" {
		t.Fatalf("healthy new widget trees %q", s)
	}
	if s := states(t, got, "running"); !slices.Equal(s, []string{"count=1 shown=1 last=p"}) {
		t.Fatalf("running widget trees %q", s)
	}
}

// A canceled context does not end Settle before the in-flight shown tails finish, and the next Sync still publishes
// a new widget.
func TestSyncAfterCanceledSettleDoesNotPanic(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modHung)
	g := newGate(r, "hung")
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: g})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-g.release:
		default:
			g.open()
		}
		reg.Close()
	})
	waitFor(t, "the hung widget's cut-off", g.reached)
	settleCtx, settleCancel := context.WithCancel(context.Background())
	settleCancel()
	settled := make(chan error, 1)
	go func() { settled <- reg.Settle(settleCtx) }()
	select {
	case err := <-settled:
		t.Fatalf("Settle returned while a shown tail was still running: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	g.open()
	select {
	case err := <-settled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Settle did not return after the shown tail finished")
	}
	r.install(modLaterWidget)
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := reg.Settle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := states(t, r.drain(), "later"); len(s) == 0 || s[0] != "later" {
		t.Fatalf("sync after settle sent %q", s)
	}
}
