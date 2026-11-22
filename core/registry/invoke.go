package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// server is an extension's server module and the invokes waiting for it.
// Invokes run on the module one at a time in the order they were issued; the instance is built by the first invoke and
// again by the first one after a cut-off.
type server struct {
	mu      sync.Mutex
	inst    *exthost.Instance
	queue   []invocation
	running bool
	// calling is set while serve runs an action on inst, and retired holds the instances a swap replaced meanwhile, which
	// serve closes when that action returns so a swap never interrupts it.
	calling bool
	retired []*exthost.Instance
	// gen counts the swaps of the server's source, so an instance built before one is not kept.
	gen uint64
	// closed is set once the extension is removed or the registry closed, after which nothing is instantiated.
	closed bool
}

// invocation is one view's request for a server action, with the view instance that issued it.
type invocation struct {
	// from is the widget that issued it, and issuer the view instance that did. The answer is delivered only while
	// issuer still serves from.
	from   *widget
	fromID string
	issuer *exthost.Instance
	id     uint32
	action string
	input  []byte
}

func (r *Registry) dispatch(fromID string, from *widget, issuer *exthost.Instance, invokes []exthost.Invoke) {
	batches := make(map[string][]invocation)
	var targets []string
	for _, inv := range invokes {
		target := inv.Extension
		if target == "" {
			target = fromID
		}
		call := invocation{from: from, fromID: fromID, issuer: issuer, id: inv.ID, action: inv.Action, input: inv.Input}
		if _, ok := batches[target]; !ok {
			targets = append(targets, target)
		}
		batches[target] = append(batches[target], call)
	}
	var spawn []*widget
	var spawnID []string
	for _, target := range targets {
		calls := batches[target]
		r.mu.Lock()
		w, closed := r.widgets[target], r.closed
		if !closed && w == nil {
			r.jobs.Add(1)
		}
		r.mu.Unlock()
		if closed {
			break
		}
		if w == nil {
			go func() {
				defer r.jobs.Done()
				for _, call := range calls {
					r.refuse(call, fmt.Sprintf("extension %q is not installed", target))
				}
			}()
			continue
		}
		w.srv.mu.Lock()
		w.srv.queue = append(w.srv.queue, calls...)
		start := !w.srv.running
		w.srv.running = true
		w.srv.mu.Unlock()
		if start {
			spawn, spawnID = append(spawn, w), append(spawnID, target)
		}
	}
	for i, w := range spawn {
		r.mu.Lock()
		closed := r.closed
		if !closed {
			r.jobs.Add(1)
		}
		r.mu.Unlock()
		if closed {
			w.srv.mu.Lock()
			w.srv.queue, w.srv.running = nil, false
			w.srv.mu.Unlock()
			continue
		}
		go r.serve(spawnID[i], w)
	}
}

// serve runs the queued invokes of w's server until the queue is empty. It is the only goroutine that runs a server's
// actions, so a server instance has one call in flight.
func (r *Registry) serve(id string, w *widget) {
	defer r.jobs.Done()
	s := &w.srv
	for {
		s.mu.Lock()
		if len(s.queue) == 0 || r.life.Err() != nil {
			s.queue, s.running = nil, false
			s.mu.Unlock()
			return
		}
		call := s.queue[0]
		s.queue = s.queue[1:]
		s.calling = true
		s.mu.Unlock()
		r.runCall(id, s, call)
		s.endCall(r.life)
	}
}

// endCall ends the action serve was running and closes the instances a swap replaced during it.
func (s *server) endCall(ctx context.Context) {
	s.mu.Lock()
	s.calling = false
	retired := s.retired
	s.retired = nil
	s.mu.Unlock()
	for _, inst := range retired {
		inst.Close(ctx)
	}
}

// runCall runs one queued invoke on the server's instance, building the instance first when there is none.
func (r *Registry) runCall(id string, s *server, call invocation) {
	s.mu.Lock()
	inst, closed := s.inst, s.closed
	s.mu.Unlock()
	if closed {
		r.refuse(call, fmt.Sprintf("extension %q was removed", id))
		return
	}
	for inst == nil {
		s.mu.Lock()
		gen := s.gen
		s.mu.Unlock()
		built, err := r.loadServer(id)
		if err != nil {
			// The same module fails the same way for everything waiting, so they share the answer.
			r.failMany(s, call, err.Error(), nil)
			return
		}
		s.mu.Lock()
		switch {
		case s.closed:
			s.mu.Unlock()
			built.Close(r.life)
			r.refuse(call, fmt.Sprintf("extension %q was removed", id))
			return
		case s.gen != gen:
			// The source changed while this was building, so it is not the module the widget now has.
			s.mu.Unlock()
			built.Close(r.life)
			continue
		}
		s.inst, inst = built, built
		s.mu.Unlock()
	}
	res, err := inst.Call(r.life, exthost.Action, abi.EncodeAction(call.action, call.input))
	s.mu.Lock()
	closed = s.closed
	s.mu.Unlock()
	if closed {
		r.refuse(call, fmt.Sprintf("extension %q was removed", id))
		return
	}
	var cut *exthost.CutOff
	var missing *exthost.NoExportError
	switch {
	case err == nil:
		status, payload, ok := abi.DecodeResult(res.Output)
		switch {
		case !ok:
			r.refuse(call, "the server action returned an invalid result")
		case status == abi.MessageError:
			r.refuse(call, string(payload))
		default:
			r.answer(call, abi.Message{ID: call.id, Status: abi.MessageOK, Payload: payload})
		}
	case errors.As(err, &cut) && r.life.Err() == nil:
		inst.Close(r.life)
		r.logf("registry: %s: server: %s", id, r.sanitizer.clean(err.Error()))
		// The module is forgotten and the queue taken in one step, so an invoke queued after this is not failed
		// with the ones queued before it and finds no instance to run on.
		r.failMany(s, call, fmt.Sprintf("The server for %q stopped responding", id), inst)
	case errors.As(err, &missing):
		r.refuse(call, "the server module has no actions")
	case r.life.Err() != nil:
	default:
		r.refuse(call, "the server is not running")
	}
}

