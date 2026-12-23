package exthost_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/sys"
	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

var (
	fixtureDir string
	// testdataDir is absolute, so tests that change the working directory cannot move it.
	testdataDir string
	// fixtures holds every testdata module, built together on first use, or why it did not build.
	fixtures     map[string]builtFixture
	fixturesOnce sync.Once
)

type builtFixture struct {
	wasm []byte
	err  error
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "exthost-fixtures-")
	if err != nil {
		panic(err)
	}
	fixtureDir = dir
	if testdataDir, err = filepath.Abs("testdata"); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// buildFixtures builds every module under testdata the way the builder builds one. The builds are independent, so they
// run side by side instead of one at a time inside the tests that first use them.
func buildFixtures() map[string]builtFixture {
	built := map[string]builtFixture{}
	entries, err := os.ReadDir(testdataDir)
	if err != nil {
		panic(err)
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, runtime.GOMAXPROCS(0))
	)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			out := filepath.Join(fixtureDir, name+".wasm")
			var f builtFixture
			cmd := exec.Command("tinygo", "build", "-target=wasip1", "-buildmode=c-shared", "-no-debug", "-o", out, ".")
			cmd.Dir = filepath.Join(testdataDir, name)
			if output, err := cmd.CombinedOutput(); err != nil {
				f.err = fmt.Errorf("tinygo build %s: %v\n%s", name, err, output)
			} else if f.wasm, err = os.ReadFile(out); err != nil {
				f.err = err
			}
			mu.Lock()
			built[name] = f
			mu.Unlock()
		})
	}
	wg.Wait()
	return built
}

// fixture is a private copy of the module built from testdata/<name>.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	fixturesOnce.Do(func() { fixtures = buildFixtures() })
	built, ok := fixtures[name]
	if !ok {
		t.Fatalf("no fixture testdata/%s", name)
	}
	if built.err != nil {
		t.Fatal(built.err)
	}
	return bytes.Clone(built.wasm)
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

// newHost returns a host over a fresh state directory. Instantiation of a real
// module is not what these tests measure, and the architecture's 50ms limit is
// only there to cut off a hung init. A caller that leaves instantiate unset gets
// two seconds, which still fails a hang and survives a loaded CI runner. A
// deadline the test sets, including a tighter instantiate limit, is left as given.
// Every other unset deadline stays at the architecture default.
func newHost(t *testing.T, cfg exthost.Config) (*exthost.Host, string) {
	t.Helper()
	if cfg.Deadlines == nil {
		cfg.Deadlines = map[string]exthost.Deadline{}
	}
	if _, set := cfg.Deadlines[exthost.Instantiate]; !set {
		cfg.Deadlines[exthost.Instantiate] = exthost.Deadline{Hard: 2 * time.Second}
	}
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
	if got := abi.MarkerName(abi.ABIMajor, abi.ABIMinor); got != "dm_abi_1_3" {
		// marker_wasip1.go spells the export as a literal; the view fixture loading below proves it matches the SDK.
		t.Fatalf("MarkerName = %q, want dm_abi_1_3, the literal in sdk/abi/marker_wasip1.go", got)
	}
	major, minor, ok := abi.ParseMarker("dm_abi_1_3")
	if !ok || major != 1 || minor != 3 {
		t.Fatalf("ParseMarker = %d.%d, %v", major, minor, ok)
	}
	for _, bad := range []string{"dm_abi_", "dm_abi_1", "dm_abi_a_0", "dm_abi_01_0", "dm_abi_1_0_0", "dm_abi_70000_0", "render"} {
		if _, _, ok := abi.ParseMarker(bad); ok {
			t.Errorf("ParseMarker(%q) accepted", bad)
		}
	}
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	load(t, h, "view")
}

