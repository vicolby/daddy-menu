package retained_test

import "core:testing"
import "core:fmt"
import "core:strings"
import "../../shell/draw"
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

// form is a card with a name field (key 2, handler 1), a secret field (key 3, handler 2), and a select (key 4, handler 3).
form :: proc(name, token, theme: string) -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = "Form"},
		{key = 2, kind = .Field, parent = 0, text = name, placeholder = "Name", handler = 1, payload = {'n'}},
		{key = 3, kind = .Field, parent = 0, text = token, placeholder = "Token", secret = true, handler = 2, payload = {'t'}},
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
	testing.expect(t, painted(&f, "Token"), "the empty field shows its placeholder")
	testing.expect(t, !painted(&f, "Name"), "a field with a value shows no placeholder")
	for op in f.rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			switch run.text {
			case "Token":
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
a_secret_is_drawn_masked_and_never_leaves_the_pasteboard :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "form", form("", "hunter2", "Light"))
	testing.expect(t, paint(&f))
	testing.expect(t, !painted(&f, "hunter2"))
	testing.expect(t, painted(&f, "•••••••"))
	click(t, &f, 3)
	e := retained.focused_edit(&f.store)
	lineedit.run_command(e, .Select_All)
	testing.expect_value(t, lineedit.copy_text(e), "")
	testing.expect_value(t, lineedit.cut_text(e), "")
	testing.expect_value(t, lineedit.text(e), "hunter2")
	testing.expect(t, paint(&f))
	testing.expect(t, !painted(&f, "hunter2"))
	// Typing grows the mask by one, and the mask is released with the frame.
	lineedit.run_command(e, .Move_End)
	type(&f, "é")
	testing.expect(t, paint(&f))
	testing.expect(t, painted(&f, "••••••••"))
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
