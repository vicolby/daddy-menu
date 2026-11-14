package turn

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxDetail bounds the text one status or result carries to the shell.
const maxDetail = 2000

// sanitizer makes text from outside the core safe to show: paths under the workspace become relative,
// the home directory becomes ~, control characters go, and the length is bounded.
type sanitizer struct {
	replacer *strings.Replacer
}

// newSanitizer returns a sanitizer for the given workspace paths (its literal path and its resolved path) and home directory.
// An empty path is skipped.
func newSanitizer(home string, workspaces ...string) sanitizer {
	var pairs []string
	for _, w := range workspaces {
		if w == "" {
			continue
		}
		pairs = append(pairs, w+"/", "", w, ".")
	}
	if home != "" {
		pairs = append(pairs, home, "~")
	}
	return sanitizer{replacer: strings.NewReplacer(pairs...)}
}

func (s sanitizer) clean(text string) string {
	text = strings.ToValidUTF8(text, "�")
	if len(text) > maxDetail {
		cut := maxDetail
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "..."
	}
	text = s.replacer.Replace(text)
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, text)
	return strings.TrimSpace(text)
}