func TestHardDeadlineCutsOffATightLoop(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.RenderSettings] = exthost.Deadline{Hard: 50 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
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
	table[exthost.OnMessage] = exthost.Deadline{Soft: 150 * time.Millisecond, Hard: 2 * time.Second}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in := load(t, h, "view")

	res, err := in.Call(context.Background(), exthost.OnMessage, []byte{250})
	if err != nil {
		t.Fatal(err)
	}
	if res.Slow == nil || res.Slow.Export != exthost.OnMessage || res.Slow.Soft != 150*time.Millisecond || res.Slow.Elapsed < 250*time.Millisecond {
		t.Fatalf("slow report = %+v, want on_message past 150ms", res.Slow)
	}
	fast, err := in.Call(context.Background(), exthost.OnMessage, []byte{0})
	if err != nil || fast.Slow != nil {
		t.Fatalf("a fast call = %+v, %v, want no slow report", fast, err)
	}
}

type queuedContext struct {
	context.Context
	observed chan struct{}
	resume   <-chan struct{}
	once     sync.Once
}

func (c *queuedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	if c.resume != nil {
		<-c.resume
	}
	return c.Context.Done()
}

func queueCall(t *testing.T, in *exthost.Instance, ctx context.Context, export string, input []byte) (<-chan exthost.Result, <-chan error) {
	t.Helper()
	observed := make(chan struct{})
	ctx = &queuedContext{Context: ctx, observed: observed}
	results, errs := make(chan exthost.Result, 1), make(chan error, 1)
	go func() { res, err := in.Call(ctx, export, input); results <- res; errs <- err }()
	select {
	case <-observed:
	case err := <-errs:
		errs <- err
	case <-time.After(5 * time.Second):
		t.Fatal("call neither queued nor completed")
	}
	return results, errs
}

func blockedCall(t *testing.T, h *exthost.Host, export string, input []byte) (*exthost.Instance, func(), <-chan error) {
	t.Helper()
	started, resume := make(chan struct{}), make(chan struct{})
	var startOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(resume) }) }
	in := load(t, h, "view", exthost.WithLog(func(stream exthost.Stream, p []byte) {
		if stream == exthost.HostLog && string(p) == "started" {
			startOnce.Do(func() { close(started); <-resume })
		}
	}))
	t.Cleanup(release)
	errs := make(chan error, 1)
	go func() { _, err := in.Call(context.Background(), export, input); errs <- err }()
	select {
	case <-started:
	case err := <-errs:
		t.Fatalf("call ended before starting: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("call never started")
	}
	return in, release, errs
}

func TestQueuedCallsFailBehindACutOffInsteadOfReplaying(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.RenderSettings] = exthost.Deadline{Hard: 200 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in, release, active := blockedCall(t, h, exthost.RenderSettings, nil)
	_, first := queueCall(t, in, context.Background(), exthost.Render, nil)
	_, second := queueCall(t, in, context.Background(), exthost.Render, nil)
	release()
	if cut := asCutOff(t, <-active); cut.Dropped || cut.Reason != exthost.ReasonDeadline {
		t.Fatalf("active cut-off = %+v", cut)
	}
	for _, errs := range []<-chan error{first, second} {
		cut := asCutOff(t, <-errs)
		var earlier *exthost.CutOff
		if !cut.Dropped || cut.Reason != exthost.ReasonDeadline || !errors.As(cut.Err, &earlier) || earlier.Reason != exthost.ReasonDeadline {
			t.Fatalf("dropped call = %+v", cut)
		}
	}
}

func TestDeadlineStartsWhenTheCallBeginsExecuting(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.Render] = exthost.Deadline{Hard: 300 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{0})
	_, queued := queueCall(t, in, context.Background(), exthost.Render, nil)
	// The render must survive waiting longer than its entire execution budget.
	time.Sleep(2 * table[exthost.Render].Hard)
	release()
	for _, errs := range []<-chan error{active, queued} {
		if err := <-errs; err != nil {
			t.Fatalf("call cut off for queued time: %v", err)
		}
	}
}

