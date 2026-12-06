package retained_test

import "core:testing"
import abi "../../shell/abi"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/tokens"

// timed_card is a titled card with a body text and a refresh icon button as its last child, key 3, and an update time.
timed_card :: proc(title, time: string) -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = title, time = time},
		{key = 2, kind = .Text, parent = 0, text = "body"},
		{key = 3, kind = .Icon_Button, parent = 0, text = "Refresh", icon = u32(abi.Icon.Refresh), handler = 5, payload = {1}},
	})
}

// The fixed measurer makes every code point 10 wide and every line 10 tall.
time_run :: proc(t: ^testing.T, f: ^Fixture, text: string, loc := #caller_location) -> draw.Glyph_Run {
	return glyph_of(t, f, text, loc)
}

@(test)
card_time_sits_immediately_left_of_the_refresh_icon_in_the_top_right_band :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", timed_card("Usage", "10:16"))
	testing.expect(t, paint(&f))

	card := rect_of(t, &f, "usage", 1)
	icon := rect_of(t, &f, "usage", 3)
	run := time_run(t, &f, "10:16")
	title := glyph_of(t, &f, "Usage")

	// Left of the icon button, with the time gap between, so the time reads as beside the refresh button.
	testing.expect_value(t, run.x + run.width, icon.x - tokens.CARD_TIME_GAP)
	testing.expect_value(t, run.width, f32(50))
	// In the same top band, vertically centered with the icon box.
	line := f32(10)
	top := (run.baseline - 8) // ascent of the fixed measurer
	testing.expect_value(t, top + line / 2, icon.y + icon.h / 2)
	testing.expect(t, run.baseline > card.y && run.baseline < icon.y + icon.h, "the time leaves the top band")
	// Secondary color, in the label style, with no "Updated" word anywhere.
	testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
	testing.expect_value(t, run.style, tokens.Text_Style.Label)
	testing.expect(t, !run.ellipsis, "the time is never cut")
	// Never over the title: the title ends before the time starts.
	testing.expect(t, title.x + title.width <= run.x, "the title overlaps the time")
	// It takes no room in the flow: the body starts where it did without a time.
	body := rect_of(t, &f, "usage", 2)
	testing.expect(t, body.y >= icon.y + icon.h || body.y >= title.baseline, "the body sits in the header band")
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	for text in texts {
		testing.expect(t, text != "Updated 10:16", "the label is gone")
	}
}

@(test)
card_time_never_pushes_flow_content_and_adds_no_height :: proc(t: ^testing.T) {
	plain, timed: Fixture
	setup(&plain)
	defer teardown(&plain)
	setup(&timed)
	defer teardown(&timed)
	put(t, &plain, "usage", timed_card("Claude usage", ""))
	put(t, &timed, "usage", timed_card("Claude usage", "10:16"))
	testing.expect(t, paint(&plain))
	testing.expect(t, paint(&timed))
	testing.expect_value(t, rect_of(t, &timed, "usage", 1), rect_of(t, &plain, "usage", 1))
	testing.expect_value(t, rect_of(t, &timed, "usage", 2), rect_of(t, &plain, "usage", 2))
}

@(test)
a_long_title_is_cut_short_before_the_time :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", timed_card("A very long widget title that cannot fit beside the time", "10:16"))
	testing.expect(t, paint(&f))
	card := rect_of(t, &f, "usage", 1)
	icon := rect_of(t, &f, "usage", 3)
	run := time_run(t, &f, "10:16")
	testing.expect(t, !run.ellipsis, "the time is kept whole")
	found := false
	for op in f.rec.last.list.ops {
		if g, ok := op.(draw.Glyph_Run); ok && g.style == .Title {
			found = true
			testing.expect(t, g.ellipsis, "the title is cut")
			testing.expect(t, g.x + g.width <= run.x - tokens.GAP, "the title runs into the time")
			testing.expect(t, g.x + g.width <= card.x + card.w, "the title leaves the card")
		}
	}
	testing.expect(t, found, "no title")
	testing.expect(t, run.x + run.width < icon.x, "the time reaches the icon")
}

@(test)
a_new_time_repaints_beside_the_icon_and_leaves_the_icon_in_place :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", timed_card("Claude usage", "10:16"))
	testing.expect(t, paint(&f))
	icon := rect_of(t, &f, "usage", 3)
	for time in ([?]string{"10:17", "11:02"}) {
		put(t, &f, "usage", timed_card("Claude usage", time))
		testing.expect(t, paint(&f))
		run := time_run(t, &f, time)
		testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
		testing.expect_value(t, run.x + run.width, icon.x - tokens.CARD_TIME_GAP)
		testing.expect_value(t, rect_of(t, &f, "usage", 3), icon)
	}
}

@(test)
an_unchanged_card_keeps_its_time_after_a_child_changes :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", timed_card("Claude usage", "10:16"))
	testing.expect(t, paint(&f))
	// Only the body text changes: the card node is clean and its time run is rebased onto the new tree.
	put(t, &f, "usage", encode({
		{key = 1, kind = .Card, parent = -1, text = "Claude usage", time = "10:16"},
		{key = 2, kind = .Text, parent = 0, text = "body2"},
		{key = 3, kind = .Icon_Button, parent = 0, text = "Refresh", icon = u32(abi.Icon.Refresh), handler = 5, payload = {1}},
	}))
	testing.expect(t, paint(&f))
	retained.set_visible(&f.store, false)
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(&f))
	run := time_run(t, &f, "10:16")
	testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
	testing.expect_value(t, glyph_of(t, &f, "body2").text, "body2")
}

