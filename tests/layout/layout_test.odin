package layout_test

import "core:math"
import "core:mem"
import "core:strings"
import "core:testing"
import "core:unicode/utf8"
import abi "../../shell/abi"
import "../../shell/layout"
import "../../shell/tokens"

// Every code point is 10 wide and every line 10 tall, with the baseline 8 down.
ADVANCE :: f32(10)
LINE :: f32(10)
ASCENT :: f32(8)

fixed := layout.Fixed_Measurer {
	advance = ADVANCE,
	metrics = {ascent = ASCENT, descent = 2},
}

// Builder makes a decoded view tree in pre-order without encoding one.
Builder :: struct {
	nodes: [dynamic]abi.Node,
	props: [dynamic]abi.Prop,
}

// add appends a node under parent, or the root when parent is -1, and returns its index.
add :: proc(b: ^Builder, kind: abi.Node_Kind, parent: int, text := "") -> int {
	first := len(b.props)
	if text != "" {
		append(&b.props, abi.Prop{id = .Text, value = text})
	}
	if kind == .Icon_Button {
		append(&b.props, abi.Prop{id = .Icon, value = u32(abi.Icon.Refresh)})
	}
	if kind == .Button || kind == .Icon_Button {
		append(&b.props, abi.Prop{id = .Handler, value = u32(1)})
		append(&b.props, abi.Prop{id = .Payload, value = []byte{}})
	}
	append(&b.nodes, abi.Node {
		key        = u64(len(b.nodes) + 1),
		kind       = kind,
		parent     = abi.ROOT_PARENT if parent < 0 else u32(parent),
		first_prop = first,
		prop_count = len(b.props) - first,
	})
	return len(b.nodes) - 1
}

// add_image appends an image node whose box is width by height points. Its label is never laid out.
add_image :: proc(b: ^Builder, parent: int, width, height: u32, label := "") -> int {
	first := len(b.props)
	if label != "" {
		append(&b.props, abi.Prop{id = .Text, value = label})
	}
	append(&b.props, abi.Prop{id = .Image, value = []byte{}})
	append(&b.props, abi.Prop{id = .Fit, value = u32(abi.Image_Fit.Contain)})
	append(&b.props, abi.Prop{id = .Mask, value = u32(abi.Image_Mask.None)})
	append(&b.props, abi.Prop{id = .Width, value = width})
	append(&b.props, abi.Prop{id = .Height, value = height})
	append(&b.nodes, abi.Node {
		key        = u64(len(b.nodes) + 1),
		kind       = .Image,
		parent     = abi.ROOT_PARENT if parent < 0 else u32(parent),
		first_prop = first,
		prop_count = len(b.props) - first,
	})
	return len(b.nodes) - 1
}

view :: proc(b: ^Builder) -> abi.Tree {
	return abi.Tree{major = abi.ABI_MAJOR, minor = abi.ABI_MINOR, nodes = b.nodes[:], props = b.props[:]}
}

free_builder :: proc(b: ^Builder) {
	delete(b.nodes)
	delete(b.props)
}

lay :: proc(t: ^testing.T, b: ^Builder, width: f32) -> layout.Tree {
	out, err := layout.layout(view(b), width, layout.fixed_measurer(&fixed))
	testing.expect_value(t, err, mem.Allocator_Error.None)
	return out
}

runs_of :: proc(out: layout.Tree, node: int) -> []layout.Text_Run {
	n := out.nodes[node]
	return out.runs[n.first_run:][:n.run_count]
}

expect_rect :: proc(t: ^testing.T, got: layout.Rect, want: layout.Rect, loc := #caller_location) {
	testing.expectf(t, got == want, "got %v, want %v", got, want, loc = loc)
}

expect_run :: proc(t: ^testing.T, run: layout.Text_Run, text: string, x, y: f32, ellipsis := false, loc := #caller_location) {
	testing.expectf(t, run.text == text, "text %q, want %q", run.text, text, loc = loc)
	testing.expectf(t, run.x == x && run.y == y, "at (%v, %v), want (%v, %v)", run.x, run.y, x, y, loc = loc)
	testing.expectf(t, run.baseline == y + ASCENT, "baseline %v, want %v", run.baseline, y + ASCENT, loc = loc)
	testing.expectf(t, run.ellipsis == ellipsis, "ellipsis %v, want %v", run.ellipsis, ellipsis, loc = loc)
	want_width := f32(strings.rune_count(text)) * ADVANCE + (ADVANCE if ellipsis else 0)
	testing.expectf(t, run.width == want_width, "width %v, want %v", run.width, want_width, loc = loc)
}

// expect_sane checks that every rect and run is finite and not negative, and that runs stay inside their node.
expect_sane :: proc(t: ^testing.T, out: layout.Tree, loc := #caller_location) {
	for node, i in out.nodes {
		r := node.rect
		for v in ([4]f32{r.x, r.y, r.w, r.h}) {
			testing.expectf(t, v >= 0 && !math.is_inf(v), "node %d rect %v", i, r, loc = loc)
		}
		for run in out.runs[node.first_run:][:node.run_count] {
			testing.expectf(t, run.node == i, "run of node %d claims %d", i, run.node, loc = loc)
			testing.expectf(t, run.x >= r.x && run.x + run.width <= r.x + r.w, "node %d run %v leaves %v", i, run, r, loc = loc)
		}
	}
}

@(test)
empty_tree :: proc(t: ^testing.T) {
	out, err := layout.layout(abi.Tree{}, 100, layout.fixed_measurer(&fixed))
	defer layout.destroy(out)
	testing.expect_value(t, err, mem.Allocator_Error.None)
	testing.expect_value(t, len(out.nodes), 0)
	testing.expect_value(t, len(out.runs), 0)
}

@(test)
column_stacks_children :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	first := add(&b, .Text, col, "ab")
	second := add(&b, .Text, col, "cd")
	badge := add(&b, .Badge, col, "x")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	badge_h := LINE + 2 * tokens.BADGE_PADDING_Y
	expect_rect(t, out.nodes[first].rect, {0, 0, 200, LINE})
	expect_rect(t, out.nodes[second].rect, {0, LINE + tokens.GAP, 200, LINE})
	expect_rect(t, out.nodes[badge].rect, {0, 2 * (LINE + tokens.GAP), 200, badge_h})
	expect_rect(t, out.nodes[col].rect, {0, 0, 200, 2 * (LINE + tokens.GAP) + badge_h})
	expect_run(t, runs_of(out, second)[0], "cd", 0, LINE + tokens.GAP)
	expect_sane(t, out)
}

@(test)
box_stacks_without_gap :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	box := add(&b, .Box, -1)
	first := add(&b, .Text, box, "ab")
	second := add(&b, .Text, box, "cd")
	out := lay(t, &b, 50)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[first].rect, {0, 0, 50, LINE})
	expect_rect(t, out.nodes[second].rect, {0, LINE, 50, LINE})
	expect_rect(t, out.nodes[box].rect, {0, 0, 50, 2 * LINE})
}

