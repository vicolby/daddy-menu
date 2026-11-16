package registry_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// counterSource renders what it has seen: handler 1 counts a press, handler 2 never returns, and shown counts the
// shown events. A fresh instance starts both counts at zero.
const counterSource = `package main

import (
	"fmt"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var (
	out    []byte
	count  int
	shown  int
	last   string
)

func pack(b []byte) uint64 {
	out = b
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(
		view.Text(fmt.Sprintf("count=%d shown=%d last=%s", count, shown, last)),
		view.Button("Add", 1, []byte("p"))))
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
	switch {
	case ev.Kind == view.EventShown:
		shown++
	case ev.Handler == 1:
		count++
		last = string(ev.Payload)
	case ev.Handler == 2:
		for {
		}
	}
	return pack([]byte{0})
}
`

// states returns the "count=.. shown=.. last=.." line of each WidgetTree for id, in arrival order.
func states(t *testing.T, msgs []any, id string) []string {
	t.Helper()
	var out []string
	for _, m := range msgs {
		if w, ok := m.(wire.WidgetTree); ok && w.ExtensionID == id {
			out = append(out, texts(t, w.Tree)[0])
		}
	}
	return out
}

func (r *rig) counter(id string) { r.extension(id, counterSource) }

func TestLaunchDeliversShownOnceAfterTheFirstRender(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	r.start()

	got := states(t, r.drain(), "counter")
	want := []string{"count=0 shown=0 last=", "count=0 shown=1 last="}
	if !slices.Equal(got, want) {
		t.Fatalf("trees %q, want the first render and then the render after shown %q", got, want)
	}
}

func TestPressReachesOnEventAndTheNewTreeIsSent(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	reg := r.start()
	r.drain()

	press := abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}
	for i := 1; i <= 2; i++ {
		if err := reg.Deliver(context.Background(), "counter", press); err != nil {
			t.Fatal(err)
		}
		got := states(t, r.drain(), "counter")
		if want := []string{fmt.Sprintf("count=%d shown=1 last=p", i)}; !slices.Equal(got, want) {
			t.Fatalf("press %d sent %q, want %q", i, got, want)
		}
	}
}

func TestEventThatChangesNothingSendsNothing(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	reg := r.start()
	r.drain()

	if err := reg.Deliver(context.Background(), "counter", abi.Event{Kind: abi.EventPress, Handler: 99}); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("an unchanged tree sent %v", got)
	}
}

func TestInputForAnUnknownOrTextOnlyWidgetIsIgnored(t *testing.T) {
	r := newRig(t)
	r.widget("plain", "no handlers")
	reg := r.start()
	r.drain()

	for _, id := range []string{"plain", "missing"} {
		if err := reg.Deliver(context.Background(), id, abi.Event{Kind: abi.EventPress, Handler: 1}); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("ignored input sent %v", got)
	}
}

func TestShownIsDeliveredOnEveryPopoverOpen(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	r.widget("plain", "no handlers")
	reg := r.start()
	r.drain()

	for want := 2; want <= 3; want++ {
		if err := reg.Shown(context.Background()); err != nil {
			t.Fatal(err)
		}
		got := r.drain()
		if s := states(t, got, "counter"); !slices.Equal(s, []string{fmt.Sprintf("count=0 shown=%d last=", want)}) {
			t.Fatalf("open %d sent %q", want, s)
		}
		if s := states(t, got, "plain"); len(s) != 0 {
			t.Fatalf("a widget with no on_event was sent %q", s)
		}
	}
}

func TestNewWidgetGetsShownAfterItsFirstRender(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	reg := r.start()
	r.drain()

	r.extension("later", counterSource)
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	if s := states(t, got, "later"); !slices.Equal(s, []string{"count=0 shown=0 last=", "count=0 shown=1 last="}) {
		t.Fatalf("new widget trees %q", s)
	}
	if s := states(t, got, "counter"); len(s) != 0 {
		t.Fatalf("an existing widget was shown again by a sync: %q", s)
	}
}

func TestCutOffViewIgnoresInputUntilShownThenGetsAFreshInstance(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	reg := r.start()
	r.drain()
	ctx := context.Background()

	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	r.drain()
	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 2}); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 1 || got[0] != any(wire.WidgetStopped{ExtensionID: "counter"}) {
		t.Fatalf("a spinning handler sent %v, want only a stopped message", got)
	}

	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("a cut-off view reacted to input: %v", got)
	}

	if err := reg.Shown(ctx); err != nil {
		t.Fatal(err)
	}
	got := states(t, r.drain(), "counter")
	if want := []string{"count=0 shown=1 last="}; !slices.Equal(got, want) {
		t.Fatalf("next shown sent %q, want a fresh instance %q", got, want)
	}
}

func TestSyncKeepsACutOffViewStoppedUntilShown(t *testing.T) {
	r := newRig(t)
	r.counter("counter")
	reg := r.start()
	r.drain()
	ctx := context.Background()

	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 2}); err != nil {
		t.Fatal(err)
	}
	r.drain()

	r.extension("later", counterSource)
	if err := reg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	if s := states(t, got, "counter"); len(s) != 0 {
		t.Fatalf("a sync restarted the cut-off view: %q", s)
	}
	if s := states(t, got, "later"); len(s) != 2 {
		t.Fatalf("the new widget sent %q, want its first tree and shown", s)
	}

	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("the cut-off view took input after a sync: %v", got)
	}

	if err := reg.Shown(ctx); err != nil {
		t.Fatal(err)
	}
	if s := states(t, r.drain(), "counter"); !slices.Equal(s, []string{"count=0 shown=1 last="}) {
		t.Fatalf("shown sent %q, want a fresh instance", s)
	}
}
