package textfield_test

import "core:strings"
import "core:testing"
import "core:unicode/utf8"
import "../../shell/textfield"

// Test text. Each is spelled with escapes so the clusters are visible: a combining accent, a ZWJ family, a flag, a skin
// tone, a Hangul syllable written as jamo, and one emoji outside the basic plane.
E_ACUTE :: "é"
FAMILY :: "\U0001F468‍\U0001F469‍\U0001F467"
FLAG :: "\U0001F1EF\U0001F1F5"
THUMB :: "\U0001F44D\U0001F3FD"
HAN :: "한"
GRIN :: "\U0001F600"

field_with :: proc(f: ^textfield.Field, text: string) {
	textfield.init(f)
	textfield.insert(f, text)
}

expect_text :: proc(t: ^testing.T, f: ^textfield.Field, want: string, loc := #caller_location) {
	testing.expect_value(t, textfield.display(f), want, loc)
}

expect_caret :: proc(t: ^testing.T, f: ^textfield.Field, want: int, loc := #caller_location) {
	sel := textfield.selection(f)
	testing.expect_value(t, sel.start, want, loc)
	testing.expect_value(t, sel.end, want, loc)
}

@(test)
a_new_field_is_empty_with_the_caret_at_the_start :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	expect_text(t, &f, "")
	expect_caret(t, &f, 0)
	testing.expect(t, !textfield.has_marked(&f))
	testing.expect(t, !textfield.has_selection(&f))
}

@(test)
insertion_goes_at_the_caret_and_moves_it_past_the_text :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "helo")
	defer textfield.destroy(&f)
	textfield.move(&f, .Left)
	textfield.insert(&f, "l")
	expect_text(t, &f, "hello")
	expect_caret(t, &f, 4)
	textfield.insert(&f, "!")
	expect_text(t, &f, "hell!o")
	expect_caret(t, &f, 5)
}

@(test)
insertion_replaces_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "hello world")
	defer textfield.destroy(&f)
	textfield.select_all(&f)
	textfield.insert(&f, "bye")
	expect_text(t, &f, "bye")
	expect_caret(t, &f, 3)
}

@(test)
insertion_into_an_explicit_range_replaces_that_range :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "hello world")
	defer textfield.destroy(&f)
	textfield.insert(&f, "there", textfield.Range{6, 11})
	expect_text(t, &f, "hello there")
	expect_caret(t, &f, 11)
}

@(test)
a_range_outside_the_text_is_clamped :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abc")
	defer textfield.destroy(&f)
	textfield.insert(&f, "d", textfield.Range{2, 99})
	expect_text(t, &f, "abd")
	textfield.insert(&f, "x", textfield.Range{50, 60})
	expect_text(t, &f, "abdx")
}

@(test)
the_field_preserves_line_breaks_and_tabs :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a\nb\r\nc\td")
	defer textfield.destroy(&f)
	expect_text(t, &f, "a\nb\r\nc\td")
}

@(test)
control_characters_and_invalid_bytes_never_enter_the_text :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a\x00b\x07c\x7Fd\xffe")
	defer textfield.destroy(&f)
	expect_text(t, &f, "abcd�e")
}

@(test)
inserting_nothing_changes_nothing_but_still_replaces_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abc")
	defer textfield.destroy(&f)
	textfield.insert(&f, "")
	expect_text(t, &f, "abc")
	textfield.select_all(&f)
	textfield.insert(&f, "")
	expect_text(t, &f, "")
}

@(test)
the_caret_moves_one_grapheme_at_a_time :: proc(t: ^testing.T) {
	clusters := [?]string{"a", E_ACUTE, FAMILY, FLAG, THUMB, HAN, GRIN, "z"}
	for cluster in clusters {
		f: textfield.Field
		field_with(&f, cluster)
		defer textfield.destroy(&f)
		expect_caret(t, &f, len(cluster))
		textfield.move(&f, .Left)
		expect_caret(t, &f, 0)
		textfield.move(&f, .Right)
		expect_caret(t, &f, len(cluster))
	}
}

@(test)
the_caret_stops_at_both_ends :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.move(&f, .Right)
	expect_caret(t, &f, 2)
	textfield.move(&f, .Home)
	expect_caret(t, &f, 0)
	textfield.move(&f, .Left)
	expect_caret(t, &f, 0)
	textfield.move(&f, .End)
	expect_caret(t, &f, 2)
}