@(test)
row_gives_spare_width_to_growing_children :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	badge := add(&b, .Badge, row, "ab")
	text := add(&b, .Text, row, "hello")
	progress := add(&b, .Progress, row)
	out := lay(t, &b, 300)
	defer layout.destroy(out)

	badge_w := 2 * ADVANCE + 2 * tokens.BADGE_PADDING_X
	text_w := 5 * ADVANCE
	progress_w := 300 - 2 * tokens.GAP - badge_w - text_w
	badge_h := LINE + 2 * tokens.BADGE_PADDING_Y
	expect_rect(t, out.nodes[badge].rect, {0, 0, badge_w, badge_h})
	expect_rect(t, out.nodes[text].rect, {badge_w + tokens.GAP, 0, text_w, LINE})
	expect_rect(t, out.nodes[progress].rect, {badge_w + text_w + 2 * tokens.GAP, 0, progress_w, tokens.PROGRESS_HEIGHT})
	expect_rect(t, out.nodes[row].rect, {0, 0, 300, max(badge_h, LINE, tokens.PROGRESS_HEIGHT)})
	expect_sane(t, out)
}

@(test)
row_splits_spare_width_evenly_between_containers :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	left := add(&b, .Column, row)
	add(&b, .Text, left, "a")
	right := add(&b, .Column, row)
	add(&b, .Text, right, "a")
	out := lay(t, &b, 108)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[left].rect, {0, 0, 50, LINE})
	expect_rect(t, out.nodes[right].rect, {50 + tokens.GAP, 0, 50, LINE})
}

@(test)
row_shrinks_text_before_labels :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	text := add(&b, .Text, row, "aaaa bbbb cccc dddd")
	badge := add(&b, .Badge, row, "ok")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	badge_w := 2 * ADVANCE + 2 * tokens.BADGE_PADDING_X
	text_w := 100 - tokens.GAP - badge_w
	expect_rect(t, out.nodes[text].rect, {0, 0, text_w, 4 * LINE})
	expect_rect(t, out.nodes[badge].rect, {text_w + tokens.GAP, 0, badge_w, LINE + 2 * tokens.BADGE_PADDING_Y})
	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 4)
	expect_run(t, runs[3], "dddd", 0, 3 * LINE)
	expect_run(t, runs_of(out, badge)[0], "ok", text_w + tokens.GAP + tokens.BADGE_PADDING_X, tokens.BADGE_PADDING_Y)
	expect_sane(t, out)
}

@(test)
row_shrinks_labels_when_nothing_else_can :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	first := add(&b, .Badge, row, "aaaa")
	second := add(&b, .Badge, row, "bbbb")
	out := lay(t, &b, 2 * (3 * ADVANCE + 2 * tokens.BADGE_PADDING_X) + tokens.GAP)
	defer layout.destroy(out)

	// Each badge has room for two code points and the ellipsis.
	expect_run(t, runs_of(out, first)[0], "aa", tokens.BADGE_PADDING_X, tokens.BADGE_PADDING_Y, ellipsis = true)
	testing.expect_value(t, runs_of(out, second)[0].text, "bb")
	expect_sane(t, out)
}

@(test)
text_wraps_at_spaces_within_the_width :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	text := add(&b, .Text, -1, "hello world  foo")
	out := lay(t, &b, 60)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 3)
	expect_run(t, runs[0], "hello", 0, 0)
	expect_run(t, runs[1], "world", 0, LINE)
	expect_run(t, runs[2], "foo", 0, 2 * LINE)
	expect_rect(t, out.nodes[text].rect, {0, 0, 60, 3 * LINE})
	expect_sane(t, out)
}

@(test)
text_fills_a_line_exactly :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	text := add(&b, .Text, -1, "abc def")
	out := lay(t, &b, 3 * ADVANCE)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 2)
	expect_run(t, runs[0], "abc", 0, 0)
	expect_run(t, runs[1], "def", 0, LINE)
}

@(test)
text_breaks_lines_at_line_feeds :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	text := add(&b, .Text, -1, "a\r\n\n b")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 2)
	expect_run(t, runs[0], "a", 0, 0)
	expect_run(t, runs[1], " b", 0, 2 * LINE)
	expect_rect(t, out.nodes[text].rect, {0, 0, 100, 3 * LINE})
}

@(test)
text_breaks_multibyte_words_on_code_points :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	text := add(&b, .Text, -1, "ééééé")
	out := lay(t, &b, 2 * ADVANCE)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 3)
	expect_run(t, runs[0], "éé", 0, 0)
	expect_run(t, runs[2], "é", 0, 2 * LINE)
}

@(test)
very_long_unbroken_text_breaks_within_the_width :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	long := strings.repeat("x", 100_000)
	defer delete(long)
	text := add(&b, .Text, -1, long)
	out := lay(t, &b, 95)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	testing.expect_value(t, len(runs), 100_000 / 9 + 1)
	joined := strings.builder_make()
	defer strings.builder_destroy(&joined)
	for run in runs {
		testing.expect(t, run.width <= 95)
		strings.write_string(&joined, run.text)
	}
	testing.expect(t, strings.to_string(joined) == long)
	expect_rect(t, out.nodes[text].rect, {0, 0, 95, f32(len(runs)) * LINE})
}

@(test)
very_long_text_with_words_keeps_every_word :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	long := strings.repeat("lorem ipsum ", 20_000)
	defer delete(long)
	text := add(&b, .Text, -1, long)
	out := lay(t, &b, 300)
	defer layout.destroy(out)

	runs := runs_of(out, text)
	// Thirty columns hold "lorem ipsum lorem ipsum lorem" and no more.
	testing.expect_value(t, len(runs), 8_000)
	words := 0
	for run in runs {
		testing.expect(t, run.width <= 300)
		words += strings.count(run.text, " ") + 1
	}
	testing.expect_value(t, words, 40_000)
}

@(test)
labels_truncate_with_an_ellipsis :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	badge := add(&b, .Badge, col, "hello world")
	button := add(&b, .Button, col, "ab cdef")
	card := add(&b, .Card, col, "a long title")
	out := lay(t, &b, 60)
	defer layout.destroy(out)

	// Badge: 48 inside the padding, so three code points and the ellipsis.
	badge_y := out.nodes[badge].rect.y
	expect_run(t, runs_of(out, badge)[0], "hel", tokens.BADGE_PADDING_X, badge_y + tokens.BADGE_PADDING_Y, ellipsis = true)
	// Button: 40 inside the padding; the cut lands after a space, which is dropped.
	button_y := out.nodes[button].rect.y
	expect_run(t, runs_of(out, button)[0], "ab", tokens.BUTTON_PADDING_X, button_y + tokens.BUTTON_PADDING_Y, ellipsis = true)
	// Card: the title is one line inside the padding, and the cut drops a space too.
	card_y := out.nodes[card].rect.y
	expect_run(t, runs_of(out, card)[0], "a", tokens.CARD_PADDING, card_y + tokens.CARD_PADDING, ellipsis = true)
	expect_sane(t, out)
}

@(test)
status_text_wraps_beside_its_dot :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	status := add(&b, .Status, col, "aaa bbb ccc\nddd")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	// 100 less the dot and its gap leaves 86, room for eight code points, so "aaa bbb ccc" breaks after "bbb".
	x := tokens.STATUS_DOT + tokens.STATUS_GAP
	runs := runs_of(out, status)
	testing.expect_value(t, len(runs), 3)
	expect_run(t, runs[0], "aaa bbb", x, 0)
	expect_run(t, runs[1], "ccc", x, LINE)
	expect_run(t, runs[2], "ddd", x, 2 * LINE)
	for run in runs {
		testing.expect(t, !run.ellipsis)
	}
	expect_rect(t, out.nodes[status].rect, {0, 0, 100, 3 * LINE})
	testing.expect_value(t, out.nodes[status].lead, max(tokens.STATUS_DOT, LINE))
	expect_sane(t, out)
}

