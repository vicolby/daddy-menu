// Package exthost runs extension modules under the extension limits of ARCHITECTURE.md.
// It owns the wazero runtime, the import table of each module kind, the WASI configuration,
// the per-instance call queue, the deadlines, the memory cap, and the cut-off state machine,
// so callers see only Load, Instance.Call, and Close, and guest faults come back as values.
//
// Modules are reactors built with TinyGo's -buildmode=c-shared. A module records its ABI version
// through the marker contract in sdk/abi/marker.go. It must export linear memory named memory,
// _initialize() with no result, malloc(u32) -> u32, and free(u32) with no result.
// View entry points (Render through Restore in limits.go) and the server action entry point
// (sdk/abi/host.go) are optional exports with the signature
//
//	func(in_ptr, in_len u32) u64
//
// The host validates these exports before initialization. For nonempty input it calls malloc,
// writes the input, and calls free after copying the output on a successful entry-point return.
// Empty input is passed as (0, 0). The result packs out_ptr<<32 | out_len; the host copies those
// bytes once, and the guest retains ownership of the output allocation. No output returns 0.
// Input allocation, output copying, and input cleanup share the entry point's deadline and elapsed time.
package exthost

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Kind is the kind of a module, which chooses its import table (ADR-0005).
type Kind int

const (
	// KindView is a view module: log, clock, invoke, and zone, nothing privileged.
	KindView Kind = iota + 1
	// KindServer is a server module: the privileged dm_server table: log, clock, HTTP, process exec, and filesystem read and write.
	KindServer
)

// Stream says where extension log output came from.
type Stream int

const (
	// Stdout and Stderr are the module's WASI output streams.
	Stdout Stream = iota + 1
	Stderr
	// HostLog is the module's call to the host's log function.
	HostLog
)

// Config configures a Host. The zero value is the architecture's defaults.
type Config struct {
	// Deadlines overrides DefaultDeadlines by entry point.
	// Every deadline needs a positive Hard no less than its Soft.
	Deadlines map[string]Deadline
	// MemoryPages caps each instance's linear memory in 64 KiB pages. Zero means DefaultMemoryPages.
	MemoryPages uint32
	// HTTP overrides DefaultHTTPLimits field by field; a zero field keeps its default.
	HTTP HTTPLimits
	// Server configures the process and filesystem host functions of a server module.
	Server ServerConfig
}

// Stats counts wazero compilations, so a restart that skips compilation can be observed.
type Stats struct {
	// Compiles is the number of modules wazero compiled to native code.
	Compiles int
	// CacheHits is the number of modules whose compiled code came from the compilation cache.
	CacheHits int
}

// Host loads supported module kinds into wazero runtimes that share one compilation cache.
// It is safe for concurrent use.
type Host struct {
	cfg       Config
	deadlines map[string]Deadline
	cacheDir  string
	cache     wazero.CompilationCache
	http      *httpClient
	runtimes  map[Kind]wazero.Runtime
	server    *serverState

	compileMu sync.Mutex
	compiles  atomic.Int64
	hits      atomic.Int64
	closed    atomic.Bool
	lifecycle sync.RWMutex
	life      context.Context
	cancel    context.CancelFunc
}

// New returns a host whose compilation cache lives in stateDir/cache/wasm, so a restart does not recompile.
// stateDir is the runtime state directory, as for builder.New.
func New(ctx context.Context, stateDir string, cfg Config) (*Host, error) {
	deadlines := DefaultDeadlines()
	if cfg.Deadlines != nil {
		for name, d := range cfg.Deadlines {
			if _, ok := deadlines[name]; !ok {
				return nil, fmt.Errorf("exthost: unknown entry point %q", name)
			}
			deadlines[name] = d
		}
	}
	names := make([]string, 0, len(deadlines))
	for name := range deadlines {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if d := deadlines[name]; d.Hard <= 0 || d.Soft < 0 || d.Soft > d.Hard {
			return nil, fmt.Errorf("exthost: deadline for %s is soft %v, hard %v; want 0 <= soft <= hard and hard > 0", name, d.Soft, d.Hard)
		}
	}
	if cfg.MemoryPages == 0 {
		cfg.MemoryPages = DefaultMemoryPages
	}
	httpLimits, err := cfg.HTTP.withDefaults()
	if err != nil {
		return nil, err
	}
	stateDir, err = filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	cacheDir := filepath.Join(stateDir, "cache", "wasm")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create wasm compilation cache: %w", err)
	}
	cache, err := wazero.NewCompilationCacheWithDir(cacheDir)
	if err != nil {
		return nil, fmt.Errorf("open wasm compilation cache: %w", err)
	}
	life, cancel := context.WithCancel(context.Background())
	h := &Host{cfg: cfg, deadlines: deadlines, cacheDir: cacheDir, cache: cache, http: newHTTPClient(httpLimits), runtimes: map[Kind]wazero.Runtime{}, life: life, cancel: cancel}
	h.server = newServerState(cfg.Server)
	// One runtime per kind, so a kind's import table is exactly the host modules instantiated into its runtime.
	rt, err := h.newRuntime(ctx, KindView, instantiateViewImports)
	if err != nil {
		cancel()
		cache.Close(ctx)
		return nil, err
	}
	h.runtimes[KindView] = rt
	rt, err = h.newRuntime(ctx, KindServer, h.instantiateServerImports)
	if err != nil {
		h.runtimes[KindView].Close(ctx)
		cancel()
		cache.Close(ctx)
		return nil, err
	}
	h.runtimes[KindServer] = rt
	return h, nil
}

