package registry_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/registry"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/core/wireserver"
	"github.com/vicolby/daddy-menu/sdk"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/tests/wireclient"
)

// hangGuard only fails a test that would otherwise hang; no test waits for it to pass.
var hangGuard = 5 * time.Minute
var wasmCallGuard = time.Second

func registryDeadlines() map[string]exthost.Deadline {
	table := exthost.DefaultDeadlines()
	for name, deadline := range table {
		if name != exthost.Action {
			deadline.Hard = wasmCallGuard
			table[name] = deadline
		}
	}
	return table
}

// widgetSource is a view module whose one text node says %s.
const widgetSource = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	tree, err := view.Finish(view.Column(view.Text(%q)))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

const brokenSource = "package main\n\nfunc main() { undefinedName() }\n"

// emptyMainSource builds and instantiates, and has no render export.
const emptyMainSource = "package main\n\nfunc main() {}\n"

// viewUndefinedSource is a view that does not compile.
const viewUndefinedSource = "package main\nfunc main() { viewUndefined() }\n"

type rig struct {
	t         *testing.T
	scratch   string
	workspace string
	stateDir  string
	// sdkDir is where the SDK source is: in the state directory, beside the workspace, as the core keeps it.
	sdkDir   string
	srv      *wireserver.Server
	client   *wireclient.Client
	received chan any
}

// prebuiltModules is the module cache TestMain builds once, before any test runs.
// newRig copies it into the test state directory. Nothing a test builds is written back.
var prebuiltModules string

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	scratch, err := os.MkdirTemp("", "dm-prebuilt")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(scratch)
	// Wazero v1.12.0 discovers its version lazily without synchronization. Initialize its cache before the parallel
	// rigs create theirs, so a race in dependency initialization does not obscure races in the registry under test.
	cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(scratch, "wazero"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := cache.Close(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	started := time.Now()
	if err := prebuildSeeded(scratch); err != nil {
		fmt.Fprintln(os.Stderr, "prebuild seeded extensions:", err)
		return 1
	}
	elapsed := time.Since(started)
	// A whole fixture build sizes the hang guard; the average fixture build
	// supplies scheduling headroom for functional Wasm calls.
	hangGuard = max(hangGuard, 4*elapsed)
	wasmCallGuard = max(wasmCallGuard, elapsed/time.Duration(max(1, len(moduleFixtures))))
	prebuiltModules = filepath.Join(scratch, "state", "cache", "modules")
	return m.Run()
}

// prebuildSeeded builds every fixed fixture, so each test's cache can start from the result.
// The module hash covers where the workspace and the SDK sit relative to each other, so each worker lays them out as a rig
// does: the workspace as extensions/ and the SDK as state/sdk under one root.
func prebuildSeeded(scratch string) error {
	return prebuildFixtures(filepath.Join(scratch, "state"))
}

// sdkSeeded seeds the SDK source into dir.
func sdkSeeded(dir string) error {
	set, err := seed.SDK()
	if err != nil {
		return err
	}
	_, err = seed.Seed(dir, set)
	return err
}

// prebuildFixtures builds moduleFixtures into the module cache of stateDir. Each worker has its own workspace, so fixture trees cannot leak into each other.
func prebuildFixtures(stateDir string) error {
	if len(moduleFixtures) == 0 {
		return nil
	}
	n := min(4, runtime.GOMAXPROCS(0), len(moduleFixtures))
	root, err := os.MkdirTemp("", "dm-fixture")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	jobs := make(chan moduleFixture)
	errs := make(chan error, len(moduleFixtures))
	var wg sync.WaitGroup
	for i := range n {
		worker := filepath.Join(root, strconv.Itoa(i))
		sdkDir := filepath.Join(worker, "state", "sdk")
		if err := sdkSeeded(sdkDir); err != nil {
			return err
		}
		b := builder.New(stateDir, builder.WithSDK(sdkDir))
		wg.Add(1)
		go func(ws, sdkDir string) {
			defer wg.Done()
			for m := range jobs {
				if err := prebuildFixture(ws, sdkDir, b, m); err != nil {
					errs <- err
				}
			}
		}(filepath.Join(worker, "extensions"), sdkDir)
	}
	for _, m := range moduleFixtures {
		jobs <- m
	}
	close(jobs)
	wg.Wait()
	close(errs)
	var joined []error
	for err := range errs {
		joined = append(joined, err)
	}
	return errors.Join(joined...)
}

// prebuildFixture writes m into workspace and builds each side that compiles.
// A broken side is still written when its sibling compiles, because the sibling's hash covers it.
func prebuildFixture(workspace, sdkDir string, b *builder.Builder, m moduleFixture) error {
	dir := filepath.Join(workspace, m.id)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := placeModule(workspace, sdkDir, m.id, m.view, m.server); err != nil {
		return err
	}
	built := false
	if compilable(m.view) {
		if _, err := b.Build(context.Background(), filepath.Join(dir, "view")); err != nil {
			return fmt.Errorf("%s view: %w", m.id, err)
		}
		built = true
	}
	if compilable(m.server) {
		if _, err := b.Build(context.Background(), filepath.Join(dir, "server")); err != nil {
			return fmt.Errorf("%s server: %w", m.id, err)
		}
		built = true
	}
	if !built {
		return fmt.Errorf("%s: fixture has no compilable module", m.id)
	}
	return nil
}

// compilable reports whether source is a module TestMain should build.
// Empty and the broken sources tests use for failure cases are not.
func compilable(source string) bool {
	switch source {
	case "", brokenSource, viewUndefinedSource:
		return false
	default:
		return true
	}
}

// seedModuleCache copies the package's prebuilt modules into dir, a state directory's module cache.
func seedModuleCache(t *testing.T, dir string) {
	t.Helper()
	if err := copyModules(prebuiltModules, dir); err != nil {
		t.Fatal(err)
	}
}

// copyModules copies every module in src that dst does not hold.
func copyModules(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".wasm") {
			continue
		}
		to := filepath.Join(dst, e.Name())
		if _, err := os.Stat(to); err == nil {
			continue
		}
		wasm, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dst, ".tmp-")
		if err != nil {
			return err
		}
		_, werr := tmp.Write(wasm)
		if cerr := tmp.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Rename(tmp.Name(), to)
		}
		if werr != nil {
			os.Remove(tmp.Name())
			return werr
		}
	}
	return nil
}