@(test)
very_long_status_text_keeps_every_word_and_grows :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	message := "Refresh failed (Claude usage answered HTTP 429); try again in a few minutes or sign in again if it keeps failing"
	status := add(&b, .Status, col, message)
	unbroken := add(&b, .Status, col, strings.repeat("x", 300, context.temp_allocator))
	out := lay(t, &b, 150)
	defer layout.destroy(out)

	width := 150 - tokens.STATUS_DOT - tokens.STATUS_GAP
	joined: [dynamic]string
	defer delete(joined)
	for run in runs_of(out, status) {
		testing.expect(t, !run.ellipsis)
		testing.expect(t, run.width <= width)
		append(&joined, run.text)
	}
	testing.expect_value(t, strings.join(joined[:], " ", context.temp_allocator), message)
	testing.expect_value(t, out.nodes[status].rect.h, f32(len(joined)) * LINE)
	testing.expect(t, len(joined) > 1)

	chars := 0
	for run in runs_of(out, unbroken) {
		testing.expect(t, !run.ellipsis)
		testing.expect(t, run.width <= width)
		chars += len(run.text)
	}
	testing.expect_value(t, chars, 300)
	testing.expect(t, out.nodes[unbroken].rect.h > 10 * LINE)
	testing.expect_value(t, out.nodes[unbroken].rect.y, out.nodes[status].rect.y + out.nodes[status].rect.h + tokens.GAP)
	expect_sane(t, out)
}

@(test)
status_in_a_row_shrinks_and_wraps :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	status := add(&b, .Status, row, "aaaa bbbb cccc dddd")
	add(&b, .Badge, row, "ok")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	badge_w := 2 * ADVANCE + 2 * tokens.BADGE_PADDING_X
	status_w := 100 - tokens.GAP - badge_w
	expect_rect(t, out.nodes[status].rect, {0, 0, status_w, 4 * LINE})
	runs := runs_of(out, status)
	testing.expect_value(t, len(runs), 4)
	expect_run(t, runs[3], "dddd", tokens.STATUS_DOT + tokens.STATUS_GAP, 3 * LINE)
	expect_sane(t, out)
}

@(test)
label_that_fits_is_whole :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	badge := add(&b, .Badge, -1, "ok")
	out := lay(t, &b, 2 * ADVANCE + 2 * tokens.BADGE_PADDING_X)
	defer layout.destroy(out)

	expect_run(t, runs_of(out, badge)[0], "ok", tokens.BADGE_PADDING_X, tokens.BADGE_PADDING_Y)
}

@(test)
label_too_narrow_for_the_ellipsis_has_no_run :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	badge := add(&b, .Badge, -1, "ok")
	out := lay(t, &b, 2 * tokens.BADGE_PADDING_X + ADVANCE / 2)
	defer layout.destroy(out)

	testing.expect_value(t, len(runs_of(out, badge)), 0)
	expect_rect(t, out.nodes[badge].rect, {0, 0, 2 * tokens.BADGE_PADDING_X + ADVANCE / 2, LINE + 2 * tokens.BADGE_PADDING_Y})
}

@(test)
kit_leaves :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	button := add(&b, .Button, col, "go")
	status := add(&b, .Status, col, "ok")
	bare := add(&b, .Status, col)
	progress := add(&b, .Progress, col)
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	button_h := LINE + 2 * tokens.BUTTON_PADDING_Y
	status_h := max(tokens.STATUS_DOT, LINE)
	expect_rect(t, out.nodes[button].rect, {0, 0, 100, button_h})
	expect_run(t, runs_of(out, button)[0], "go", tokens.BUTTON_PADDING_X, tokens.BUTTON_PADDING_Y)
	status_y := button_h + tokens.GAP
	expect_rect(t, out.nodes[status].rect, {0, status_y, 100, status_h})
	expect_run(t, runs_of(out, status)[0], "ok", tokens.STATUS_DOT + tokens.STATUS_GAP, status_y + (status_h - LINE) / 2)
	bare_y := status_y + status_h + tokens.GAP
	expect_rect(t, out.nodes[bare].rect, {0, bare_y, 100, status_h})
	testing.expect_value(t, out.nodes[bare].run_count, 0)
	expect_rect(t, out.nodes[progress].rect, {0, bare_y + status_h + tokens.GAP, 100, tokens.PROGRESS_HEIGHT})
	expect_sane(t, out)
}

@(test)
nested_cards :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	outer := add(&b, .Card, -1, "Outer")
	inner := add(&b, .Card, outer, "Inner")
	text := add(&b, .Text, inner, "hi")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	p := tokens.CARD_PADDING
	head := LINE + tokens.CARD_TITLE_GAP
	inner_h := 2 * p + head + LINE
	expect_rect(t, out.nodes[outer].rect, {0, 0, 200, 2 * p + head + inner_h})
	expect_rect(t, out.nodes[inner].rect, {p, p + head, 200 - 2 * p, inner_h})
	expect_rect(t, out.nodes[text].rect, {2 * p, 2 * p + 2 * head, 200 - 4 * p, LINE})
	expect_run(t, runs_of(out, outer)[0], "Outer", p, p)
	expect_run(t, runs_of(out, inner)[0], "Inner", 2 * p, 2 * p + head)
	expect_run(t, runs_of(out, text)[0], "hi", 2 * p, 2 * p + 2 * head)
	expect_sane(t, out)
}

@(test)
untitled_card_starts_children_at_the_padding :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1)
	text := add(&b, .Text, card, "hi")
	empty := add(&b, .Card, card, "Empty")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	p := tokens.CARD_PADDING
	empty_h := 2 * p + LINE
	expect_rect(t, out.nodes[text].rect, {p, p, 100 - 2 * p, LINE})
	expect_rect(t, out.nodes[empty].rect, {p, p + LINE + tokens.GAP, 100 - 2 * p, empty_h})
	expect_rect(t, out.nodes[card].rect, {0, 0, 100, 2 * p + LINE + tokens.GAP + empty_h})
	testing.expect_value(t, out.nodes[card].run_count, 0)
}

@(test)
runs_are_in_pre_order :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	card := add(&b, .Card, col, "T")
	add(&b, .Text, card, "aaaa bbbb cccc dddd")
	add(&b, .Badge, col, "c")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	order := [?]int{1, 2, 2, 2, 2, 3}
	testing.expect_value(t, len(out.runs), len(order))
	for run, i in out.runs {
		testing.expect_value(t, run.node, order[i])
	}
}

@(test)
children_of_a_leaf_take_no_space :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	add(&b, .Text, col, "a")
	text := add(&b, .Text, col, "b")
	hidden := add(&b, .Card, text, "hidden")
	deeper := add(&b, .Text, hidden, "deeper")
	after := add(&b, .Badge, col, "c")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	origin := out.nodes[text].rect
	expect_rect(t, out.nodes[hidden].rect, {origin.x, origin.y, 0, 0})
	expect_rect(t, out.nodes[deeper].rect, {origin.x, origin.y, 0, 0})
	testing.expect_value(t, out.nodes[hidden].run_count, 0)
	testing.expect_value(t, out.nodes[deeper].run_count, 0)
	testing.expect_value(t, out.nodes[after].rect.y, 2 * (LINE + tokens.GAP))
	testing.expect_value(t, len(out.runs), 3)
}

