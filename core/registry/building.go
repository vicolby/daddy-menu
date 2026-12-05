package registry

import (
	"context"
	"slices"
	"strings"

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

// BeginTurn marks the start of a turn. Until EndTurn, no build failure is shown: a widget that fails to build says it is
// building, because the agent may still be writing it and the failure is not news. Nothing tracks which extensions the
// turn touches.
func (r *Registry) BeginTurn() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.building = true
}

// EndTurn marks the end of a turn and rebuilds the widgets whose failure it hid, from what is on disk, so a failure
// that was fixed leaves no trace and one that is still there is shown in person's words with its detail behind a
// button. It returns once those widgets have been sent. ctx bounds the rebuild, and so does the registry's lifetime.
func (r *Registry) EndTurn(ctx context.Context) error {
	r.mu.Lock()
	r.building = false
	masked := r.masked
	r.masked = nil
	r.mu.Unlock()
	if len(masked) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()
	var mods []watcher.Module
	for _, id := range slices.Sorted(mapKeys(masked)) {
		if masked[id].view {
			mods = append(mods, watcher.Module{Extension: id, Kind: watcher.View})
		}
		if masked[id].server {
			mods = append(mods, watcher.Module{Extension: id, Kind: watcher.Server})
		}
	}
	return r.Swap(ctx, mods)
}

// failureState reports whether the widget's failure is hidden because a turn is running, and remembers what was hidden
// so EndTurn rebuilds it. A failure that appears while a turn runs is a turn failure for as long as it lasts, so it is
// worded for a person once the turn ends. w.mu must be held.
func (r *Registry) failureState(id string, w *widget) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.building {
		if r.masked == nil {
			r.masked = map[string]changed{}
		}
		r.masked[id] = changed{view: w.failed != "" || w.viewNotice != "", server: w.serverNotice != ""}
		w.turnFailure = true
	}
	return r.building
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