func (h *Host) newRuntime(ctx context.Context, kind Kind, imports func(context.Context, wazero.Runtime) error) (wazero.Runtime, error) {
	rc := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(h.cfg.MemoryPages).
		WithCompilationCache(h.cache)
	rt := wazero.NewRuntimeWithConfig(ctx, rc)
	// WASI is instantiated with each module's own config; the runtime carries only its function table.
	// No directory is preopened and sockets answer ENOSYS, so only clock, random, and stdout/stderr do anything.
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, fmt.Errorf("instantiate wasi for kind %d: %w", kind, err)
	}
	if err := imports(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, err
	}
	return rt, nil
}

// Imports returns the names of the functions kind's import table provides, sorted, or nil for an unknown kind.
func (h *Host) Imports(kind Kind) []string {
	rt, ok := h.runtimes[kind]
	if !ok {
		return nil
	}
	module := abi.ModuleView
	if kind == KindServer {
		module = abi.ModuleServer
	}
	var names []string
	for name := range rt.Module(module).ExportedFunctionDefinitions() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Stats returns the compilation counters.
func (h *Host) Stats() Stats {
	return Stats{Compiles: int(h.compiles.Load()), CacheHits: int(h.hits.Load())}
}

// Close closes every runtime, and with them every instance. It is safe to call more than once.
func (h *Host) Close(ctx context.Context) error {
	if !h.closed.CompareAndSwap(false, true) {
		return nil
	}
	h.cancel()
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	var errs []error
	for _, rt := range h.runtimes {
		errs = append(errs, rt.Close(ctx))
	}
	errs = append(errs, h.cache.Close(ctx))
	return errors.Join(errs...)
}

// LoadOption configures one Load.
type LoadOption func(*loadConfig)

type loadConfig struct{ log func(Stream, []byte) }

// WithLog routes the module's stdout, stderr, and host log writes to log synchronously.
// The callback must return promptly and must not retain p. It runs on the executing call's
// goroutine and cannot be interrupted by the host's deadline. Without it output is discarded.
func WithLog(log func(stream Stream, p []byte)) LoadOption {
	return func(c *loadConfig) { c.log = log }
}

// Load checks wasm's recorded ABI version, imports, and export signatures before initialization,
// then instantiates it under the Instantiate deadline. Compilation is outside that deadline.
// A module from an unknown ABI major is refused with an *ABIError before anything of it runs.
// A module that traps, exits (including exit code zero), exhausts memory, or runs past the
// Instantiate deadline while initializing returns a *CutOff.
func (h *Host) Load(ctx context.Context, wasm []byte, kind Kind, opts ...LoadOption) (*Instance, error) {
	h.lifecycle.RLock()
	defer h.lifecycle.RUnlock()
	if h.closed.Load() {
		return nil, errors.New("exthost: host is closed")
	}
	rt, ok := h.runtimes[kind]
	if !ok {
		return nil, fmt.Errorf("exthost: unknown module kind %d", kind)
	}
	var lc loadConfig
	for _, o := range opts {
		o(&lc)
	}
	compiled, err := h.compile(ctx, rt, wasm)
	if err != nil {
		return nil, err
	}
	if err := checkABI(compiled); err != nil {
		compiled.Close(ctx)
		return nil, err
	}
	if err := checkImports(rt, compiled); err != nil {
		compiled.Close(ctx)
		return nil, err
	}
	if err := checkExports(compiled); err != nil {
		compiled.Close(ctx)
		return nil, err
	}

	life, cancelLife := context.WithCancel(h.life)
	in := &Instance{host: h, compiled: compiled, log: lc.log, life: life, cancel: cancelLife, zone: localZone()}
	dl := h.deadlines[Instantiate]
	callCtx, cancel := context.WithTimeout(context.WithValue(ctx, instanceKey{}, in), dl.Hard)
	stop := context.AfterFunc(in.life, cancel)
	defer func() { stop(); cancel(); in.callCtx = nil }()
	in.callCtx = callCtx
	mod, err := rt.InstantiateModule(callCtx, compiled, wazero.NewModuleConfig().
		WithName("").
		// wazero's clocks are fake unless asked for: clock is one of the three things WASI keeps live.
		WithSysWalltime().
		WithSysNanotime().
		WithNanosleep(in.sleep).
		WithRandSource(rand.Reader).
		WithStartFunctions("_initialize").
		WithStdout(streamWriter{in, Stdout}).
		WithStderr(streamWriter{in, Stderr}))
	if err == nil {
		err = callCtx.Err()
		if err == nil && mod.IsClosed() {
			err = sys.NewExitError(0)
		}
	}
	if err != nil {
		compiled.Close(ctx)
		cut := in.classify(ctx, err, Instantiate, dl)
		in.cancel()
		if mod != nil {
			mod.Close(ctx)
		}
		return nil, cut
	}
	in.mod = mod
	in.mem = mod.Memory()
	return in, nil
}

// compile compiles wasm, counting whether wazero compiled it or took it from the compilation cache.
// wazero reports neither, so a miss is seen as a new entry in the cache directory.
func (h *Host) compile(ctx context.Context, rt wazero.Runtime, wasm []byte) (wazero.CompiledModule, error) {
	h.compileMu.Lock()
	defer h.compileMu.Unlock()
	before := countFiles(h.cacheDir)
	compiled, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("module does not compile: %w", err)
	}
	if countFiles(h.cacheDir) > before {
		h.compiles.Add(1)
	} else {
		h.hits.Add(1)
	}
	return compiled, nil
}

