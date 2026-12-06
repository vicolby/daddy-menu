package retained_test

import "core:testing"
import "core:fmt"
import "core:strings"
import "../../shell/composer"
import "../../shell/draw"
import "../../shell/header"
import "../../shell/kit"
import "../../shell/layout"
import "../../shell/textroute"
import "../../shell/textfield"
import "../../shell/tokens"
import "../../shell/lineedit"
import "../../shell/retained"
import "../../shell/wire"

// Log is what the store sent while a test ran, as strings, and how often the keyboard focus changed hands.
Log :: struct {
	sent:   [dynamic]string,
	grabs:  int,
	drops:  int,
}

log_send :: proc(data: rawptr, msg: wire.Input) {
	l := (^Log)(data)
	append(&l.sent, fmt.aprintf("%s h=%d a=%d p=%q v=%q", msg.extension_id, msg.handler, msg.action, msg.payload, msg.value))
}

log_focus :: proc(data: rawptr, field: bool) {
	l := (^Log)(data)
	if field {
		l.grabs += 1
	} else {
		l.drops += 1
	}
}

log_attach :: proc(f: ^Fixture, l: ^Log) {
	retained.set_sender(&f.store, retained.Sender{data = l, send = log_send, focus_changed = log_focus})
}

log_destroy :: proc(l: ^Log) {
	for s in l.sent {
		delete(s)
	}
	delete(l.sent)
}

// form is a card with a name field (key 2, handler 1), a city field (key 3, handler 2), and a select (key 4, handler 3).
form :: proc(name, city, theme: string) -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = "Form"},
		{key = 2, kind = .Field, parent = 0, text = name, placeholder = "Name", handler = 1, payload = {'n'}},
		{key = 3, kind = .Field, parent = 0, text = city, placeholder = "City", handler = 2, payload = {'c'}},
		{key = 4, kind = .Select, parent = 0, text = theme, options = {"Light", "Dark", "Auto"}, handler = 3, payload = {'s'}},
	})
}

center :: proc(t: ^testing.T, f: ^Fixture, key: u64) -> (x, y: f32) {
	r := rect_of(t, f, "form", key)
	return r.x + r.w / 2, r.y + r.h / 2
}

click :: proc(t: ^testing.T, f: ^Fixture, key: u64) {
	x, y := center(t, f, key)
	retained.button_down(&f.store, x, y)
	retained.button_up(&f.store, x, y)
}

type :: proc(f: ^Fixture, text: string) {
	lineedit.insert_text(retained.focused_edit(&f.store), text)
}

run_texts :: proc(f: ^Fixture) -> [dynamic]string {
	return glyph_texts(f.rec.last.list)
}

painted :: proc(f: ^Fixture, text: string) -> bool {
	texts := run_texts(f)
	defer delete(texts)
	for run in texts {
		if run == text {
			return true
		}
	}
	return false
}

@(test)
a_field_shows_its_value_or_its_placeholder_in_the_right_color :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "Ada"))
	testing.expect(t, painted(&f, "City"), "the empty field shows its placeholder")
	testing.expect(t, !painted(&f, "Name"), "a field with a value shows no placeholder")
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			switch run.text {
			case "City":
				testing.expect_value(t, run.fill, draw.Fill.Text_Secondary)
			case "Ada":
				testing.expect_value(t, run.fill, draw.Fill.Text)
			}
		}
	}
}

@(test)
a_click_gives_a_field_the_keyboard_and_each_edit_is_sent_whole :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))

	testing.expect(t, retained.focused_edit(&f.store) == nil)
	click(t, &f, 2)
	testing.expect(t, retained.focused_edit(&f.store) != nil)
	testing.expect_value(t, log.grabs, 1)
	testing.expect_value(t, len(log.sent), 0)
	testing.expect(t, paint(&f), "taking focus paints the caret")

	type(&f, "!")
	testing.expect_value(t, len(log.sent), 1)
	testing.expect_value(t, log.sent[0], `form h=1 a=1 p="n" v="Ada!"`)
	testing.expect(t, paint(&f), "an edit paints")
	testing.expect(t, painted(&f, "Ada!"))

	// A key that changes no text sends nothing but still repaints the caret.
	lineedit.run_command(retained.focused_edit(&f.store), .Move_Left)
	testing.expect_value(t, len(log.sent), 1)
	testing.expect(t, paint(&f))
}

@(test)
a_click_elsewhere_or_on_a_button_takes_the_keyboard_back :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	retained.button_down(&f.store, 1, 1)
	testing.expect(t, retained.focused_edit(&f.store) == nil)
	testing.expect_value(t, log.drops, 1)
	testing.expect(t, paint(&f), "the caret is cleared")

	// A second field takes the keyboard from the first.
	click(t, &f, 2)
	click(t, &f, 3)
	testing.expect_value(t, log.grabs, 3)
	testing.expect_value(t, log.drops, 2)
	info, ok := retained.field_info(&f.store)
	testing.expect(t, ok)
	testing.expect_value(t, info.key, u64(3))
}