func TestCallsRunOneAtATimeInOrder(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{0})
	var results []<-chan exthost.Result
	var errs []<-chan error
	for id := byte(1); id <= 3; id++ {
		res, err := queueCall(t, in, context.Background(), exthost.OnEvent, []byte{id})
		results, errs = append(results, res), append(errs, err)
	}
	release()
	if err := <-active; err != nil {
		t.Fatal(err)
	}
	for i, ch := range results {
		res := <-ch
		if err := <-errs[i]; err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(res.Output, []byte{byte(i + 1), byte(i + 1)}) {
			t.Fatalf("call %d output = %v", i+1, res.Output)
		}
	}
}

func TestCanceledContextEndsAQueuedWaitWithoutCuttingOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{0})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, queued := queueCall(t, in, ctx, exthost.Render, nil)
	if err := <-queued; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued error = %v", err)
	}
	release()
	if err := <-active; err != nil {
		t.Fatal(err)
	}
	if _, err := in.Call(context.Background(), exthost.Render, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCanceledGrantPassesToNextWaiter(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	for range 32 {
		in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{0})
		parent, cancel := context.WithCancel(context.Background())
		resume := make(chan struct{})
		ctx := &queuedContext{Context: parent, observed: make(chan struct{}), resume: resume}
		canceled := make(chan error, 1)
		go func() { _, err := in.Call(ctx, exthost.Render, nil); canceled <- err }()
		<-ctx.observed
		_, next := queueCall(t, in, context.Background(), exthost.Render, nil)
		release()
		if err := <-active; err != nil {
			t.Fatal(err)
		}
		cancel()
		close(resume)
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled grant = %v", err)
		}
		if err := <-next; err != nil {
			t.Fatalf("next waiter = %v", err)
		}
		in.Close(context.Background())
	}
}

func TestCloseFailsQueuedCallsAndLaterCalls(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{255})
	_, queued := queueCall(t, in, context.Background(), exthost.Render, nil)
	release()
	in.Close(context.Background())
	<-active
	if err := <-queued; !errors.Is(err, exthost.ErrClosed) {
		t.Fatalf("queued error = %v", err)
	}
	if _, err := in.Call(context.Background(), exthost.Render, nil); !errors.Is(err, exthost.ErrClosed) {
		t.Fatalf("later error = %v", err)
	}
	if err := in.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestInstantiationRunsUnderItsDeadline(t *testing.T) {
	for _, name := range []string{"slowinit", "sleepinit", "panicinit", "oominit"} {
		t.Run(name, func(t *testing.T) {
			table := deadlines(2 * time.Second)
			if name == "slowinit" || name == "sleepinit" {
				table[exthost.Instantiate] = exthost.Deadline{Hard: 100 * time.Millisecond}
			}
			if name == "oominit" {
				table[exthost.Instantiate] = exthost.Deadline{Hard: 5 * time.Second}
			}
			h, _ := newHost(t, exthost.Config{Deadlines: table, MemoryPages: 128})
			_, err := h.Load(context.Background(), fixture(t, name), exthost.KindView)
			cut := asCutOff(t, err)
			want := map[string]exthost.Reason{"slowinit": exthost.ReasonDeadline, "sleepinit": exthost.ReasonDeadline, "panicinit": exthost.ReasonTrap, "oominit": exthost.ReasonMemory}[name]
			if cut.Reason != want || cut.Export != exthost.Instantiate {
				t.Fatalf("cut-off = %+v, want %v during instantiate", cut, want)
			}
		})
	}
}