func countFiles(dir string) int {
	n := 0
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

// checkABI refuses a module that records no ABI version, several, or a major this core does not speak.
// It reads the export list only, so no module code has run.
func checkABI(compiled wazero.CompiledModule) error {
	var markers []string
	for name := range compiled.ExportedFunctions() {
		if strings.HasPrefix(name, abi.MarkerPrefix) {
			markers = append(markers, name)
		}
	}
	sort.Strings(markers)
	e := &ABIError{HostMajor: abi.ABIMajor, HostMinor: abi.ABIMinor}
	switch len(markers) {
	case 0:
		e.Message = "module records no ABI version, so it was not built against this SDK"
		return e
	case 1:
	default:
		e.Message = fmt.Sprintf("module records several ABI versions (%s)", strings.Join(markers, ", "))
		return e
	}
	major, minor, ok := abi.ParseMarker(markers[0])
	if !ok {
		e.Message = fmt.Sprintf("module records an unreadable ABI version %q", markers[0])
		return e
	}
	e.Recorded, e.Major, e.Minor = true, major, minor
	if major != abi.ABIMajor {
		e.Message = fmt.Sprintf("module was built against ABI %d.%d, but this app speaks ABI %d.x; rebuild it against the current SDK", major, minor, abi.ABIMajor)
		return e
	}
	return nil
}

func checkExports(compiled wazero.CompiledModule) error {
	if _, ok := compiled.ExportedMemories()["memory"]; !ok {
		return errors.New("module exports no linear memory named memory")
	}
	functions := compiled.ExportedFunctions()
	for _, name := range []string{"_initialize", "malloc", "free", Render, RenderSettings, OnEvent, OnMessage, Snapshot, Restore, Action} {
		params, results := []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI64}
		required := false
		switch name {
		case "_initialize":
			params, results, required = nil, nil, true
		case "malloc":
			params, results, required = []api.ValueType{api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}, true
		case "free":
			params, results, required = []api.ValueType{api.ValueTypeI32}, nil, true
		}
		def, ok := functions[name]
		if !ok {
			if required {
				return fmt.Errorf("module exports no %s; build a reactor with -buildmode=c-shared", name)
			}
			continue
		}
		if !slices.Equal(def.ParamTypes(), params) || !slices.Equal(def.ResultTypes(), results) {
			return fmt.Errorf("module export %s has signature %v -> %v; want %v -> %v", name, def.ParamTypes(), def.ResultTypes(), params, results)
		}
	}
	return nil
}