// newRig is newRigWith a state directory whose module cache starts from the package's prebuilt modules.
// A test that watches, blocks, or cancels the compiler uses newBuildRig, so every module it starts is compiled for real.
// A broken source is never cached, so a build failure test compiles its broken module for real either way.
func newRig(t *testing.T) *rig { return newRigWith(t, true) }

// newBuildRig is newRigWith an empty module cache.
func newBuildRig(t *testing.T) *rig { return newRigWith(t, false) }

// newRigWith seeds a temp workspace and connects a wire test client to a server.
func newRigWith(t *testing.T, prebuilt bool) *rig {
	t.Helper()
	scratch, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(scratch) })
	r := &rig{t: t, scratch: scratch, workspace: filepath.Join(scratch, "extensions"), stateDir: filepath.Join(scratch, "state"), received: make(chan any, 64)}
	r.sdkDir = statedir.SDK(r.stateDir)
	if err := sdkSeeded(r.sdkDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(r.workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if prebuilt {
		seedModuleCache(t, filepath.Join(r.stateDir, "cache", "modules"))
	}
	r.connect()
	return r
}

// connect dials a fresh server and client, replacing any earlier pair.
func (r *rig) connect() {
	t := r.t
	t.Helper()
	sock := filepath.Join(r.scratch, "s")
	os.Remove(sock)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan *wireserver.Server, 1)
	go func() {
		srv, err := wireserver.Serve(context.Background(), ln)
		if err != nil {
			t.Error(err)
		}
		served <- srv
	}()
	client, err := wireclient.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if _, err := client.Handshake(wireclient.Current()); err != nil {
		t.Fatal(err)
	}
	r.srv = <-served
	if r.srv == nil {
		t.FailNow()
	}
	t.Cleanup(func() { r.srv.Close() })
	r.client = client
	received := make(chan any, 64)
	r.received = received
	go func() {
		for {
			msg, err := client.Receive()
			if err != nil {
				close(received)
				return
			}
			received <- msg
		}
	}()
}

// extension writes a view module for extension id, with the go.mod the instructions teach.
func (r *rig) extension(id, source string) {
	r.t.Helper()
	if err := placeModule(r.workspace, r.sdkDir, id, source, ""); err != nil {
		r.t.Fatal(err)
	}
}

// install writes the view and server files of one shared fixture.
func (r *rig) install(m moduleFixture) {
	r.t.Helper()
	if err := placeModule(r.workspace, r.sdkDir, m.id, m.view, m.server); err != nil {
		r.t.Fatal(err)
	}
}