func TestOnlyDeclaredEntryPointsCanBeCalled(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")
	for _, export := range []string{"malloc", "_initialize", "dm_abi_1_3", "nope", exthost.Instantiate, exthost.Render + "x"} {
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
	// wazero reports no hit or miss, so a compile is seen as a new entry in the cache directory.
	cacheFiles := func() int {
		n := 0
		filepath.WalkDir(filepath.Join(stateDir, "cache", "wasm"), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				n++
			}
			return nil
		})
		return n
	}
	load := func(h *exthost.Host, wasm []byte) {
		t.Helper()
		in, err := h.Load(context.Background(), wasm, exthost.KindView)
		if err != nil {
			t.Fatal(err)
		}
		in.Close(context.Background())
	}

	first := hostIn(t, stateDir, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	load(first, wasm)
	compiled := cacheFiles()
	if compiled == 0 {
		t.Fatal("nothing under cache/wasm after the first load")
	}
	load(first, wasm)
	if got := cacheFiles(); got != compiled {
		t.Fatalf("cache entries after a repeat load = %d, want %d", got, compiled)
	}
	first.Close(context.Background())

	// A restart is a new host over the same state directory.
	second := hostIn(t, stateDir, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	load(second, wasm)
	if got := cacheFiles(); got != compiled {
		t.Fatalf("cache entries after a restart = %d, want %d: the module was recompiled", got, compiled)
	}

	// A different module is a miss.
	load(second, fixture(t, "sandbox"))
	if got := cacheFiles(); got <= compiled {
		t.Fatalf("cache entries after a new module = %d, want more than %d", got, compiled)
	}
}

func TestConfigRejectsBadDeadlines(t *testing.T) {
	for name, table := range map[string]map[string]exthost.Deadline{
		"zero hard": {exthost.Render: {}},
		"non-entry": {"malloc": {Hard: time.Second}},
		"soft>hard": {exthost.Render: {Soft: time.Second, Hard: time.Millisecond}},
		"negative":  {exthost.Render: {Soft: -1, Hard: time.Second}},
	} {
		if h, err := exthost.New(context.Background(), t.TempDir(), exthost.Config{Deadlines: table}); err == nil {
			h.Close(context.Background())
			t.Errorf("%s: New accepted %v", name, table)
		}
	}
}

func remapExports(t *testing.T, wasm []byte, replacements map[string]string) []byte {
	t.Helper()
	read := func(p *[]byte) uint64 {
		v, n := binary.Uvarint(*p)
		if n <= 0 {
			t.Fatal("invalid wasm integer")
		}
		*p = (*p)[n:]
		return v
	}
	out := bytes.Clone(wasm[:8])
	for p := wasm[8:]; len(p) > 0; {
		id := p[0]
		p = p[1:]
		n := read(&p)
		section := p[:n]
		p = p[n:]
		if id == 7 {
			type entry struct {
				name  string
				kind  byte
				index uint64
			}
			q := section
			count := read(&q)
			entries := make([]entry, count)
			byName := map[string]entry{}
			for i := range entries {
				size := read(&q)
				name := string(q[:size])
				q = q[size:]
				kind := q[0]
				q = q[1:]
				index := read(&q)
				entries[i] = entry{name, kind, index}
				byName[name] = entries[i]
			}
			section = binary.AppendUvarint(nil, count)
			for _, e := range entries {
				if replacement, ok := replacements[e.name]; ok {
					other, exists := byName[replacement]
					if !exists {
						t.Fatalf("missing replacement %s", replacement)
					}
					e.kind, e.index = other.kind, other.index
				}
				section = binary.AppendUvarint(section, uint64(len(e.name)))
				section = append(section, e.name...)
				section = append(section, e.kind)
				section = binary.AppendUvarint(section, e.index)
			}
		}
		out = append(out, id)
		out = binary.AppendUvarint(out, uint64(len(section)))
		out = append(out, section...)
	}
	return out
}

func TestMalformedExportsAreRefusedBeforeInitialization(t *testing.T) {
	wasm := fixture(t, "abicases")
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	for _, name := range []string{exthost.Render, exthost.RenderSettings, exthost.OnEvent, exthost.OnMessage, exthost.Snapshot, exthost.Restore, "malloc", "free", "_initialize", "memory"} {
		for _, replacement := range []string{"wrong_params", "wrong_result", "wrong_void"} {
			t.Run(name+"/"+replacement, func(t *testing.T) {
				if name == "_initialize" && replacement == "wrong_void" {
					return
				}
				_, err := h.Load(context.Background(), remapExports(t, wasm, map[string]string{name: replacement}), exthost.KindView)
				var cut *exthost.CutOff
				if err == nil || errors.As(err, &cut) || !strings.Contains(err.Error(), name) {
					t.Fatalf("Load = %v, want ABI refusal for %s", err, name)
				}
			})
		}
	}
}

func TestGuestSleepIsCutOffAtHardDeadline(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.OnMessage] = exthost.Deadline{Hard: 50 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in := load(t, h, "view")
	start := time.Now()
	_, err := in.Call(context.Background(), exthost.OnMessage, []byte{255})
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline {
		t.Fatalf("sleep cut-off = %+v", cut)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("sleep took %v", elapsed)
	}
	assertClosed(t, in)
}

func TestCloseInterruptsGuestSleep(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(time.Hour)})
	started := make(chan struct{})
	in := load(t, h, "view", exthost.WithLog(func(stream exthost.Stream, p []byte) {
		if stream == exthost.HostLog {
			close(started)
		}
	}))
	done := make(chan error, 1)
	go func() { _, err := in.Call(context.Background(), exthost.OnMessage, []byte{255}); done <- err }()
	<-started
	in.Close(context.Background())
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("sleep succeeded after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not interrupt sleep")
	}
}

