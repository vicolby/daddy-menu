package registry

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// errorCardTree is the core's own widget tree for a widget that cannot be served: a card titled by the extension id
// holding an unavailable status that carries the sanitized reason. It also returns the tree's root hash.
func errorCardTree(id, reason string) ([]byte, uint64) {
	tree, err := view.Finish(view.Card(id, view.Status(abi.StateUnavailable, reason)))
	if err != nil {
		// The card is built from constructors with no keys, so this cannot happen.
		panic("registry: error card: " + err.Error())
	}
	decoded, err := abi.Decode(tree)
	if err != nil {
		panic("registry: error card: " + err.Error())
	}
	return tree, decoded.Nodes[0].Hash
}