zero_width_tree :: proc(b: ^Builder) {
	col := add(b, .Column, -1)
	add(b, .Text, col, "some text")
	add(b, .Badge, col, "badge")
	add(b, .Button, col, "button")
	add(b, .Status, col, "status")
	add(b, .Progress, col)
	card := add(b, .Card, col, "card")
	add(b, .Text, card, "inside")
	row := add(b, .Row, col)
	add(b, .Text, row, "left")
	add(b, .Badge, row, "right")
	add(b, .Box, col)
}

@(test)
zero_width_lays_out_without_runs :: proc(t: ^testing.T) {
	for width in ([?]f32{0, -50, math.nan_f32(), math.inf_f32(1), math.inf_f32(-1)}) {
		b: Builder
		defer free_builder(&b)
		zero_width_tree(&b)
		out := lay(t, &b, width)
		defer layout.destroy(out)

		testing.expectf(t, len(out.runs) == 0, "width %v: %d runs", width, len(out.runs))
		for node, i in out.nodes {
			testing.expectf(t, node.rect.w == 0, "width %v: node %d is %v wide", width, i, node.rect.w)
		}
		expect_sane(t, out)
	}
}

@(test)
narrow_row_never_overflows :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	for _ in 0 ..< 5 {
		add(&b, .Badge, row, "abc")
	}
	out := lay(t, &b, 12)
	defer layout.destroy(out)

	for child in 1 ..< len(out.nodes) {
		r := out.nodes[child].rect
		testing.expectf(t, r.x + r.w <= 12.001, "child %d ends at %v", child, r.x + r.w)
	}
	expect_sane(t, out)
}

// A measurer that lies: fit answers past the end and inside code points, and width is not a number.
@(test)
misbehaving_measurer_cannot_break_layout :: proc(t: ^testing.T) {
	liar := layout.Measurer {
		width = proc(_: rawptr, text: string, _: tokens.Text_Style) -> f32 {
			return math.nan_f32() if len(text) % 2 == 0 else -1
		},
		fit = proc(_: rawptr, text: string, _: tokens.Text_Style, _: f32) -> int {
			return len(text) + 7 if len(text) % 3 == 0 else 1
		},
		metrics = proc(_: rawptr, _: tokens.Text_Style) -> layout.Font_Metrics {
			return {ascent = math.inf_f32(1), descent = math.nan_f32(), leading = -3}
		},
	}
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	add(&b, .Text, col, "héllo wörld ✓ ok")
	add(&b, .Badge, col, "ééé")
	card := add(&b, .Card, col, "tïtle")
	add(&b, .Status, card, "s")
	out, err := layout.layout(view(&b), 100, liar)
	defer layout.destroy(out)
	testing.expect_value(t, err, mem.Allocator_Error.None)
	for run in out.runs {
		testing.expectf(t, utf8.valid_string(run.text), "run %q splits a code point", run.text)
	}
	expect_sane(t, out)
}

@(test)
allocation_failure_returns_an_error :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	add(&b, .Text, col, "a b c")
	buf: [64]byte
	arena: mem.Arena
	mem.arena_init(&arena, buf[:])
	out, err := layout.layout(view(&b), 100, layout.fixed_measurer(&fixed), mem.arena_allocator(&arena))
	testing.expect_value(t, err, mem.Allocator_Error.Out_Of_Memory)
	testing.expect_value(t, len(out.nodes), 0)
}

// Widest records the longest text layout ever offers to fit.
Widest :: struct {
	fixed: layout.Measurer,
	most:  int,
}

@(test)
fit_is_offered_a_window_not_the_rest_of_the_text :: proc(t: ^testing.T) {
	w := Widest {
		fixed = layout.fixed_measurer(&fixed),
	}
	m := layout.Measurer {
		data = &w,
		width = proc(data: rawptr, text: string, style: tokens.Text_Style) -> f32 {
			w := (^Widest)(data)
			return w.fixed.width(w.fixed.data, text, style)
		},
		fit = proc(data: rawptr, text: string, style: tokens.Text_Style, max_width: f32) -> int {
			w := (^Widest)(data)
			w.most = max(w.most, len(text))
			return w.fixed.fit(w.fixed.data, text, style, max_width)
		},
		metrics = proc(data: rawptr, style: tokens.Text_Style) -> layout.Font_Metrics {
			w := (^Widest)(data)
			return w.fixed.metrics(w.fixed.data, style)
		},
	}
	b: Builder
	defer free_builder(&b)
	long := strings.repeat("x", 100_000)
	defer delete(long)
	add(&b, .Text, -1, long)
	out, err := layout.layout(view(&b), 95, m)
	defer layout.destroy(out)
	testing.expect_value(t, err, mem.Allocator_Error.None)
	testing.expectf(t, w.most <= 1024, "fit was offered %d bytes for nine-character lines", w.most)
}

// An icon button directly inside a card sits at the card's top right corner and takes no room in the card's flow.
@(test)
icon_button_in_a_card_anchors_to_the_top_right_corner :: proc(t: ^testing.T) {
	plain: Builder
	defer free_builder(&plain)
	pc := add(&plain, .Card, -1, "Usage")
	add(&plain, .Text, pc, "ab")
	expected := lay(t, &plain, 200)
	defer layout.destroy(expected)

	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "Usage")
	text := add(&b, .Text, card, "ab")
	icon := add(&b, .Icon_Button, card, "Refresh")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	size, inset := tokens.ICON_BUTTON_SIZE, tokens.ICON_BUTTON_INSET
	expect_rect(t, out.nodes[icon].rect, {200 - inset - size, inset, size, size})
	// The card and its other children lay out exactly as without the button.
	expect_rect(t, out.nodes[card].rect, expected.nodes[pc].rect)
	expect_rect(t, out.nodes[text].rect, expected.nodes[1].rect)
	expect_sane(t, out)
}

@(test)
icon_button_draws_only_its_glyph_never_its_label :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "Usage")
	icon := add(&b, .Icon_Button, card, "Refresh usage")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	runs := runs_of(out, icon)
	testing.expect_value(t, len(runs), 1)
	testing.expect_value(t, runs[0].text, tokens.ICON_GLYPH_REFRESH)
	testing.expect_value(t, runs[0].style, tokens.Text_Style.Icon)
	// The glyph is centered in the button.
	r := out.nodes[icon].rect
	expect_rect(t, {runs[0].x, runs[0].y, runs[0].width, LINE}, {r.x + (r.w - ADVANCE) / 2, r.y + (r.h - LINE) / 2, ADVANCE, LINE})
}

@(test)
card_title_stops_before_the_icon_button :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "A very long card title indeed")
	add(&b, .Icon_Button, card, "Refresh")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	run := runs_of(out, card)[0]
	testing.expect(t, run.ellipsis, "the title is cut short")
	button_left := 200 - tokens.ICON_BUTTON_INSET - tokens.ICON_BUTTON_SIZE
	testing.expectf(t, run.x + run.width <= button_left - tokens.GAP, "title ends at %v, button starts at %v", run.x + run.width, button_left)
}

