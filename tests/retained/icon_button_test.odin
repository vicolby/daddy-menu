package retained_test

import "core:testing"
import abi "../../shell/abi"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/tokens"
import "../../shell/retained"

// usage_card is a titled card with a text, and a refresh icon button as its last child, key 3.
usage_card :: proc(text: string) -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = "Claude usage"},
		{key = 2, kind = .Text, parent = 0, text = text},
		{key = 3, kind = .Icon_Button, parent = 0, text = "Refresh", icon = u32(abi.Icon.Refresh), handler = 5, payload = {1}},
	})
}

glyph_of :: proc(t: ^testing.T, f: ^Fixture, text: string, loc := #caller_location) -> draw.Glyph_Run {
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && run.text == text {
			return run
		}
	}
	testing.expectf(t, false, "no glyph run %q", text, loc = loc)
	return {}
}

quad_at :: proc(f: ^Fixture, rect: layout.Rect) -> (quad: draw.Quad, found: bool) {
	for op in f.rec.last.list.ops {
		if q, ok := op.(draw.Quad); ok && q.rect == rect {
			return q, true
		}
	}
	return
}

@(test)
refresh_icon_sits_at_the_top_right_of_its_card_in_the_secondary_color :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", usage_card("Session 42% used"))
	testing.expect(t, paint(&f))

	card := rect_of(t, &f, "usage", 1)
	icon := rect_of(t, &f, "usage", 3)
	// Geometry: the button's box is inset from the card's top and right edges by the same distance.
	testing.expect_value(t, icon.w, tokens.ICON_BUTTON_SIZE)
	testing.expect_value(t, icon.h, tokens.ICON_BUTTON_SIZE)
	testing.expect_value(t, icon.y - card.y, tokens.ICON_BUTTON_INSET)
	testing.expect_value(t, (card.x + card.w) - (icon.x + icon.w), tokens.ICON_BUTTON_INSET)

	// Pixels: the glyph is painted inside that box, in the secondary text color, and no label is drawn.
	run := glyph_of(t, &f, tokens.ICON_GLYPH_REFRESH)
	testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
	testing.expect_value(t, run.style, tokens.Text_Style.Icon)
	testing.expect(t, run.x >= icon.x && run.x + run.width <= icon.x + icon.w, "glyph leaves the button box horizontally")
	mid := icon.x + icon.w / 2
	testing.expect(t, abs((run.x + run.width / 2) - mid) <= 0.5, "glyph is centered in the box")
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	for text in texts {
		testing.expect(t, text != "Refresh", "the accessible label must not be drawn")
	}
	// At rest the button has no plate, so the icon reads as a plain glyph.
	_, plated := quad_at(&f, icon)
	testing.expect(t, !plated, "an unpressed icon button paints no plate")
}

@(test)
icon_button_shows_a_pressed_state_and_activates_on_release_inside :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", usage_card("Session 42% used"))
	testing.expect(t, paint(&f))
	icon := rect_of(t, &f, "usage", 3)
	x, y := icon.x + icon.w / 2, icon.y + icon.h / 2

	retained.button_down(&f.store, x, y)
	testing.expect(t, paint(&f), "pressing paints")
	plate, plated := quad_at(&f, icon)
	testing.expect(t, plated, "a pressed icon button paints a plate")
	testing.expect_value(t, plate.fill, draw.Fill.Badge)
	testing.expect_value(t, plate.radius, tokens.BUTTON_RADIUS)
	testing.expect_value(t, glyph_of(t, &f, tokens.ICON_GLYPH_REFRESH).fill, draw.Fill.Text)

	// Dragging off clears the pressed look, and releasing there activates nothing.
	retained.button_move(&f.store, -1, -1)
	testing.expect(t, paint(&f))
	_, plated = quad_at(&f, icon)
	testing.expect(t, !plated, "dragging off clears the plate")
	testing.expect_value(t, glyph_of(t, &f, tokens.ICON_GLYPH_REFRESH).fill, draw.Fill.Text_Secondary)
	_, activated := retained.button_up(&f.store, -1, -1)
	testing.expect(t, !activated)

	retained.button_down(&f.store, x, y)
	msg, ok := retained.button_up(&f.store, x, y)
	testing.expect(t, ok, "release inside activates")
	testing.expect_value(t, msg.extension_id, "usage")
	testing.expect_value(t, msg.handler, u32(5))
	testing.expect_value(t, len(msg.payload), 1)
	testing.expect(t, paint(&f))
	_, plated = quad_at(&f, icon)
	testing.expect(t, !plated, "the plate clears after release")
}

@(test)
icon_button_outside_its_box_is_not_hit :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", usage_card("Session 42% used"))
	testing.expect(t, paint(&f))
	icon := rect_of(t, &f, "usage", 3)
	// Just left of the box is the card, which is not a button.
	retained.button_down(&f.store, icon.x - 2, icon.y + icon.h / 2)
	_, activated := retained.button_up(&f.store, icon.x - 2, icon.y + icon.h / 2)
	testing.expect(t, !activated)
}

@(test)
refresh_update_reuses_the_icon_run_after_freeing_the_old_tree :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", usage_card("presses=0"))
	testing.expect(t, paint(&f))
	icon := rect_of(t, &f, "usage", 3)
	for text in ([?]string{"presses=1", "presses=2"}) {
		before := f.store.counters
		put(t, &f, "usage", usage_card(text))
		testing.expect(t, paint(&f))
		testing.expect_value(t, f.store.counters.full_layouts, before.full_layouts)
		testing.expect_value(t, f.store.counters.subtree_layouts - before.subtree_layouts, 1)
		testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, 1)
		testing.expect_value(t, rect_of(t, &f, "usage", 3), icon)
		retained.set_visible(&f.store, false)
		retained.set_visible(&f.store, true)
		testing.expect(t, paint(&f))
		testing.expect_value(t, glyph_of(t, &f, tokens.ICON_GLYPH_REFRESH).fill, draw.Fill.Text_Secondary)
		testing.expect_value(t, glyph_of(t, &f, text).text, text)
	}
}

@(test)
refresh_label_and_handler_update_preserves_the_anchored_button :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "usage", usage_card("presses=0"))
	testing.expect(t, paint(&f))
	before := f.store.counters
	icon := rect_of(t, &f, "usage", 3)
	put(t, &f, "usage", encode({
		{key = 1, kind = .Card, parent = -1, text = "Claude usage"},
		{key = 2, kind = .Text, parent = 0, text = "presses=0"},
		{key = 3, kind = .Icon_Button, parent = 0, text = "Reload usage", icon = u32(abi.Icon.Refresh), handler = 6, payload = {2}},
	}))
	testing.expect(t, paint(&f))
	testing.expect_value(t, f.store.counters.full_layouts, before.full_layouts)
	testing.expect_value(t, f.store.counters.nodes_laid_out - before.nodes_laid_out, 1)
	testing.expect_value(t, rect_of(t, &f, "usage", 3), icon)
	testing.expect_value(t, glyph_of(t, &f, tokens.ICON_GLYPH_REFRESH).fill, draw.Fill.Text_Secondary)
	x, y := icon.x + icon.w / 2, icon.y + icon.h / 2
	retained.button_down(&f.store, x, y)
	msg, ok := retained.button_up(&f.store, x, y)
	testing.expect(t, ok)
	testing.expect_value(t, msg.handler, u32(6))
	testing.expect_value(t, msg.payload[0], u8(2))
}
