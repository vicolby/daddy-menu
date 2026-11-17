package registry_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

// rawViewSource is a view whose exports call the invoke import directly, the way no SDK context lets them: render does
// when told to, and on_message always does. on_event invokes echo on shown, so on_message runs once.
const rawViewSource = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

//go:wasmimport dm_view invoke
func invoke(extPtr, extLen, actPtr, actLen, inPtr, inLen uint32) uint32

var (
	out   []byte
	armed bool
)

func ask() {
	a := "echo"
	invoke(0, 0, uint32(uintptr(unsafe.Pointer(unsafe.StringData(a)))), uint32(len(a)), 0, 0)
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	if armed {
		ask()
	}
	tree, err := view.Finish(view.Column(view.Text("raw")))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}

//go:wasmexport on_event
func onEvent(ptr, n uint32) uint64 {
	if ev, ok := view.DecodeEvent(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), n)); ok && ev.Kind == view.EventPress {
		armed = true
		return 0
	}
	ask()
	return 0
}

//go:wasmexport on_message
func onMessage(ptr, n uint32) uint64 {
	ask()
	return 0
}
`

func TestInvokeFromRenderIsACutOff(t *testing.T) {
	r := newRig(t)
	r.extension("raw", rawViewSource)
	r.server("raw", fetcherServer)
	reg := r.start()
	// Launch: render ok, shown invokes (legal), the answer reaches on_message, which invokes (illegal).
	r.waitStopped("raw")

	// The fresh instance renders again; arm it through a press, so its next render invokes and is cut off.
	ctx := context.Background()
	if err := reg.Shown(ctx); err != nil {
		t.Fatal(err)
	}
	r.waitStopped("raw")
}

func TestBuildFailureOfTheServerAnswersThePendingInvokeWithTheSanitizedError(t *testing.T) {
	r := newRig(t)
	r.extension("broken", fetcherSource)
	r.server("broken", brokenSource)
	r.start()

	seen := r.waitText("broken", "err:Build failed")
	last := seen[len(seen)-1].(wire.WidgetTree)
	line := texts(t, last.Tree)[0]
	if !strings.Contains(line, "undefinedName") {
		t.Fatalf("the answer lacks the compiler's reason: %q", line)
	}
	if strings.Contains(line, r.scratch) {
		t.Fatalf("the answer leaks a path: %q", line)
	}
}

func TestInvokeWithoutAServerModuleIsAnsweredWithAnError(t *testing.T) {
	r := newRig(t)
	r.extension("lonely", fetcherSource)
	r.start()

	r.waitText("lonely", `err:extension "lonely" has no server module`)
}

func TestInvokeAnswersAnActionErrorAsAnErrorMessage(t *testing.T) {
	r := newRig(t)
	r.extension("failing", strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("fail", nil)`, 1))
	r.server("failing", fetcherServer)
	r.start()

	r.waitText("failing", "msgs=err:no luck")
}

func TestResultForAClosedViewInstanceIsDiscarded(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")
	ctx := context.Background()

	// The slow action is running when its view is cut off, so the view instance that asked for it is closed.
	if err := reg.Deliver(ctx, "fetcher", press(5)); err != nil {
		t.Fatal(err)
	}
	if err := reg.Deliver(ctx, "fetcher", press(2)); err != nil {
		t.Fatal(err)
	}
	r.waitStopped("fetcher")

	// The fresh instance's shown queues an echo behind the slow action, so the slow answer is dropped before this one.
	if err := reg.Shown(ctx); err != nil {
		t.Fatal(err)
	}
	seen := r.waitText("fetcher", "msgs=ok:echo:shown")
	for _, m := range seen {
		if w, ok := m.(wire.WidgetTree); ok && strings.Contains(texts(t, w.Tree)[0], "slow") {
			t.Fatalf("a result for a closed view instance reached its replacement: %q", texts(t, w.Tree)[0])
		}
	}
	if line := texts(t, seen[len(seen)-1].(wire.WidgetTree).Tree)[0]; line != "clicks=0 msgs=ok:echo:shown" {
		t.Fatalf("fresh instance shows %q, want only its own answer", line)
	}
}
