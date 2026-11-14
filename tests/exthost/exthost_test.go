package exthost_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

var (
	fixtureDir string
	buildOnce  sync.Map
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "exthost-fixtures-")
	if err != nil {
		panic(err)
	}
	fixtureDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fixture builds testdata/<name> the way the builder builds a module, once per test run.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	once, _ := buildOnce.LoadOrStore(name, &sync.Once{})
	out := filepath.Join(fixtureDir, name+".wasm")
	var buildErr error
	once.(*sync.Once).Do(func() {
		cmd := exec.Command("tinygo", "build", "-target=wasip1", "-buildmode=c-shared", "-no-debug", "-o", out, "./testdata/"+name)
		if output, err := cmd.CombinedOutput(); err != nil {
			buildErr = errors.New(string(output))
		}
	})
	if buildErr != nil {
		t.Fatalf("tinygo build %s: %v", name, buildErr)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("fixture %s was not built: %v", name, err)
	}
	return wasm
}

// logSink collects extension log output.
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) write(stream exthost.Stream, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	prefix := map[exthost.Stream]string{exthost.Stdout: "out: ", exthost.Stderr: "err: ", exthost.HostLog: "log: "}[stream]
	l.lines = append(l.lines, prefix+string(p))
}

func (l *logSink) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "")
}

// newHost returns a host over a fresh state directory, with deadlines wide enough for a loaded CI machine
// unless the test shrinks them.
func newHost(t *testing.T, cfg exthost.Config) (*exthost.Host, string) {
	t.Helper()
	stateDir := t.TempDir()
	return hostIn(t, stateDir, cfg), stateDir
}