func TestInputCleanupUsesCallDeadline(t *testing.T) {
	for _, mode := range []string{"deadline", "slow", "trap"} {
		t.Run(mode, func(t *testing.T) {
			table := deadlines(2 * time.Second)
			// Hung and trapping cleanup are cut off at 100ms. Slow cleanup sleeps 30ms,
			// past the soft deadline; its hard deadline stays at the loaded-CI width so
			// scheduling delay is not reported as a cut-off.
			onEvent := exthost.Deadline{Hard: 100 * time.Millisecond}
			if mode == "slow" {
				onEvent = exthost.Deadline{Soft: 10 * time.Millisecond, Hard: 2 * time.Second}
			}
			table[exthost.OnEvent] = onEvent
			h, _ := newHost(t, exthost.Config{Deadlines: table})
			wasm := remapExports(t, fixture(t, "view"), map[string]string{"free": "cleanup_" + mode})
			in, err := h.Load(context.Background(), wasm, exthost.KindView)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close(context.Background())
			res, err := in.Call(context.Background(), exthost.OnEvent, []byte{1})
			if mode == "slow" {
				if err != nil || res.Elapsed < 30*time.Millisecond || res.Slow == nil {
					t.Fatalf("cleanup result = %+v, %v", res, err)
				}
				if _, err := in.Call(context.Background(), exthost.Render, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				want := exthost.ReasonDeadline
				if mode == "trap" {
					want = exthost.ReasonTrap
				}
				if cut := asCutOff(t, err); cut.Reason != want {
					t.Fatalf("cleanup cut-off = %+v", cut)
				}
				assertClosed(t, in)
			}
		})
	}
}

func TestRandomDiffersAcrossInstances(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	var previous string
	for range 3 {
		in := load(t, h, "sandbox")
		res, err := in.Call(context.Background(), exthost.Render, nil)
		if err != nil {
			t.Fatal(err)
		}
		var random string
		for _, line := range strings.Split(string(res.Output), "\n") {
			if strings.HasPrefix(line, "random_bytes=") {
				random = line
			}
		}
		if random == "" || random == previous {
			t.Fatalf("repeated or missing entropy: %q", random)
		}
		previous = random
	}
}

func TestMemoryFailureClassification(t *testing.T) {
	for _, pages := range []uint32{128, 192} {
		h, _ := newHost(t, exthost.Config{Deadlines: deadlines(5 * time.Second), MemoryPages: pages})
		in := load(t, h, "view")
		_, err := in.Call(context.Background(), exthost.Restore, nil)
		if cut := asCutOff(t, err); cut.Reason != exthost.ReasonMemory {
			t.Fatalf("cap %d: %+v", pages, cut)
		}
	}
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(5 * time.Second), MemoryPages: 128})
	in := load(t, h, "view")
	if res, err := in.Call(context.Background(), exthost.Restore, []byte{1}); err != nil || !bytes.Equal(res.Output, []byte{128}) {
		t.Fatalf("grow to cap: %+v, %v", res, err)
	}
	_, err := in.Call(context.Background(), exthost.Snapshot, nil)
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonTrap {
		t.Fatalf("panic at cap = %+v", cut)
	}
}

