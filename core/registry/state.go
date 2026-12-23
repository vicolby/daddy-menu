package registry

import (
	"slices"

	"github.com/vicolby/daddy-menu/core/exthost"
)

// phase is where a widget is in its life. A widget starts loading and ends retired; between, each applied outcome moves
// it to serving, errorCard, or stopped.
type phase uint8

const (
	// loading is a new widget whose first outcome has not been applied. It has no instance and no tree.
	loading phase = iota
	// serving is a widget an instance serves. Its live data holds the instance and the instance's last render.
	serving
	// errorCard is a widget no instance can serve. Its card data holds the core's error card and the reason for it.
	errorCard
	// stopped is a widget whose instance was cut off. It has no tree, and it ignores input until its next shown event
	// runs a fresh instance.
	stopped
	// retired is a widget whose extension was removed or whose registry closed. Nothing runs on it again.
	retired
)

// live is the data of a serving widget. It belongs to one instance: a new instance starts it afresh.
type live struct {
	inst *exthost.Instance
	// tree is the instance's last render before any notice, and root its root hash. tree is nil only while a fresh
	// instance's first render is in flight.
	tree []byte
	root uint64
	// shown is set once inst has been sent the shown event.
	shown bool
	// buildingReply is set once inst received the neutral building reply from its own server through on_message.
	buildingReply bool
	// viewNotice is the sanitized reason a swap of the view module failed while inst kept serving.
	viewNotice string
}

// card is the data of a widget that shows an error card.
type card struct {
	tree   []byte
	root   uint64
	reason string
}

// wording is how a widget puts its failure into words.
type wording uint8

const (
	// raw shows the failure as the host or the toolchain reported it, for a failure that did not begin in a turn.
	raw wording = iota
	// folded shows a failure that began in a turn as one plain sentence with its detail closed.
	folded
	// unfolded is folded with the detail open.
	unfolded
)

// state is what a widget is and what it presents. Only the data of the current phase is set: live while serving,
// card while it shows an error card. serverNotice and wording belong to the widget, not to an instance, so they outlive
// phase changes.
type state struct {
	phase phase
	live  live
	card  card
	// serverNotice is the sanitized reason a build of the server module failed. It rides whatever tree the widget
	// presents until a later swap of the server module clears or replaces it.
	serverNotice string
	// wording is how the widget's failure is worded. It returns to raw once the widget has no failure.
	wording wording
}

// serve makes inst serve the widget with tree, its render, and root, the tree's root hash. The instance already serving
// keeps its live data; any other instance starts it afresh.
func (s *state) serve(inst *exthost.Instance, tree []byte, root uint64) {
	if s.phase != serving || s.live.inst != inst {
		s.live = live{inst: inst}
	}
	s.phase, s.card = serving, card{}
	s.live.tree, s.live.root = tree, root
}

// showCard makes the widget show the error card tree, with root its root hash, for reason.
func (s *state) showCard(tree []byte, root uint64, reason string) {
	s.phase, s.live, s.card = errorCard, live{}, card{tree: tree, root: root, reason: reason}
}

// stop records that the widget's instance was cut off.
func (s *state) stop() {
	s.phase, s.live, s.card = stopped, live{}, card{}
}

// retire records that nothing runs on the widget again, and returns the instance that served it, if any, for the caller
// to close.
func (s *state) retire() *exthost.Instance {
	inst := s.live.inst
	s.phase, s.live, s.card = retired, live{}, card{}
	return inst
}

// tree returns the tree the widget presents before notices, and its root hash: the serving instance's render, or the
// error card. It is nil in every other phase.
func (s *state) tree() ([]byte, uint64) {
	switch s.phase {
	case serving:
		return s.live.tree, s.live.root
	case errorCard:
		return s.card.tree, s.card.root
	}
	return nil, 0
}

// hasTree reports whether the widget has a tree to present.
func (s *state) hasTree() bool {
	tree, _ := s.tree()
	return len(tree) > 0
}

// notices returns the sanitized reasons of the swaps that failed while the widget kept going, without duplicates.
func (s *state) notices() []string {
	var out []string
	for _, n := range []string{s.live.viewNotice, s.serverNotice} {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// failing reports whether the widget carries a failure: an error card, or a notice on the tree it presents.
func (s *state) failing() bool {
	return s.card.reason != "" || len(s.notices()) > 0
}

// sentRoot is the root hash of the tree the shell holds for a widget. It holds none before the widget's first tree and
// after wire.WidgetStopped.
type sentRoot struct {
	root uint64
	ok   bool
}

// holds reports whether the shell holds the tree with root hash root.
func (s sentRoot) holds(root uint64) bool { return s.ok && s.root == root }