@(test)
card_holding_only_an_icon_button_is_tall_enough_for_it :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1)
	add(&b, .Icon_Button, card, "Refresh")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	testing.expect(t, out.nodes[card].rect.h >= tokens.ICON_BUTTON_INSET + tokens.ICON_BUTTON_SIZE + tokens.ICON_BUTTON_INSET)
}

@(test)
icon_button_stays_at_the_card_corner_inside_each_container :: proc(t: ^testing.T) {
	for kind in ([?]abi.Node_Kind{.Box, .Row, .Column, .Card}) {
		b: Builder
		defer free_builder(&b)
		parent := add(&b, kind, -1)
		add(&b, .Text, parent, "above")
		card := add(&b, .Card, parent, "Usage")
		add(&b, .Text, card, "ab")
		icon := add(&b, .Icon_Button, card, "Refresh")
		out := lay(t, &b, 200)
		defer layout.destroy(out)
		r := out.nodes[card].rect
		size, inset := tokens.ICON_BUTTON_SIZE, tokens.ICON_BUTTON_INSET
		expect_rect(t, out.nodes[icon].rect, {r.x + r.w - inset - size, r.y + inset, size, size})
		expect_sane(t, out)
	}
}

// Issue 107: the first row of flow content never runs through the anchored icon, titled or not.
@(test)
first_row_never_overlaps_the_icon_button :: proc(t: ^testing.T) {
	for title in ([]string{"", "Usage"}) {
		b: Builder
		defer free_builder(&b)
		card := add(&b, .Card, -1, title)
		text := add(&b, .Text, card, "ab")
		icon := add(&b, .Icon_Button, card, "Refresh")
		out := lay(t, &b, 200)
		defer layout.destroy(out)

		icon_bottom := out.nodes[icon].rect.y + out.nodes[icon].rect.h
		testing.expectf(t, out.nodes[text].rect.y >= icon_bottom, "title %q: first row at %v, icon ends at %v", title, out.nodes[text].rect.y, icon_bottom)
	}
}

// The title, the update time, and the refresh icon read as one header line: with a title line taller than the inset
// leaves room for, the icon's box and the time are centered on the title's line, and the icon keeps its right inset.
@(test)
card_header_centers_the_icon_and_time_on_the_title_line :: proc(t: ^testing.T) {
	tall := layout.Fixed_Measurer {
		advance = ADVANCE,
		metrics = {ascent = 16, descent = 4},
	}
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "Usage")
	append(&b.props, abi.Prop{id = .Time, value = "10:16"})
	b.nodes[card].prop_count += 1
	text := add(&b, .Text, card, "ab")
	icon := add(&b, .Icon_Button, card, "Refresh")
	out, err := layout.layout(view(&b), 200, layout.fixed_measurer(&tall))
	defer layout.destroy(out)
	testing.expect_value(t, err, mem.Allocator_Error.None)

	runs := runs_of(out, card)
	testing.expect_value(t, len(runs), 2)
	title, time := runs[0], runs[1]
	testing.expect_value(t, title.text, "Usage")
	testing.expect_value(t, time.text, "10:16")
	line := f32(20)
	title_middle := title.y + line / 2
	testing.expect_value(t, title.y, tokens.CARD_PADDING)
	r := out.nodes[icon].rect
	size, inset := tokens.ICON_BUTTON_SIZE, tokens.ICON_BUTTON_INSET
	expect_rect(t, r, {200 - inset - size, title_middle - size / 2, size, size})
	testing.expect_value(t, time.y + line / 2, title_middle)
	testing.expect_value(t, time.baseline, title.baseline)
	// The first row still starts below both the title and the icon.
	testing.expect(t, out.nodes[text].rect.y >= r.y + r.h, "the first row runs through the icon")
	testing.expect(t, out.nodes[card].rect.h >= r.y + r.h + inset, "the card is too short for its icon")
	expect_sane(t, out)
}

// Issue 108: the card's preferred width is never below its minimum, so a row that shrinks it never leaves it narrower
// than its icon button.
@(test)
untitled_card_with_an_icon_button_is_never_narrower_than_the_button :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	card := add(&b, .Card, row)
	add(&b, .Icon_Button, card, "Refresh")
	add(&b, .Text, row, "abcdefghij")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	min_width := 2 * tokens.ICON_BUTTON_INSET + tokens.ICON_BUTTON_SIZE
	testing.expectf(t, out.nodes[card].rect.w >= min_width, "card is %v wide, the icon needs %v", out.nodes[card].rect.w, min_width)
}

// add_table appends a table under parent, or the root when parent is -1, with one column per entry of columns.
add_table :: proc(b: ^Builder, parent: int, columns: []abi.Column = nil) -> int {
	first := len(b.props)
	if len(columns) > 0 {
		bytes := make([]byte, len(columns) * abi.COLUMN_SIZE)
		for col, i in columns {
			at := bytes[i * abi.COLUMN_SIZE:]
			at[0], at[1], at[2] = u8(col.align), u8(col.overflow), u8(col.width_kind)
			bits := transmute(u32)col.width
			at[3], at[4], at[5], at[6] = u8(bits), u8(bits >> 8), u8(bits >> 16), u8(bits >> 24)
		}
		append(&b.props, abi.Prop{id = .Columns, value = bytes})
	}
	append(&b.nodes, abi.Node {
		key        = u64(len(b.nodes) + 1),
		kind       = .Table,
		parent     = abi.ROOT_PARENT if parent < 0 else u32(parent),
		first_prop = first,
		prop_count = len(b.props) - first,
	})
	return len(b.nodes) - 1
}

add_row :: proc(b: ^Builder, table: int, header := false) -> int {
	first := len(b.props)
	if header {
		append(&b.props, abi.Prop{id = .Header, value = u32(1)})
	}
	append(&b.nodes, abi.Node {
		key        = u64(len(b.nodes) + 1),
		kind       = .Table_Row,
		parent     = u32(table),
		first_prop = first,
		prop_count = len(b.props) - first,
	})
	return len(b.nodes) - 1
}

free_columns :: proc(b: ^Builder) {
	for prop in b.props {
		if bytes, ok := prop.value.([]byte); ok && prop.id == .Columns {
			delete(bytes)
		}
	}
}

ROW :: LINE + 2 * tokens.TABLE_ROW_PADDING_Y

@(test)
table_flex_columns_share_the_width_and_rows_stack :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	r0 := add_row(&b, table)
	a0 := add(&b, .Text, r0, "a")
	b0 := add(&b, .Text, r0, "b")
	c0 := add(&b, .Text, r0, "c")
	r1 := add_row(&b, table)
	a1 := add(&b, .Text, r1, "d")
	out := lay(t, &b, 316)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	expect_rect(t, out.nodes[table].rect, {0, 0, 316, 2 * ROW})
	expect_rect(t, out.nodes[r0].rect, {0, 0, 316, ROW})
	expect_rect(t, out.nodes[r1].rect, {0, ROW, 316, ROW})
	expect_rect(t, out.nodes[a0].rect, {0, pad, 100, LINE})
	expect_rect(t, out.nodes[b0].rect, {100 + tokens.TABLE_COLUMN_GAP, pad, 100, LINE})
	expect_rect(t, out.nodes[c0].rect, {2 * (100 + tokens.TABLE_COLUMN_GAP), pad, 100, LINE})
	expect_rect(t, out.nodes[a1].rect, {0, ROW + pad, 100, LINE})
	expect_run(t, runs_of(out, b0)[0], "b", 100 + tokens.TABLE_COLUMN_GAP, pad)
	expect_sane(t, out)
}

