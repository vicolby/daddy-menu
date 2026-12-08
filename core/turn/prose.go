package turn

import (
	"regexp"
	"strings"
)

// The agent writes Markdown, and the status line is plain text, so prose keeps the agent's words and drops the syntax
// around them. It covers what a short progress note uses: block markers at the start of a line (headings, list items,
// quotes, code fences), code spans, links, and emphasis. Code span contents are kept verbatim, and markers that are not
// emphasis, such as the * in 5 * 3 or the _ in top_mem, are left alone.
var (
	blockMarker = regexp.MustCompile(`^\s*(?:#{1,6}\s+|>\s?|[-*+]\s+|\d{1,9}[.)]\s+)`)
	fence       = regexp.MustCompile("^\\s*(?:```|~~~)")
	link        = regexp.MustCompile(`!?\[([^\]]*)\]\([^)\s]*\)`)
	strong      = regexp.MustCompile(`\*\*(\S(?:.*?\S)??)\*\*`)
	strongLine  = regexp.MustCompile(`(^|[^\w])__(\S(?:.*?\S)??)__($|[^\w])`)
	strike      = regexp.MustCompile(`~~(\S(?:.*?\S)??)~~`)
	emphasis    = regexp.MustCompile(`(^|[^\w*])\*(\S(?:[^*]*?\S)??)\*($|[^\w*])`)
)

// prose is text written in Markdown as the plain text it reads as.
func prose(text string) string {
	lines := strings.Split(text, "\n")
	out := lines[:0]
	for _, line := range lines {
		if fence.MatchString(line) {
			continue
		}
		out = append(out, inline(blockMarker.ReplaceAllString(line, "")))
	}
	return strings.Join(out, "\n")
}

// inline drops the inline syntax of one line. Code spans are found first, so nothing inside one is read as Markdown.
func inline(line string) string {
	var b strings.Builder
	for line != "" {
		start := strings.IndexByte(line, '`')
		if start < 0 {
			b.WriteString(markup(line))
			break
		}
		b.WriteString(markup(line[:start]))
		ticks := run(line[start:], '`')
		rest := line[start+ticks:]
		end := closing(rest, ticks)
		if end < 0 {
			// An unmatched run of backticks is literal text.
			b.WriteString(line[start : start+ticks])
			line = rest
			continue
		}
		code := rest[:end]
		if len(code) > 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
			code = code[1 : len(code)-1]
		}
		b.WriteString(code)
		line = rest[end+ticks:]
	}
	return b.String()
}

// markup drops links and emphasis from text that holds no code span.
func markup(text string) string {
	text = link.ReplaceAllString(text, "$1")
	text = strong.ReplaceAllString(text, "$1")
	text = bounded(strongLine, text)
	text = strike.ReplaceAllString(text, "$1")
	return bounded(emphasis, text)
}

// bounded drops every span re matches, where re also matches the character on each side of the span. Matches do not
// overlap, so a span that shares its leading character with the previous span's trailing one is dropped on a later pass.
func bounded(re *regexp.Regexp, text string) string {
	for {
		next := re.ReplaceAllString(text, "$1$2$3")
		if next == text {
			return text
		}
		text = next
	}
}

// run is the length of the run of c that s starts with.
func run(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// closing is the offset in s of the first run of exactly n backticks, or -1 if there is none.
func closing(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		m := run(s[i:], '`')
		if m == n {
			return i
		}
		i += m
	}
	return -1
}