@(test)
backspace_deletes_a_whole_grapheme :: proc(t: ^testing.T) {
	clusters := [?]string{E_ACUTE, FAMILY, FLAG, THUMB, HAN, GRIN}
	for cluster in clusters {
		f: textfield.Field
		field_with(&f, cluster)
		defer textfield.destroy(&f)
		textfield.insert(&f, "x")
		textfield.move(&f, .Left)
		textfield.delete_backward(&f)
		expect_text(t, &f, "x")
		expect_caret(t, &f, 0)
	}
}

@(test)
forward_delete_deletes_a_whole_grapheme :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + FAMILY + "b")
	defer textfield.destroy(&f)
	textfield.move(&f, .Home)
	textfield.move(&f, .Right)
	textfield.delete_forward(&f)
	expect_text(t, &f, "ab")
	expect_caret(t, &f, 1)
}

@(test)
deleting_at_the_edges_does_nothing :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.delete_forward(&f)
	expect_text(t, &f, "ab")
	textfield.move(&f, .Home)
	textfield.delete_backward(&f)
	expect_text(t, &f, "ab")
	expect_caret(t, &f, 0)
}

@(test)
deleting_with_a_selection_removes_only_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcdef")
	defer textfield.destroy(&f)
	textfield.move(&f, .Left)
	textfield.move(&f, .Left, extend = true)
	textfield.move(&f, .Left, extend = true)
	textfield.delete_backward(&f)
	expect_text(t, &f, "abcf")
	expect_caret(t, &f, 3)

	textfield.select_all(&f)
	textfield.delete_forward(&f)
	expect_text(t, &f, "")
}

@(test)
extending_keeps_the_anchor_and_moves_the_caret :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcd")
	defer textfield.destroy(&f)
	textfield.move(&f, .Home)
	textfield.move(&f, .Right)
	textfield.move(&f, .Right, extend = true)
	textfield.move(&f, .Right, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{1, 3})
	testing.expect_value(t, textfield.caret(&f), 3)
	textfield.move(&f, .Left, extend = true)
	textfield.move(&f, .Left, extend = true)
	textfield.move(&f, .Left, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{0, 1})
	testing.expect_value(t, textfield.caret(&f), 0)
}

@(test)
moving_without_extending_collapses_to_the_edge_of_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcd")
	defer textfield.destroy(&f)
	textfield.select_all(&f)
	textfield.move(&f, .Left)
	expect_caret(t, &f, 0)
	textfield.select_all(&f)
	textfield.move(&f, .Right)
	expect_caret(t, &f, 4)
}

@(test)
home_and_end_can_extend_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcd")
	defer textfield.destroy(&f)
	textfield.move(&f, .Left)
	textfield.move(&f, .Home, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{0, 3})
	textfield.move(&f, .End, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{3, 4})
}

@(test)
words_are_skipped_whole :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "one  two three")
	defer textfield.destroy(&f)
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 9)
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 5)
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 0)
	textfield.move(&f, .Word_Right)
	expect_caret(t, &f, 3)
	textfield.move(&f, .Word_Right)
	expect_caret(t, &f, 8)

	textfield.move(&f, .End)
	textfield.delete_word_backward(&f)
	expect_text(t, &f, "one  two ")
}

@(test)
delete_to_start_removes_everything_before_the_caret :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcdef")
	defer textfield.destroy(&f)
	textfield.move(&f, .Left)
	textfield.move(&f, .Left)
	textfield.delete_to_start(&f)
	expect_text(t, &f, "ef")
	expect_caret(t, &f, 0)
}

@(test)
placing_the_caret_snaps_to_a_grapheme_boundary :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + FAMILY + "b")
	defer textfield.destroy(&f)
	// Inside the family: the zero width joiner after the first person.
	textfield.set_caret_at(&f, 1 + 4 + 1)
	testing.expect(t, textfield.caret(&f) == 1 || textfield.caret(&f) == 1 + len(FAMILY))
	textfield.set_caret_at(&f, 1)
	expect_caret(t, &f, 1)
	textfield.set_caret_at(&f, 1 + len(FAMILY))
	expect_caret(t, &f, 1 + len(FAMILY))
	textfield.set_caret_at(&f, 999)
	expect_caret(t, &f, len(textfield.display(&f)))
	textfield.set_caret_at(&f, -5)
	expect_caret(t, &f, 0)
}

