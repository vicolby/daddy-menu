// Package sanitize makes error text from outside the core safe to show to the user.
package sanitize

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLen bounds the text Clean returns, before its "..." marker.
const MaxLen = 2000

// boundary is what may follow a path: a separator, space, or the punctuation and closing brackets that end a path in a
// message, or a "." that ends a sentence (followed by space or the end). A "." inside a name, as in "ws.bak", is not one.
const boundary = `([/\s:'"(),;!?\[\]{}<>|` + "`" + `]|\.(?:\s|$)|$)`

// homePaths returns the user's home directory and its resolved form, or nil when there is none worth rewriting.
func homePaths() []string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" || h == string(filepath.Separator) {
		return nil
	}
	return withResolved(h)
}

type rule struct {
	re *regexp.Regexp
	// repl is what the path becomes; the boundary that follows it is kept, except that a directory's own "/" is dropped.
	repl string
	// dropSlash removes the "/" that follows a directory, so its contents become relative paths.
	dropSlash bool
	// keepBare leaves the directory itself as written, so only paths under it change.
	keepBare bool
}

// Sanitizer rewrites paths in text: a directory it was built with becomes ".", and paths under it become relative;
// the home directory becomes ~. A path is rewritten only where it ends at a path boundary, so a sibling that shares
// its prefix is left alone. Use New. It is safe for concurrent use.
type Sanitizer struct {
	rules []rule
}

// New returns a Sanitizer for dirs. Each directory is also matched by its symlink-resolved form. An empty dir is skipped.
// The home directory and each dir are resolved here, once, not per call.
func New(dirs ...string) *Sanitizer { return build(false, dirs) }

// NewRelative is New except that a directory itself is left as written, so the home rule may still shorten it;
// only paths under a directory become relative to it.
func NewRelative(dirs ...string) *Sanitizer { return build(true, dirs) }

func build(keepBare bool, dirs []string) *Sanitizer {
	var all []string
	for _, d := range dirs {
		if d != "" {
			all = append(all, withResolved(d)...)
		}
	}
	// Longer directories go first, so a directory inside another is not half rewritten.
	slices.SortStableFunc(all, func(a, b string) int { return len(b) - len(a) })
	all = slices.Compact(all)
	s := &Sanitizer{}
	for _, d := range all {
		s.rules = append(s.rules, rule{re: regexp.MustCompile(regexp.QuoteMeta(d) + boundary), repl: ".", dropSlash: true, keepBare: keepBare})
	}
	homes := homePaths()
	slices.SortStableFunc(homes, func(a, b string) int { return len(b) - len(a) })
	for _, h := range homes {
		s.rules = append(s.rules, rule{re: regexp.MustCompile(regexp.QuoteMeta(h) + boundary), repl: "~"})
	}
	return s
}

// Paths rewrites the paths in text and changes nothing else.
func (s *Sanitizer) Paths(text string) string {
	for _, r := range s.rules {
		text = r.re.ReplaceAllStringFunc(text, func(m string) string {
			sep := r.re.FindStringSubmatch(m)[1]
			if sep == "/" && r.dropSlash {
				return ""
			}
			if r.keepBare {
				return m
			}
			return r.repl + sep
		})
	}
	return text
}

// Clean drops control characters other than newline and tab, rewrites the paths in text, trims space,
// and bounds the length. The length is cut after the rewrite, so a path is never left half rewritten.
func (s *Sanitizer) Clean(text string) string {
	text = strings.ToValidUTF8(text, "�")
	// Control characters go first, so one right after a path cannot hide that path's boundary.
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, text)
	text = s.Paths(text)
	text = strings.TrimSpace(text)
	if len(text) > MaxLen {
		cut := MaxLen
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "..."
	}
	return text
}

// withResolved returns the absolute, cleaned path and, when it differs, its symlink-resolved form.
func withResolved(path string) []string {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	paths := []string{path}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != path {
		paths = append(paths, resolved)
	}
	return paths
}
