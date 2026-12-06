package lineedit_test

import "core:testing"
import "../../shell/lineedit"
import "../../shell/textfield"

Seen :: struct {
	calls:   int,
	changed: int,
}

on_change :: proc(data: rawptr, text: bool) {
	s := (^Seen)(data)
	s.calls += 1
	if text {
		s.changed += 1
	}
}

make_edit :: proc(seen: ^Seen, text: string, secret := false) -> lineedit.Edit {
	e: lineedit.Edit
	lineedit.init(&e, lineedit.Host{data = seen, changed = on_change}, text, secret)
	return e
}

@(test)
typing_reports_each_text_change_and_a_caret_move_reports_none :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "ab")
	defer lineedit.destroy(&e)
	lineedit.insert_text(&e, "c")
	testing.expect_value(t, lineedit.text(&e), "abc")
	testing.expect_value(t, seen.changed, 1)
	lineedit.run_command(&e, .Move_Left)
	testing.expect_value(t, seen.calls, 2)
	testing.expect_value(t, seen.changed, 1)
}

@(test)
a_line_has_no_line_breaks_and_enter_does_nothing :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "a\nb")
	defer lineedit.destroy(&e)
	testing.expect_value(t, lineedit.text(&e), "a b")
	lineedit.insert_text(&e, "x\r\ny\tz")
	testing.expect_value(t, lineedit.text(&e), "a bx y z")
	before := seen.calls
	lineedit.run_command(&e, .Submit)
	lineedit.run_command(&e, .Newline)
	testing.expect_value(t, lineedit.text(&e), "a bx y z")
	testing.expect_value(t, seen.calls, before)
}

@(test)
a_composition_is_shown_and_reported_only_once_committed :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "x")
	defer lineedit.destroy(&e)
	lineedit.set_marked_text(&e, "ni", {2, 2})
	testing.expect_value(t, lineedit.text(&e), "xni")
	testing.expect_value(t, seen.changed, 0)
	committed := lineedit.committed(&e)
	defer delete(committed)
	testing.expect_value(t, committed, "x")
	// A paste is refused mid composition.
	lineedit.paste_text(&e, "zz")
	testing.expect_value(t, lineedit.text(&e), "xni")
	lineedit.unmark_text(&e)
	testing.expect_value(t, seen.changed, 1)
	lineedit.set_marked_text(&e, "q", {1, 1})
	lineedit.cancel_marked_text(&e)
	testing.expect_value(t, lineedit.text(&e), "xni")
	testing.expect_value(t, seen.changed, 1)
}

@(test)
a_value_the_widget_echoes_is_not_taken_back_but_a_new_one_is :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "")
	defer lineedit.destroy(&e)
	lineedit.insert_text(&e, "a")
	lineedit.insert_text(&e, "b")
	testing.expect(t, !lineedit.sync(&e, "a", false), "an echo of an earlier edit is dropped")
	testing.expect_value(t, lineedit.text(&e), "ab")
	testing.expect(t, !lineedit.sync(&e, "ab", false))
	testing.expect(t, lineedit.sync(&e, "zzz", false), "a value the field never sent replaces the text")
	testing.expect_value(t, lineedit.text(&e), "zzz")
	// The widget cannot replace a composition.
	lineedit.set_marked_text(&e, "ni", {2, 2})
	testing.expect(t, !lineedit.sync(&e, "other", false))
	testing.expect_value(t, lineedit.text(&e), "zzzni")
}

@(test)
a_secret_gives_nothing_to_the_pasteboard :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "hunter2", secret = true)
	defer lineedit.destroy(&e)
	lineedit.run_command(&e, .Select_All)
	testing.expect_value(t, lineedit.copy_text(&e), "")
	cut := lineedit.cut_text(&e)
	defer delete(cut)
	testing.expect_value(t, cut, "")
	testing.expect_value(t, lineedit.text(&e), "hunter2")
	lineedit.sync(&e, "hunter2", false)
	testing.expect_value(t, lineedit.copy_text(&e), "hunter2")
	cut = lineedit.cut_text(&e)
	testing.expect_value(t, cut, "hunter2")
	testing.expect_value(t, lineedit.text(&e), "")
}

@(test)
a_mask_has_one_glyph_per_character_and_maps_offsets :: proc(t: ^testing.T) {
	plain := lineedit.shown("abc", false)
	testing.expect_value(t, plain, "abc")
	masked := lineedit.shown("aé🙂", true)
	defer delete(masked)
	testing.expect_value(t, masked, "•••")
	testing.expect_value(t, lineedit.shown_offset("aé🙂", true, 0), 0)
	testing.expect_value(t, lineedit.shown_offset("aé🙂", true, 3), 2 * len(lineedit.MASK))
	testing.expect_value(t, lineedit.shown_offset("aé🙂", false, 3), 3)
}

@(test)
utf16_ranges_cover_what_an_input_method_asks_about :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "a🙂b")
	defer lineedit.destroy(&e)
	testing.expect_value(t, lineedit.selected_range_utf16(&e), textfield.Range{4, 4})
	testing.expect_value(t, lineedit.clamp_utf16(&e, {2, 99}), textfield.Range{2, 4})
	testing.expect_value(t, lineedit.substring_utf16(&e, {1, 3}), "🙂")
	lineedit.insert_text_utf16(&e, "X", textfield.Range{0, 1})
	testing.expect_value(t, lineedit.text(&e), "X🙂b")
	_, marked := lineedit.marked_range_utf16(&e)
	testing.expect(t, !marked)
}
