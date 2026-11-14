package registry

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// errorCard is the host-generated tree of a widget that cannot be served: a card titled by the extension id
// holding an unavailable status that carries the sanitized reason. It also returns the tree's root hash.
func errorCard(id, reason string) ([]byte, uint64) {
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

// maxReason bounds the reason an error card carries.
const maxReason = 2000

// sanitizer makes error text from outside the registry safe to show: paths under the workspace and state
// directory become relative, the home directory becomes ~, control characters go, and the length is bounded.
type sanitizer struct {
	replacer *strings.Replacer
}

// newSanitizer returns a sanitizer for the given directories and home directory. An empty path is skipped.
func newSanitizer(home string, dirs ...string) sanitizer {
	var pairs []string
	for _, d := range dirs {
		if d != "" {
			pairs = append(pairs, d+"/", "", d, ".")
		}
	}
	if home != "" {
		pairs = append(pairs, home, "~")
	}
	return sanitizer{replacer: strings.NewReplacer(pairs...)}
}

func (s sanitizer) clean(text string) string {
	text = strings.ToValidUTF8(text, "�")
	text = s.replacer.Replace(text)
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, text)
	text = strings.TrimSpace(text)
	if len(text) > maxReason {
		cut := maxReason
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "..."
	}
	return text
}
