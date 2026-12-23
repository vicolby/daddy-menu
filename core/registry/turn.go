package registry

import (
	"context"
	"maps"
	"slices"

	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/watcher"
)

// turn is the turn-masking policy: whether a turn is running, and which modules were built while it ran.
// Between BeginTurn and EndTurn every build failure is masked as building, because the agent may still be writing the
// widget. A failure met during the turn, or in a widget the turn built, is worded for a person once the turn ends.
// Any other failure shows as the host or the toolchain reported it.
// turn does no locking; the registry holds r.mu around every use of it, and the policy's methods on the registry below
// are the only code that reads or writes it.
type turn struct {
	building bool
	touched  map[string]changed
}

// track records modules as built during the turn. Outside a turn it does nothing.
func (t *turn) track(modules []watcher.Module) {
	if !t.building {
		return
	}
	if t.touched == nil {
		t.touched = map[string]changed{}
	}
	for _, module := range modules {
		c := t.touched[module.Extension]
		c.view = c.view || module.Kind == watcher.View
		c.server = c.server || module.Kind == watcher.Server
		t.touched[module.Extension] = c
	}
}

// BeginTurn marks the start of a turn. Until EndTurn, no build failure is shown: a widget that fails to build says it is
// building, because the agent may still be writing it and the failure is not news.
func (r *Registry) BeginTurn(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.turn.building = true
	return nil
}

// EndTurn ends the turn and rebuilds, from disk, every module the changes name or the turn built, together with the
// views of the servers among them, so each failure the turn masked is shown in a person's words or is gone.
func (r *Registry) EndTurn(ctx context.Context, changes ...changesession.Change) error {
	var pending []watcher.Module
	for _, change := range changes {
		if change.Surface == changesession.SurfaceExtension {
			pending = append(pending, watcher.Affected(r.cfg.Workspace, change.Name)...)
		}
	}
	r.trackBuilds(pending)
	r.mu.Lock()
	r.turn.building = false
	touched := r.turn.touched
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.turn.touched = nil
		r.mu.Unlock()
	}()
	if len(touched) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()
	var mods []watcher.Module
	for _, id := range slices.Sorted(maps.Keys(touched)) {
		if touched[id].view || touched[id].server {
			mods = append(mods, watcher.Module{Extension: id, Kind: watcher.View})
		}
		if touched[id].server {
			mods = append(mods, watcher.Module{Extension: id, Kind: watcher.Server})
		}
	}
	return r.Swap(ctx, mods)
}

// trackBuilds records modules as built during the turn, if one is running.
func (r *Registry) trackBuilds(modules []watcher.Module) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turn.track(modules)
}

// mask applies the policy to the failure widget id carries in w, with w.mu held, before the widget is presented. It
// records the failing modules as built during the turn, words the failure for a person once the turn has touched the
// widget, and reports whether the failure is masked as building because the turn is still running. A widget with no
// failure goes back to raw wording.
func (r *Registry) mask(id string, w *widget) bool {
	if !w.failing() {
		w.wording = raw
		return false
	}
	modules := []watcher.Module{{Extension: id, Kind: watcher.View}}
	if w.serverNotice != "" {
		modules = append(modules, watcher.Module{Extension: id, Kind: watcher.Server})
	}
	r.mu.Lock()
	r.turn.track(modules)
	_, touched := r.turn.touched[id]
	masked := r.turn.building
	r.mu.Unlock()
	if (masked || touched) && w.wording == raw {
		w.wording = folded
	}
	return masked
}

// serverFailed applies the policy to a failed build of widget id's server module, with w.mu held, and returns the text
// the waiting invokes are answered with, and whether that is the neutral building reply.
// While a turn runs the failure is masked and the invokes hear that the server is building. A failure the turn touched,
// or one already worded for a person, becomes the widget's server notice and the invokes hear the plain sentence. Any
// other failure reaches the invokes as reason and leaves the widget's notices as they were.
func (r *Registry) serverFailed(id string, w *widget, reason string) (text string, building bool) {
	prev := w.serverNotice
	w.serverNotice = "Server: " + reason
	if r.mask(id, w) {
		return buildingLabel, true
	}
	if w.wording != raw {
		return failedLabel, false
	}
	w.serverNotice = prev
	return reason, false
}

// settledReply rewords a neutral building reply that is delivered after its turn ended: the build it waited on failed,
// so the view hears the plain failure sentence instead and the reply no longer counts as a building reply.
func (r *Registry) settledReply(call *invocation, payload *[]byte) {
	if !call.buildingReply {
		return
	}
	r.mu.Lock()
	building := r.turn.building
	r.mu.Unlock()
	if !building {
		*payload = []byte(failedLabel)
		call.buildingReply = false
	}
}

// retiresOnFailure reports whether a failed final rebuild of widget id's view replaces the serving instance instead of
// attaching a notice to it. That is so once the turn has ended and its touched server answered the instance with a
// building reply, which must not outlive the turn.
func (r *Registry) retiresOnFailure(id string, buildingReply bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return buildingReply && !r.turn.building && r.turn.touched[id].server
}
