package exthost

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/sys"
	"github.com/vicolby/daddy-menu/core/hostcounters"
)

// Result is what a call that was not cut off returns.
type Result struct {
	// Output is the entry point's output bytes, copied out of linear memory once. It is nil when the entry point returned none.
	Output []byte
	// Elapsed is how long the call executed, not counting time queued.
	Elapsed time.Duration
	// Invokes are the server actions on_event asked for, in call order. They are set only for a call that was not cut off.
	Invokes []Invoke
	// Slow is set when Elapsed passed the entry point's soft deadline. The call was not cut off.
	Slow *Slow
}

// Invoke is one request for a server action that a view's on_event made through the invoke import.
type Invoke struct {
	// ID is the value the guest's invoke call returned, unique within the instance. The answer carries it.
	ID uint32
	// Extension is the extension whose server runs the action; empty means the caller's own.
	Extension string
	Action    string
	Input     []byte
}

// Slow reports a call that finished past its soft deadline.
type Slow struct {
	Export  string
	Elapsed time.Duration
	Soft    time.Duration
}

// Instance is one loaded module. Its calls run one at a time, in order.
// It is safe for concurrent use.
type Instance struct {
	host        *Host
	compiled    wazero.CompiledModule
	mod         api.Module
	mem         api.Memory
	log         func(Stream, []byte)
	callCtx     context.Context
	life        context.Context
	cancel      context.CancelFunc
	execMu      sync.Mutex
	diagnostics [2]int
	memoryFault bool
	// running is the export executing, and invokes the requests it has made; both belong to the call holding execMu.
	running    string
	invokes    []Invoke
	nextInvoke uint32
	// http counts the requests of the running call.
	http httpCall
	// calls are the privileged host calls the running call has made.
	calls serverCalls
	// zone is the host's local time zone as TZif data when the instance started, nil for UTC.
	zone []byte

	mu      sync.Mutex
	busy    bool
	waiters []*waiter
	cut     *CutOff
	closed  bool
	freed   sync.Once
}

type waiter struct {
	ready   chan struct{}
	granted bool
}

func (in *Instance) write(stream Stream, p []byte) {
	if in.callCtx.Err() != nil {
		return
	}
	if stream == Stdout || stream == Stderr {
		const fatal = "fatal error: out of memory\n"
		matched := &in.diagnostics[int(stream)-1]
		for i, b := range p {
			if i%4096 == 0 && in.callCtx.Err() != nil {
				return
			}
			if b == fatal[*matched] {
				*matched++
			} else {
				*matched = 0
				if b == fatal[0] {
					*matched = 1
				}
			}
			if *matched == len(fatal) {
				in.memoryFault = true
				*matched = 0
			}
		}
	}

	if in.log != nil && len(p) > 0 && in.callCtx.Err() == nil {
		in.log(stream, p)
	}
}

// Call runs export with input and returns its output, reporting a soft-deadline overrun as Result.Slow.
// The call waits behind earlier calls on this instance, and its deadlines start when it begins executing.
// A call that hits its hard deadline, traps, or exhausts memory returns a *CutOff, closes the instance, and
// fails every call queued behind it with a *CutOff whose Dropped is true; none is replayed.
// A canceled ctx ends the wait of a queued call with ctx.Err() and cuts off a running one.
func (in *Instance) Call(ctx context.Context, export string, input []byte) (Result, error) {
	in.host.lifecycle.RLock()
	defer in.host.lifecycle.RUnlock()
	dl, ok := in.host.deadlines[export]
	if !ok || export == Instantiate {
		return Result{}, &NoExportError{Export: export}
	}
	if err := in.acquire(ctx, export); err != nil {
		return Result{}, err
	}
	res, err := in.run(ctx, export, dl, input)
	if err != nil {
		var cut *CutOff
		if errors.As(err, &cut) {
			in.cutOff(cut)
		} else {
			in.handoff()
		}
		return Result{}, err
	}
	in.handoff()
	return res, nil
}

// run executes one call on the goroutine that owns the instance's turn.
func (in *Instance) run(ctx context.Context, export string, dl Deadline, input []byte) (Result, error) {
	in.execMu.Lock()
	defer in.execMu.Unlock()
	if in.life.Err() != nil {
		return Result{}, ErrClosed
	}
	fn := in.mod.ExportedFunction(export)
	if fn == nil {
		return Result{}, &NoExportError{Export: export}
	}
	callCtx, cancel := context.WithTimeout(context.WithValue(ctx, instanceKey{}, in), dl.Hard)
	stop := context.AfterFunc(in.life, cancel)
	defer func() { stop(); cancel(); in.callCtx = nil }()
	in.callCtx = callCtx
	in.diagnostics = [2]int{}
	in.memoryFault = false
	in.running, in.invokes, in.http, in.calls = export, nil, httpCall{}, serverCalls{}
	defer func() { in.running, in.invokes, in.http, in.calls = "", nil, httpCall{}, serverCalls{} }()

	start := time.Now()
	var inPtr, inLen uint64
	if len(input) > 0 {
		malloc := in.mod.ExportedFunction("malloc")
		res, err := malloc.Call(callCtx, uint64(len(input)))
		if err != nil {
			return Result{}, in.classify(ctx, err, export, dl)
		}
		if !in.mem.Write(uint32(res[0]), input) {
			return Result{}, &CutOff{Reason: ReasonTrap, Export: export, Err: fmt.Errorf("malloc returned %d for %d input bytes, outside linear memory", uint32(res[0]), len(input))}
		}
		inPtr, inLen = res[0], uint64(len(input))
	}
	hostcounters.WasmCall()
	res, err := fn.Call(callCtx, inPtr, inLen)
	if err != nil {
		return Result{}, in.classify(ctx, err, export, dl)
	}
	r := Result{}
	ptr, n := uint32(res[0]>>32), uint32(res[0])
	if n > 0 {
		p, ok := in.mem.Read(ptr, n)
		if !ok {
			return Result{}, &CutOff{Reason: ReasonTrap, Export: export, Err: fmt.Errorf("output %d+%d is outside linear memory", ptr, n)}
		}
		r.Output = append([]byte(nil), p...)
	}
	if inLen > 0 {
		if _, err := in.mod.ExportedFunction("free").Call(callCtx, inPtr); err != nil {
			return Result{}, in.classify(ctx, err, export, dl)
		}
	}
	if err := callCtx.Err(); err != nil {
		return Result{}, in.classify(ctx, err, export, dl)
	}
	r.Elapsed = time.Since(start)
	r.Invokes = in.invokes
	if dl.Soft > 0 && r.Elapsed > dl.Soft {
		r.Slow = &Slow{Export: export, Elapsed: r.Elapsed, Soft: dl.Soft}
	}
	return r, nil
}