@(test)
a_composition_is_sent_only_when_it_is_committed :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	e := retained.focused_edit(&f.store)
	lineedit.set_marked_text(e, "ni", {2, 2})
	testing.expect_value(t, len(log.sent), 0)
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "Adani"), "the composition is drawn")
	// A click elsewhere ends the composition as it stands, and it is sent.
	retained.button_down(&f.store, 1, 1)
	testing.expect_value(t, len(log.sent), 1)
	testing.expect_value(t, log.sent[0], `form h=1 a=1 p="n" v="Adani"`)
}

@(test)
closing_the_window_or_losing_the_core_ends_the_edit_and_sends_nothing :: proc(t: ^testing.T) {
	for action in 0 ..< 3 {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		log: Log
		defer log_destroy(&log)
		log_attach(&f, &log)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 2)
		lineedit.run_command(retained.focused_edit(&f.store), .Select_All)
		lineedit.set_marked_text(retained.focused_edit(&f.store), "ni", {2, 2})
		switch action {
		case 0:
			retained.set_visible(&f.store, false)
		case 1:
			retained.set_core_state(&f.store, .Restarting)
		case 2:
			retained.remove(&f.store, "form")
		}
		testing.expect(t, retained.focused_edit(&f.store) == nil)
		testing.expect_value(t, len(log.sent), 0)
		testing.expect_value(t, log.drops, 1)
	}
}

@(test)
the_widgets_answer_leaves_a_typed_ahead_keystroke_alone :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	type(&f, "a")
	type(&f, "b")
	// The widget answers the first edit while the second is in flight.
	put(t, &f, "form", form("a", "", "Light"))
	testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "ab")
	put(t, &f, "form", form("ab", "", "Light"))
	testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "ab")
	// The widget changing the text on its own replaces it.
	put(t, &f, "form", form("reset", "", "Light"))
	testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "reset")
	testing.expect_value(t, len(log.sent), 2)
}

@(test)
a_tree_without_the_focused_field_ends_the_focus :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	put(t, &f, "form", encode({{key = 1, kind = .Card, parent = -1, text = "Gone"}}))
	testing.expect(t, retained.focused_edit(&f.store) == nil)
}

@(test)
a_field_caret_follows_the_text_and_a_long_value_scrolls :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	rect := rect_of(t, &f, "form", 2)
	type(&f, strings.repeat("w", 60, context.temp_allocator))
	testing.expect(t, paint(&f))
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && len(run.text) == 60 {
			testing.expect(t, run.x + run.width <= rect.x + rect.w, "the text is scrolled so the caret stays inside the field")
		}
	}
}

@(test)
a_blurred_field_draws_from_the_start_and_refocus_keeps_the_caret :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	type(&f, strings.repeat("w", 60, context.temp_allocator))
	testing.expect(t, paint(&f))
	rect := rect_of(t, &f, "form", 2)
	start := rect.x + tokens.FIELD_PADDING_X
	scrolled := false
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && len(run.text) == 60 {
			testing.expect(t, run.x < start, "the caret scroll moves the text left while the field is focused")
			scrolled = true
		}
	}
	testing.expect(t, scrolled, "the focused field draws its long value")

	click(t, &f, 3)
	testing.expect(t, paint(&f))
	rect = rect_of(t, &f, "form", 2)
	city := rect_of(t, &f, "form", 3)
	long_x, city_x: f32
	drew, city_drew := false, false
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && len(run.text) == 60 {
			long_x = run.x
			drew = true
		} else if label, is_label := op.(draw.Glyph_Run); is_label && label.text == "City" {
			city_x = label.x
			city_drew = true
		}
	}
	testing.expect(t, drew, "the blurred field draws its value")
	testing.expect(t, city_drew, "the other field draws its text")
	testing.expect_value(t, long_x, rect.x + tokens.FIELD_PADDING_X)
	testing.expect_value(t, long_x - rect.x, city_x - city.x)

	testing.expect(t, retained.focus_field(&f.store, "form", 2))
	testing.expect(t, paint(&f))
	inner := kit.field_inner(rect_of(t, &f, "form", 2))
	caret := false
	for op in f.rec.last.list.ops {
		if q, ok := op.(draw.Quad); ok && q.fill == .Text && q.rect.w == tokens.CARET_WIDTH && q.rect.y == inner.y {
			testing.expect(t, q.rect.x >= inner.x && q.rect.x + q.rect.w <= inner.x + inner.w, "the caret stays inside the field")
			testing.expect(t, q.rect.x > inner.x + inner.w / 2, "the caret stays at the end of the text")
			caret = true
		}
	}
	testing.expect(t, caret, "refocus draws the caret")
}