@(test)
dragging_extends_the_selection_from_where_it_started :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcdef")
	defer textfield.destroy(&f)
	textfield.set_caret_at(&f, 2)
	textfield.set_caret_at(&f, 5, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{2, 5})
	textfield.set_caret_at(&f, 0, extend = true)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{0, 2})
}

@(test)
select_all_selects_everything_and_an_empty_field_has_nothing_to_select :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abc")
	defer textfield.destroy(&f)
	textfield.select_all(&f)
	testing.expect_value(t, textfield.selection(&f), textfield.Range{0, 3})
	testing.expect(t, textfield.has_selection(&f))

	e: textfield.Field
	textfield.init(&e)
	defer textfield.destroy(&e)
	textfield.select_all(&e)
	testing.expect(t, !textfield.has_selection(&e))
}

@(test)
the_selected_text_is_readable_for_copying :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "hello world")
	defer textfield.destroy(&f)
	testing.expect_value(t, textfield.selected_text(&f), "")
	textfield.set_caret_at(&f, 6)
	textfield.set_caret_at(&f, 11, extend = true)
	testing.expect_value(t, textfield.selected_text(&f), "world")
}

// Marked text, the in-progress text of an input method.

@(test)
marked_text_shows_in_the_field_but_is_not_committed :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "にほ", textfield.Range{len("にほ"), len("にほ")})
	expect_text(t, &f, "abにほ")
	testing.expect(t, textfield.has_marked(&f))
	testing.expect_value(t, textfield.marked_range(&f), textfield.Range{2, 2 + len("にほ")})
	committed := textfield.committed(&f, context.temp_allocator)
	testing.expect_value(t, committed, "ab")
}

@(test)
the_selection_inside_marked_text_is_where_the_caret_sits :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "nihon", textfield.Range{2, 4})
	testing.expect_value(t, textfield.selection(&f), textfield.Range{2, 4})
	testing.expect_value(t, textfield.marked_range(&f), textfield.Range{0, 5})
}

@(test)
a_second_marked_update_replaces_the_first :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.set_marked(&f, "に", textfield.Range{len("に"), len("に")})
	expect_text(t, &f, "abに")
	testing.expect_value(t, textfield.marked_range(&f), textfield.Range{2, 2 + len("に")})
	expect_caret(t, &f, 2 + len("に"))
}

@(test)
inserting_while_marked_commits_in_place_of_the_marked_text :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.insert(&f, "日本")
	expect_text(t, &f, "ab日本")
	testing.expect(t, !textfield.has_marked(&f))
	expect_caret(t, &f, 2 + len("日本"))
}

@(test)
unmarking_commits_the_marked_text_as_it_stands :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.unmark(&f)
	expect_text(t, &f, "ni")
	testing.expect(t, !textfield.has_marked(&f))
	expect_caret(t, &f, 2)
	committed := textfield.committed(&f, context.temp_allocator)
	testing.expect_value(t, committed, "ni")
}

@(test)
cancelling_removes_the_marked_text_and_leaves_the_rest :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.cancel_marked(&f)
	expect_text(t, &f, "ab")
	testing.expect(t, !textfield.has_marked(&f))
	expect_caret(t, &f, 2)
}

@(test)
marking_empty_text_cancels_the_composition :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.set_marked(&f, "", textfield.Range{0, 0})
	expect_text(t, &f, "ab")
	testing.expect(t, !textfield.has_marked(&f))
}

@(test)
starting_a_composition_replaces_the_selection :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "hello")
	defer textfield.destroy(&f)
	textfield.select_all(&f)
	textfield.set_marked(&f, "x", textfield.Range{1, 1})
	expect_text(t, &f, "x")
	testing.expect_value(t, textfield.marked_range(&f), textfield.Range{0, 1})
}

@(test)
marking_into_an_explicit_range_replaces_that_range :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abcd")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "XY", textfield.Range{2, 2}, textfield.Range{1, 3})
	expect_text(t, &f, "aXYd")
	testing.expect_value(t, textfield.marked_range(&f), textfield.Range{1, 3})
}

@(test)
a_marked_selection_past_the_marked_text_is_clamped :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ab", textfield.Range{1, 9})
	testing.expect_value(t, textfield.selection(&f), textfield.Range{1, 2})
	textfield.set_marked(&f, "ab", textfield.Range{5, 7})
	testing.expect_value(t, textfield.selection(&f), textfield.Range{2, 2})
}

