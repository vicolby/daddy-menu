package registry_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// fetcherSource is a view that asks its server for data. Shown invokes echo, and each handler asks for something else:
// 1 echo, 2 spins forever, 3 queues a slow action that panics behind two echoes, 4 count, 5 slow, 7 only counts the
// press. Every answer is appended to the line it renders, so a test reads exactly what on_message was given.
const fetcherSource = `package main

import (
	"fmt"
	"strings"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var (
	out    []byte
	clicks int
	msgs   []string
	kept   []byte
)

func init() {
	widget.OnEvent(onEvent)
	widget.OnMessage(onMessage)
}

func onEvent(ctx *widget.Context, ev view.Event) {
	if ev.Kind == view.EventShown {
		ctx.Invoke("echo", []byte("shown"))
		return
	}
	switch ev.Handler {
	case 1:
		ctx.Invoke("echo", []byte("press"))
	case 2:
		for {
		}
	case 3:
		ctx.Invoke("slowpanic", nil)
		ctx.Invoke("echo", []byte("queued1"))
		ctx.Invoke("echo", []byte("queued2"))
	case 4:
		ctx.Invoke("count", nil)
	case 5:
		ctx.Invoke("slow", nil)
	case 7:
		clicks++
	case 8:
		ctx.Invoke("panic", nil)
		ctx.Invoke("echo", []byte("queued1"))
		ctx.Invoke("echo", []byte("queued2"))
	case 9:
		kept = ev.Payload
	}
}

func onMessage(m widget.Message) {
	if m.Err != "" {
		msgs = append(msgs, "err:"+m.Err)
		return
	}
	msgs = append(msgs, "ok:"+string(m.Output))
}

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text(fmt.Sprintf("clicks=%d msgs=%s kept=%s", clicks, strings.Join(msgs, "|"), kept))))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

// fetcherServer is the server module the fetcher view invokes. Its count is module state, so a fresh instance restarts it.
const fetcherServer = `package main