func TestPartialDeadlineTableKeepsOtherDefaults(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: map[string]exthost.Deadline{exthost.Render: {Hard: time.Second}}})
	in := load(t, h, "view")
	// This export loops forever, so its cut-off proves the default was retained
	// without requiring a normal event to finish within 50ms on a loaded race run.
	_, err := in.Call(context.Background(), exthost.RenderSettings, nil)
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline || cut.Limit != 50*time.Millisecond || cut.Dropped {
		t.Fatalf("cut-off = %+v, want the default 50ms deadline", cut)
	}
	assertClosed(t, in)
}

func TestAlreadyCanceledCallLeavesInstanceServing(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "view")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := in.Call(ctx, exthost.Render, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call = %v", err)
	}
	if _, err := in.Call(context.Background(), exthost.Render, nil); err != nil {
		t.Fatal(err)
	}
}

func TestHostCloseInterruptsGuestSleep(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(time.Hour)})
	started := make(chan struct{})
	in := load(t, h, "view", exthost.WithLog(func(stream exthost.Stream, p []byte) {
		if stream == exthost.HostLog {
			close(started)
		}
	}))
	done := make(chan error, 1)
	go func() { _, err := in.Call(context.Background(), exthost.OnMessage, []byte{255}); done <- err }()
	<-started
	h.Close(context.Background())
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("sleep succeeded after host Close")
		}
	case <-time.After(time.Second):
		t.Fatal("host Close did not interrupt sleep")
	}
}

func TestHostCloseFailsQueuedCalls(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(time.Hour)})
	in, release, active := blockedCall(t, h, exthost.OnMessage, []byte{255})
	_, first := queueCall(t, in, context.Background(), exthost.Render, nil)
	_, second := queueCall(t, in, context.Background(), exthost.Render, nil)
	release()
	if err := h.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-active
	for _, errs := range []<-chan error{first, second} {
		if err := <-errs; err == nil {
			t.Fatal("queued call succeeded after host Close")
		}
	}
}

func TestZeroExitDuringInitializationIsACutOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in, err := h.Load(context.Background(), fixture(t, "exitinit"), exthost.KindView)
	if in != nil {
		in.Close(context.Background())
		t.Fatalf("Load published an instance after initialization exited: %v", err)
	}
	cut := asCutOff(t, err)
	var exit *sys.ExitError
	if cut.Reason != exthost.ReasonTrap || cut.Export != exthost.Instantiate || cut.Dropped || !errors.As(cut.Err, &exit) || exit.ExitCode() != 0 {
		t.Fatalf("initialization exit = %+v, want a trap cut-off with exit code zero", cut)
	}
	healthy := load(t, h, "view")
	if _, err := healthy.Call(context.Background(), exthost.Render, nil); err != nil {
		t.Fatal(err)
	}
}

func TestGuestExitsAreCutOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	for _, input := range [][]byte{nil, {1}} {
		in := load(t, h, "exitcall")
		_, err := in.Call(context.Background(), exthost.Render, input)
		cut := asCutOff(t, err)
		var exit *sys.ExitError
		if cut.Reason != exthost.ReasonTrap || cut.Export != exthost.Render || cut.Dropped || !errors.As(cut.Err, &exit) || exit.ExitCode() != uint32(len(input)) {
			t.Fatalf("guest exit = %+v, want a trap cut-off with exit code %d", cut, len(input))
		}
		assertClosed(t, in)
	}
}

