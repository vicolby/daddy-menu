package registry_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/registry"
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

func TestLaunchDeliversShownOnceAfterTheFirstRender(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	r.start()

	got := states(t, r.drain(), "counter")
	want := []string{"count=0 shown=0 last=", "count=0 shown=1 last="}
	if !slices.Equal(got, want) {
		t.Fatalf("trees %q, want the first render and then the render after shown %q", got, want)
	}
}

func TestPressReachesOnEventAndTheNewTreeIsSent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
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
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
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
	t.Parallel()
	r := newRig(t)
	r.install(modPlain)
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
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	r.install(modPlain)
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
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()

	r.install(modLaterCounter)
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	reg.Settle()
	got := r.drain()
	if s := states(t, got, "later"); !slices.Equal(s, []string{"count=0 shown=0 last=", "count=0 shown=1 last="}) {
		t.Fatalf("new widget trees %q", s)
	}
	if s := states(t, got, "counter"); len(s) != 0 {
		t.Fatalf("an existing widget was shown again by a sync: %q", s)
	}
}

func TestCutOffViewIgnoresInputUntilShownThenGetsAFreshInstance(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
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
	t.Parallel()
	r := newRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()
	ctx := context.Background()

	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 2}); err != nil {
		t.Fatal(err)
	}
	r.drain()

	r.install(modLaterCounter)
	if err := reg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	reg.Settle()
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

// fragileSource is counterSource whose render returns a tree that does not decode once it has counted a press, so the
// registry replaces the widget with an error card. A fresh instance renders again.
func fragileSource() string {
	return strings.Replace(counterSource, "func render(ptr, n uint32) uint64 {",
		"func render(ptr, n uint32) uint64 {\n\tif count > 0 {\n\t\treturn pack([]byte{0xff})\n\t}", 1)
}

func TestSyncDeliversShownToTheInstanceThatReplacesAnErrorCard(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modFragile)
	reg := r.start()
	if got := states(t, r.drain(), "fragile"); !slices.Equal(got, []string{"count=0 shown=0 last=", "count=0 shown=1 last="}) {
		t.Fatalf("launch sent %q, want the first tree and then shown", got)
	}
	ctx := context.Background()

	if err := reg.Deliver(ctx, "fragile", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	card, ok := trees(t, r.drain())["fragile"]
	if !ok || !slices.ContainsFunc(texts(t, card.Tree), func(s string) bool { return strings.HasPrefix(s, "Render failed:") }) {
		t.Fatalf("a render that does not decode sent %v, want the error card", card)
	}

	if err := reg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	reg.Settle()
	if got := states(t, r.drain(), "fragile"); !slices.Equal(got, []string{"count=0 shown=0 last=", "count=0 shown=1 last="}) {
		t.Fatalf("the sync that replaced the error card sent %q, want the fresh instance's first tree and then shown", got)
	}
}

func TestLaunchSettlementsProgressIndependently(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modAlphaCounter)
	r.install(modBetaCounter)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	alpha, beta := make(chan struct{}), make(chan struct{})
	var alphaOnce, betaOnce sync.Once
	out := senderFunc(func(msg any) error {
		if tree, ok := msg.(wire.WidgetTree); ok {
			switch tree.ExtensionID {
			case "alpha":
				alphaOnce.Do(func() { close(alpha) })
				select {
				case <-beta:
				case <-ctx.Done():
					return ctx.Err()
				}
			case "beta":
				select {
				case <-alpha:
				case <-ctx.Done():
					return ctx.Err()
				}
				betaOnce.Do(func() { close(beta) })
			}
		}
		return r.srv.Send(msg)
	})
	reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: out})
	if err != nil {
		t.Fatalf("one widget's settlement blocked another: %v", err)
	}
	defer reg.Close()
	reg.Settle()
	got := r.drain()
	for _, id := range []string{"alpha", "beta"} {
		if states := states(t, got, id); len(states) != 2 {
			t.Fatalf("%s launch states %q", id, states)
		}
	}
}

