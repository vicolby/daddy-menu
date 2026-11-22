package registry

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// changed is which modules of one extension a batch names.
type changed struct{ view, server bool }

// Swap applies a batch of changed modules to the running extensions.
//
// A new extension directory becomes a new widget, built, rendered, and sent shown as at launch, and a removed one is
// closed and reported with wire.WidgetRemoved. For an extension that is running, each changed module is rebuilt and
// instantiated beside the instance that serves, and only a module that builds, instantiates, and (for a view) renders
// replaces it: the new instance starts with fresh state, the old one is closed, and the widget's tree is sent and the
// widget receives shown, so it fetches its data through the new code.
// A module that fails keeps the old instance serving, and the sanitized reason is attached to the widget's card until
// a later swap of that module succeeds. A widget with no instance to keep, as when its first build failed or its
// instance was cut off, gets the error card for the failure, or its fresh tree on success.
// A server module that has not been instantiated yet is not built here: the next invoke builds it from the new source.
// A module that is not named is left alone, and so is a module of an extension that is not running.
func (r *Registry) Swap(ctx context.Context, modules []watcher.Module) error {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return errors.New("registry: closed")
	}
	named := map[string]changed{}
	for _, m := range modules {
		c := named[m.Extension]
		switch m.Kind {
		case watcher.View:
			c.view = true
		case watcher.Server:
			c.server = true
		}
		named[m.Extension] = c
	}
	ids, widgets, created, err := r.reconcile(ctx)
	if err != nil {
		return err
	}
	var jobIDs []string
	var jobs []*widget
	for i, id := range ids {
		if _, ok := named[id]; ok || created[id] {
			jobIDs, jobs = append(jobIDs, id), append(jobs, widgets[i])
		}
	}
	return forEach(ctx, jobIDs, jobs, func(ctx context.Context, id string, w *widget, slots slots) error {
		if created[id] {
			return r.start(ctx, id, w, slots)
		}
		return r.swap(ctx, id, w, named[id], slots)
	})
}

// start builds, renders, and shows a widget that was just added.
func (r *Registry) start(ctx context.Context, id string, w *widget, slots slots) error {
	if !slots.acquire(ctx) {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.retired {
		slots.release()
		return nil
	}
	o := r.prepare(ctx, id, w)
	slots.release()
	return r.settle(ctx, id, w, o)
}

// swap replaces the changed modules of the running widget w, as Swap describes.
func (r *Registry) swap(ctx context.Context, id string, w *widget, c changed, slots slots) error {
	var next *exthost.Instance
	var nextOut outcome
	if c.view {
		if !slots.acquire(ctx) {
			return nil
		}
		next, nextOut = r.build(ctx, id)
		slots.release()
		if err := ctx.Err(); err != nil {
			if next != nil {
				next.Close(ctx)
			}
			return err
		}
	}
	var srv *exthost.Instance
	var srvReason string
	rebuildServer := c.server && w.srv.loaded()
	if rebuildServer {
		if !slots.acquire(ctx) {
			if next != nil {
				next.Close(ctx)
			}
			return nil
		}
		var err error
		if srv, err = r.loadServer(id); err != nil {
			srvReason = "Server: " + err.Error()
		}
		slots.release()
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.retired || r.life.Err() != nil {
		for _, inst := range []*exthost.Instance{next, srv} {
			if inst != nil {
				inst.Close(ctx)
			}
		}
		return nil
	}
	// swapped is set when new code now serves, so the widget is shown and fetches through it. A failed module changes
	// nothing a view could fetch differently.
	swapped := false
	if c.view {
		swappedView, err := r.installView(ctx, id, w, next, nextOut)
		if err != nil {
			if srv != nil {
				srv.Close(ctx)
			}
			return err
		}
		swapped = swappedView
	}
	if c.server {
		switch {
		case srv != nil:
			w.srv.install(srv)
			w.serverNotice = ""
			swapped = true
		case srvReason != "":
			w.serverNotice = srvReason
		default:
			// Nothing was running, so the next invoke builds from the new source, and there is no old instance a
			// notice could say still serves.
			w.srv.invalidate()
			w.serverNotice = ""
			swapped = true
		}
	}
	if w.inst != nil {
		// The notices changed what the card shows even when the view kept serving, so the tree is sent again.
		if err := r.apply(id, w, outcome{inst: w.inst, tree: w.good, root: rootHash(w.good)}); err != nil {
			return err
		}
	}
	if w.inst != nil && swapped {
		w.needShown = true
		return r.deliver(ctx, id, w, abi.Event{Kind: abi.EventShown})
	}
	return nil
}

// build builds, instantiates, and renders a widget's view module on a fresh instance. A failure is the outcome that
// describes it, with a nil instance.
func (r *Registry) build(ctx context.Context, id string) (*exthost.Instance, outcome) {
	inst, failed := r.load(ctx, id)
	if failed != nil {
		return nil, *failed
	}
	o := r.render(ctx, id, inst)
	if o.inst == nil {
		return nil, o
	}
	return inst, o
}

// installView makes a freshly built view instance, or its failure, the widget's state, and reports whether the widget
// now runs new code or a new outcome of its own. w.mu must be held.
func (r *Registry) installView(ctx context.Context, id string, w *widget, next *exthost.Instance, o outcome) (bool, error) {
	if next == nil && w.inst != nil && o.reason != "" {
		// The old instance keeps serving, and the card says why the edit did not take.
		w.viewNotice = o.reason
		return false, nil
	}
	old := w.inst
	w.viewNotice = ""
	err := r.apply(id, w, o)
	if old != nil && old != w.inst {
		old.Close(ctx)
	}
	w.needShown = true
	return true, err
}

// withNotice attaches the widget's failure notices to tree, the tree its instance rendered, and returns the tree to
// send and its root hash. Without a notice it returns tree and root unchanged.
func (r *Registry) withNotice(id string, w *widget, tree []byte, root uint64) ([]byte, uint64) {
	var reasons []string
	for _, n := range []string{w.viewNotice, w.serverNotice} {
		if n != "" && !slices.Contains(reasons, n) {
			reasons = append(reasons, n)
		}
	}
	if len(reasons) == 0 {
		return tree, root
	}
	notice, err := view.Finish(view.Status(abi.StateUnavailable, strings.Join(reasons, "\n")))
	var grafted []byte
	if err == nil {
		grafted, err = abi.AppendRootChild(tree, notice)
	}
	if err != nil {
		r.logf("registry: %s: attach the build error: %v", id, err)
		return tree, root
	}
	return grafted, rootHash(grafted)
}

// rootHash returns the root hash of an encoded tree the registry already validated, or zero.
func rootHash(tree []byte) uint64 {
	decoded, err := abi.Decode(tree)
	if err != nil {
		panic(fmt.Sprintf("registry: stored tree does not decode: %v", err))
	}
	return decoded.Nodes[0].Hash
}