@(test)
a_select_opens_on_release_and_a_choice_is_sent :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	x, y := center(t, &f, 4)

	retained.button_down(&f.store, x, y)
	testing.expect(t, !retained.menu_open(&f.store), "pressing alone does not open it")
	retained.button_up(&f.store, x, y)
	testing.expect(t, retained.menu_open(&f.store))
	testing.expect_value(t, len(retained.menu_options(&f.store)), 3)
	testing.expect_value(t, retained.menu_selected(&f.store), 0)
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "Auto"))

	rect, ok := retained.menu_option_rect(&f.store, 1)
	testing.expect(t, ok)
	ox, oy := rect.x + rect.w / 2, rect.y + rect.h / 2
	retained.button_down(&f.store, ox, oy)
	msg, sent := retained.button_up(&f.store, ox, oy)
	testing.expect(t, sent)
	testing.expect_value(t, msg.handler, u32(3))
	testing.expect_value(t, msg.action, wire.INPUT_CHOICE)
	testing.expect_value(t, string(msg.value), "Dark")
	testing.expect(t, !retained.menu_open(&f.store))
	testing.expect(t, paint(&f))
	testing.expect(t, !painted(&f, "Auto"), "the list is gone")

	// The widget's answer is the new value, and choosing it again says nothing.
	put(t, &f, "form", form("Ada", "", "Dark"))
	testing.expect(t, paint(&f))
	retained.button_down(&f.store, x, y)
	retained.button_up(&f.store, x, y)
	testing.expect_value(t, retained.menu_selected(&f.store), 1)
	rect, _ = retained.menu_option_rect(&f.store, 1)
	ox, oy = rect.x + rect.w / 2, rect.y + rect.h / 2
	retained.button_down(&f.store, ox, oy)
	_, sent = retained.button_up(&f.store, ox, oy)
	testing.expect(t, !sent)
	testing.expect(t, !retained.menu_open(&f.store))
}

@(test)
an_open_list_closes_on_an_outside_click_a_scroll_a_resize_and_a_new_tree :: proc(t: ^testing.T) {
	for action in 0 ..< 5 {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 4)
		testing.expect(t, retained.menu_open(&f.store))
		switch action {
		case 0:
			x, y := center(t, &f, 2)
			retained.button_down(&f.store, x, y)
			_, sent := retained.button_up(&f.store, x, y)
			testing.expect(t, !sent)
		case 1:
			retained.scroll_by(&f.store, 5)
		case 2:
			retained.set_width(&f.store, 220)
		case 3:
			put(t, &f, "form", form("Ada", "x", "Light"))
		case 4:
			retained.set_visible(&f.store, false)
		}
		testing.expect(t, !retained.menu_open(&f.store), "the list is closed")
	}
}

@(test)
a_field_and_a_list_leave_nothing_pending_while_idle :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	testing.expect(t, paint(&f))
	frames := f.rec.frames
	testing.expect(t, !retained.has_pending(&f.store), "a focused field has nothing to paint")
	testing.expect(t, !paint(&f))
	click(t, &f, 4)
	testing.expect(t, paint(&f))
	testing.expect(t, !retained.has_pending(&f.store), "an open list has nothing to paint")
	testing.expect(t, !paint(&f))
	testing.expect_value(t, f.rec.frames, frames + 1)
}

@(test)
repeated_tree_echoes_do_not_restore_deleted_text :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 2)
	type(&f, "a")
	type(&f, "b")
	lineedit.run_command(retained.focused_edit(&f.store), .Delete_Backward)
	put(t, &f, "form", form("", "updated", "Light"))
	for value, i in ([]string{"a", "a", "ab", "a"}) {
		put(t, &f, "form", form(value, fmt.tprintf("update%d", i), "Light"))
		testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "a")
	}
}

