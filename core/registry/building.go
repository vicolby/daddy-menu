package registry

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/vicolby/daddy-menu/core/changesession"
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// DetailsHandler is the handler id of the button that opens and closes the detail of a build failure that began in a
// turn. The card is the core's own, and the core handles a press on it; the id is the largest handler id, so it cannot
// collide with the handlers a running widget registers, which count up from small numbers.
const DetailsHandler uint32 = 1<<32 - 1

const (
	buildingLabel   = "Building…"
	failedLabel     = "Couldn't build this widget yet"
	showDetailLabel = "Show details"
	hideDetailLabel = "Hide details"
)

// BeginTurn marks the start of a turn. Until EndTurn, a build failure of a widget that the turn creates or edits is
// not shown: the widget says it is building, because the agent is still writing it and the failure is not news. A
// widget the turn does not touch shows its failures as it always does.
func (r *Registry) BeginTurn(session changesession.Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.building = true
	r.touched = map[string]bool{}
	r.session = session
}

// EndTurn marks the end of a turn and rebuilds the widgets it touched, from what is on disk, so a failure
// that was fixed leaves no trace and one that is still there is shown in person's words with its detail behind a
// button. It returns once those widgets have been sent.
func (r *Registry) EndTurn(ctx context.Context) error {
	r.mu.Lock()
	changesErr := r.recordTurnChanges()
	r.building = false
	r.session = nil
	touched := slices.Sorted(mapKeys(r.touched))
	r.mu.Unlock()
	if len(touched) == 0 {
		return changesErr
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()
	defer func() {
		r.mu.Lock()
		r.touched = nil
		r.mu.Unlock()
	}()
	var mods []watcher.Module
	for _, id := range touched {
		mods = append(mods, watcher.Module{Extension: id, Kind: watcher.View}, watcher.Module{Extension: id, Kind: watcher.Server})
	}

	return errors.Join(changesErr, r.Swap(ctx, mods))
}

// touch records the extensions a swap during a turn names or creates as ones the turn is working on.
func (r *Registry) touch(ids []string, named map[string]changed, created map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.building {
		return
	}
	for _, id := range ids {
		if _, ok := named[id]; ok || created[id] {
			r.touched[id] = true
		}
	}
}

func (r *Registry) recordTurnChanges() error {
	if r.session == nil {
		return nil
	}
	changes, err := r.session.Changes()
	for _, c := range changes {
		if c.Surface == changesession.SurfaceExtension {
			r.touched[c.Name] = true
		}
	}
	return err
}

func (r *Registry) failureState(id string, w *widget) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.touched[id] {
		if err := r.recordTurnChanges(); err != nil {
			r.logf("registry: read turn changes: %v", err)
		}
	}
	if r.touched[id] {
		w.turnFailure = true
	}
	return r.building && r.touched[id]
}

// refresh sends the widget's tree again, as the widget's own state now presents it. w.mu must be held.
func (r *Registry) refresh(id string, w *widget) error {
	return r.apply(id, w, outcome{inst: w.inst, tree: w.tree, root: rootHash(w.tree), reason: w.failed})
}

// toggleDetails opens or closes the detail of the widget's build failure. w.mu must be held.
func (r *Registry) toggleDetails(id string, w *widget) error {
	w.expanded = !w.expanded
	return r.refresh(id, w)
}

// notices returns the sanitized reasons of the swaps that failed while the previous instance kept serving.
func (w *widget) notices() []string {
	var out []string
	for _, n := range []string{w.viewNotice, w.serverNotice} {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// present returns the tree to send for a widget and its root hash: base is the widget's tree before any failure
// notice, and root its hash. A failure the widget carries is shown as it is, unless it began in a turn, when it is
// hidden while the turn runs and shown in person's words after. w.mu must be held.
func (r *Registry) present(id string, w *widget, base []byte, root uint64) ([]byte, uint64) {
	notices := w.notices()
	if w.failed == "" && len(notices) == 0 {
		w.turnFailure, w.expanded = false, false
		return base, root
	}
	masking := r.failureState(id, w)
	detail := strings.Join(notices, "\n")
	if w.failed != "" {
		detail = strings.Join(append([]string{w.failed}, notices...), "\n")
	}
	switch {
	case masking && w.failed != "":
		return r.finishOwn(id, view.Card(id, view.Text(buildingLabel)), base, root)
	case masking:
		return r.graft(id, base, root, view.Text(buildingLabel))
	case w.turnFailure && w.failed != "":
		return r.finishOwn(id, view.Card(id, failureNodes(w.expanded, detail)...), base, root)
	case w.turnFailure:
		return r.graft(id, base, root, view.Column(failureNodes(w.expanded, detail)...))
	case len(notices) == 0:
		return base, root
	}
	return r.graft(id, base, root, view.Status(abi.StateUnavailable, strings.Join(notices, "\n")))
}

// failureNodes is the person-worded failure: the plain sentence, and the button that opens the detail.
func failureNodes(expanded bool, detail string) []view.Node {
	label := showDetailLabel
	if expanded {
		label = hideDetailLabel
	}
	nodes := []view.Node{view.Status(abi.StateUnavailable, failedLabel), view.Button(label, DetailsHandler, nil)}
	if expanded {
		nodes = append(nodes, view.Text(detail))
	}
	return nodes
}

// finishOwn encodes a card the core builds in place of the widget's tree. A card built from constructors with no keys
// cannot fail to encode, so a failure keeps the base tree and is logged.
func (r *Registry) finishOwn(id string, card view.Node, base []byte, root uint64) ([]byte, uint64) {
	tree, err := view.Finish(card)
	if err != nil {
		r.logf("registry: %s: build the card: %v", id, err)
		return base, root
	}
	return tree, rootHash(tree)
}

// graft attaches a node to the root of base, or keeps base and logs when it cannot.
func (r *Registry) graft(id string, base []byte, root uint64, node view.Node) ([]byte, uint64) {
	sub, err := view.Finish(node)
	var grafted []byte
	if err == nil {
		grafted, err = abi.AppendRootChild(base, sub)
	}
	if err != nil {
		r.logf("registry: %s: attach the build state: %v", id, err)
		return base, root
	}
	return grafted, rootHash(grafted)
}