// loaded reports whether the server has an instance.
func (s *server) loaded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inst != nil
}

// install makes next the server's instance, and closes the one it replaces: at once, or when the action running on it
// returns. A server that was removed meanwhile closes next instead.
func (s *server) install(next *exthost.Instance) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		next.Close(context.Background())
		return
	}
	old := s.inst
	s.inst = next
	s.gen++
	if old != nil && s.calling {
		s.retired = append(s.retired, old)
		old = nil
	}
	s.mu.Unlock()
	if old != nil {
		old.Close(context.Background())
	}
}

// invalidate drops an instance still being built from the old source, so the next invoke builds from the new one.
func (s *server) invalidate() {
	s.mu.Lock()
	s.gen++
	s.mu.Unlock()
}

// loadServer builds and instantiates the extension's server module. A failure is the sanitized text that answers the
// invokes waiting for it.
func (r *Registry) loadServer(id string) (*exthost.Instance, error) {
	dir := filepath.Join(r.cfg.Workspace, id, "server")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("extension %q has no server module", id)
	}
	mod, err := r.builder.Build(r.life, dir)
	if err != nil {
		return nil, r.reason("Build failed", id, err)
	}
	inst, err := r.host.Load(r.life, mod.Wasm, exthost.KindServer, exthost.WithLog(r.logExtension(id)))
	if err != nil {
		return nil, r.reason("Could not start", id, err)
	}
	return inst, nil
}

// reason is the sanitized text for err, also logged.
func (r *Registry) reason(what, id string, err error) error {
	text := r.sanitizer.clean(fmt.Sprintf("%s: %v", what, err))
	r.logf("registry: %s: server: %s", id, text)
	return errors.New(text)
}

func (r *Registry) logf(format string, args ...any) {
	if r.cfg.Log != nil {
		fmt.Fprintf(r.cfg.Log, format+"\n", args...)
	}
}

// failMany answers call and every invoke queued behind it on s with text. A non-nil dead is the instance that was cut
// off, which s forgets in the same step that takes the queue.
func (r *Registry) failMany(s *server, call invocation, text string, dead *exthost.Instance) {
	s.mu.Lock()
	if dead != nil && s.inst == dead {
		s.inst = nil
	}
	rest := s.queue
	s.queue = nil
	s.mu.Unlock()
	for _, c := range append([]invocation{call}, rest...) {
		r.refuse(c, text)
	}
}

// refuse answers call with a failure text, which is sanitized first.
func (r *Registry) refuse(call invocation, text string) {
	r.answer(call, abi.Message{ID: call.id, Status: abi.MessageError, Payload: []byte(r.sanitizer.clean(text))})
}

// answer delivers m to the view instance that issued call through on_message and renders. A result whose issuing view
// instance was closed is discarded, as is one for a view without on_message.
func (r *Registry) answer(call invocation, m abi.Message) {
	w := call.from
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.retired || w.inst != call.issuer || r.life.Err() != nil {
		return
	}
	_, err := call.issuer.Call(r.life, exthost.OnMessage, abi.EncodeMessage(m))
	var missing *exthost.NoExportError
	var o outcome
	switch {
	case errors.As(err, &missing):
		return
	case err != nil:
		o = r.recover(r.life, call.fromID, call.issuer, "Message failed", err)
	default:
		o = r.render(r.life, call.fromID, call.issuer)
	}
	if err := r.finish(r.life, call.fromID, w, o); err != nil && r.life.Err() == nil {
		r.logf("registry: %s: %v", call.fromID, err)
	}
}

// close stops the server: its instance is closed and nothing is instantiated again.
func (s *server) close(ctx context.Context) {
	s.mu.Lock()
	s.closed = true
	inst := s.inst
	s.inst = nil
	s.mu.Unlock()
	if inst != nil {
		inst.Close(ctx)
	}
}