@(test)
table_fixed_columns_keep_their_width_and_flex_columns_share_the_rest :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {
		{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 50},
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 1},
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 3},
	})
	row := add_row(&b, table)
	first := add(&b, .Text, row, "a")
	second := add(&b, .Text, row, "b")
	third := add(&b, .Text, row, "c")
	out := lay(t, &b, 266)
	defer layout.destroy(out)

	gap := tokens.TABLE_COLUMN_GAP
	expect_rect(t, out.nodes[first].rect, {0, tokens.TABLE_ROW_PADDING_Y, 50, LINE})
	expect_rect(t, out.nodes[second].rect, {50 + gap, tokens.TABLE_ROW_PADDING_Y, 50, LINE})
	expect_rect(t, out.nodes[third].rect, {100 + 2 * gap, tokens.TABLE_ROW_PADDING_Y, 150, LINE})
}

@(test)
table_fixed_columns_shrink_together_when_they_overflow :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	fixed100 := abi.Column{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 100}
	table := add_table(&b, -1, {fixed100, fixed100})
	row := add_row(&b, table)
	first := add(&b, .Text, row, "a")
	second := add(&b, .Text, row, "b")
	out := lay(t, &b, 108)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[first].rect, {0, tokens.TABLE_ROW_PADDING_Y, 50, LINE})
	expect_rect(t, out.nodes[second].rect, {58, tokens.TABLE_ROW_PADDING_Y, 50, LINE})
	expect_sane(t, out)
}

@(test)
table_text_aligns_to_its_column :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {
		{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 100},
		{align = .Center, overflow = .Wrap, width_kind = .Fixed, width = 100},
		{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 100},
	})
	row := add_row(&b, table)
	start := add(&b, .Text, row, "ab")
	center := add(&b, .Text, row, "ab")
	end := add(&b, .Text, row, "ab")
	out := lay(t, &b, 316)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	gap := tokens.TABLE_COLUMN_GAP
	expect_run(t, runs_of(out, start)[0], "ab", 0, pad)
	expect_run(t, runs_of(out, center)[0], "ab", 100 + gap + 40, pad)
	expect_run(t, runs_of(out, end)[0], "ab", 2 * (100 + gap) + 80, pad)
	expect_sane(t, out)
}

@(test)
table_wrapping_cell_grows_its_row :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	row := add_row(&b, table)
	long := add(&b, .Text, row, "abcdef ghijkl")
	short := add(&b, .Text, row, "x")
	next := add_row(&b, table)
	add(&b, .Text, next, "y")
	out := lay(t, &b, 208)
	defer layout.destroy(out)

	// Two columns of 100.
	tall := 2 * LINE + 2 * tokens.TABLE_ROW_PADDING_Y
	expect_rect(t, out.nodes[row].rect, {0, 0, 208, tall})
	expect_rect(t, out.nodes[long].rect, {0, tokens.TABLE_ROW_PADDING_Y, 100, 2 * LINE})
	expect_rect(t, out.nodes[short].rect, {108, tokens.TABLE_ROW_PADDING_Y, 100, LINE})
	expect_rect(t, out.nodes[next].rect, {0, tall, 208, ROW})
	runs := runs_of(out, long)
	testing.expect_value(t, len(runs), 2)
	expect_run(t, runs[0], "abcdef", 0, tokens.TABLE_ROW_PADDING_Y)
	expect_run(t, runs[1], "ghijkl", 0, tokens.TABLE_ROW_PADDING_Y + LINE)
}

@(test)
table_truncating_cell_stays_on_one_line_with_an_ellipsis :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {{align = .End, overflow = .Truncate, width_kind = .Fixed, width = 100}})
	row := add_row(&b, table)
	cell := add(&b, .Text, row, "abcdefghijkl")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[row].rect, {0, 0, 100, ROW})
	expect_rect(t, out.nodes[cell].rect, {0, tokens.TABLE_ROW_PADDING_Y, 100, LINE})
	runs := runs_of(out, cell)
	testing.expect_value(t, len(runs), 1)
	expect_run(t, runs[0], "abcdefghi", 0, tokens.TABLE_ROW_PADDING_Y, ellipsis = true)
	expect_sane(t, out)
}

@(test)
table_header_cells_use_the_title_style :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	head := add_row(&b, table, header = true)
	title := add(&b, .Text, head, "Plan")
	body := add_row(&b, table)
	plain := add(&b, .Text, body, "Team")
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	testing.expect_value(t, runs_of(out, title)[0].style, tokens.Text_Style.Title)
	testing.expect_value(t, runs_of(out, plain)[0].style, tokens.Text_Style.Body)
}

@(test)
table_badge_and_status_keep_their_width_and_align :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {
		{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 100},
		{align = .Center, overflow = .Wrap, width_kind = .Fixed, width = 100},
	})
	row := add_row(&b, table)
	badge := add(&b, .Badge, row, "ab")
	status := add(&b, .Status, row, "ok")
	out := lay(t, &b, 208)
	defer layout.destroy(out)

	badge_w := 2 * ADVANCE + 2 * tokens.BADGE_PADDING_X
	status_w := tokens.STATUS_DOT + tokens.STATUS_GAP + 2 * ADVANCE
	pad := tokens.TABLE_ROW_PADDING_Y
	testing.expect_value(t, out.nodes[badge].rect.w, badge_w)
	testing.expect_value(t, out.nodes[badge].rect.x, 100 - badge_w)
	testing.expect_value(t, out.nodes[badge].rect.y, pad)
	testing.expect_value(t, out.nodes[status].rect.w, status_w)
	testing.expect_value(t, out.nodes[status].rect.x, 108 + (100 - status_w) / 2)
	expect_sane(t, out)
}

@(test)
table_cell_container_takes_the_column_width :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	row := add_row(&b, table)
	box := add(&b, .Box, row)
	inner := add(&b, .Text, box, "ab")
	progress := add(&b, .Progress, row)
	out := lay(t, &b, 208)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	expect_rect(t, out.nodes[box].rect, {0, pad, 100, LINE})
	expect_rect(t, out.nodes[inner].rect, {0, pad, 100, LINE})
	expect_rect(t, out.nodes[progress].rect, {108, pad, 100, tokens.PROGRESS_HEIGHT})
	expect_rect(t, out.nodes[row].rect, {0, 0, 208, LINE + 2 * pad})
}

@(test)
table_inside_a_card_fills_its_content_width :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "T")
	table := add_table(&b, card)
	row := add_row(&b, table)
	cell := add(&b, .Text, row, "a")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	inner := 200 - 2 * tokens.CARD_PADDING
	head := LINE + tokens.CARD_TITLE_GAP
	expect_rect(t, out.nodes[table].rect, {tokens.CARD_PADDING, tokens.CARD_PADDING + head, inner, ROW})
	expect_rect(t, out.nodes[cell].rect, {tokens.CARD_PADDING, tokens.CARD_PADDING + head + tokens.TABLE_ROW_PADDING_Y, inner, LINE})
	expect_rect(t, out.nodes[card].rect, {0, 0, 200, 2 * tokens.CARD_PADDING + head + ROW})
}

