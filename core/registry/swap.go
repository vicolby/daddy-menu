package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// changed is which modules of one extension a batch names.
type changed struct{ view, server bool }

// Swap applies a batch of changed modules to the running extensions.
//
// A new extension directory becomes a new widget, with both present modules built before shown, and a removed one is
// closed and reported with wire.WidgetRemoved. For an extension that is running, each changed module is rebuilt and
// instantiated beside the instance that serves, and only a module that builds, instantiates, and (for a view) renders
// replaces it: the new instance starts with fresh state, the old one is closed, and the widget's tree is sent and the
// widget receives shown, so it fetches its data through the new code.
// A failed build, instantiation, or first view render keeps the serving instance and attaches a sanitized notice to
// its card. With no serving view, a failure produces an error card; a cut-off produces wire.WidgetStopped instead.
// Server notices survive view failures and recovery until a successful server swap clears them.
// EndTurn rebuilds the views of affected servers to retire transient Building results. If a serving view successfully
// received a neutral Building reply from its own server through on_message and its final rebuild fails, that failure
// replaces the instance, even if the server has been repaired. Replacing the view clears its record of that reply.
// A view-only failure or a server-swap notice alone keeps the working view with a notice. Already-answered
// cross-extension callers retain their neutral result until their next invocation or view replacement; EndTurn does
// not revise past answers. A neutral reply delivered after the turn ends becomes the plain failure sentence instead.
// A module that is not named is left alone, and so is a module of an extension that is not running.
func (r *Registry) Swap(ctx context.Context, modules []watcher.Module) error {
	r.trackBuilds(modules)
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
	ids, widgets, created, err := r.beginSwap(ctx)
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
		c := named[id]
		if created[id] {
			c = changed{view: true, server: true}
		}
		return r.swap(ctx, id, w, c, slots)
	})
}

// beginSwap reconciles the widget set under syncMu, which is released before any build or extension call runs.
func (r *Registry) beginSwap(ctx context.Context) ([]string, []*widget, map[string]bool, error) {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil, nil, nil, errors.New("registry: closed")
	}
	return r.reconcile(ctx)
}

// swap replaces the changed modules of the running widget w, as Swap describes.
func (r *Registry) swap(ctx context.Context, id string, w *widget, c changed, slots slots) error {
	w.swapMu.Lock()
	defer w.swapMu.Unlock()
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
	var srvGen uint64
	rebuildServer := false
	if c.server {
		srvGen, rebuildServer = w.srv.invalidate()
		_, err := os.Stat(filepath.Join(r.cfg.Workspace, id, "server"))
		rebuildServer = rebuildServer || !os.IsNotExist(err)
	}
	if rebuildServer {
		if !slots.acquire(ctx) {
			if next != nil {
				next.Close(ctx)
			}
			return nil
		}
		var err error
		if srv, err = r.loadServer(ctx, id, &w.srv, srvGen); err != nil {
			srvReason = "Server: " + err.Error()
		}
		slots.release()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.phase == retired || r.life.Err() != nil || ctx.Err() != nil {
		for _, inst := range []*exthost.Instance{next, srv} {
			if inst != nil {
				inst.Close(ctx)
			}
		}
		return ctx.Err()
	}
	// swapped is set when new code now serves, so the widget is shown and fetches through it. A failed module changes
	// nothing a view could fetch differently.
	swapped := false
	if c.server {
		switch {
		case srv != nil:
			w.srv.install(srv)
			w.serverNotice = ""
			swapped = true
		case srvReason != "":
			w.serverNotice = srvReason
		default:
			w.serverNotice = ""
		}
	}
	if c.view {
		swappedView, err := r.installView(ctx, id, w, next, nextOut)
		if err != nil {
			return err
		}
		swapped = swapped || swappedView
	}
	if w.hasTree() {
		// The notices changed what the card shows even when the view kept serving, so the tree is sent again.
		if err := r.publish(id, w); err != nil {
			return err
		}
	}
	if w.phase == serving && swapped {
		w.live.shown = false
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
	if next == nil && w.phase == serving && o.reason != "" && !r.retiresOnFailure(id, w.live.buildingReply) {
		// The old instance keeps serving, and the card says why the edit did not take.
		w.live.viewNotice = o.reason
		return false, nil
	}
	old := w.live.inst
	w.live.viewNotice = ""
	err := r.apply(id, w, o)
	if old != nil && old != w.live.inst {
		old.Close(ctx)
	}
	return true, err
}

// rootHash returns the root hash of an encoded tree the registry already validated. It panics on a tree that does not decode.
func rootHash(tree []byte) uint64 {
	decoded, err := abi.Decode(tree)
	if err != nil {
		panic(fmt.Sprintf("registry: stored tree does not decode: %v", err))
	}
	return decoded.Nodes[0].Hash
}