@(test)
editing_commands_wait_while_text_is_marked :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.delete_backward(&f)
	textfield.delete_forward(&f)
	textfield.delete_word_backward(&f)
	textfield.delete_to_start(&f)
	textfield.move(&f, .Left)
	textfield.select_all(&f)
	expect_text(t, &f, "abni")
	testing.expect(t, textfield.has_marked(&f))
	expect_caret(t, &f, 4)
}

@(test)
marked_text_preserves_line_breaks :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "a\nb", textfield.Range{3, 3})
	expect_text(t, &f, "a\nb")
}

// UTF-16 offsets, which the platform's text input protocol speaks.

@(test)
offsets_convert_between_utf8_bytes_and_utf16_units :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + GRIN + "b")
	defer textfield.destroy(&f)
	// a=1 byte/1 unit, the emoji 4 bytes/2 units, b=1 byte/1 unit.
	testing.expect_value(t, textfield.to_utf16(&f, 0), 0)
	testing.expect_value(t, textfield.to_utf16(&f, 1), 1)
	testing.expect_value(t, textfield.to_utf16(&f, 5), 3)
	testing.expect_value(t, textfield.to_utf16(&f, 6), 4)
	testing.expect_value(t, textfield.from_utf16(&f, 0), 0)
	testing.expect_value(t, textfield.from_utf16(&f, 1), 1)
	testing.expect_value(t, textfield.from_utf16(&f, 3), 5)
	testing.expect_value(t, textfield.from_utf16(&f, 4), 6)
}

@(test)
a_utf16_offset_inside_a_surrogate_pair_rounds_down :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + GRIN + "b")
	defer textfield.destroy(&f)
	testing.expect_value(t, textfield.from_utf16(&f, 2), 1)
}

@(test)
utf16_offsets_are_clamped_to_the_text :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "ab")
	defer textfield.destroy(&f)
	testing.expect_value(t, textfield.from_utf16(&f, 99), 2)
	testing.expect_value(t, textfield.from_utf16(&f, -3), 0)
	testing.expect_value(t, textfield.to_utf16(&f, 99), 2)
	testing.expect_value(t, textfield.to_utf16(&f, -3), 0)
}

@(test)
the_utf16_length_counts_units_not_bytes :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + GRIN + "日")
	defer textfield.destroy(&f)
	testing.expect_value(t, textfield.utf16_len(&f), 4)
}

@(test)
a_utf16_replacement_range_edits_the_right_bytes :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + GRIN + "b")
	defer textfield.destroy(&f)
	// Replace the emoji, units 1 to 3.
	start, end := textfield.from_utf16(&f, 1), textfield.from_utf16(&f, 3)
	textfield.insert(&f, "x", textfield.Range{start, end})
	expect_text(t, &f, "axb")
}

@(test)
the_selection_and_marked_range_can_be_read_in_utf16 :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "a" + GRIN)
	defer textfield.destroy(&f)
	sel := textfield.range_to_utf16(&f, textfield.selection(&f))
	testing.expect_value(t, sel, textfield.Range{3, 3})
	textfield.set_marked(&f, "日本", textfield.Range{3, 3})
	marked := textfield.range_to_utf16(&f, textfield.marked_range(&f))
	testing.expect_value(t, marked, textfield.Range{3, 5})
}

@(test)
text_can_be_read_back_by_byte_range :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "hello")
	defer textfield.destroy(&f)
	testing.expect_value(t, textfield.substring(&f, textfield.Range{1, 3}), "el")
	testing.expect_value(t, textfield.substring(&f, textfield.Range{3, 99}), "lo")
	testing.expect_value(t, textfield.substring(&f, textfield.Range{4, 2}), "")
}

@(test)
clearing_empties_the_field_and_drops_any_composition :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abc")
	defer textfield.destroy(&f)
	textfield.set_marked(&f, "ni", textfield.Range{2, 2})
	textfield.clear(&f)
	expect_text(t, &f, "")
	testing.expect(t, !textfield.has_marked(&f))
	expect_caret(t, &f, 0)
}

@(test)
a_field_can_be_set_to_text_with_the_caret_at_the_end :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	textfield.set_text(&f, "a\nb")
	expect_text(t, &f, "a\nb")
	expect_caret(t, &f, 3)
}