import (
	"errors"
	"strconv"
	"time"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

var count int

func init() {
	server.Action("echo", func(in []byte) ([]byte, error) { return append([]byte("echo:"), in...), nil })
	server.Action("count", func([]byte) ([]byte, error) { count++; return []byte(strconv.Itoa(count)), nil })
	server.Action("fail", func([]byte) ([]byte, error) { return nil, errors.New("no luck") })
	server.Action("slow", func([]byte) ([]byte, error) { time.Sleep(500 * time.Millisecond); return []byte("slow"), nil })
	server.Action("panic", func([]byte) ([]byte, error) { panic("action panic") })
	server.Action("slowpanic", func([]byte) ([]byte, error) { time.Sleep(300 * time.Millisecond); panic("action panic") })
}
`

// server writes a server module for extension id, next to its view.
func (r *rig) server(id, source string) {
	r.t.Helper()
	write(r.t, filepath.Join(r.workspace, id, "server", "main.go"), source)
}

func (r *rig) fetcher(id string) {
	r.extension(id, fetcherSource)
	r.server(id, fetcherServer)
}

// waitText receives messages until a tree for id has a status line containing want, and returns every message received.
// It fails if a cut-off for id arrives first, unless want is empty.
func (r *rig) waitText(id, want string) []any {
	r.t.Helper()
	var seen []any
	timeout := time.After(hangGuard)
	for {
		select {
		case msg, ok := <-r.received:
			if !ok {
				r.t.Fatalf("wire closed while waiting for %q", want)
			}
			seen = append(seen, msg)
			if w, ok := msg.(wire.WidgetTree); ok && w.ExtensionID == id && strings.Contains(texts(r.t, w.Tree)[0], want) {
				return seen
			}
		case <-timeout:
			r.t.Fatalf("timed out waiting for a tree for %s containing %q; saw %v", id, want, seen)
		}
	}
}

// waitStopped receives messages until the widget is reported stopped.
func (r *rig) waitStopped(id string) []any {
	r.t.Helper()
	var seen []any
	timeout := time.After(hangGuard)
	for {
		select {
		case msg, ok := <-r.received:
			if !ok {
				r.t.Fatal("wire closed while waiting for a stop")
			}
			seen = append(seen, msg)
			if w, ok := msg.(wire.WidgetStopped); ok && w.ExtensionID == id {
				return seen
			}
		case <-timeout:
			r.t.Fatalf("timed out waiting for %s to stop; saw %v", id, seen)
		}
	}
}

func press(handler uint32) abi.Event { return abi.Event{Kind: abi.EventPress, Handler: handler} }

func TestShownInvokeResultArrivesThroughOnMessageThenRender(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	r.start()

	// The first render has no data; shown invokes; the answer reaches on_message and the render after it carries it.
	r.waitText("fetcher", "clicks=0 msgs=ok:echo:shown")
}

func TestPressInvokesAndTheAnswerIsRenderedInPlace(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")

	if err := reg.Deliver(context.Background(), "fetcher", press(1)); err != nil {
		t.Fatal(err)
	}
	r.waitText("fetcher", "msgs=ok:echo:shown|ok:echo:press")
}

func TestServerRunsOnItsOwnInstanceSoItsViewStillRenders(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")

	ctx := context.Background()
	if err := reg.Deliver(ctx, "fetcher", press(5)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := reg.Deliver(ctx, "fetcher", press(7)); err != nil {
		t.Fatal(err)
	}
	seen := r.waitText("fetcher", "clicks=1")
	if time.Since(start) > 400*time.Millisecond {
		t.Fatalf("the view took %v to render behind a 500ms server action", time.Since(start))
	}
	for _, m := range seen {
		if w, ok := m.(wire.WidgetTree); ok && strings.Contains(texts(t, w.Tree)[0], "ok:slow") {
			t.Fatal("the slow answer arrived before the view rendered")
		}
	}
	r.waitText("fetcher", "clicks=1 msgs=ok:echo:shown|ok:slow")
}

func TestCutOffServerFailsQueuedInvokesAndTheNextInvokeReinstantiates(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")
	ctx := context.Background()

	for _, want := range []string{"ok:1", "ok:1|ok:2"} {
		if err := reg.Deliver(ctx, "fetcher", press(4)); err != nil {
			t.Fatal(err)
		}
		r.waitText("fetcher", "msgs=ok:echo:shown|"+want)
	}

	// The panic cuts the server off while two echoes wait behind it; each is failed, not replayed.
	if err := reg.Deliver(ctx, "fetcher", press(3)); err != nil {
		t.Fatal(err)
	}
	stopped := `|err:The server for "fetcher" stopped responding`
	seen := r.waitText("fetcher", "ok:1|ok:2"+strings.Repeat(stopped, 3))
	for _, m := range seen {
		if _, ok := m.(wire.WidgetStopped); ok {
			t.Fatal("a cut-off server stopped its view")
		}
	}

	// The next invoke runs on a fresh instance, whose count starts over.
	if err := reg.Deliver(ctx, "fetcher", press(4)); err != nil {
		t.Fatal(err)
	}
	r.waitText("fetcher", "|ok:1")
}

// The panic traps at once on a warm server, so it is the first call to finish while its own view is still delivering
// the batch: the invokes behind it must already be queued to fail with it.
func TestFastCutOffFailsTheRestOfItsBatchAndTheNextInvokeReinstantiates(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")
	ctx := context.Background()

	if err := reg.Deliver(ctx, "fetcher", press(8)); err != nil {
		t.Fatal(err)
	}
	stopped := `|err:The server for "fetcher" stopped responding`
	r.waitText("fetcher", "msgs=ok:echo:shown"+strings.Repeat(stopped, 3))

	if err := reg.Deliver(ctx, "fetcher", press(4)); err != nil {
		t.Fatal(err)
	}
	r.waitText("fetcher", strings.Repeat(stopped, 3)+"|ok:1 ")
}

// A handler may keep the payload of a press for its next render, though the host frees the event's memory when
// on_event returns and reuses it for the next call.
func TestAViewKeepsAPressPayloadAcrossLaterEvents(t *testing.T) {
	r := newRig(t)
	r.fetcher("fetcher")
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")
	ctx := context.Background()

	if err := reg.Deliver(ctx, "fetcher", abi.Event{Kind: abi.EventPress, Handler: 9, Payload: []byte("AAAAAAAA")}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Deliver(ctx, "fetcher", abi.Event{Kind: abi.EventPress, Handler: 7, Payload: []byte("BBBBBBBB")}); err != nil {
		t.Fatal(err)
	}
	r.waitText("fetcher", "clicks=1 msgs=ok:echo:shown kept=AAAAAAAA")
}