@(test)
table_without_rows_or_cells_is_empty :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	empty := add_row(&b, table)
	out := lay(t, &b, 100)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[empty].rect, {0, 0, 100, 2 * tokens.TABLE_ROW_PADDING_Y})
	expect_sane(t, out)
}

@(test)
table_has_more_cells_than_columns_use_the_default_column :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 50}})
	row := add_row(&b, table)
	add(&b, .Text, row, "a")
	extra := add(&b, .Text, row, "b")
	out := lay(t, &b, 108)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[extra].rect, {58, tokens.TABLE_ROW_PADDING_Y, 50, LINE})
}

// A column title is one word the header cell must not break, so "Comments" in a 50 wide column widens it to its 80, and
// the flexible column gives up the difference. Its body cells take the same width.
@(test)
table_fixed_column_widens_to_the_longest_word_of_its_header :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {
		{align = .Start, overflow = .Truncate, width_kind = .Flex, width = 1},
		{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 50},
	})
	head := add_row(&b, table, header = true)
	add(&b, .Text, head, "Title")
	comments := add(&b, .Text, head, "Comments")
	body := add_row(&b, table)
	story := add(&b, .Text, body, "A story")
	count := add(&b, .Text, body, "68")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	gap := tokens.TABLE_COLUMN_GAP
	expect_rect(t, out.nodes[comments].rect, {112 + gap, pad, 80, LINE})
	runs := runs_of(out, comments)
	testing.expect_value(t, len(runs), 1)
	expect_run(t, runs[0], "Comments", 112 + gap, pad)
	expect_rect(t, out.nodes[story].rect, {0, ROW + pad, 112, LINE})
	expect_rect(t, out.nodes[count].rect, {112 + gap, ROW + pad, 80, LINE})
	expect_sane(t, out)
}

// A flexible column too narrow for its header's longest word takes that word's width, and the other flexible columns
// share what is left by their weights.
@(test)
table_flex_column_widens_to_the_longest_word_of_its_header :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	head := add_row(&b, table, header = true)
	wide := add(&b, .Text, head, "Total cost")
	narrow := add(&b, .Text, head, "a")
	other := add(&b, .Text, head, "b")
	out := lay(t, &b, 116)
	defer layout.destroy(out)

	// Three columns of 100 / 3 leave "cost" (40) whole but not "Total" (50), so the first column takes 50 and the
	// other two share the remaining 50 equally.
	pad := tokens.TABLE_ROW_PADDING_Y
	gap := tokens.TABLE_COLUMN_GAP
	expect_rect(t, out.nodes[wide].rect, {0, pad, 50, 2 * LINE})
	expect_rect(t, out.nodes[narrow].rect, {50 + gap, pad, 25, LINE})
	expect_rect(t, out.nodes[other].rect, {75 + 2 * gap, pad, 25, LINE})
	runs := runs_of(out, wide)
	testing.expect_value(t, len(runs), 2)
	expect_run(t, runs[0], "Total", 0, pad)
	expect_run(t, runs[1], "cost", 0, pad + LINE)
	expect_sane(t, out)
}

// A table too narrow for every header word keeps the widths its columns ask for, and the words break as other text does.
@(test)
table_too_narrow_for_its_header_words_keeps_its_column_widths :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	table := add_table(&b, -1, {
		{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 50},
		{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 50},
	})
	head := add_row(&b, table, header = true)
	first := add(&b, .Text, head, "Comments")
	second := add(&b, .Text, head, "Points")
	out := lay(t, &b, 108)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	expect_rect(t, out.nodes[first].rect, {0, pad, 50, 2 * LINE})
	expect_rect(t, out.nodes[second].rect, {58, pad, 50, 2 * LINE})
	expect_sane(t, out)
}

// Header_Words counts how often layout measures one header word in the title style.
Header_Words :: struct {
	fixed: layout.Measurer,
	word:  string,
	count: int,
}

header_measures :: proc(t: ^testing.T, rows: int) -> int {
	h := Header_Words {
		fixed = layout.fixed_measurer(&fixed),
		word  = "Total",
	}
	m := layout.Measurer {
		data = &h,
		width = proc(data: rawptr, text: string, style: tokens.Text_Style) -> f32 {
			h := (^Header_Words)(data)
			if text == h.word && style == .Title {
				h.count += 1
			}
			return h.fixed.width(h.fixed.data, text, style)
		},
		fit = proc(data: rawptr, text: string, style: tokens.Text_Style, max_width: f32) -> int {
			h := (^Header_Words)(data)
			return h.fixed.fit(h.fixed.data, text, style, max_width)
		},
		metrics = proc(data: rawptr, style: tokens.Text_Style) -> layout.Font_Metrics {
			h := (^Header_Words)(data)
			return h.fixed.metrics(h.fixed.data, style)
		},
	}
	b: Builder
	defer free_builder(&b)
	table := add_table(&b, -1)
	head := add_row(&b, table, header = true)
	add(&b, .Text, head, "Total cost")
	add(&b, .Text, head, "a")
	add(&b, .Text, head, "b")
	for _ in 0 ..< rows {
		body := add_row(&b, table)
		add(&b, .Text, body, "1")
		add(&b, .Text, body, "2")
		add(&b, .Text, body, "3")
	}
	out, err := layout.layout(view(&b), 116, m)
	defer layout.destroy(out)
	testing.expect_value(t, err, mem.Allocator_Error.None)
	return h.count
}

// A header's words are measured for the table, not again for every body cell, so a longer table costs no more of them.
@(test)
table_header_words_are_measured_once_per_layout_not_per_row :: proc(t: ^testing.T) {
	testing.expect_value(t, header_measures(t, 30), header_measures(t, 1))
}

// Two weight-1 columns of advances 140 and 20 need flex space max(140*2/1, 20*2/1) = 280, plus one column gap, 288.
// column_width gives each column flex_space * weight / flex_total, so 288 keeps both at 140. Summing the advances
// (168) and splitting a row's leftover with a growing sibling leaves each column at 114 and wraps the wide cell.
@(test)
table_preferred_width_fits_unequal_flex_columns :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	row := add(&b, .Row, -1)
	table := add_table(&b, row, {
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 1},
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 1},
	})
	tr := add_row(&b, table)
	wide := add(&b, .Text, tr, "abcdefghijklmn")
	narrow := add(&b, .Text, tr, "ab")
	box := add(&b, .Box, row)
	add(&b, .Text, box, "abcd")
	out := lay(t, &b, 336)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	expect_rect(t, out.nodes[table].rect, {0, 0, 288, ROW})
	expect_rect(t, out.nodes[wide].rect, {0, pad, 140, LINE})
	expect_rect(t, out.nodes[narrow].rect, {148, pad, 140, LINE})
	expect_rect(t, out.nodes[box].rect, {296, 0, 40, LINE})
	expect_run(t, runs_of(out, wide)[0], "abcdefghijklmn", 0, pad)
	testing.expect_value(t, len(runs_of(out, wide)), 1)
	expect_sane(t, out)
}