// classify turns a failed guest call into the cut-off it is.
func (in *Instance) classify(parent context.Context, err error, export string, dl Deadline) *CutOff {
	var exit *sys.ExitError
	var code uint32
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	if code == sys.ExitCodeDeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
		if parent.Err() == nil {
			return &CutOff{Reason: ReasonDeadline, Export: export, Limit: dl.Hard, Err: err}
		}
		return &CutOff{Reason: ReasonCanceled, Export: export, Err: parent.Err()}
	}
	if code == sys.ExitCodeContextCanceled || errors.Is(err, context.Canceled) {
		cause := parent.Err()
		if cause == nil {
			cause = context.Canceled
		}
		return &CutOff{Reason: ReasonCanceled, Export: export, Err: cause}
	}
	if in.memoryFault {
		return &CutOff{Reason: ReasonMemory, Export: export, Err: err}
	}
	return &CutOff{Reason: ReasonTrap, Export: export, Err: err}
}

// acquire waits for this call's turn.
func (in *Instance) acquire(ctx context.Context, export string) error {
	in.mu.Lock()
	if err := in.refusal(export); err != nil {
		in.mu.Unlock()
		return err
	}
	if err := ctx.Err(); err != nil {
		in.mu.Unlock()
		return err
	}
	if !in.busy {
		in.busy = true
		in.mu.Unlock()
		return nil
	}
	w := &waiter{ready: make(chan struct{})}
	in.waiters = append(in.waiters, w)
	in.mu.Unlock()

	select {
	case <-w.ready:
		in.mu.Lock()
		defer in.mu.Unlock()
		if w.granted {
			if err := in.refusal(export); err != nil {
				in.handoffLocked()
				return err
			}
			if err := ctx.Err(); err != nil {
				in.handoffLocked()
				return err
			}
			return nil
		}
		return in.refusal(export)
	case <-ctx.Done():
		in.mu.Lock()
		defer in.mu.Unlock()
		if w.granted {
			in.handoffLocked()
			return ctx.Err()
		}
		for i, x := range in.waiters {
			if x == w {
				in.waiters = append(in.waiters[:i], in.waiters[i+1:]...)
				break
			}
		}
		return ctx.Err()
	}
}

// refusal is the error for a call on an instance that is no longer serving. It is nil while it is.
func (in *Instance) refusal(export string) error {
	if in.closed || in.host.closed.Load() {
		return ErrClosed
	}
	if in.cut != nil {
		return &CutOff{Reason: in.cut.Reason, Export: export, Dropped: true, Err: in.cut}
	}
	return nil
}

func (in *Instance) handoff() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.handoffLocked()
}

func (in *Instance) handoffLocked() {
	if in.host.closed.Load() {
		in.failWaitersLocked()
		return
	}
	if in.closed || in.cut != nil {
		return
	}
	if len(in.waiters) == 0 {
		in.busy = false
		return
	}
	w := in.waiters[0]
	in.waiters = in.waiters[1:]
	w.granted = true
	close(w.ready)
}

// cutOff closes the instance and fails the calls queued behind the culprit.
func (in *Instance) cutOff(c *CutOff) {
	in.mu.Lock()
	if in.closed || in.cut != nil {
		in.mu.Unlock()
		return
	}
	in.cut = c
	in.failWaitersLocked()
	in.mu.Unlock()
	in.release()
}

// Close closes the instance. Queued calls fail with ErrClosed and a running call is interrupted.
// It is safe to call more than once and after a cut-off.
func (in *Instance) Close(ctx context.Context) error {
	in.mu.Lock()
	if in.closed {
		in.mu.Unlock()
		return nil
	}
	in.closed = true
	in.failWaitersLocked()
	in.mu.Unlock()
	in.release()
	return nil
}

func (in *Instance) failWaitersLocked() {
	in.busy = false
	for _, w := range in.waiters {
		close(w.ready)
	}
	in.waiters = nil
}

func (in *Instance) release() {
	in.cancel()
	in.freed.Do(func() {
		in.execMu.Lock()
		defer in.execMu.Unlock()
		ctx := context.Background()
		if in.mod != nil {
			in.mod.Close(ctx)
		}
		in.compiled.Close(ctx)
	})
}

func (in *Instance) sleep(ns int64) {
	timer := time.NewTimer(time.Duration(ns))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-in.callCtx.Done():
	}
}
