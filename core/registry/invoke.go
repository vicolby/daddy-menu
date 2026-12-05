package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/watcher"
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
	calling *exthost.Instance
	epoch   uint64
	builds  map[uint64]*serverBuild
	// gen counts the swaps of the server's source, so an instance built before one is not kept.
	gen uint64
	// closed is set once the extension is removed or the registry closed, after which nothing is instantiated.
	closed bool
}

type serverBuild struct {
	done chan struct{}
	wasm []byte
	err  error
}

// invocation is one view's request for a server action, with the view instance that issued it.
type invocation struct {
	// from is the widget that issued it, and issuer the view instance that did. The answer is delivered only while
	// issuer still serves from.
	from          *widget
	fromID        string
	issuer        *exthost.Instance
	id            uint32
	action        string
	input         []byte
	epoch         uint64
	buildingReply bool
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
		for i := range calls {
			calls[i].epoch = w.srv.epoch
		}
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
		s.mu.Unlock()
		r.runCall(id, w, call)
		s.endCall(r.life)
	}
}

func (s *server) endCall(ctx context.Context) {
	s.mu.Lock()
	inst := s.calling
	s.calling = nil
	if inst == s.inst {
		inst = nil
	}
	s.mu.Unlock()
	if inst != nil {
		inst.Close(ctx)
	}
}

// runCall runs one queued invoke on the server's instance, building the instance first when there is none.
func (r *Registry) runCall(id string, w *widget, call invocation) {
	s := &w.srv
	var inst *exthost.Instance
	var gen, epoch uint64
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			r.refuse(call, fmt.Sprintf("extension %q was removed", id))
			return
		}
		inst, gen, epoch = s.inst, s.gen, s.epoch
		if inst != nil {
			s.calling = inst
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		built, err := r.loadServer(r.life, id, s, gen)
		if err != nil {
			w.mu.Lock()
			s.mu.Lock()
			closed := s.closed || w.retired
			current := s.gen == gen
			s.mu.Unlock()
			if closed {
				w.mu.Unlock()
				r.refuse(call, fmt.Sprintf("extension %q was removed", id))
				return
			}
			if !current {
				w.mu.Unlock()
				continue
			}
			text := err.Error()
			// A failure that began in a turn is hidden while the turn runs, and the view sees the same neutral
			// words the card shows. Any other failure reaches the view as it always did.
			prev := w.serverNotice
			w.serverNotice = "Server: " + text
			if hidden := r.failureState(id, w); hidden {
				text = buildingLabel
				call.buildingReply = true
			} else if w.turnFailure {
				text = failedLabel
			} else {
				w.serverNotice = prev
			}
			if w.turnFailure && len(w.tree) > 0 {
				if refreshErr := r.refresh(id, w); refreshErr != nil {
					r.logf("registry: %s: %v", id, refreshErr)
				}
			}
			w.mu.Unlock()
			r.failMany(s, call, text, epoch, nil)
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
		s.inst, s.calling, inst = built, built, built
		s.mu.Unlock()
		break
	}
	res, err := inst.Call(r.life, exthost.Action, abi.EncodeAction(call.action, call.input))
	s.mu.Lock()
	closed := s.closed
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
		r.failMany(s, call, fmt.Sprintf("The server for %q stopped responding", id), epoch, inst)
	case errors.As(err, &missing):
		r.refuse(call, "the server module has no actions")
	case r.life.Err() != nil:
	default:
		r.refuse(call, "the server is not running")
	}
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
	s.epoch++
	if old == s.calling {
		old = nil
	}
	s.mu.Unlock()
	if old != nil {
		old.Close(context.Background())
	}
}

func (s *server) invalidate() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	return s.gen, s.inst != nil
}

// loadServer builds and instantiates the extension's server module. Its sanitized failure remains available for
// host disclosure; runCall applies the turn policy before answering waiting invokes.
func (r *Registry) loadServer(ctx context.Context, id string, s *server, gen uint64) (*exthost.Instance, error) {
	r.trackBuilds([]watcher.Module{{Extension: id, Kind: watcher.Server}})
	dir := filepath.Join(r.cfg.Workspace, id, "server")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("extension %q has no server module", id)
	}
	s.mu.Lock()
	build := s.builds[gen]
	owner := build == nil
	if owner {
		build = &serverBuild{done: make(chan struct{})}
		if s.builds == nil {
			s.builds = make(map[uint64]*serverBuild)
		}
		s.builds[gen] = build
	}
	s.mu.Unlock()
	if owner {
		mod, err := r.builder.Build(ctx, dir)
		build.wasm, build.err = mod.Wasm, err
		s.mu.Lock()
		delete(s.builds, gen)
		close(build.done)
		s.mu.Unlock()
	} else {
		select {
		case <-build.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if build.err != nil {
		return nil, r.reason("Build failed", id, build.err)
	}
	inst, err := r.host.Load(ctx, build.wasm, exthost.KindServer, exthost.WithLog(r.logExtension(id)))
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

func (r *Registry) failMany(s *server, call invocation, text string, epoch uint64, dead *exthost.Instance) {
	s.mu.Lock()
	if dead != nil && s.inst == dead {
		s.inst = nil
	}
	var rest, keep []invocation
	for _, c := range s.queue {
		if c.epoch <= epoch {
			rest = append(rest, c)
		} else {
			keep = append(keep, c)
		}
	}
	s.queue = keep
	s.mu.Unlock()
	for _, c := range append([]invocation{call}, rest...) {
		c.buildingReply = call.buildingReply && &c.from.srv == s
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
	if call.buildingReply {
		r.mu.Lock()
		building := r.building
		r.mu.Unlock()
		if !building {
			m.Payload = []byte(failedLabel)
			call.buildingReply = false
		}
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
		w.buildingReply = w.buildingReply || call.buildingReply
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
	calling := s.calling
	s.inst = nil
	s.mu.Unlock()
	if inst != nil {
		inst.Close(ctx)
	}
	if calling != nil && calling != inst {
		calling.Close(ctx)
	}
}