func hostIn(t *testing.T, stateDir string, cfg exthost.Config) *exthost.Host {
	t.Helper()
	h, err := exthost.New(context.Background(), stateDir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	return h
}

// deadlines is the default table with every entry point's hard deadline set to hard and no soft deadline.
func deadlines(hard time.Duration) map[string]exthost.Deadline {
	table := exthost.DefaultDeadlines()
	for name := range table {
		table[name] = exthost.Deadline{Hard: hard}
	}
	return table
}

func load(t *testing.T, h *exthost.Host, name string, opts ...exthost.LoadOption) *exthost.Instance {
	t.Helper()
	in, err := h.Load(context.Background(), fixture(t, name), exthost.KindView, opts...)
	if err != nil {
		t.Fatalf("Load(%s): %v", name, err)
	}
	t.Cleanup(func() { in.Close(context.Background()) })
	return in
}

func asCutOff(t *testing.T, err error) *exthost.CutOff {
	t.Helper()
	var cut *exthost.CutOff
	if !errors.As(err, &cut) {
		t.Fatalf("error = %v (%T), want *exthost.CutOff", err, err)
	}
	return cut
}

func TestRenderReturnsTreeThatDecodes(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")

	res, err := in.Call(context.Background(), exthost.Render, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(res.Output)
	if err != nil {
		t.Fatalf("decode %d output bytes: %v", len(res.Output), err)
	}
	if len(tree.Nodes) != 4 {
		t.Fatalf("tree has %d nodes, want 4 (column, text, button, progress)", len(tree.Nodes))
	}
	// An unchanged instance keeps serving.
	if _, err := in.Call(context.Background(), exthost.Render, nil); err != nil {
		t.Fatalf("second render: %v", err)
	}
}

func TestInputReachesTheModuleAndOutputIsCopiedOut(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")

	first, err := in.Call(context.Background(), exthost.OnEvent, []byte("tap"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := in.Call(context.Background(), exthost.OnEvent, []byte("press"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Output, []byte{1, 't', 'a', 'p'}) || !bytes.Equal(second.Output, []byte{2, 'p', 'r', 'e', 's', 's'}) {
		t.Fatalf("outputs = %q, %q; the first must survive the second call", first.Output, second.Output)
	}
}

func TestUnknownABIMajorIsRefusedBeforeInstantiation(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	// The module hangs in init, so only a refusal that precedes instantiation returns promptly with an ABI error.
	_, err := h.Load(context.Background(), fixture(t, "unknownabi"), exthost.KindView)
	var abiErr *exthost.ABIError
	if !errors.As(err, &abiErr) {
		t.Fatalf("Load error = %v (%T), want *exthost.ABIError", err, err)
	}
	if !abiErr.Recorded || abiErr.Major != 9 || abiErr.Minor != 0 {
		t.Fatalf("recorded version = %d.%d (recorded %v), want 9.0", abiErr.Major, abiErr.Minor, abiErr.Recorded)
	}
	want := "module was built against ABI 9.0, but this app speaks ABI 1.x; rebuild it against the current SDK"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}

func TestModuleWithoutABIVersionIsRefused(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	_, err := h.Load(context.Background(), fixture(t, "noabi"), exthost.KindView)
	var abiErr *exthost.ABIError
	if !errors.As(err, &abiErr) || abiErr.Recorded {
		t.Fatalf("Load error = %v, want *exthost.ABIError with no recorded version", err)
	}
}

func TestMarkerNameMatchesTheSDKVersion(t *testing.T) {
	if got := abi.MarkerName(abi.ABIMajor, abi.ABIMinor); got != "dm_abi_1_0" {
		// marker_wasip1.go spells the export as a literal; the view fixture loading below proves it matches the SDK.
		t.Fatalf("MarkerName = %q, want dm_abi_1_0, the literal in sdk/abi/marker_wasip1.go", got)
	}
	major, minor, ok := abi.ParseMarker("dm_abi_1_0")
	if !ok || major != 1 || minor != 0 {
		t.Fatalf("ParseMarker = %d.%d, %v", major, minor, ok)
	}
	for _, bad := range []string{"dm_abi_", "dm_abi_1", "dm_abi_a_0", "dm_abi_01_0", "dm_abi_1_0_0", "dm_abi_70000_0", "render"} {
		if _, _, ok := abi.ParseMarker(bad); ok {
			t.Errorf("ParseMarker(%q) accepted", bad)
		}
	}
	h, _ := newHost(t, exthost.Config{})
	load(t, h, "view")
}

func TestHardDeadlineCutsOffATightLoop(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(50 * time.Millisecond)})
	in := load(t, h, "view")

	start := time.Now()
	_, err := in.Call(context.Background(), exthost.RenderSettings, nil)
	cut := asCutOff(t, err)
	if cut.Reason != exthost.ReasonDeadline || cut.Limit != 50*time.Millisecond || cut.Dropped {
		t.Fatalf("cut-off = %+v, want a deadline cut-off at 50ms", cut)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a tight loop took %v to cut off", elapsed)
	}
	assertClosed(t, in)
}

// assertClosed checks that a cut-off instance refuses every later call with a dropped cut-off.
func assertClosed(t *testing.T, in *exthost.Instance) {
	t.Helper()
	_, err := in.Call(context.Background(), exthost.Render, nil)
	cut := asCutOff(t, err)
	if !cut.Dropped {
		t.Fatalf("call on a cut-off instance = %+v, want a dropped call", cut)
	}
}

func TestTrapIsACutOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	sink := &logSink{}
	in := load(t, h, "view", exthost.WithLog(sink.write))

	_, err := in.Call(context.Background(), exthost.Snapshot, nil)
	cut := asCutOff(t, err)
	if cut.Reason != exthost.ReasonTrap || cut.Dropped {
		t.Fatalf("cut-off = %+v, want a trap", cut)
	}
	// TinyGo writes panic text to stdout.
	if !strings.Contains(sink.text(), "panic: assignment to entry in nil map") {
		t.Fatalf("the panic message did not reach the extension log: %q", sink.text())
	}
	assertClosed(t, in)
}

func TestMemoryCapIsACutOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(5 * time.Second), MemoryPages: 128})
	in := load(t, h, "view")

	_, err := in.Call(context.Background(), exthost.Restore, nil)
	cut := asCutOff(t, err)
	if cut.Reason != exthost.ReasonMemory {
		t.Fatalf("cut-off = %+v, want a memory cut-off", cut)
	}
	assertClosed(t, in)
}

func TestSoftDeadlineIsReportedWithoutCuttingOff(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.OnMessage] = exthost.Deadline{Soft: 10 * time.Millisecond, Hard: 2 * time.Second}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in := load(t, h, "view")

	res, err := in.Call(context.Background(), exthost.OnMessage, []byte{40})
	if err != nil {
		t.Fatal(err)
	}
	if res.Slow == nil || res.Slow.Export != exthost.OnMessage || res.Slow.Soft != 10*time.Millisecond || res.Slow.Elapsed < 40*time.Millisecond {
		t.Fatalf("slow report = %+v, want on_message past 10ms", res.Slow)
	}
	fast, err := in.Call(context.Background(), exthost.OnMessage, []byte{0})
	if err != nil || fast.Slow != nil {
		t.Fatalf("a fast call = %+v, %v, want no slow report", fast, err)
	}
}

