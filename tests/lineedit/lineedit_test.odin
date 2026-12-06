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

make_edit :: proc(seen: ^Seen, text: string) -> lineedit.Edit {
	e: lineedit.Edit
	lineedit.init(&e, lineedit.Host{data = seen, changed = on_change}, text)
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
	testing.expect(t, !lineedit.sync(&e, "a"), "an echo of an earlier edit is dropped")
	testing.expect_value(t, lineedit.text(&e), "ab")
	testing.expect(t, !lineedit.sync(&e, "ab"))
	testing.expect(t, lineedit.sync(&e, "zzz"), "a value the field never sent replaces the text")
	testing.expect_value(t, lineedit.text(&e), "zzz")
	// The widget cannot replace a composition.
	lineedit.set_marked_text(&e, "ni", {2, 2})
	testing.expect(t, !lineedit.sync(&e, "other"))
	testing.expect_value(t, lineedit.text(&e), "zzzni")
}

@(test)
repeated_echoes_and_the_rendered_baseline_preserve_newer_edits :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "")
	defer lineedit.destroy(&e)
	lineedit.insert_text(&e, "a")
	lineedit.insert_text(&e, "b")
	lineedit.run_command(&e, .Delete_Backward)
	for value in ([]string{"", "a", "a", "ab", "a"}) {
		testing.expect(t, !lineedit.sync(&e, value))
		testing.expect_value(t, lineedit.text(&e), "a")
	}
	lineedit.insert_text(&e, "c")
	testing.expect_value(t, lineedit.text(&e), "ac")
	testing.expect(t, lineedit.sync(&e, "reset"))
	testing.expect_value(t, lineedit.text(&e), "reset")
}

@(test)
composition_over_a_selection_is_paint_only_until_it_ends :: proc(t: ^testing.T) {
	for ending in 0 ..< 4 {
		seen: Seen
		e := make_edit(&seen, "Ada")
		defer lineedit.destroy(&e)
		lineedit.run_command(&e, .Select_All)
		lineedit.set_marked_text_utf16(&e, "ni", {2, 2})
		testing.expect_value(t, lineedit.text(&e), "ni")
		testing.expect_value(t, seen.changed, 0)
		lineedit.run_command(&e, .Move_Left)
		testing.expect_value(t, seen.changed, 0)
		switch ending {
		case 0:
			lineedit.unmark_text(&e)
			testing.expect_value(t, lineedit.text(&e), "ni")
		case 1:
			lineedit.insert_text_utf16(&e, "你", nil)
			testing.expect_value(t, lineedit.text(&e), "你")
		case 2:
			lineedit.cancel_marked_text(&e)
			testing.expect_value(t, lineedit.text(&e), "Ada")
		case 3:
			lineedit.set_marked_text_utf16(&e, "", {})
			testing.expect_value(t, lineedit.text(&e), "")
		}
		testing.expect_value(t, seen.changed, 0 if ending == 2 else 1)
	}
}

@(test)
a_plain_field_copies_and_cuts_selected_text :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "hello")
	defer lineedit.destroy(&e)
	lineedit.run_command(&e, .Select_All)
	testing.expect_value(t, lineedit.copy_text(&e), "hello")
	cut := lineedit.cut_text(&e)
	defer delete(cut)
	testing.expect_value(t, cut, "hello")
	testing.expect_value(t, lineedit.text(&e), "")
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

@(test)
a_delayed_typing_burst_keeps_its_earliest_acknowledgement :: proc(t: ^testing.T) {
	seen: Seen
	e := make_edit(&seen, "")
	defer lineedit.destroy(&e)
	for _ in 0 ..< 100 {
		lineedit.insert_text(&e, "a")
	}
	testing.expect(t, !lineedit.sync(&e, "a"))
	testing.expect_value(t, len(lineedit.text(&e)), 100)
	lineedit.insert_text(&e, "b")
	testing.expect_value(t, len(lineedit.text(&e)), 101)
	testing.expect_value(t, seen.changed, 101)
}
