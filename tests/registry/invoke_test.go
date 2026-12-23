package registry_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/seed"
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

	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)

func main() {}

var (
	clicks int
	msgs   []string
	kept   []byte
)

func init() {
	widget.Render(render)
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

func render() view.Node {
	return view.Column(view.Text(fmt.Sprintf("clicks=%d msgs=%s kept=%s", clicks, strings.Join(msgs, "|"), kept)))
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
	if err := placeModule(r.workspace, seed.Set{}, id, "", source); err != nil {
		r.t.Fatal(err)
	}
}

func fetcherNoShown() string {
	return strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "", 1)
}

func fetcherCountShown() string {
	return strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, "clicks++", 1)
}

func fetcherFailShown() string {
	return strings.Replace(fetcherSource, `ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("fail", nil)`, 1)
}

func fetcherCaller() string {
	return strings.ReplaceAll(fetcherSource, "ctx.Invoke(", `ctx.InvokeExtension("backend", `)
}

func fetcherRenderPanic() string {
	return strings.Replace(fetcherSource, "func render() view.Node {", "func render() view.Node { if clicks > 0 { panic(\"render failed\") }", 1)
}

func fetcherMessagePanic() string {
	return strings.Replace(fetcherSource, "func onMessage(m widget.Message) {", "func onMessage(m widget.Message) { if clicks > 0 { panic(\"message failed\") }", 1)
}

// fetcherRenderInvalid renders, after a click, a tree that Finish accepts and the host's decoder refuses: an image with no bytes.
func fetcherRenderInvalid() string {
	return strings.Replace(fetcherSource, "func render() view.Node {", "func render() view.Node { if clicks > 0 { return view.Image(\"empty\", nil, 1, 1, 0, 0) }", 1)
}

func fetcherCountQueued() string {
	return strings.NewReplacer(
		`ctx.Invoke("echo", []byte("queued1"))`, `ctx.Invoke("count", nil)`,
		`ctx.Invoke("echo", []byte("queued2"))`, `ctx.Invoke("count", nil)`,
	).Replace(fetcherSource)
}

// TestFetcherVariantsChangeTheSource fails at once when a variant's replacement no longer matches the fetcher source,
// which would otherwise leave a failure test waiting on a view that never fails.
func TestFetcherVariantsChangeTheSource(t *testing.T) {
	for name, variant := range map[string]string{
		"no shown": fetcherNoShown(), "count shown": fetcherCountShown(), "fail shown": fetcherFailShown(),
		"caller": fetcherCaller(), "render panic": fetcherRenderPanic(), "message panic": fetcherMessagePanic(),
		"render invalid": fetcherRenderInvalid(), "count queued": fetcherCountQueued(),
	} {
		if variant == fetcherSource {
			t.Errorf("%s: the replacement matched nothing", name)
		}
	}
}

func fetcherServerHang() string {
	return strings.Replace(fetcherServer, `time.Sleep(300 * time.Millisecond); panic("action panic")`, `server.Log("action started"); for {}`, 1)
}

func fetcherServerBusy() string {
	return strings.Replace(fetcherServer, "time.Sleep(500 * time.Millisecond)", `server.Log("busy"); time.Sleep(time.Millisecond)`, 1)
}

func fetcherServerInitPanic() string {
	return strings.Replace(fetcherServer, "func init() {", "func init() { panic(\"server init failed\")", 1)
}

func batchCallerSource() string {
	batch := strings.Replace(fetcherCaller(), `ctx.InvokeExtension("backend", "echo", []byte("shown"))`, "", 1)
	batch = strings.Replace(batch, `ctx.InvokeExtension("backend", "panic", nil)`, `
		defer fmt.Println("batch ready")
		ctx.InvokeExtension("backend", "panic", nil)
		for i := 0; i < 4096; i++ {
			ctx.InvokeExtension("absent", "echo", nil)
		}`, 1)
	batch = strings.Replace(batch, "func onMessage(m widget.Message) {", `func onMessage(m widget.Message) {
	if strings.Contains(m.Err, "is not installed") {
		return
	}`, 1)
	batch = strings.Replace(batch, "kept=%s", "kept=%s replies=%d", 1)
	return strings.Replace(batch, `strings.Join(msgs, "|"), kept)`, `strings.Join(msgs, "|"), kept, len(msgs))`, 1)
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
			if w, ok := msg.(wire.WidgetStopped); ok && w.ExtensionID == id && want != "" {
				r.t.Fatalf("%s stopped while waiting for %q; saw %v", id, want, seen)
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
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
	r.start()

	// The first render has no data; shown invokes; the answer reaches on_message and the render after it carries it.
	r.waitText("fetcher", "clicks=0 msgs=ok:echo:shown")
}

func TestPressInvokesAndTheAnswerIsRenderedInPlace(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
	reg := r.start()
	r.waitText("fetcher", "msgs=ok:echo:shown")

	if err := reg.Deliver(context.Background(), "fetcher", press(1)); err != nil {
		t.Fatal(err)
	}
	r.waitText("fetcher", "msgs=ok:echo:shown|ok:echo:press")
}

func TestServerRunsOnItsOwnInstanceSoItsViewStillRenders(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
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
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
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
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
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

func TestBusySharedServerFailsTheWholeBatchOnCutOff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modFirst)
	r.install(modBatch)
	r.install(modBackendBusy)
	busy, release := make(chan struct{}), make(chan struct{})
	ctx := context.Background()
	reg, err := registry.Start(ctx, registry.Config{
		Deadlines: registryDeadlines(),
		Workspace: r.workspace,
		StateDir:  r.stateDir,
		Out:       r.srv,
		Log: logWriter(func(p []byte) (int, error) {
			switch {
			case strings.Contains(string(p), "extension backend: busy"):
				close(busy)
				select {
				case <-release:
				case <-time.After(hangGuard):
					t.Error("the second caller never released the busy server")
				}
			case strings.Contains(string(p), "batch ready"):
				close(release)
			}
			return len(p), nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reg.Close)
	r.waitText("first", "msgs=ok:echo:shown")
	if err := reg.Deliver(ctx, "first", press(5)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-busy:
	case <-time.After(hangGuard):
		t.Fatal("the shared server never started the first caller's action")
	}
	if err := reg.Deliver(ctx, "batch", press(8)); err != nil {
		t.Fatal(err)
	}
	seen := r.waitText("batch", "replies=3")
	line := texts(t, seen[len(seen)-1].(wire.WidgetTree).Tree)[0]
	stopped := `err:The server for "backend" stopped responding`
	want := "msgs=" + strings.Join([]string{stopped, stopped, stopped}, "|") + " kept= replies=3"
	if !strings.Contains(line, want) {
		t.Fatalf("batch answers = %q, want %q", line, want)
	}
	t.Logf("shared server batch rendered: %s", line)
	if err := reg.Deliver(ctx, "batch", press(4)); err != nil {
		t.Fatal(err)
	}
	seen = r.waitText("batch", stopped+"|ok:1 kept= replies=4")
	t.Logf("replacement server rendered: %s", texts(t, seen[len(seen)-1].(wire.WidgetTree).Tree)[0])
}

// A handler may keep the payload of a press for its next render, though the host frees the event's memory when
// on_event returns and reuses it for the next call.
func TestAViewKeepsAPressPayloadAcrossLaterEvents(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modFetcher)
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