func TestSyncBuildDoesNotBlockHealthyWidgetInput(t *testing.T) {
	r := newBuildRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()
	r.widget("later", "new")
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(r.scratch, "bin")
	started, release := filepath.Join(r.scratch, "started"), filepath.Join(r.scratch, "release")
	write(t, filepath.Join(bin, "tinygo"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */later/view)
   : > "$DM_BUILD_STARTED"
   while [ ! -f "$DM_BUILD_RELEASE" ]; do sleep 0.01; done
   ;;
 esac
fi
exec %q "$@"
`, tinygo))
	if err := os.Chmod(filepath.Join(bin, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DM_BUILD_STARTED", started)
	t.Setenv("DM_BUILD_RELEASE", release)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	synced := make(chan error, 1)
	syncDone := make(chan struct{})
	go func() { defer close(syncDone); synced <- reg.Sync(ctx) }()
	defer func() { cancel(); <-syncDone }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("new widget build never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	delivered := make(chan error, 1)
	go func() {
		reg.Extensions()
		delivered <- reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")})
	}()
	select {
	case err := <-delivered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("new widget build blocked healthy widget input")
	}
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, []string{"count=1 shown=1 last=p"}) {
		t.Fatalf("healthy input sent %q", got)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-synced; err != nil {
		t.Fatal(err)
	}
}

// An overlapping Sync must not succeed while a new widget's first tree is still unsent. If the sync that is
// building it is canceled, the overlapping sync sends that tree itself.
func TestOverlappingSyncDoesNotReportSuccessBeforeANewWidgetsFirstTree(t *testing.T) {
	r := newBuildRig(t)
	r.install(modRunning)
	reg := r.start()
	r.drain()
	r.install(modFreshWidget)
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(r.scratch, "bin")
	started, release := filepath.Join(r.scratch, "started"), filepath.Join(r.scratch, "release")
	write(t, filepath.Join(bin, "tinygo"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */fresh/view)
   : > "$DM_BUILD_STARTED"
   while [ ! -f "$DM_BUILD_RELEASE" ]; do sleep 0.01; done
   ;;
 esac
fi
exec %q "$@"
`, tinygo))
	if err := os.Chmod(filepath.Join(bin, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DM_BUILD_STARTED", started)
	t.Setenv("DM_BUILD_RELEASE", release)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	sync1Ctx, sync1Cancel := context.WithCancel(ctx)
	sync1 := make(chan error, 1)
	sync1Done := make(chan struct{})
	go func() { defer close(sync1Done); sync1 <- reg.Sync(sync1Ctx) }()
	sync2 := make(chan error, 1)
	sync2Done := make(chan struct{})
	var sync2Started bool
	defer func() {
		sync1Cancel()
		cancel()
		_ = os.WriteFile(release, nil, 0o644)
		<-sync1Done
		if sync2Started {
			<-sync2Done
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("new widget build never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	sync2Started = true
	go func() { defer close(sync2Done); sync2 <- reg.Sync(ctx) }()
	select {
	case err := <-sync2:
		t.Fatalf("overlapping Sync returned %v before the new widget's first tree was sent", err)
	case <-time.After(3 * time.Second):
	}
	sync1Cancel()
	select {
	case err := <-sync1:
		if err == nil {
			t.Fatal("the sync canceled during the build returned success")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the canceled sync did not return")
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sync2:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the overlapping sync did not send the new widget's first tree")
	}
	reg.Settle()
	if s := states(t, r.drain(), "fresh"); len(s) == 0 || s[0] != "fresh" {
		t.Fatalf("new widget trees %q, want its first tree", s)
	}
}

func TestSaturatedSyncBuildsDoNotBlockHealthyWidgetEvents(t *testing.T) {
	r := newBuildRig(t)
	r.install(modCounter)
	reg := r.start()
	r.drain()
	for i := range 4 {
		r.widget(fmt.Sprintf("cold%d", i), "new")
	}
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(r.scratch, "bin")
	started, release := filepath.Join(r.scratch, "started"), filepath.Join(r.scratch, "release")
	if err := os.MkdirAll(started, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(bin, "tinygo"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = build ]; then
 case "$PWD" in
  */cold[0-3]/view)
   module_dir=${PWD%%/view}
   : > "$DM_BUILD_STARTED/${module_dir##*/}"
   while [ ! -f "$DM_BUILD_RELEASE" ]; do sleep 0.01; done
   ;;
 esac
fi
exec %q "$@"
`, tinygo))
	if err := os.Chmod(filepath.Join(bin, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DM_BUILD_STARTED", started)
	t.Setenv("DM_BUILD_RELEASE", release)
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	previousProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previousProcs)
	synced := make(chan error, 1)
	syncDone := make(chan struct{})
	go func() { defer close(syncDone); synced <- reg.Sync(ctx) }()
	defer func() { cancel(); <-syncDone }()
	deadline := time.Now().Add(30 * time.Second)
	for i := range 4 {
		for {
			if _, err := os.Stat(filepath.Join(started, fmt.Sprintf("cold%d", i))); err == nil {
				break
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if time.Now().After(deadline) {
				t.Fatal("four builds never occupied all build slots")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, step := range []struct {
		event abi.Event
		want  string
	}{
		{abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}, "count=1 shown=1 last=p"},
		{abi.Event{Kind: abi.EventShown}, "count=1 shown=2 last=p"},
		{abi.Event{Kind: abi.EventPress, Handler: 2}, ""},
		{abi.Event{Kind: abi.EventPress, Handler: 1}, ""},
	} {
		delivered := make(chan error, 1)
		deliveryDone := make(chan struct{})
		go func() { defer close(deliveryDone); delivered <- reg.Deliver(ctx, "counter", step.event) }()
		defer func() { cancel(); <-deliveryDone }()
		wait := 5 * time.Second
		if step.event.Handler == 2 {
			// This handler deliberately spins until the configured Wasm deadline.
			wait = max(wait, 2*wasmCallGuard)
		}
		select {
		case err := <-delivered:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(wait):
			t.Fatal("saturated build slots blocked healthy widget event")
		}
		got := r.drain()
		if step.want != "" {
			if states := states(t, got, "counter"); !slices.Equal(states, []string{step.want}) {
				t.Fatalf("healthy event sent %q, want %q", states, step.want)
			}
		} else if step.event.Handler == 2 {
			if len(got) != 1 || got[0] != any(wire.WidgetStopped{ExtensionID: "counter"}) {
				t.Fatalf("cut-off sent %v", got)
			}
		} else if len(got) != 0 {
			t.Fatalf("stopped widget took input: %v", got)
		}
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-synced; err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	for i := range 4 {
		id := fmt.Sprintf("cold%d", i)
		if trees := states(t, got, id); !slices.Equal(trees, []string{"new"}) {
			t.Fatalf("%s sent %q", id, trees)
		}
	}
	if states := states(t, got, "counter"); len(states) != 0 {
		t.Fatalf("queued sync restarted stopped widget: %q", states)
	}
	if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventShown}); err != nil {
		t.Fatal(err)
	}
	if got := states(t, r.drain(), "counter"); !slices.Equal(got, []string{"count=0 shown=1 last="}) {
		t.Fatalf("shown after sync sent %q", got)
	}
}

// Each round waits out a hard deadline, so the 32 rounds race on 8 registries side by side, 4 rounds each. Every round
// after a registry's first races against a widget recovered by shown.
func TestSyncRacingWithCutOffDoesNotRestartTheWidget(t *testing.T) {
	t.Parallel()
	for i := range 8 {
		t.Run(fmt.Sprint("registry-", i), func(t *testing.T) {
			t.Parallel()
			testSyncRacingWithCutOff(t, 4)
		})
	}
}

func testSyncRacingWithCutOff(t *testing.T, rounds int) {
	r := newRig(t)
	r.install(modCounter)
	var mu sync.Mutex
	var messages []any
	out := senderFunc(func(msg any) error { mu.Lock(); defer mu.Unlock(); messages = append(messages, msg); return nil })
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	for round := range rounds {
		mu.Lock()
		messages = nil
		mu.Unlock()
		start := make(chan struct{})
		errs := make(chan error, 2)
		go func() { <-start; errs <- reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 2}) }()
		go func() { <-start; runtime.Gosched(); errs <- reg.Sync(ctx) }()
		close(start)
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		if err := reg.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		got := slices.Clone(messages)
		mu.Unlock()
		stopped := false
		for _, msg := range got {
			switch m := msg.(type) {
			case wire.WidgetStopped:
				if m.ExtensionID == "counter" {
					stopped = true
				}
			case wire.WidgetTree:
				if m.ExtensionID == "counter" && stopped {
					t.Fatalf("round %d: sync restarted a cut-off widget", round)
				}
			}
		}
		if !stopped {
			t.Fatal("handler was not cut off")
		}
		if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventShown}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPendingDeliveriesCannotResurrectARemovedWidget(t *testing.T) {
	t.Parallel()
	for _, kind := range []abi.EventKind{abi.EventPress, abi.EventShown} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			r := newRig(t)
			r.install(modCounter)
			var mu sync.Mutex
			var messages []any
			out := senderFunc(func(msg any) error { mu.Lock(); defer mu.Unlock(); messages = append(messages, msg); return nil })
			ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
			defer cancel()
			reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: out})
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			for round := 0; round < 8; round++ {
				if kind == abi.EventShown {
					if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 2}); err != nil {
						t.Fatal(err)
					}
				}
				mu.Lock()
				messages = nil
				mu.Unlock()
				if err := os.RemoveAll(filepath.Join(r.workspace, "counter")); err != nil {
					t.Fatal(err)
				}
				start := make(chan struct{})
				errs := make(chan error, 65)
				for range 64 {
					go func() { <-start; errs <- reg.Deliver(ctx, "counter", abi.Event{Kind: kind, Handler: 1}) }()
				}
				go func() { <-start; errs <- reg.Sync(ctx) }()
				close(start)
				for range 65 {
					if err := <-errs; err != nil {
						t.Fatal(err)
					}
				}
				mu.Lock()
				got := slices.Clone(messages)
				mu.Unlock()
				removed := false
				for _, msg := range got {
					switch m := msg.(type) {
					case wire.WidgetRemoved:
						if m.ExtensionID == "counter" {
							removed = true
						}
					case wire.WidgetTree:
						if m.ExtensionID == "counter" && removed {
							t.Fatalf("round %d: pending delivery resurrected removed widget", round)
						}
					case wire.WidgetStopped:
						if m.ExtensionID == "counter" && removed {
							t.Fatalf("round %d: pending delivery stopped removed widget", round)
						}
					}
				}
				if !removed {
					t.Fatal("widget was not removed")
				}
				r.install(modCounter)
				if err := reg.Sync(ctx); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
