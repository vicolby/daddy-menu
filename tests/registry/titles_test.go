package registry_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"fmt"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// titledSource is a view module whose card is titled %s and says one line.
const titledSource = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text("above"), view.Card(%q, view.Text("body"))))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

func titledWidget(title string) string { return fmt.Sprintf(titledSource, title) }

func TestTitlesNameAWidgetByItsCardTitle(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()
	r.extension("weather", titledWidget("Weather now"))

	got := reg.Titles(context.Background(), []string{"starter", "weather"})
	want := map[string]string{"starter": "Ask for a widget", "weather": "Weather now"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("titles %v want %v", got, want)
	}
}

func TestAWidgetWithNoCardAndAnUnknownExtensionHaveNoTitle(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.widget("plain", "no card here")
	reg := r.start()
	r.drain()

	if got := reg.Titles(context.Background(), []string{"plain", "nobody"}); len(got) != 0 {
		t.Fatalf("titles %v", got)
	}
}

func TestTitlesFindAnExtensionTheWorkspaceHasButTheRegistryHasNotBuiltYet(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	reg := r.start()
	r.drain()

	// The agent wrote the extension a moment ago, before the watcher's batch reached the registry.
	r.extension("clock", titledWidget("Clock - local"))
	got := reg.Titles(context.Background(), []string{"clock"})
	if want := map[string]string{"clock": "Clock - local"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("titles %v want %v", got, want)
	}
}

func TestTitlesRememberARemovedWidgetAndKeepAGoodTitleThroughABrokenEdit(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.extension("weather", titledWidget("Weather now"))
	reg := r.start()
	r.drain()

	// A removed widget is still known by the title it showed.
	if err := os.RemoveAll(filepath.Join(r.workspace, "weather")); err != nil {
		t.Fatal(err)
	}
	got := reg.Titles(context.Background(), []string{"weather"})
	if want := map[string]string{"weather": "Weather now"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("titles after removal %v want %v", got, want)
	}

	// An error card is the core's own tree, titled by the extension id, and is not a title the widget chose.
	r.extension("starter", brokenSource)
	r.swap(reg, viewOf("starter"))
	if got := reg.Titles(context.Background(), []string{"starter"}); got["starter"] != "Ask for a widget" {
		t.Fatalf("a broken edit changed the title to %v", got)
	}
}

func TestTitlesRefreshEditedViewsBeforeWatcherAndForgetTitlelessRenders(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.extension("weather", titledWidget("Old weather"))
	reg := r.start()
	r.drain()
	for _, title := range []string{"New weather", ""} {
		r.extension("weather", titledWidget(title))
		if got := reg.Titles(context.Background(), []string{"weather"})["weather"]; got != title {
			t.Fatalf("title %q want %q", got, title)
		}
	}
	r.extension("weather", titledWidget("Restored title"))
	r.swap(reg, viewOf("weather"))
	if err := os.RemoveAll(filepath.Join(r.workspace, "weather")); err != nil {
		t.Fatal(err)
	}
	reg.Titles(context.Background(), []string{"weather"})
	r.widget("weather", "no card")
	if got := reg.Titles(context.Background(), []string{"weather"}); len(got) != 0 {
		t.Fatalf("recreated titleless widget retained title: %v", got)
	}
}

func TestCanceledRefreshLeavesInstalledWidgetRecoverable(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"titles", "swap", "input"} {
		t.Run(operation, func(t *testing.T) {
			r := newRig(t)
			r.install(modCounterV1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var armed atomic.Bool
			out := senderFunc(func(msg any) error {
				err := r.srv.Send(msg)
				if _, ok := msg.(wire.WidgetTree); ok && armed.Swap(false) {
					cancel()
				}
				return err
			})
			reg, err := registry.Start(context.Background(), registry.Config{Workspace: r.workspace, StateDir: r.stateDir, Out: out, Deadlines: registryDeadlines()})
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			if err := reg.Settle(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.drain()
			if operation == "input" {
				cancel()
				if err := reg.Deliver(ctx, "counter", abi.Event{Kind: abi.EventPress, Handler: 1}); !errors.Is(err, context.Canceled) {
					t.Fatalf("input returned %v", err)
				}
			} else {
				r.install(modCounterV2)
				armed.Store(true)
				if operation == "titles" {
					reg.Titles(ctx, []string{"counter"})
				} else if err := reg.Swap(ctx, []watcher.Module{viewOf("counter")}); !errors.Is(err, context.Canceled) {
					t.Fatalf("swap returned %v", err)
				}
			}
			stopped := false
			for _, msg := range r.drain() {
				if msg == any(wire.WidgetStopped{ExtensionID: "counter"}) {
					stopped = true
				}
			}
			if !stopped {
				t.Fatal("cancellation left a last render without a recoverable stopped state")
			}
			if err := reg.Shown(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.drain()
			if err := reg.Deliver(context.Background(), "counter", abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("p")}); err != nil {
				t.Fatal(err)
			}
			want := "v2 count=1 shown=1 last=p"
			if operation == "input" {
				want = "v1 count=1 shown=1 last=p"
			}
			if got := states(t, r.drain(), "counter"); !slices.Equal(got, []string{want}) {
				t.Fatalf("recovered input sent %q want %q", got, want)
			}
		})
	}
}