@(test)
long_lists_scroll_and_keyboard_commands_choose_without_reaching_the_composer :: proc(t: ^testing.T) {
	for anchor_above in ([]bool{false, true}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		retained.set_height(&f.store, 240)
		top := Top_Fake{height = 60, marker = .Card}
		retained.set_top(&f.store, top_region(&top))
		padding := "x" if !anchor_above else "x\nx\nx\nx\nx\nx\nx\nx\nx"
		put(t, &f, "form", encode({
			{key = 1, kind = .Column, parent = -1},
			{key = 2, kind = .Text, parent = 0, text = padding},
			{key = 4, kind = .Select, parent = 0, text = "0", options = {"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}, handler = 3},
		}))
		testing.expect(t, paint(&f))
		log: Log
		defer log_destroy(&log)
		log_attach(&f, &log)
		c: composer.Composer
		composer.init(&c, {})
		composer.set_measurer(&c, layout.fixed_measurer(&fixed))
		composer.insert_text(&c, "draft")
		defer composer.destroy(&c)
		route := textroute.Route{store = &f.store, composer = &c}
		click(t, &f, 4)
		testing.expect(t, paint(&f))
		rect, visible := retained.menu_option_rect(&f.store, 0)
		testing.expect(t, visible)
		testing.expect(t, rect.y >= 60)
		testing.expect(t, retained.scroll_menu(&f.store, rect.x + 1, rect.y + 1, 1000))
		testing.expect(t, paint(&f))
		_, visible = retained.menu_option_rect(&f.store, 0)
		testing.expect(t, !visible)
		last, reachable := retained.menu_option_rect(&f.store, 9)
		testing.expect(t, reachable)
		testing.expect(t, last.y + last.h <= 240 - tokens.POPOVER_INSET)
		testing.expect(t, painted(&f, "9"))
		retained.button_down(&f.store, last.x + 1, last.y + 1)
		msg, chosen := retained.button_up(&f.store, last.x + 1, last.y + 1)
		testing.expect(t, chosen)
		testing.expect_value(t, string(msg.value), "9")
		click(t, &f, 4)
		for _ in 0 ..< 9 {
			textroute.command(route, .Move_Down)
		}
		textroute.command(route, .Move_Up)
		textroute.command(route, .Submit)
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect_value(t, len(log.sent), 1)
		testing.expect_value(t, log.sent[0], `form h=3 a=2 p="" v="8"`)
		click(t, &f, 4)
		testing.expect(t, textroute.cancel(route))
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect_value(t, textfield.display(&c.field), "draft")
		testing.expect_value(t, composer.state(&c), composer.State.Idle)
	}
}

@(test)
menu_fitting_reserves_insets_and_keeps_both_directions_below_the_header :: proc(t: ^testing.T) {
	m := layout.fixed_measurer(&fixed)
	for y in ([]f32{70, 200, 260, 400}) {
		r, row := kit.menu_rect(m, {12, y, 150, 28}, 10, 480, 150)
		testing.expect(t, r.y >= 150)
		testing.expect(t, r.y + r.h <= 480 - tokens.POPOVER_INSET)
		testing.expect(t, r.h == 0 || r.h >= row + 2 * tokens.MENU_INSET)
	}
	r, _ := kit.menu_rect(m, {12, 110, 150, 28}, 4, 210, 0)
	testing.expect(t, r.y < 110)
}

@(test)
wheel_dismissal_requests_a_frame_even_at_both_column_limits :: proc(t: ^testing.T) {
	for delta in ([]f32{-100, 100}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		retained.set_height(&f.store, 480)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 4)
		testing.expect(t, paint(&f))
		c: composer.Composer
		composer.init(&c, {})
		composer.set_measurer(&c, layout.fixed_measurer(&fixed))
		composer.insert_text(&c, "draft")
		defer composer.destroy(&c)
		h := header.Header{composer = &c}
		testing.expect(t, header.scroll(&h, &f.store, 0, 479, delta))
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect(t, paint(&f))
		testing.expect(t, !painted(&f, "Auto"))
	}
}

@(test)
committed_field_edits_survive_focus_changes_and_window_closure :: proc(t: ^testing.T) {
	for transition in 0 ..< 4 {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		log: Log
		defer log_destroy(&log)
		log_attach(&f, &log)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 2)
		type(&f, "!")
		switch transition {
		case 0:
			click(t, &f, 3)
		case 1:
			retained.blur_field(&f.store)
		case 2:
			click(t, &f, 4)
			retained.close_menu(&f.store)
		case 3:
			retained.set_visible(&f.store, false)
			retained.set_visible(&f.store, true)
		}
		testing.expect(t, paint(&f))
		testing.expect(t, painted(&f, "Ada!"))
		testing.expect(t, retained.focus_field(&f.store, "form", 2))
		type(&f, "?")
		testing.expect_value(t, log.sent[1], `form h=1 a=1 p="n" v="Ada!?"`)
		retained.blur_field(&f.store)
		put(t, &f, "form", form("Ada!", "", "Light"))
		testing.expect(t, paint(&f))
		testing.expect(t, painted(&f, "Ada!?"))
		put(t, &f, "form", form("Ada!?", "", "Light"))
		testing.expect(t, paint(&f))
		testing.expect(t, painted(&f, "Ada!?"))
		put(t, &f, "form", form("reset", "", "Light"))
		testing.expect(t, paint(&f))
		testing.expect(t, painted(&f, "reset"))
		testing.expect(t, retained.focus_field(&f.store, "form", 2))
		testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "reset")
		testing.expect_value(t, len(log.sent), 2)
	}
}