// placeModule writes the extension files tests and the prebuild both hash.
// An empty view or server is left unwritten. A non-empty view also writes the extension go.mod.
func placeModule(workspace, sdkDir, id, view, server string) error {
	if view != "" {
		if err := os.MkdirAll(filepath.Join(workspace, id, "view"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(workspace, id, "go.mod"), []byte(extensionGoMod(sdkDir, id)), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(workspace, id, "view", "main.go"), []byte(view), 0o644); err != nil {
			return err
		}
	}
	if server != "" {
		if err := os.MkdirAll(filepath.Join(workspace, id, "server"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(workspace, id, "server", "main.go"), []byte(server), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// extensionGoMod is the go.mod the workspace instructions teach, for extension id and the SDK in sdkDir.
func extensionGoMod(sdkDir, id string) string {
	return "module " + id + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => " + sdkDir + "\n"
}

func widgetText(text string) string { return fmt.Sprintf(widgetSource, text) }

func (r *rig) widget(id, text string) { r.extension(id, widgetText(text)) }

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) start() *registry.Registry {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: r.srv, Log: os.Stderr})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(reg.Close)
	reg.Settle()
	return reg
}

// sentinel is a message no registry sends, so everything before it on the wire was the registry's.
var sentinel = wire.Visibility{Visible: true}

// drain returns everything the client receives up to the sentinel.
func (r *rig) drain() []any {
	r.t.Helper()
	if err := r.srv.Send(sentinel); err != nil {
		r.t.Fatal(err)
	}
	var got []any
	timeout := time.After(hangGuard)
	for {
		select {
		case msg, ok := <-r.received:
			if !ok {
				r.t.Fatal("wire closed before the sentinel")
			}
			if msg == any(sentinel) {
				return got
			}
			got = append(got, msg)
		case <-timeout:
			r.t.Fatal("timed out waiting for the sentinel")
		}
	}
}

// trees returns the received trees by extension id and fails on a second tree for one id.
func trees(t *testing.T, msgs []any) map[string]wire.WidgetTree {
	t.Helper()
	out := map[string]wire.WidgetTree{}
	for _, m := range msgs {
		if w, ok := m.(wire.WidgetTree); ok {
			if _, dup := out[w.ExtensionID]; dup {
				t.Fatalf("two trees for %s", w.ExtensionID)
			}
			out[w.ExtensionID] = w
		}
	}
	return out
}

func list(t *testing.T, msgs []any) []string {
	t.Helper()
	var ids []string
	n := 0
	for _, m := range msgs {
		if l, ok := m.(wire.WidgetList); ok {
			n++
			ids = nil
			for _, w := range l.Widgets {
				ids = append(ids, w.ExtensionID)
			}
		}
	}
	if n != 1 {
		t.Fatalf("got %d widget lists, want 1", n)
	}
	return ids
}

// texts returns every string a tree's nodes carry.
func texts(t *testing.T, raw []byte) []string {
	t.Helper()
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatalf("tree does not decode: %v", err)
	}
	var out []string
	for _, n := range tree.Nodes {
		for _, p := range n.Props {
			if p.Type == abi.TypeString {
				out = append(out, p.Str)
			}
		}
	}
	return out
}

// moduleFixture is one extension tree a newRig test installs.
// view and server are the main.go contents; an empty string means that file is absent.
type moduleFixture struct {
	id     string
	view   string
	server string
}

// The named fixtures are the rows of moduleFixtures. Tests install these values, and TestMain builds them.
var (
	modCounter              = moduleFixture{id: "counter", view: counterSource}
	modLaterCounter         = moduleFixture{id: "later", view: counterSource}
	modAlphaCounter         = moduleFixture{id: "alpha", view: counterSource}
	modBetaCounter          = moduleFixture{id: "beta", view: counterSource}
	modSibling              = moduleFixture{id: "sibling", view: counterSource}
	modRunning              = moduleFixture{id: "running", view: counterSource}
	modCounterV1            = moduleFixture{id: "counter", view: counterV2("v1")}
	modCounterV2            = moduleFixture{id: "counter", view: counterV2("v2")}
	modCounterV3            = moduleFixture{id: "counter", view: counterV2("v3")}
	modOneV1                = moduleFixture{id: "one", view: counterV2("v1")}
	modOneV2                = moduleFixture{id: "one", view: counterV2("v2")}
	modTwoV1                = moduleFixture{id: "two", view: counterV2("v1")}
	modLateV1               = moduleFixture{id: "late", view: counterV2("v1")}
	modFreshCounter         = moduleFixture{id: "fresh", view: counterV2("new")}
	modCounterEmpty         = moduleFixture{id: "counter", view: emptyMainSource}
	modMute                 = moduleFixture{id: "mute", view: emptyMainSource}
	modZuluLast             = moduleFixture{id: "zulu", view: widgetText("last")}
	modAlphaFirst           = moduleFixture{id: "alpha", view: widgetText("first")}
	modAlphaOne             = moduleFixture{id: "alpha", view: widgetText("one")}
	modGood                 = moduleFixture{id: "good", view: widgetText("fine")}
	modPlain                = moduleFixture{id: "plain", view: widgetText("no handlers")}
	modBetaSecond           = moduleFixture{id: "beta", view: widgetText("second")}
	modBetaTwo              = moduleFixture{id: "beta", view: widgetText("two")}
	modFreshWidget          = moduleFixture{id: "fresh", view: widgetText("fresh")}
	modLaterWidget          = moduleFixture{id: "later", view: widgetText("later")}
	modFeedValue            = moduleFixture{id: "feed", view: widgetText("value")}
	modFeedNewValue         = moduleFixture{id: "feed", view: widgetText("new value")}
	modSpinner              = moduleFixture{id: "spinner", view: cutOffSource}
	modTrap                 = moduleFixture{id: "trap", view: panicSource}
	modHung                 = moduleFixture{id: "hung", view: hungShownSource}
	modLonely               = moduleFixture{id: "lonely", view: fetcherSource}
	modFetcher              = moduleFixture{id: "fetcher", view: fetcherSource, server: fetcherServer}
	modRaw                  = moduleFixture{id: "raw", view: rawViewSource, server: fetcherServer}
	modFailing              = moduleFixture{id: "failing", view: fetcherFailShown(), server: fetcherServer}
	modCaller               = moduleFixture{id: "caller", view: fetcherCaller()}
	modFirst                = moduleFixture{id: "first", view: fetcherCaller()}
	modBatch                = moduleFixture{id: "batch", view: batchCallerSource()}
	modBackendHang          = moduleFixture{id: "backend", view: widgetText("server owner"), server: fetcherServerHang()}
	modBackendBusy          = moduleFixture{id: "backend", view: widgetText("server owner"), server: fetcherServerBusy()}
	modFeed                 = moduleFixture{id: "feed", view: fetcherSource, server: fetcherServer}
	modFeedV2               = moduleFixture{id: "feed", view: fetcherSource, server: fetcherServerV2()}
	modFeedNoShown          = moduleFixture{id: "feed", view: fetcherNoShown(), server: fetcherServer}
	modFeedNoShownV2        = moduleFixture{id: "feed", view: fetcherNoShown(), server: fetcherServerV2()}
	modFeedNoShownBroken    = moduleFixture{id: "feed", view: fetcherNoShown(), server: brokenSource}
	modFeedCountShownBroken = moduleFixture{id: "feed", view: fetcherCountShown(), server: brokenSource}
	modFeedCountShownPanic  = moduleFixture{id: "feed", view: fetcherCountShown(), server: fetcherServerInitPanic()}
	modFeedCountShownV2     = moduleFixture{id: "feed", view: fetcherCountShown(), server: fetcherServerV2()}
	modFeedRenderPanic      = moduleFixture{id: "feed", view: fetcherRenderPanic(), server: fetcherServer}
	modFeedRenderPanicV2    = moduleFixture{id: "feed", view: fetcherRenderPanic(), server: fetcherServerV2()}
	modFeedMessagePanic     = moduleFixture{id: "feed", view: fetcherMessagePanic(), server: fetcherServer}
	modFeedMessagePanicV2   = moduleFixture{id: "feed", view: fetcherMessagePanic(), server: fetcherServerV2()}
	modFeedRenderInvalid    = moduleFixture{id: "feed", view: fetcherRenderInvalid(), server: fetcherServer}
	modFeedRenderInvalidV2  = moduleFixture{id: "feed", view: fetcherRenderInvalid(), server: fetcherServerV2()}
	modFeedViewUndefinedV2  = moduleFixture{id: "feed", view: viewUndefinedSource, server: fetcherServerV2()}
	modFeedBrokenServer     = moduleFixture{id: "feed", view: fetcherSource, server: brokenSource}
	modBrokenServer         = moduleFixture{id: "broken", view: fetcherSource, server: brokenSource}
	modFeedCountQueuedV2    = moduleFixture{id: "feed", view: fetcherCountQueued(), server: fetcherServerV2()}
	modFragile              = moduleFixture{id: "fragile", view: fragileSource()}
	modRecorder             = moduleFixture{id: "recorder", view: recorderSource}
)

// moduleFixtures is the fixed extension trees newRig tests install, built once by TestMain.
// The extension id is part of the cache hash, so one source under two ids is two rows.
// A broken source is not built; it is listed only when a sibling module that does compile must hash it.
var moduleFixtures = []moduleFixture{
	modCounter,
	modLaterCounter,
	modAlphaCounter,
	modBetaCounter,
	modSibling,
	modRunning,
	modCounterV1,
	modCounterV2,
	modCounterV3,
	modOneV1,
	modOneV2,
	modTwoV1,
	modLateV1,
	modFreshCounter,
	modCounterEmpty,
	modMute,
	modZuluLast,
	modAlphaFirst,
	modAlphaOne,
	modGood,
	modPlain,
	modBetaSecond,
	modBetaTwo,
	modFreshWidget,
	modLaterWidget,
	modFeedValue,
	modFeedNewValue,
	modSpinner,
	modTrap,
	modHung,
	modLonely,
	modFetcher,
	modRaw,
	modFailing,
	modCaller,
	modFirst,
	modBatch,
	modBackendHang,
	modBackendBusy,
	modFeed,
	modFeedV2,
	modFeedNoShown,
	modFeedNoShownV2,
	modFeedNoShownBroken,
	modFeedCountShownBroken,
	modFeedCountShownPanic,
	modFeedCountShownV2,
	modFeedRenderPanic,
	modFeedRenderPanicV2,
	modFeedMessagePanic,
	modFeedMessagePanicV2,
	modFeedRenderInvalid,
	modFeedRenderInvalidV2,
	modFeedViewUndefinedV2,
	modFeedBrokenServer,
	modBrokenServer,
	modFeedCountQueuedV2,
	modFragile,
	modRecorder,
}

func TestLaunchRenderSendsEveryFirstTreeBeforeAnyInput(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modZuluLast)
	r.install(modAlphaFirst)
	r.start()

	got := r.drain()
	if ids := list(t, got); !slices.Equal(ids, []string{"alpha", "zulu"}) {
		t.Fatalf("widget list %v, want ordered by extension id", ids)
	}
	if _, ok := got[0].(wire.WidgetList); !ok {
		t.Fatalf("first message is %T, want the widget list", got[0])
	}
	byID := trees(t, got)
	for id, text := range map[string]string{"alpha": "first", "zulu": "last"} {
		w, ok := byID[id]
		if !ok {
			t.Fatalf("no tree for %s", id)
		}
		if !slices.Contains(texts(t, w.Tree), text) {
			t.Fatalf("%s tree %v lacks %q", id, texts(t, w.Tree), text)
		}
	}
}