@(test)
card_time_layout_widens_a_narrow_card_to_keep_the_time_whole :: proc(t: ^testing.T) {
	data := timed_card("T", "10:16")
	defer delete(data)
	view, err := abi.decode(data)
	defer abi.destroy(view)
	testing.expect_value(t, err.kind, abi.Decode_Error_Kind.None)
	m := fixed
	tree, lerr := layout.layout(view, 60, layout.fixed_measurer(&m))
	defer layout.destroy(tree)
	testing.expect(t, lerr == nil)
	card := tree.nodes[0].rect
	icon := tree.nodes[2].rect
	found := false
	for run in tree.runs {
		if run.style == .Label {
			found = true
			testing.expect_value(t, run.text, "10:16")
			testing.expect(t, !run.ellipsis)
			testing.expect(t, run.x >= card.x + tokens.CARD_PADDING, "the time starts outside the card")
			testing.expect(t, run.x + run.width <= card.x + card.w, "the time ends outside the card")
			testing.expect_value(t, run.x + run.width, icon.x - tokens.CARD_TIME_GAP)
		}
	}
	testing.expect(t, found, "the complete time must be drawn")
}

@(test)
card_time_stays_inside_every_narrow_container :: proc(t: ^testing.T) {
	for kind in ([?]abi.Node_Kind{.Box, .Column, .Card, .Row}) {
		data := encode({
			{key = 1, kind = kind, parent = -1},
			{key = 2, kind = .Card, parent = 0, text = "T", time = "10:16"},
			{key = 3, kind = .Badge, parent = 1, text = "a long body label that may shrink"},
			{key = 4, kind = .Icon_Button, parent = 1, icon = u32(abi.Icon.Refresh), handler = 5},
			{key = 5, kind = .Card, parent = 0, time = "10:17"},
			{key = 6, kind = .Icon_Button, parent = 4, icon = u32(abi.Icon.Refresh), handler = 6},
		})
		defer delete(data)
		view, err := abi.decode(data)
		defer abi.destroy(view)
		if !testing.expect_value(t, err.kind, abi.Decode_Error_Kind.None) {
			continue
		}
		for width in ([?]f32{0, 60, 400}) {
			tree, lerr := layout.layout(view, width, layout.fixed_measurer(&fixed))
			defer layout.destroy(tree)
			testing.expect(t, lerr == nil)
			parent := tree.nodes[0].rect
			for card_index in ([?]int{1, 4}) {
				card := tree.nodes[card_index].rect
				icon := tree.nodes[3 if card_index == 1 else 5].rect
				testing.expect(t, card.x >= parent.x && card.x + card.w <= parent.x + parent.w, "the card leaves its parent")
				found := false
				for run in tree.runs {
					if run.node == card_index && run.style == .Label {
						found = true
						testing.expect_value(t, run.width, f32(50))
						testing.expect(t, !run.ellipsis)
						testing.expect(t, run.x >= card.x + tokens.CARD_PADDING && run.x + run.width <= card.x + card.w, "the time leaves the card")
						testing.expect_value(t, run.x + run.width, icon.x - tokens.CARD_TIME_GAP)
					}
				}
				testing.expect(t, found)
			}
			if kind == .Row {
				testing.expect(t, tree.nodes[1].rect.x + tree.nodes[1].rect.w <= tree.nodes[4].rect.x, "row siblings overlap")
			}
		}
	}
}

@(test)
changed_times_relayout_expanded_ancestors :: proc(t: ^testing.T) {
	for kind in ([?]abi.Node_Kind{.Box, .Column, .Card, .Row}) {
		available := f32(100) + (2 * tokens.CARD_PADDING if kind == .Card else 0)
		f: Fixture
		retained.init(&f.store, layout.fixed_measurer(&fixed), available + 2 * INSET)
		retained.set_visible(&f.store, true)
		defer teardown(&f)
		for time in ([?]string{"10:16", "10:17", "10:16:01 UTC", "10:16", "10:16:01 UTC", ""}) {
			put(t, &f, "usage", encode({
				{key = 1, kind = kind, parent = -1},
				{key = 2, kind = .Card, parent = 0, time = time},
				{key = 3, kind = .Icon_Button, parent = 1, icon = u32(abi.Icon.Refresh), handler = 5},
			}))
			testing.expect(t, paint(&f))
			parent := rect_of(t, &f, "usage", 1)
			card := rect_of(t, &f, "usage", 2)
			icon := rect_of(t, &f, "usage", 3)
			testing.expect(t, card.x >= parent.x && card.x + card.w <= parent.x + parent.w, "the time widened its card without its parent")
			if time == "10:16:01 UTC" {
				testing.expect(t, parent.w > available, "the long time must expand the ancestor")
			} else {
				testing.expect_value(t, parent.w, available)
				testing.expect(t, icon.x + icon.w <= INSET + available, "the refresh button remains outside the viewport")
			}
			if time != "" {
				run := time_run(t, &f, time)
				testing.expect(t, !run.ellipsis && run.x >= card.x + tokens.CARD_PADDING)
				testing.expect_value(t, run.x + run.width, icon.x - tokens.CARD_TIME_GAP)
			} else {
				for op in f.rec.last.list.ops {
					if run, ok := op.(draw.Glyph_Run); ok {
						testing.expect(t, run.style != .Label, "the removed time is still drawn")
					}
				}
			}
		}
	}
}