@(test)
blur_commits_a_composition_but_window_closure_discards_only_the_composition :: proc(t: ^testing.T) {
	for closing in ([?]bool{false, true}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		log: Log
		defer log_destroy(&log)
		log_attach(&f, &log)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 2)
		type(&f, "!")
		lineedit.set_marked_text(retained.focused_edit(&f.store), "ni", {2, 2})
		if closing {
			retained.set_visible(&f.store, false)
			retained.set_visible(&f.store, true)
		} else {
			retained.blur_field(&f.store)
		}
		testing.expect(t, retained.focus_field(&f.store, "form", 2))
		testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "Ada!" if closing else "Ada!ni")
		testing.expect_value(t, len(log.sent), 1 if closing else 2)
	}
}

@(test)
field_state_ends_with_its_node_widget_or_core :: proc(t: ^testing.T) {
	for ending in 0 ..< 4 {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 2)
		type(&f, "!")
		click(t, &f, 3)
		type(&f, "Manila")
		retained.blur_field(&f.store)
		switch ending {
		case 0:
			put(t, &f, "form", encode({
				{key = 1, kind = .Card, parent = -1, text = "Form"},
				{key = 2, kind = .Text, parent = 0, text = "Name removed"},
				{key = 3, kind = .Text, parent = 0, text = "City removed"},
			}))
		case 1:
			retained.remove(&f.store, "form")
		case 2:
			retained.set_core_state(&f.store, .Restarting)
			retained.set_core_state(&f.store, .Connected)
		case 3:
			retained.set_host_state(&f.store, "form", .Stopped_Responding)
		}
		put(t, &f, "form", form("fresh", "new", "Light"))
		testing.expect(t, paint(&f))
		testing.expect(t, retained.focus_field(&f.store, "form", 2))
		testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "fresh")
		testing.expect(t, retained.focus_field(&f.store, "form", 3))
		testing.expect_value(t, lineedit.text(retained.focused_edit(&f.store)), "new")
	}
}

@(test)
a_displaced_menu_closes_and_clears_its_painted_rows_in_the_same_frame :: proc(t: ^testing.T) {
	Change :: enum { Grow, Shrink, Insert, Remove, Reorder, Reveal, Header, Width }
	for change in Change {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		retained.set_height(&f.store, 480)
		top := Top_Fake{marker = .Card}
		retained.set_top(&f.store, top_region(&top))
		retained.set_list(&f.store, {"above", "form", "below"})
		put(t, &f, "above", encode({
			{key = 1, kind = .Column, parent = -1},
			{key = 2, kind = .Text, parent = 0, text = "above\nabove\nabove" if change == .Shrink else "above"},
		}))
		put(t, &f, "form", form("Ada", "", "Light"))
		put(t, &f, "below", encode({
			{key = 1, kind = .Column, parent = -1},
			{key = 2, kind = .Text, parent = 0, text = strings.repeat("below\n", 40, context.temp_allocator) if change == .Reveal else "below"},
		}))
		testing.expect(t, paint(&f))
		click(t, &f, 4)
		testing.expect(t, paint(&f))
		first, has_first := retained.menu_option_rect(&f.store, 0)
		last, has_last := retained.menu_option_rect(&f.store, 2)
		testing.expect(t, has_first && has_last)
		old_menu := layout.Rect{first.x - tokens.MENU_INSET, first.y - tokens.MENU_INSET, first.w + 2 * tokens.MENU_INSET, last.y + last.h - first.y + 2 * tokens.MENU_INSET}
		anchor := rect_of(t, &f, "form", 4)
		switch change {
		case .Grow, .Shrink:
			put(t, &f, "above", encode({
				{key = 1, kind = .Column, parent = -1},
				{key = 2, kind = .Text, parent = 0, text = "above\nabove\nabove" if change == .Grow else "above"},
			}))
		case .Insert:
			retained.set_list(&f.store, {"new", "above", "form", "below"})
		case .Remove:
			retained.remove(&f.store, "above")
		case .Reorder:
			retained.set_list(&f.store, {"form", "above", "below"})
		case .Reveal:
			retained.set_marks(&f.store, {{widget = "below", label = "New"}})
		case .Header:
			top.height = 40
			retained.top_changed(&f.store)
		case .Width:
			retained.set_width(&f.store, 240)
		}
		_ = retained.dirty_region(&f.store)
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect(t, paint(&f))
		testing.expect(t, rect_of(t, &f, "form", 4) != anchor)
		testing.expect(t, !painted(&f, "Auto"))
		cleared := false
		for damage in f.rec.last.list.damage {
			cleared = cleared || (damage.x <= old_menu.x && damage.y <= old_menu.y && damage.x + damage.w >= old_menu.x + old_menu.w && damage.y + damage.h >= old_menu.y + old_menu.h)
		}
		testing.expect(t, cleared)
		retained.button_down(&f.store, first.x + 1, first.y + first.h + 1)
		msg, sent := retained.button_up(&f.store, first.x + 1, first.y + first.h + 1)
		testing.expect(t, !sent || msg.action != wire.INPUT_CHOICE)
	}
}

