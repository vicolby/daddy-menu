package registry

import (
	"fmt"
	"strings"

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

// present returns the tree to send for widget id in state s, and its root hash. s must have a tree. masked reports that
// a turn is running, so a failure says only that the widget is building. Otherwise a failure worded for a person shows
// the plain sentence and its detail button, and a raw failure shows as it is: the error card itself, or the tree with
// its notices attached.
// present reads nothing but its arguments and changes nothing. A card or notice that cannot be encoded leaves the tree
// without it, and the error says why.
func present(id string, s state, masked bool) ([]byte, uint64, error) {
	base, root := s.tree()
	reason, notices := s.card.reason, s.notices()
	if reason == "" && len(notices) == 0 {
		return base, root, nil
	}
	detail := strings.Join(notices, "\n")
	if reason != "" {
		detail = strings.Join(append([]string{reason}, notices...), "\n")
	}
	switch {
	case masked && reason != "":
		return own(view.Card(id, view.Text(buildingLabel)), base, root)
	case masked:
		return graft(base, root, view.Text(buildingLabel))
	case s.wording != raw && reason != "":
		return own(view.Card(id, failureNodes(s.wording == unfolded, detail)...), base, root)
	case s.wording != raw:
		return graft(base, root, view.Column(failureNodes(s.wording == unfolded, detail)...))
	case len(notices) == 0:
		return base, root, nil
	}
	return graft(base, root, view.Status(abi.StateUnavailable, strings.Join(notices, "\n")))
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

// own encodes a card the core builds in place of the widget's tree. A card built from constructors with no keys cannot
// fail to encode, so a failure keeps the base tree.
func own(c view.Node, base []byte, root uint64) ([]byte, uint64, error) {
	tree, err := view.Finish(c)
	if err != nil {
		return base, root, fmt.Errorf("build the card: %w", err)
	}
	return tree, rootHash(tree), nil
}

// graft attaches a node to the root of base, or keeps base when it cannot.
func graft(base []byte, root uint64, node view.Node) ([]byte, uint64, error) {
	sub, err := view.Finish(node)
	var grafted []byte
	if err == nil {
		grafted, err = abi.AppendRootChild(base, sub)
	}
	if err != nil {
		return base, root, fmt.Errorf("attach the build state: %w", err)
	}
	return grafted, rootHash(grafted), nil
}