// checkImports refuses a module that imports a function its kind's import table does not have,
// which is how a view module that wants the network or a socket gets nothing.
func checkImports(rt wazero.Runtime, compiled wazero.CompiledModule) error {
	var missing []string
	for _, def := range compiled.ImportedFunctions() {
		module, name, _ := def.Import()
		m := rt.Module(module)
		if m == nil {
			missing = append(missing, module+"."+name)
			continue
		}
		// ExportedFunction panics on a host module; its definitions do not.
		if _, ok := m.ExportedFunctionDefinitions()[name]; !ok {
			missing = append(missing, module+"."+name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("module imports %s, which its kind does not provide", strings.Join(missing, ", "))
	}
	return nil
}

// hostLog and hostClock are the two functions both import tables carry.
func hostLog(ctx context.Context, m api.Module, ptr, n uint32) {
	in, _ := ctx.Value(instanceKey{}).(*Instance)
	if in == nil {
		return
	}
	if p, ok := m.Memory().Read(ptr, n); ok {
		in.write(HostLog, p)
	}
}

func hostClock(context.Context) uint64 { return uint64(time.Now().UnixNano()) }

// instantiateViewImports is the view kind's import table: log, clock, invoke, and zone, and nothing privileged.
func instantiateViewImports(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder(abi.ModuleView).
		NewFunctionBuilder().WithFunc(hostLog).Export("log").
		NewFunctionBuilder().WithFunc(hostClock).Export("clock").
		NewFunctionBuilder().WithFunc(hostInvoke).Export("invoke").
		NewFunctionBuilder().WithFunc(hostZone).Export("zone").
		Instantiate(ctx)
	if err != nil {
		return fmt.Errorf("instantiate %s: %w", abi.ModuleView, err)
	}
	return nil
}

// instantiateServerImports is the server kind's import table. Privileged capability is added here and nowhere else.
func (h *Host) instantiateServerImports(ctx context.Context, rt wazero.Runtime) error {
	b := rt.NewHostModuleBuilder(abi.ModuleServer).
		NewFunctionBuilder().WithFunc(hostLog).Export("log").
		NewFunctionBuilder().WithFunc(hostClock).Export("clock").
		NewFunctionBuilder().WithFunc(hostHTTP).Export("http").
		NewFunctionBuilder().WithFunc(hostZone).Export("zone")
	_, err := h.serverImports(b).Instantiate(ctx)
	if err != nil {
		return fmt.Errorf("instantiate %s: %w", abi.ModuleServer, err)
	}
	return nil
}

// hostInvoke records a request for a server action and returns its id. Only on_event may call it: the call from any
// other export, or from instantiation, panics, which wazero returns as the call's error, so it is a guest fault and the
// instance is cut off like any other.
func hostInvoke(ctx context.Context, m api.Module, extPtr, extLen, actPtr, actLen, inPtr, inLen uint32) uint32 {
	in, _ := ctx.Value(instanceKey{}).(*Instance)
	if in == nil || in.running != OnEvent {
		panic(ErrIllegalInvoke)
	}
	mem := m.Memory()
	ext, ok1 := mem.Read(extPtr, extLen)
	act, ok2 := mem.Read(actPtr, actLen)
	input, ok3 := mem.Read(inPtr, inLen)
	if !ok1 || !ok2 || !ok3 {
		panic(fmt.Errorf("exthost: invoke arguments are outside linear memory"))
	}
	in.nextInvoke++
	in.invokes = append(in.invokes, Invoke{ID: in.nextInvoke, Extension: string(ext), Action: string(act), Input: append([]byte(nil), input...)})
	return in.nextInvoke
}

type instanceKey struct{}

// streamWriter routes a WASI stream into the instance's extension log.
type streamWriter struct {
	in     *Instance
	stream Stream
}

var _ io.Writer = streamWriter{}

func (w streamWriter) Write(p []byte) (int, error) {
	w.in.write(w.stream, p)
	if err := w.in.callCtx.Err(); err != nil {
		return 0, err
	}
	return len(p), nil
}