@(test)
a_background_update_that_keeps_the_anchor_in_place_leaves_the_menu_usable :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	retained.set_list(&f.store, {"above", "form"})
	put(t, &f, "above", encode({{key = 1, kind = .Column, parent = -1}, {key = 2, kind = .Text, parent = 0, text = "above"}}))
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	click(t, &f, 4)
	testing.expect(t, paint(&f))
	before, _ := retained.menu_option_rect(&f.store, 1)
	put(t, &f, "above", encode({{key = 1, kind = .Column, parent = -1}, {key = 2, kind = .Text, parent = 0, text = "other"}}))
	testing.expect(t, paint(&f))
	testing.expect(t, retained.menu_open(&f.store))
	after, open := retained.menu_option_rect(&f.store, 1)
	testing.expect(t, open)
	testing.expect_value(t, before, after)
	retained.button_down(&f.store, after.x + 1, after.y + 1)
	msg, sent := retained.button_up(&f.store, after.x + 1, after.y + 1)
	testing.expect(t, sent)
	testing.expect_value(t, string(msg.value), "Dark")
}

@(test)
coalesced_echoes_and_resets_repaint_focused_and_blurred_field_values :: proc(t: ^testing.T) {
	for focused in ([?]bool{false, true}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		log: Log
		defer log_destroy(&log)
		log_attach(&f, &log)
		put(t, &f, "form", form("", "", "Light"))
		testing.expect(t, paint(&f))
		click(t, &f, 2)
		type(&f, "x")
		click(t, &f, 3)
		type(&f, "y")
		if !focused {
			retained.blur_field(&f.store)
		}
		testing.expect(t, paint(&f))
		testing.expect(t, painted(&f, "x"))
		testing.expect(t, painted(&f, "y"))
		put(t, &f, "form", form("x", "y", "Light"))
		put(t, &f, "form", form("", "", "Light"))
		testing.expect(t, paint(&f))
		testing.expect(t, !painted(&f, "x"))
		testing.expect(t, !painted(&f, "y"))
		testing.expect(t, painted(&f, "Name"))
		testing.expect(t, painted(&f, "City"))
		testing.expect_value(t, len(log.sent), 2)
		testing.expect(t, !retained.has_pending(&f.store))
		testing.expect(t, !paint(&f))
	}
}

// host_composer is a composer whose edits ask the store for a frame, as the shell's composer does, so an edit closes
// an open list.
host_composer :: proc(f: ^Fixture, c: ^composer.Composer, text: string) {
	composer.init(c, composer.Host {
		data = &f.store,
		changed = proc(data: rawptr) {
			retained.top_changed((^retained.Store)(data))
		},
	})
	composer.set_measurer(c, layout.fixed_measurer(&fixed))
	composer.insert_text(c, text)
}

@(test)
typing_while_a_menu_is_open_leaves_the_composer_and_the_list_alone :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	put(t, &f, "form", form("Ada", "", "Light"))
	testing.expect(t, paint(&f))
	c: composer.Composer
	host_composer(&f, &c, "draft")
	defer composer.destroy(&c)
	composer.run_command(&c, .Select_All)
	click(t, &f, 4)
	testing.expect(t, paint(&f))
	route := textroute.Route{store = &f.store, composer = &c}
	textroute.insert(route, "d", nil)
	textroute.mark(route, "ni", {0, 0}, nil)
	textroute.unmark(route)
	textroute.cancel_marked(route)
	textroute.paste(route, "pasted")
	testing.expect_value(t, textroute.cut(route), "")
	testing.expect(t, retained.menu_open(&f.store))
	testing.expect_value(t, textfield.display(&c.field), "draft")
	testing.expect_value(t, composer.state(&c), composer.State.Idle)
	testing.expect_value(t, composer.status(&c).text, "")
	textroute.command(route, .Submit)
	testing.expect(t, !retained.menu_open(&f.store))
	testing.expect_value(t, len(log.sent), 0)
	testing.expect_value(t, textfield.display(&c.field), "draft")
	testing.expect_value(t, composer.state(&c), composer.State.Idle)
	testing.expect_value(t, composer.status(&c).text, "")
}

