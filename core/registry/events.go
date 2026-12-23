package registry

import (
	"context"
	"sync"

	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// events routes the shell's input and the popover's shown to the widgets. Each widget has its own queue and worker, so
// the events for one widget run in the order they arrived while a slow widget holds up neither the others nor the
// caller. A queue is keyed by extension id and resolved to its widget only when its event is delivered.
type events struct {
	mu     sync.Mutex
	closed bool
	queues map[string][]queued
	// pending counts the events queued or being delivered; idle is signaled when it reaches zero.
	pending int
	idle    sync.Cond
}

// queued is one event waiting on a widget's queue, with the context of the call that queued it.
type queued struct {
	ctx   context.Context
	event abi.Event
}

// Shown queues the shown event on the queue of every widget the registry runs, as the popover opens, and returns at
// once; Settle waits for the deliveries. An event whose ctx has ended by its turn, or that is queued after Close, is
// dropped.
func (r *Registry) Shown(ctx context.Context) {
	ids := r.Extensions()
	q := &r.events
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, id := range ids {
		r.enqueue(ctx, id, abi.Event{Kind: abi.EventShown})
	}
}

// Input queues the shell's input on its widget's queue and returns at once, as Shown does: a press, the text of a field,
// or the option a select chose. The value is the shell's to carry and the widget's to read, so it is never logged. An
// action this core does not know is dropped, since delivering it as a press would run a handler the user never pressed.
func (r *Registry) Input(ctx context.Context, m wire.Input) {
	event := abi.Event{Handler: m.Handler, Payload: m.Payload}
	switch m.Action {
	case wire.InputPress:
		event.Kind = abi.EventPress
	case wire.InputText:
		event.Kind, event.Value = abi.EventInput, m.Value
	case wire.InputChoice:
		event.Kind, event.Value = abi.EventChange, m.Value
	default:
		return
	}
	q := &r.events
	q.mu.Lock()
	defer q.mu.Unlock()
	r.enqueue(ctx, m.ExtensionID, event)
}

// enqueue appends event to the widget's queue, starting its worker on first use. r.events.mu must be held.
func (r *Registry) enqueue(ctx context.Context, id string, event abi.Event) {
	q := &r.events
	if q.closed {
		return
	}
	q.pending++
	if list, ok := q.queues[id]; ok {
		q.queues[id] = append(list, queued{ctx: ctx, event: event})
		return
	}
	if q.queues == nil {
		q.queues = map[string][]queued{}
	}
	q.queues[id] = []queued{{ctx: ctx, event: event}}
	go r.work(id)
}

// work delivers the events on id's queue in order until it is empty.
func (r *Registry) work(id string) {
	q := &r.events
	for {
		q.mu.Lock()
		list := q.queues[id]
		if len(list) == 0 {
			delete(q.queues, id)
			q.mu.Unlock()
			return
		}
		next := list[0]
		list[0] = queued{}
		q.queues[id] = list[1:]
		q.mu.Unlock()
		r.deliverQueued(id, next)
		q.mu.Lock()
		q.pending--
		if q.pending == 0 {
			q.idle.Broadcast()
		}
		q.mu.Unlock()
	}
}

// deliverQueued delivers one queued event, unless its context or the registry has ended. The delivery ends with
// either.
func (r *Registry) deliverQueued(id string, next queued) {
	if next.ctx.Err() != nil || r.life.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(next.ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()
	if err := r.Deliver(ctx, id, next.event); err != nil {
		r.logf("registry: %s: deliver: %v", id, err)
	}
}

// wait returns once no event is queued or being delivered.
func (q *events) wait() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.pending > 0 {
		q.idle.Wait()
	}
}

// close drops every event queued from now on.
func (q *events) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
}