func TestBuildFailureIsAnErrorCardWithSanitizedReason(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modGood)
	r.extension("broken", brokenSource)
	r.start()

	got := r.drain()
	byID := trees(t, got)
	if len(byID) != 2 {
		t.Fatalf("got trees for %d widgets, want 2", len(byID))
	}
	card := strings.Join(texts(t, byID["broken"].Tree), "\n")
	if !strings.Contains(card, "undefinedName") {
		t.Fatalf("error card lacks the compiler's reason:\n%s", card)
	}
	if strings.Contains(card, r.scratch) {
		t.Fatalf("error card leaks a path:\n%s", card)
	}
	if !slices.Contains(texts(t, byID["good"].Tree), "fine") {
		t.Fatal("a failing widget stopped the others")
	}
}

func TestInstantiateFailureIsAnErrorCard(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// A module that builds but has no render export cannot render.
	r.install(modMute)
	r.start()

	byID := trees(t, r.drain())
	card := strings.Join(texts(t, byID["mute"].Tree), "\n")
	if card == "" || strings.Contains(card, r.scratch) {
		t.Fatalf("error card %q", card)
	}
}

func TestRestartResendsEveryTree(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modAlphaFirst)
	r.install(modBetaSecond)
	reg := r.start()
	first := trees(t, r.drain())
	reg.Close()

	r.connect()
	r.start()
	again := r.drain()
	second := trees(t, again)
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("launch sent %d trees and restart sent %d, want 2 each", len(first), len(second))
	}
	for id, w := range first {
		if string(second[id].Tree) != string(w.Tree) {
			t.Fatalf("%s tree changed across restart", id)
		}
	}
	list(t, again)
}