@(test)
enter_scrolls_an_undrawn_highlight_into_view_and_the_next_enter_chooses_it :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	retained.set_height(&f.store, 240)
	top := Top_Fake{height = 60, marker = .Card}
	retained.set_top(&f.store, top_region(&top))
	put(t, &f, "form", encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Text, parent = 0, text = "x"},
		{key = 4, kind = .Select, parent = 0, text = "0", options = {"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}, handler = 3},
	}))
	testing.expect(t, paint(&f))
	log: Log
	defer log_destroy(&log)
	log_attach(&f, &log)
	c: composer.Composer
	host_composer(&f, &c, "draft")
	defer composer.destroy(&c)
	route := textroute.Route{store = &f.store, composer = &c}
	click(t, &f, 4)
	testing.expect(t, paint(&f))
	textroute.command(route, .Move_Down)
	rect, visible := retained.menu_option_rect(&f.store, 1)
	testing.expect(t, visible)
	testing.expect(t, retained.scroll_menu(&f.store, rect.x + 1, rect.y + 1, 1000))
	testing.expect(t, paint(&f))
	_, visible = retained.menu_option_rect(&f.store, 1)
	testing.expect(t, !visible)
	textroute.command(route, .Submit)
	testing.expect(t, retained.menu_open(&f.store))
	testing.expect_value(t, len(log.sent), 0)
	_, visible = retained.menu_option_rect(&f.store, 1)
	testing.expect(t, visible)
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "1"))
	textroute.command(route, .Submit)
	testing.expect(t, !retained.menu_open(&f.store))
	testing.expect_value(t, len(log.sent), 1)
	testing.expect_value(t, log.sent[0], `form h=3 a=2 p="" v="1"`)
	testing.expect_value(t, textfield.display(&c.field), "draft")
	testing.expect_value(t, composer.state(&c), composer.State.Idle)
}

@(test)
opening_a_menu_against_a_pending_shorter_tree_paints_without_the_list :: proc(t: ^testing.T) {
	for absent in ([]bool{true, false}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		if absent {
			put(t, &f, "form", encode({{key = 1, kind = .Text, parent = -1, text = "short"}}))
		} else {
			put(t, &f, "form", encode({
				{key = 1, kind = .Column, parent = -1},
				{key = 4, kind = .Select, parent = 0, text = "Light", options = {"Light", "Dark"}, handler = 3},
			}))
		}
		click(t, &f, 4)
		testing.expect(t, retained.menu_open(&f.store))
		testing.expect(t, paint(&f))
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect(t, !painted(&f, "Auto"))
		if absent {
			testing.expect(t, painted(&f, "short"))
		}
	}
}

@(test)
a_pending_same_rect_tree_closes_the_list_before_it_can_choose :: proc(t: ^testing.T) {
	for replacement in ([]string{"options", "field"}) {
		f: Fixture
		setup(&f)
		defer teardown(&f)
		put(t, &f, "form", form("Ada", "", "Light"))
		testing.expect(t, paint(&f))
		anchor := rect_of(t, &f, "form", 4)
		c: composer.Composer
		host_composer(&f, &c, "draft")
		defer composer.destroy(&c)
		switch replacement {
		case "options":
			put(t, &f, "form", encode({
				{key = 1, kind = .Card, parent = -1, text = "Form"},
				{key = 2, kind = .Field, parent = 0, text = "Ada", placeholder = "Name", handler = 1, payload = {'n'}},
				{key = 3, kind = .Field, parent = 0, text = "", placeholder = "City", handler = 2, payload = {'c'}},
				{key = 4, kind = .Select, parent = 0, text = "Light", options = {"Light", "Night", "Auto"}, handler = 3, payload = {'s'}},
			}))
		case "field":
			put(t, &f, "form", encode({
				{key = 1, kind = .Card, parent = -1, text = "Form"},
				{key = 2, kind = .Field, parent = 0, text = "Ada", placeholder = "Name", handler = 1, payload = {'n'}},
				{key = 3, kind = .Field, parent = 0, text = "", placeholder = "City", handler = 2, payload = {'c'}},
				{key = 4, kind = .Field, parent = 0, text = "Light", placeholder = "Theme", handler = 3, payload = {'s'}},
			}))
		}
		click(t, &f, 4)
		testing.expect(t, retained.menu_open(&f.store))
		first, has_first := retained.menu_option_rect(&f.store, 0)
		dark, has_dark := retained.menu_option_rect(&f.store, 1)
		last, has_last := retained.menu_option_rect(&f.store, 2)
		testing.expect(t, has_first && has_dark && has_last)
		old_menu := layout.Rect{first.x - tokens.MENU_INSET, first.y - tokens.MENU_INSET, first.w + 2 * tokens.MENU_INSET, last.y + last.h - first.y + 2 * tokens.MENU_INSET}
		testing.expect(t, paint(&f))
		testing.expect_value(t, rect_of(t, &f, "form", 4), anchor)
		testing.expect(t, !retained.menu_open(&f.store))
		testing.expect(t, !painted(&f, "Dark"))
		cleared := false
		for damage in f.rec.last.list.damage {
			cleared = cleared || (damage.x <= old_menu.x && damage.y <= old_menu.y && damage.x + damage.w >= old_menu.x + old_menu.w && damage.y + damage.h >= old_menu.y + old_menu.h)
		}
		testing.expect(t, cleared)
		retained.button_down(&f.store, dark.x + 1, dark.y + 1)
		msg, sent := retained.button_up(&f.store, dark.x + 1, dark.y + 1)
		testing.expect(t, !sent || msg.action != wire.INPUT_CHOICE)
		textroute.insert(textroute.Route{store = &f.store, composer = &c}, "d", nil)
		testing.expect_value(t, textfield.display(&c.field), "draftd")
	}
}