func TestQueuedCallsFailBehindACutOffInsteadOfReplaying(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(200 * time.Millisecond)})
	in := load(t, h, "view")

	errs := make(chan error, 3)
	go func() { _, err := in.Call(context.Background(), exthost.RenderSettings, nil); errs <- err }()
	time.Sleep(50 * time.Millisecond)
	for range 2 {
		go func() { _, err := in.Call(context.Background(), exthost.Render, nil); errs <- err }()
	}

	var culprit, dropped int
	for range 3 {
		cut := asCutOff(t, <-errs)
		if cut.Dropped {
			dropped++
			var earlier *exthost.CutOff
			if !errors.As(cut.Err, &earlier) || earlier.Reason != exthost.ReasonDeadline || cut.Reason != exthost.ReasonDeadline {
				t.Fatalf("dropped call = %+v, want it to carry the deadline cut-off that closed the instance", cut)
			}
		} else {
			culprit++
		}
	}
	if culprit != 1 || dropped != 2 {
		t.Fatalf("got %d cut-off and %d dropped calls, want 1 and 2", culprit, dropped)
	}
}

func TestDeadlineStartsWhenTheCallBeginsExecuting(t *testing.T) {
	table := deadlines(150 * time.Millisecond)
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in := load(t, h, "view")

	// Each call spins 100ms, so the second waits 100ms and finishes 200ms after it was issued, past its own 150ms.
	errs := make(chan error, 2)
	for range 2 {
		go func() { _, err := in.Call(context.Background(), exthost.OnMessage, []byte{100}); errs <- err }()
		time.Sleep(10 * time.Millisecond)
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("a call was cut off for time spent queued: %v", err)
		}
	}
}

func TestCallsRunOneAtATimeInOrder(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")

	type done struct {
		id    byte
		count byte
	}
	results := make(chan done, 4)
	go func() {
		_, err := in.Call(context.Background(), exthost.OnMessage, []byte{60})
		results <- done{id: 0}
		_ = err
	}()
	time.Sleep(20 * time.Millisecond)
	for id := byte(1); id <= 3; id++ {
		go func() {
			res, err := in.Call(context.Background(), exthost.OnEvent, []byte{id})
			if err != nil {
				t.Error(err)
				return
			}
			results <- done{id: id, count: res.Output[0]}
		}()
		time.Sleep(10 * time.Millisecond)
	}
	var order []done
	for range 4 {
		order = append(order, <-results)
	}
	for i, d := range order {
		if int(d.id) != i {
			t.Fatalf("completion order = %v, want issue order", order)
		}
		if i > 0 && int(d.count) != i {
			t.Fatalf("call %d saw counter %d, want %d: calls overlapped or reordered", d.id, d.count, i)
		}
	}
}

func TestCanceledContextEndsAQueuedWaitWithoutCuttingOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")

	go in.Call(context.Background(), exthost.OnMessage, []byte{80})
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := in.Call(ctx, exthost.Render, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued call with an expired context = %v, want its context error", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := in.Call(context.Background(), exthost.Render, nil); err != nil {
		t.Fatalf("instance stopped serving after a queued caller gave up: %v", err)
	}
}

func TestCloseFailsQueuedCallsAndLaterCalls(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")

	queued := make(chan error, 1)
	go in.Call(context.Background(), exthost.OnMessage, []byte{100})
	time.Sleep(20 * time.Millisecond)
	go func() { _, err := in.Call(context.Background(), exthost.Render, nil); queued <- err }()
	time.Sleep(20 * time.Millisecond)
	in.Close(context.Background())
	if err := <-queued; !errors.Is(err, exthost.ErrClosed) {
		t.Fatalf("queued call after Close = %v, want ErrClosed", err)
	}
	if _, err := in.Call(context.Background(), exthost.Render, nil); !errors.Is(err, exthost.ErrClosed) {
		t.Fatalf("call after Close = %v, want ErrClosed", err)
	}
	if err := in.Close(context.Background()); err != nil {
		t.Fatalf("second Close = %v", err)
	}
}

func TestInstantiationRunsUnderItsDeadline(t *testing.T) {
	for _, name := range []string{"slowinit", "panicinit"} {
		t.Run(name, func(t *testing.T) {
			h, _ := newHost(t, exthost.Config{Deadlines: deadlines(100 * time.Millisecond)})
			_, err := h.Load(context.Background(), fixture(t, name), exthost.KindView)
			cut := asCutOff(t, err)
			want := map[string]exthost.Reason{"slowinit": exthost.ReasonDeadline, "panicinit": exthost.ReasonTrap}[name]
			if cut.Reason != want || cut.Export != exthost.Instantiate {
				t.Fatalf("cut-off = %+v, want %v during instantiate", cut, want)
			}
		})
	}
}