func TestUnchangedTreeIsNotResent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modAlphaOne)
	r.install(modBetaTwo)
	reg := r.start()
	first := trees(t, r.drain())
	for _, id := range []string{"alpha", "beta"} {
		t.Logf("initial widget_tree id=%s text=%q", id, texts(t, first[id].Tree))
	}

	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("unchanged workspace sent %v", got)
	}
	t.Log("wire after unchanged workspace sync: sentinel only, no widget messages")
}

func TestUnchangedErrorCardIsNotResent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.extension("broken", brokenSource)
	reg := r.start()
	first := trees(t, r.drain())
	t.Logf("initial broken widget tree: %q", texts(t, first["broken"].Tree))

	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("unchanged error card sent %v", got)
	}
	t.Log("wire after unchanged error card sync: sentinel only, no widget messages")
}

func TestMissingAndEmptyWorkspaceSendOnlyOneEmptyList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if err := os.RemoveAll(r.workspace); err != nil {
		t.Fatal(err)
	}
	reg := r.start()
	got := r.drain()
	if len(got) != 1 || len(list(t, got)) != 0 {
		t.Fatalf("missing workspace sent %v, want one empty list", got)
	}
	t.Log("missing workspace wire: widget_list [], no widget trees")
	if err := os.MkdirAll(r.workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("empty workspace sent %v, want no changes", got)
	}
	t.Log("empty workspace sync wire: sentinel only, no widget messages")
}