@(test)
a_taller_bar_clears_the_upward_menu_plate :: proc(t: ^testing.T) {
	composer_h :: f32(41)
	bar_h :: f32(62)
	window_h :: f32(480)
	f: Fixture
	measure := layout.Fixed_Measurer{advance = 7, metrics = {ascent = 10, descent = 3}}
	retained.init(&f.store, layout.fixed_measurer(&measure), window_h)
	retained.set_visible(&f.store, true)
	retained.set_height(&f.store, window_h)
	defer teardown(&f)
	top := Top_Fake{height = composer_h, marker = .Card}
	retained.set_top(&f.store, top_region(&top))
	ids := [8]string{"a", "b", "c", "d", "e", "f", "g", "h"}
	retained.set_list(&f.store, ids[:])
	for id in ids[:7] {
		put(t, &f, id, encode({{key = 1, kind = .Field, parent = -1, text = "w", placeholder = "p", handler = 1, payload = {'n'}}}))
	}
	options := [?]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}
	put(t, &f, "h", encode({{key = 1, kind = .Select, parent = -1, text = "0", options = options[:], handler = 1, payload = {'s'}}}))
	testing.expect(t, paint(&f))
	anchor := rect_of(t, &f, "h", 1)
	retained.button_down(&f.store, anchor.x + 1, anchor.y + 1)
	retained.button_up(&f.store, anchor.x + 1, anchor.y + 1)
	testing.expect(t, retained.menu_open(&f.store))
	testing.expect(t, paint(&f))
	first, has_first := retained.menu_option_rect(&f.store, 0)
	last_index := 0
	for i in 1 ..< len(options) {
		if _, visible := retained.menu_option_rect(&f.store, i); visible {
			last_index = i
		}
	}
	last, has_last := retained.menu_option_rect(&f.store, last_index)
	testing.expect(t, has_first && has_last && last_index > 0)
	plate := layout.Rect{first.x - tokens.MENU_INSET, first.y - tokens.MENU_INSET, first.w + 2 * tokens.MENU_INSET, last.y + last.h - first.y + 2 * tokens.MENU_INSET}
	testing.expect(t, plate.y + plate.h <= anchor.y, "the list opens upward over the widgets")
	top.height = composer_h + bar_h
	retained.top_changed(&f.store)
	testing.expect(t, !retained.menu_open(&f.store))
	testing.expect(t, paint(&f))
	testing.expect(t, plate_covered(f.rec.last.list.damage[:], plate))
	retained.button_down(&f.store, first.x + 1, first.y + 1)
	msg, sent := retained.button_up(&f.store, first.x + 1, first.y + 1)
	testing.expect(t, !sent || msg.action != wire.INPUT_CHOICE)
}

@(private)
plate_covered :: proc(damage: []layout.Rect, plate: layout.Rect) -> bool {
	if plate.w <= 0 || plate.h <= 0 {
		return false
	}
	y := plate.y + 0.5
	for y < plate.y + plate.h {
		x := plate.x + 0.5
		for x < plate.x + plate.w {
			hit := false
			for r in damage {
				if x >= r.x && x < r.x + r.w && y >= r.y && y < r.y + r.h {
					hit = true
					break
				}
			}
			if !hit {
				return false
			}
			x += 1
		}
		y += 1
	}
	return true
}

@(test)
a_field_draws_line_breaks_and_tabs_as_spaces :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", encode({
		{key = 1, kind = .Card, parent = -1, text = "Form"},
		{key = 2, kind = .Field, parent = 0, text = "Ada\nLovelace", placeholder = "Name", handler = 1, payload = {'n'}},
		{key = 3, kind = .Field, parent = 0, text = "", placeholder = "City\tname", handler = 2, payload = {'c'}},
	}))
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "Ada Lovelace"))
	testing.expect(t, !painted(&f, "Ada\nLovelace"))
	testing.expect(t, painted(&f, "City name"))
	testing.expect(t, !painted(&f, "City\tname"))
	click(t, &f, 3)
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "City name"))
	testing.expect(t, !painted(&f, "City\tname"))
}
