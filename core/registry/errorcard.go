package registry

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// errorCard is the core's own widget tree for a widget that cannot be served: a card titled by the extension id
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
// A path is rewritten only where it ends at a path boundary, so a sibling that shares its prefix is left alone.
type sanitizer struct {
	rules []rule
}

type rule struct {
	re *regexp.Regexp
	// repl is what the path becomes; the boundary that follows it is kept, except that a directory's own "/" is dropped.
	repl string
	// dropSlash removes the "/" that follows a directory, so its contents become relative paths.
	dropSlash bool
}

// boundary is what may follow a path: a separator or the punctuation and space that end a path in a message.
const boundary = `([/\s:'"(),;` + "`" + `]|$)`

// newSanitizer returns a sanitizer for the given directories and home directory. An empty path is skipped.
func newSanitizer(home string, dirs ...string) sanitizer {
	var s sanitizer
	// Longer directories go first, so a directory inside another is not half rewritten.
	slices.SortStableFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		if d != "" {
			s.rules = append(s.rules, rule{re: regexp.MustCompile(regexp.QuoteMeta(d) + boundary), repl: ".", dropSlash: true})
		}
	}
	if home != "" {
		s.rules = append(s.rules, rule{re: regexp.MustCompile(regexp.QuoteMeta(home) + boundary), repl: "~"})
	}
	return s
}

func (s sanitizer) replace(text string) string {
	for _, r := range s.rules {
		text = r.re.ReplaceAllStringFunc(text, func(m string) string {
			sep := r.re.FindStringSubmatch(m)[1]
			if sep == "/" && r.dropSlash {
				return ""
			}
			return r.repl + sep
		})
	}
	return text
}

func (s sanitizer) clean(text string) string {
	text = strings.ToValidUTF8(text, "�")
	text = s.replace(text)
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