func TestRemovalIsReported(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modAlphaOne)
	r.install(modBetaTwo)
	reg := r.start()
	r.drain()

	if err := os.RemoveAll(filepath.Join(r.workspace, "beta")); err != nil {
		t.Fatal(err)
	}
	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	if len(got) != 2 {
		t.Fatalf("removal sent %v", got)
	}
	if got[0] != any(wire.WidgetRemoved{ExtensionID: "beta"}) {
		t.Fatalf("first message %v, want the removal", got[0])
	}
	if ids := list(t, got[1:]); !slices.Equal(ids, []string{"alpha"}) {
		t.Fatalf("widget list %v", ids)
	}
	t.Log("wire after removing beta: widget_removed beta, widget_list [alpha], no unchanged trees")
}

type senderFunc func(any) error

func (f senderFunc) Send(msg any) error { return f(msg) }

func TestReadyTreeBypassesBlockedBuildsAndSendFailureCancelsThem(t *testing.T) {
	r := newBuildRig(t)
	r.widget("zulu", "ready")
	for i := range 5 {
		r.extension(fmt.Sprintf("alpha%d", i), brokenSource)
	}
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(r.scratch, "bin")
	started := filepath.Join(r.scratch, "build-started")
	write(t, filepath.Join(bin, "tinygo"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = build ]; then
	case "$PWD" in
		*/alpha[01]/view)
			: > "$DM_BLOCKED_BUILD"
			exec sleep 300
			;;
	esac
fi
exec %q "$@"
`, tinygo))
	if err := os.Chmod(filepath.Join(bin, "tinygo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DM_BLOCKED_BUILD", started)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sendErr := errors.New("tree send failed")
	failed := make(chan struct{})
	done := make(chan error, 1)
	out := senderFunc(func(msg any) error {
		if tree, ok := msg.(wire.WidgetTree); !ok || tree.ExtensionID != "zulu" {
			return r.srv.Send(msg)
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := os.Stat(started); err == nil {
				close(failed)
				return sendErr
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	})
	go func() {
		reg, err := registry.Start(ctx, registry.Config{Deadlines: registryDeadlines(), Workspace: r.workspace, StateDir: r.stateDir, Out: out})
		if reg != nil {
			reg.Close()
		}
		done <- err
	}()
	select {
	case <-failed:
	case err := <-done:
		if !errors.Is(err, sendErr) {
			t.Fatalf("Start returned before sending the ready tree: %v", err)
		}
		return
	case <-ctx.Done():
		<-done
		t.Fatal("no tree reached the sender")
	}
	select {
	case err := <-done:
		if !errors.Is(err, sendErr) {
			t.Fatalf("Start error = %v, want %v", err, sendErr)
		}
	case <-time.After(5 * time.Second):
		cancel()
		<-done
		t.Fatal("Start did not cancel outstanding builds after send failure")
	}
}

func TestErrorCardKeepsPathsThatOnlySharePrefixWithKnownDirectories(t *testing.T) {
	r := newRig(t)
	home := filepath.Join(r.scratch, "home")
	t.Setenv("HOME", home)
	siblings := map[string]string{"workspace": r.workspace + "x", "home": home + "x", "state": r.stateDir + "x"}
	for id, sibling := range siblings {
		r.extension(id, "package main\n\nimport _ \""+sibling+"/pkg\"\n\nfunc main() {}\n")
	}
	r.start()

	byID := trees(t, r.drain())
	for id, sibling := range siblings {
		card := strings.Join(texts(t, byID[id].Tree), "\n")
		if !strings.Contains(card, sibling+"/pkg") {
			t.Fatalf("%s: error card rewrote the sibling path %s:\n%s", id, sibling, card)
		}
		t.Logf("%s compiler error card preserves sibling path: %q", id, card)
	}
}

func TestErrorCardSanitizesPathsAtDirectoryBoundaries(t *testing.T) {
	r := newRig(t)
	home := filepath.Join(r.scratch, "home")
	t.Setenv("HOME", home)
	paths := map[string]string{"workspace": r.workspace, "home": home, "state": r.stateDir}
	for id, path := range paths {
		r.extension(id, "package main\nimport _ "+strconv.Quote(path+"/private")+"\nfunc main() {}\n")
	}
	r.start()

	byID := trees(t, r.drain())
	for id, path := range paths {
		card := strings.Join(texts(t, byID[id].Tree), "\n")
		want := `"private"`
		if id == "home" {
			want = `"~/private"`
		}
		if !strings.Contains(card, want) || strings.Contains(card, path+"/private") {
			t.Fatalf("%s: unexpected error card %q, want %q", id, card, want)
		}
		t.Logf("%s error card rewrites path at directory boundary: %q", id, card)
	}
}

// cutOffSource renders once, then spins on every later render until the host cuts it off.
const cutOffSource = `package main

import (
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

var out []byte
var renders int

//go:wasmexport render
func render(ptr, n uint32) uint64 {
	renders++
	for renders > 1 {
	}
	tree, err := view.Finish(view.Column(view.Text("alive")))
	if err != nil {
		panic(err)
	}
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

const panicSource = `package main

import "github.com/vicolby/daddy-menu/sdk/abi"

var _ = abi.ABIMajor

func main() {}

//go:wasmexport render
func render(ptr, n uint32) uint64 { panic("no") }
`

func TestCutOffWidgetIsReportedStoppedAndRecoversWithItsNextShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modSpinner)
	reg := r.start()
	first := trees(t, r.drain())
	if _, ok := first["spinner"]; !ok {
		t.Fatal("no first tree for spinner")
	}

	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := r.drain()
	if len(got) != 1 || got[0] != any(wire.WidgetStopped{ExtensionID: "spinner"}) {
		t.Fatalf("after the cut-off sync sent %v, want only a stopped message for spinner", got)
	}

	if err := reg.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.drain(); len(got) != 0 {
		t.Fatalf("a sync restarted the cut-off widget: %v", got)
	}
	reg.Shown(context.Background())
	reg.Settle()
	again := trees(t, r.drain())
	if !slices.Equal(texts(t, again["spinner"].Tree), texts(t, first["spinner"].Tree)) {
		t.Fatalf("recovered tree %v differs from the first %v", texts(t, again["spinner"].Tree), texts(t, first["spinner"].Tree))
	}
}

func TestWidgetThatTrapsAtLaunchIsReportedStopped(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.install(modTrap)
	r.start()
	var stopped []any
	for _, m := range r.drain() {
		switch w := m.(type) {
		case wire.WidgetStopped:
			stopped = append(stopped, m)
		case wire.WidgetTree:
			if w.ExtensionID == "trap" {
				t.Fatalf("a trapped widget sent a tree: %v", w)
			}
		}
	}
	if len(stopped) != 1 || stopped[0] != any(wire.WidgetStopped{ExtensionID: "trap"}) {
		t.Fatalf("stopped messages = %v, want one for trap", stopped)
	}
}