// Weight 1 beside weight 3, advances 100 and 30, plus a fixed 50. Flex weights sum to 4, so flex space is
// max(100*4/1, 30*4/3) = 400. The table is 50 + 400 + two gaps = 466, and the columns are 50, 100, and 300.
@(test)
table_preferred_width_keeps_flex_proportions_with_a_fixed_column :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	defer free_columns(&b)
	row := add(&b, .Row, -1)
	table := add_table(&b, row, {
		{align = .Start, overflow = .Wrap, width_kind = .Fixed, width = 50},
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 1},
		{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 3},
	})
	tr := add_row(&b, table)
	pinned := add(&b, .Text, tr, "ab")
	light := add(&b, .Text, tr, "abcdefghij")
	heavy := add(&b, .Text, tr, "abc")
	box := add(&b, .Box, row)
	add(&b, .Text, box, "abcd")
	out := lay(t, &b, 514)
	defer layout.destroy(out)

	pad := tokens.TABLE_ROW_PADDING_Y
	gap := tokens.TABLE_COLUMN_GAP
	expect_rect(t, out.nodes[table].rect, {0, 0, 466, ROW})
	expect_rect(t, out.nodes[pinned].rect, {0, pad, 50, LINE})
	expect_rect(t, out.nodes[light].rect, {50 + gap, pad, 100, LINE})
	expect_rect(t, out.nodes[heavy].rect, {50 + 100 + 2 * gap, pad, 300, LINE})
	expect_run(t, runs_of(out, light)[0], "abcdefghij", 50 + gap, pad)
	testing.expect_value(t, len(runs_of(out, light)), 1)
	expect_sane(t, out)
}

@(test)
table_in_a_row_takes_a_share_of_the_spare_width :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	add(&b, .Text, row, "ab")
	table := add_table(&b, row)
	tr := add_row(&b, table)
	add(&b, .Text, tr, "x")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	// The label keeps 20 and the gap 8; the table, which grows, takes the rest.
	expect_rect(t, out.nodes[table].rect, {28, 0, 172, ROW})
}

@(test)
table_labels_in_containers_inherit_column_rules_and_header_style :: proc(t: ^testing.T) {
	for container in ([?]abi.Node_Kind{.Box, .Row, .Column}) {
		for align in ([?]abi.Column_Align{.Start, .Center, .End}) {
			for overflow in ([?]abi.Column_Overflow{.Wrap, .Truncate}) {
				for header in ([?]bool{false, true}) {
					b: Builder
					defer free_builder(&b)
					defer free_columns(&b)
					table := add_table(&b, -1, {{align = align, overflow = overflow, width_kind = .Fixed, width = 60}})
					row := add_row(&b, table, header = header)
					cell := add(&b, container, row)
					inner := add(&b, .Box, cell)
					text := add(&b, .Text, inner, "abcdefgh")
					out := lay(t, &b, 60)
					defer layout.destroy(out)

					runs := runs_of(out, text)
					testing.expect_value(t, len(runs), 1 if overflow == .Truncate else 2)
					testing.expect_value(t, runs[0].style, tokens.Text_Style.Title if header else .Body)
					if overflow == .Truncate {
						expect_run(t, runs[0], "abcde", 0, tokens.TABLE_ROW_PADDING_Y, ellipsis = true)
					} else {
						x := f32(0) if align == .Start else (f32(20) if align == .Center else f32(40))
						expect_run(t, runs[1], "gh", x, tokens.TABLE_ROW_PADDING_Y + LINE)
					}
					expect_sane(t, out)
				}
			}
		}
	}
}

@(test)
table_status_labels_inherit_overflow_through_containers :: proc(t: ^testing.T) {
	for container in ([?]abi.Node_Kind{.Table_Row, .Box, .Row, .Column}) {
		for overflow in ([?]abi.Column_Overflow{.Wrap, .Truncate}) {
			b: Builder
			defer free_builder(&b)
			defer free_columns(&b)
			offset := tokens.STATUS_DOT + tokens.STATUS_GAP
			width := offset + 60
			table := add_table(&b, -1, {{align = .End, overflow = overflow, width_kind = .Fixed, width = width}})
			row := add_row(&b, table)
			parent := row
			if container != .Table_Row {
				parent = add(&b, container, row)
			}
			status := add(&b, .Status, parent, "abcdefgh")
			out := lay(t, &b, width)
			defer layout.destroy(out)

			runs := runs_of(out, status)
			testing.expect_value(t, len(runs), 1 if overflow == .Truncate else 2)
			if overflow == .Truncate {
				expect_run(t, runs[0], "abcde", offset, tokens.TABLE_ROW_PADDING_Y, ellipsis = true)
				testing.expect_value(t, out.nodes[status].rect.h, max(tokens.STATUS_DOT, LINE))
			} else {
				expect_run(t, runs[1], "gh", offset, tokens.TABLE_ROW_PADDING_Y + LINE)
				testing.expect_value(t, out.nodes[status].rect.h, 2 * LINE)
			}
			expect_sane(t, out)
		}
	}
}

@(test)
image_takes_its_box_and_sits_at_the_left_of_a_stack :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	image := add_image(&b, col, 48, 32, "Acme logo")
	text := add(&b, .Text, col, "ab")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[image].rect, {0, 0, 48, 32})
	expect_rect(t, out.nodes[text].rect, {0, 32 + tokens.GAP, 200, LINE})
	testing.expect_value(t, out.nodes[image].run_count, 0)
	expect_sane(t, out)
}

@(test)
image_shrinks_to_a_narrow_parent_keeping_its_proportions :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	col := add(&b, .Column, -1)
	image := add_image(&b, col, 300, 100)
	out := lay(t, &b, 150)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[image].rect, {0, 0, 150, 50})
	expect_rect(t, out.nodes[col].rect, {0, 0, 150, 50})
}

@(test)
image_in_a_card_sits_inside_the_padding :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	card := add(&b, .Card, -1, "Team")
	image := add_image(&b, card, 40, 40)
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	r := out.nodes[image].rect
	testing.expect_value(t, r.w, 40)
	testing.expect_value(t, r.h, 40)
	testing.expect_value(t, r.x, tokens.CARD_PADDING)
	testing.expect(t, r.y >= tokens.CARD_PADDING + LINE, "the image starts below the title")
	testing.expect_value(t, out.nodes[card].rect.h, r.y + r.h + tokens.CARD_PADDING)
}

@(test)
image_beside_text_in_a_row_keeps_its_box_and_text_takes_the_rest :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	image := add_image(&b, row, 40, 40)
	text := add(&b, .Text, row, "hello")
	out := lay(t, &b, 200)
	defer layout.destroy(out)

	expect_rect(t, out.nodes[image].rect, {0, 0, 40, 40})
	testing.expect_value(t, out.nodes[text].rect.x, 40 + tokens.GAP)
	testing.expect_value(t, out.nodes[row].rect.h, 40)
	expect_sane(t, out)
}

@(test)
images_in_a_short_row_shrink_together_keeping_their_proportions :: proc(t: ^testing.T) {
	b: Builder
	defer free_builder(&b)
	row := add(&b, .Row, -1)
	first := add_image(&b, row, 40, 20)
	second := add_image(&b, row, 40, 20)
	out := lay(t, &b, 50)
	defer layout.destroy(out)

	w := (50 - tokens.GAP) / 2
	expect_rect(t, out.nodes[first].rect, {0, 0, w, w / 2})
	expect_rect(t, out.nodes[second].rect, {w + tokens.GAP, 0, w, w / 2})
	expect_sane(t, out)
}