func TestOnlyDeclaredEntryPointsCanBeCalled(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")
	for _, export := range []string{"malloc", "_initialize", "dm_abi_1_0", "nope", exthost.Instantiate, exthost.Render + "x"} {
		var ne *exthost.NoExportError
		if _, err := in.Call(context.Background(), export, nil); !errors.As(err, &ne) {
			t.Errorf("Call(%q) = %v, want *NoExportError", export, err)
		}
	}
}

func TestWASIExposesOnlyClockRandomAndOutput(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	sink := &logSink{}
	in := load(t, h, "sandbox", exthost.WithLog(sink.write))

	res, err := in.Call(context.Background(), exthost.Render, nil)
	if err != nil {
		t.Fatal(err)
	}
	report := string(res.Output)
	for _, want := range []string{
		"prestat3=8",   // EBADF: nothing is preopened
		"sock_accept=", // checked below: not success
		"open=true",    // /etc/passwd is unreachable
		"readdir=true", // so is the working directory
		"random=0",     // random works
		"random_nonzero=true",
		"clock=true", // clock works
		"env=0",      // no environment
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "sock_accept=0\n") {
		t.Errorf("sock_accept succeeded:\n%s", report)
	}
	if log := sink.text(); !strings.Contains(log, "out: to-stdout") || !strings.Contains(log, "err: to-stderr") {
		t.Errorf("extension log = %q, want stdout and stderr lines", log)
	}
}

func TestModuleImportingTheNetworkIsRefused(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	_, err := h.Load(context.Background(), fixture(t, "serverimport"), exthost.KindView)
	if err == nil || !strings.Contains(err.Error(), "imports dm_server.http, which its kind does not provide") {
		t.Fatalf("Load error = %v, want a refusal naming dm_server.http", err)
	}
	var cut *exthost.CutOff
	if errors.As(err, &cut) {
		t.Fatalf("an unresolvable import is a refusal, not a cut-off: %v", err)
	}
}

func TestCompilationCachePersistsAcrossHosts(t *testing.T) {
	stateDir := t.TempDir()
	wasm := fixture(t, "view")

	first := hostIn(t, stateDir, exthost.Config{})
	for range 2 {
		in, err := first.Load(context.Background(), wasm, exthost.KindView)
		if err != nil {
			t.Fatal(err)
		}
		in.Close(context.Background())
	}
	if got := first.Stats(); got.Compiles != 1 || got.CacheHits != 1 {
		t.Fatalf("first host stats = %+v, want 1 compile and 1 hit", got)
	}
	first.Close(context.Background())

	// A restart is a new host over the same state directory.
	second := hostIn(t, stateDir, exthost.Config{})
	in, err := second.Load(context.Background(), wasm, exthost.KindView)
	if err != nil {
		t.Fatal(err)
	}
	in.Close(context.Background())
	if got := second.Stats(); got.Compiles != 0 || got.CacheHits != 1 {
		t.Fatalf("restarted host stats = %+v, want no compiles and 1 hit", got)
	}
	if entries, _ := filepath.Glob(filepath.Join(stateDir, "cache", "wasm", "*")); len(entries) == 0 {
		t.Fatal("nothing under cache/wasm")
	}

	// A different module is a miss.
	other := fixture(t, "sandbox")
	in, err = second.Load(context.Background(), other, exthost.KindView)
	if err != nil {
		t.Fatal(err)
	}
	in.Close(context.Background())
	if got := second.Stats(); got.Compiles != 1 {
		t.Fatalf("stats after a new module = %+v, want 1 compile", got)
	}
}

func TestConfigRejectsBadDeadlines(t *testing.T) {
	for name, table := range map[string]map[string]exthost.Deadline{
		"zero hard": {exthost.Render: {}},
		"soft>hard": {exthost.Render: {Soft: time.Second, Hard: time.Millisecond}},
		"negative":  {exthost.Render: {Soft: -1, Hard: time.Second}},
	} {
		if h, err := exthost.New(context.Background(), t.TempDir(), exthost.Config{Deadlines: table}); err == nil {
			h.Close(context.Background())
			t.Errorf("%s: New accepted %v", name, table)
		}
	}
}
