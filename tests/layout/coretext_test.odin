#+build darwin
package layout_test

import "core:testing"
import "core:unicode/utf8"
import "../../shell/layout"
import "../../shell/tokens"

core_text :: proc(t: ^testing.T, c: ^layout.Core_Text_Measurer) -> layout.Measurer {
	testing.expect(t, layout.core_text_init(c))
	return layout.core_text_measurer(c)
}

@(test)
core_text_metrics_follow_the_tokens :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	for style in tokens.Text_Style {
		metrics := m.metrics(m.data, style)
		testing.expectf(t, metrics.ascent > 0 && metrics.descent > 0 && metrics.leading >= 0, "%v: %v", style, metrics)
		// The system font's line is a little taller than its point size.
		line := metrics.ascent + metrics.descent + metrics.leading
		size := tokens.TEXT_SIZE[style]
		testing.expectf(t, line > size && line < 2 * size, "%v: line %v at size %v", style, line, size)
	}
}

@(test)
core_text_width_depends_on_glyphs_and_style :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	narrow := m.width(m.data, "iiii", .Body)
	wide := m.width(m.data, "WWWW", .Body)
	testing.expectf(t, narrow > 0 && wide > narrow, "iiii %v, WWWW %v", narrow, wide)
	testing.expect_value(t, m.width(m.data, "", .Body), 0)

	body := m.width(m.data, "Usage", .Body)
	testing.expectf(t, m.width(m.data, "Usage", .Label) < body, "label is not smaller than body")
	testing.expectf(t, m.width(m.data, "Usage", .Title) > body, "title is not heavier than body")
}

@(test)
core_text_fit_is_the_longest_prefix_within_the_width :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	text := "The quick brown fox jumps over the lazy dog"
	full := m.width(m.data, text, .Body)
	testing.expect_value(t, m.fit(m.data, text, .Body, full + 1), len(text))
	for max_width: f32 = 1; max_width < full; max_width += 7 {
		n := m.fit(m.data, text, .Body, max_width)
		testing.expectf(t, m.width(m.data, text[:n], .Body) <= max_width, "%q is wider than %v", text[:n], max_width)
		testing.expectf(t, n < len(text) && m.width(m.data, text[:n + 1], .Body) > max_width, "%q could take one more at %v", text[:n], max_width)
	}
}

@(test)
core_text_fit_ends_on_cluster_boundaries :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	// An e with a combining acute accent is one cluster of three bytes; a flag is one cluster of eight.
	cases := [?]struct {
		text:    string,
		cluster: int,
	}{{"éééé", 3}, {"🇨🇭🇨🇭🇨🇭🇨🇭", 8}}
	for tc in cases {
		full := m.width(m.data, tc.text, .Body)
		for max_width: f32 = 0; max_width <= full + 1; max_width += 0.5 {
			n := m.fit(m.data, tc.text, .Body, max_width)
			testing.expectf(t, n % tc.cluster == 0, "%q at %v splits a cluster at byte %d", tc.text, max_width, n)
		}
	}
}

@(test)
core_text_fit_is_zero_when_one_cluster_is_too_wide :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	w := m.width(m.data, "W", .Body)
	testing.expect_value(t, m.fit(m.data, "WWW", .Body, w / 2), 0)
	testing.expect_value(t, m.fit(m.data, "WWW", .Body, 0), 0)
}

@(test)
core_text_layout_wraps_within_the_width :: proc(t: ^testing.T) {
	c: layout.Core_Text_Measurer
	m := core_text(t, &c)
	defer layout.core_text_destroy(&c)

	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "Claude usage this week")
	text := add(&b, .Text, card, "Five hour window resets at 14:00; weekly limit at 62% with Supercalifragilisticexpialidocious")
	add(&b, .Badge, card, "62%")
	out, err := layout.layout(view(&b), 160, m)
	defer layout.destroy(out)
	testing.expect(t, err == nil)

	inner := out.nodes[text].rect
	testing.expect(t, len(runs_of(out, text)) > 2)
	for run in runs_of(out, text) {
		testing.expectf(t, run.width <= inner.w, "%q is %v wide in %v", run.text, run.width, inner.w)
		testing.expect(t, utf8.valid_string(run.text))
	}
	title := runs_of(out, card)[0]
	testing.expect(t, title.ellipsis)
	testing.expect(t, title.width <= 160 - 2 * tokens.CARD_PADDING)
	expect_sane(t, out)
}