@(test)
text_past_the_limit_is_cut_at_a_character_boundary :: proc(t: ^testing.T) {
	f: textfield.Field
	textfield.init(&f)
	defer textfield.destroy(&f)
	// Each character is 3 bytes, and the limit is not a multiple of 3 plus the one ASCII byte, so a cut lands mid-character.
	textfield.insert(&f, "a")
	long := make([dynamic]u8)
	defer delete(long)
	for _ in 0 ..< textfield.MAX_BYTES {
		append(&long, "日")
	}
	textfield.insert(&f, string(long[:]))
	testing.expect(t, len(textfield.display(&f)) <= textfield.MAX_BYTES)
	testing.expect(t, len(textfield.display(&f)) > textfield.MAX_BYTES - 3)
	testing.expect_value(t, textfield.caret(&f), len(textfield.display(&f)))
	testing.expect(t, utf8.valid_string(textfield.display(&f)))

	// A field at the limit still takes an edit that makes room.
	textfield.delete_backward(&f)
	textfield.insert(&f, "x")
	testing.expect(t, len(textfield.display(&f)) <= textfield.MAX_BYTES)
}

@(test)
word_commands_stop_at_retained_whitespace_separators :: proc(t: ^testing.T) {
	separators := [?]string{" ", "\t", "\n", "\r", "\r\n", "\u00A0", "\u1680", "\u2000", "\u2001", "\u2002", "\u2003", "\u2004", "\u2005", "\u2006", "\u2007", "\u2008", "\u2009", "\u200A", "\u2028", "\u2029", "\u202F", "\u205F", "\u3000", " \t\r\n\u2028\u2029 "}
	for separator in separators {
		text := strings.concatenate({"abc", separator, "def"}, context.temp_allocator)
		prefix := strings.concatenate({"abc", separator}, context.temp_allocator)
		f: textfield.Field
		field_with(&f, text)
		defer textfield.destroy(&f)
		textfield.move(&f, .Word_Left)
		expect_caret(t, &f, len(prefix))
		textfield.move(&f, .Word_Right, extend = true)
		testing.expect_value(t, textfield.selected_text(&f), "def")
		textfield.move(&f, .Home)
		textfield.move(&f, .Word_Right)
		expect_caret(t, &f, 3)
		textfield.move(&f, .Word_Left, extend = true)
		testing.expect_value(t, textfield.selected_text(&f), "abc")
		textfield.move(&f, .End)
		textfield.delete_word_backward(&f)
		expect_text(t, &f, prefix)
		expect_caret(t, &f, len(prefix))
		textfield.delete_word_backward(&f)
		expect_text(t, &f, "")
		expect_caret(t, &f, 0)
		textfield.move(&f, .Word_Right)
		textfield.move(&f, .Word_Left)
		textfield.delete_word_backward(&f)
		expect_caret(t, &f, 0)
	}
}

@(test)
word_commands_skip_leading_trailing_and_only_separators :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "\t\nabc\u2028\r\n")
	defer textfield.destroy(&f)
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 2)
	textfield.move(&f, .Home)
	textfield.move(&f, .Word_Right)
	expect_caret(t, &f, 5)
	textfield.move(&f, .Word_Right)
	expect_caret(t, &f, 10)
	textfield.set_text(&f, "\t\n\u2029")
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 0)
	textfield.move(&f, .Word_Right)
	expect_caret(t, &f, 5)
	textfield.delete_word_backward(&f)
	expect_text(t, &f, "")
	expect_caret(t, &f, 0)
}

@(test)
word_commands_preserve_graphemes_and_compositions :: proc(t: ^testing.T) {
	f: textfield.Field
	field_with(&f, "abc\n" + E_ACUTE + FAMILY)
	defer textfield.destroy(&f)
	textfield.move(&f, .Word_Left)
	expect_caret(t, &f, 4)
	textfield.move(&f, .Word_Right, extend = true)
	testing.expect_value(t, textfield.selected_text(&f), E_ACUTE + FAMILY)
	textfield.delete_word_backward(&f)
	expect_text(t, &f, "abc\n")
	textfield.set_marked(&f, "日本", {6, 6})
	textfield.move(&f, .Word_Left)
	textfield.move(&f, .Word_Right, extend = true)
	textfield.delete_word_backward(&f)
	expect_text(t, &f, "abc\n日本")
	expect_caret(t, &f, 10)
	testing.expect(t, textfield.has_marked(&f))
}