func TestOutputBurstRespectsHardDeadline(t *testing.T) {
	for _, logging := range []bool{false, true} {
		for _, input := range [][]byte{nil, {2}} {
			name := "stdout"
			if len(input) > 0 {
				name = "stderr"
			}
			if logging {
				name += "/logging"
			} else {
				name += "/discard"
			}
			t.Run(name, func(t *testing.T) {
				table := deadlines(2 * time.Second)
				table[exthost.Render] = exthost.Deadline{Hard: 100 * time.Millisecond}
				h, _ := newHost(t, exthost.Config{Deadlines: table})
				var opts []exthost.LoadOption
				if logging {
					opts = append(opts, exthost.WithLog(func(exthost.Stream, []byte) {}))
				}
				in := load(t, h, "writeburst", opts...)
				start := time.Now()
				_, err := in.Call(context.Background(), exthost.Render, input)
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("output burst held Call for %v", elapsed)
				}
				if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline || cut.Dropped {
					t.Fatalf("output cut-off = %+v", cut)
				}
				assertClosed(t, in)
			})
		}
	}
}

func TestOutputBurstDuringInitializationRespectsDeadline(t *testing.T) {
	for _, name := range []string{"writeinit", "writeinitstderr"} {
		t.Run(name, func(t *testing.T) {
			wasm := fixture(t, name)
			table := deadlines(2 * time.Second)
			table[exthost.Instantiate] = exthost.Deadline{Hard: 100 * time.Millisecond}
			h, _ := newHost(t, exthost.Config{Deadlines: table})
			start := time.Now()
			in, err := h.Load(context.Background(), wasm, exthost.KindView)
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("output burst held Load for %v", elapsed)
			}
			if in != nil {
				in.Close(context.Background())
				t.Fatal("initialization output burst succeeded")
			}
			if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline || cut.Export != exthost.Instantiate {
				t.Fatalf("initialization cut-off = %+v", cut)
			}
		})
	}
}

func TestOutputBurstReleasesQueuedCallsAndClose(t *testing.T) {
	for _, action := range []string{"deadline", "instance close", "host close"} {
		t.Run(action, func(t *testing.T) {
			hard := time.Hour
			if action == "deadline" {
				hard = 100 * time.Millisecond
			}
			table := deadlines(2 * time.Second)
			table[exthost.Render] = exthost.Deadline{Hard: hard}
			h, _ := newHost(t, exthost.Config{Deadlines: table})
			started, resume := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(resume) }) }
			in := load(t, h, "writeburst", exthost.WithLog(func(stream exthost.Stream, p []byte) {
				if stream == exthost.HostLog {
					close(started)
					<-resume
				}
			}))
			t.Cleanup(release)
			active := make(chan error, 1)
			go func() { _, err := in.Call(context.Background(), exthost.Render, nil); active <- err }()
			select {
			case <-started:
			case err := <-active:
				t.Fatalf("burst ended before starting: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("burst never started")
			}
			_, queued := queueCall(t, in, context.Background(), exthost.Render, nil)
			start := time.Now()
			release()
			switch action {
			case "instance close":
				in.Close(context.Background())
			case "host close":
				h.Close(context.Background())
			}
			if err := <-active; err == nil {
				t.Fatal("output burst succeeded")
			}
			err := <-queued
			if action == "deadline" {
				if cut := asCutOff(t, err); !cut.Dropped || cut.Reason != exthost.ReasonDeadline {
					t.Fatalf("queued cut-off = %+v", cut)
				}
			} else if !errors.Is(err, exthost.ErrClosed) {
				t.Fatalf("queued call = %v, want ErrClosed", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("burst held %s and queued caller for %v", action, elapsed)
			}
		})
	}
}

// A widget written before sdk/render imports widget and declares its own render export. It must keep building against
// the current SDK and render its own tree.
func TestAWidgetWithItsOwnRenderExportStillBuildsAndRenders(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "legacywidget")
	res, err := in.Call(context.Background(), exthost.Render, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(res.Output)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Nodes[0].Kind != abi.KindCard {
		t.Fatalf("root kind %v, want the widget's own card", tree.Nodes[0].Kind)
	}
	if _, err := in.Call(context.Background(), exthost.OnEvent, abi.EncodeEvent(abi.Event{Kind: abi.EventPress, Handler: 1})); err != nil {
		t.Fatalf("on_event from widget: %v", err)
	}
}
