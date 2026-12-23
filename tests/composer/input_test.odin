package composer_test

import "core:testing"
import "../../shell/composer"
import "../../shell/layout"
import "../../shell/textfield"

// These are the platform text input protocol as the composer sees it: UTF-16 ranges, replacement ranges, marked text,
// and the selectors a key press turns into.

@(test)
the_selection_and_marked_range_are_reported_in_utf16_units :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a😀b")
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{4, 4})
	composer.run_command(&r.c, .Move_Left)
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{3, 3})
	composer.run_command(&r.c, .Select_Left)
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{1, 3})
	_, has := composer.marked_range_utf16(&r.c)
	testing.expect(t, !has)
	composer.set_marked_text_utf16(&r.c, "にほ", {2, 2})
	marked, has_marked := composer.marked_range_utf16(&r.c)
	testing.expect(t, has_marked)
	testing.expect_value(t, marked, textfield.Range{1, 3})
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{3, 3})
}

@(test)
text_is_read_back_by_utf16_range :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a😀bc")
	testing.expect_value(t, composer.substring_utf16(&r.c, {0, 1}), "a")
	testing.expect_value(t, composer.substring_utf16(&r.c, {1, 3}), "😀")
	testing.expect_value(t, composer.substring_utf16(&r.c, {3, 5}), "bc")
	testing.expect_value(t, composer.substring_utf16(&r.c, {3, 500}), "bc")
	testing.expect_value(t, composer.substring_utf16(&r.c, {500, 600}), "")
	testing.expect_value(t, composer.substring_utf16(&r.c, {2, 1}), "")
}

@(test)
inserted_text_replaces_the_given_utf16_range_or_the_selection :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a😀bc")
	composer.insert_text_utf16(&r.c, "X", textfield.Range{1, 3})
	testing.expect_value(t, textfield.display(&r.c.field), "aXbc")
	composer.insert_text_utf16(&r.c, "Y", nil)
	testing.expect_value(t, textfield.display(&r.c.field), "aXYbc")
}

@(test)
a_composition_replaces_the_previous_one_and_commits_with_final_text :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	composer.set_marked_text_utf16(&r.c, "に", {1, 1})
	composer.set_marked_text_utf16(&r.c, "にほ", {2, 2})
	testing.expect_value(t, textfield.display(&r.c.field), "xにほ")
	composer.set_marked_text_utf16(&r.c, "日本", {2, 2})
	testing.expect_value(t, textfield.display(&r.c.field), "x日本")
	composer.insert_text_utf16(&r.c, "日本語", nil)
	testing.expect_value(t, textfield.display(&r.c.field), "x日本語")
	testing.expect(t, !textfield.has_marked(&r.c.field))
}

@(test)
the_selection_inside_a_composition_is_in_utf16_units_of_the_composition :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	composer.set_marked_text_utf16(&r.c, "😀ab", {2, 3})
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{2, 3})
	composer.set_marked_text_utf16(&r.c, "ab", {99, 99})
	testing.expect_value(t, composer.selected_range_utf16(&r.c), textfield.Range{2, 2})
}

@(test)
a_composition_with_a_replacement_range_replaces_that_text :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "hello")
	composer.set_marked_text_utf16(&r.c, "ya", {2, 2}, textfield.Range{1, 3})
	testing.expect_value(t, textfield.display(&r.c.field), "hyalo")
	marked, _ := composer.marked_range_utf16(&r.c)
	testing.expect_value(t, marked, textfield.Range{1, 3})
}

@(test)
input_is_ignored_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "first")
	_ = composer.submit(&r.c)
	composer.insert_text_utf16(&r.c, "more", nil)
	composer.set_marked_text_utf16(&r.c, "more", {4, 4})
	testing.expect_value(t, textfield.display(&r.c.field), "first")
}

@(test)
the_first_rect_is_where_the_candidate_window_goes :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "ab")
	composer.set_marked_text_utf16(&v.c, "にほ", {2, 2})
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	testing.expect_value(t, composer.first_rect_utf16(&v.c, {2, 4}), layout.Rect{g.text_x + 2 * ADVANCE, g.text_top, 2 * ADVANCE, LINE})
	testing.expect_value(t, composer.first_rect_utf16(&v.c, {0, 0}), layout.Rect{g.text_x, g.text_top, 0, LINE})
}

@(test)
a_point_maps_to_a_utf16_character_index :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	type(&v.rig, "a😀b")
	paint(&v)
	g := composer.geometry(&v.c, WIDTH)
	testing.expect_value(t, composer.index_at_utf16(&v.c, g.text_x, g.text_top), 0)
	testing.expect_value(t, composer.index_at_utf16(&v.c, g.text_x + ADVANCE, g.text_top), 1)
	testing.expect_value(t, composer.index_at_utf16(&v.c, g.text_x + 2 * ADVANCE, g.text_top), 3)
	testing.expect_value(t, composer.index_at_utf16(&v.c, g.text_x + 900, g.text_top), 4)
}

@(test)
selectors_map_to_commands :: proc(t: ^testing.T) {
	Case :: struct {
		selector: string,
		command:  textfield.Command,
	}
	cases := [?]Case {
		{"insertNewline:", .Submit},
		{"insertLineBreak:", .Newline},
		{"deleteBackward:", .Delete_Backward},
		{"deleteBackwardByDecomposingPreviousCharacter:", .Delete_Backward},
		{"deleteForward:", .Delete_Forward},
		{"deleteWordBackward:", .Delete_Word_Backward},
		{"deleteToBeginningOfLine:", .Delete_Line_Start},
		{"deleteToBeginningOfParagraph:", .Delete_Paragraph_Start},
		{"moveLeft:", .Move_Left},
		{"moveBackward:", .Move_Left},
		{"moveRight:", .Move_Right},
		{"moveForward:", .Move_Right},
		{"moveWordLeft:", .Move_Word_Left},
		{"moveWordBackward:", .Move_Word_Left},
		{"moveWordRight:", .Move_Word_Right},
		{"moveWordForward:", .Move_Word_Right},
		{"moveToBeginningOfLine:", .Move_Line_Start},
		{"moveToBeginningOfParagraph:", .Move_Paragraph_Start},
		{"moveToLeftEndOfLine:", .Move_Line_Start},
		{"moveUp:", .Move_Up},
		{"moveToBeginningOfDocument:", .Move_Home},
		{"moveToEndOfLine:", .Move_Line_End},
		{"moveToEndOfParagraph:", .Move_Paragraph_End},
		{"moveToRightEndOfLine:", .Move_Line_End},
		{"moveDown:", .Move_Down},
		{"moveToEndOfDocument:", .Move_End},
		{"moveLeftAndModifySelection:", .Select_Left},
		{"moveBackwardAndModifySelection:", .Select_Left},
		{"moveRightAndModifySelection:", .Select_Right},
		{"moveForwardAndModifySelection:", .Select_Right},
		{"moveWordLeftAndModifySelection:", .Select_Word_Left},
		{"moveWordRightAndModifySelection:", .Select_Word_Right},
		{"moveToBeginningOfLineAndModifySelection:", .Select_Line_Start},
		{"moveToBeginningOfParagraphAndModifySelection:", .Select_Paragraph_Start},
		{"moveToLeftEndOfLineAndModifySelection:", .Select_Line_Start},
		{"moveUpAndModifySelection:", .Select_Up},
		{"moveToEndOfLineAndModifySelection:", .Select_Line_End},
		{"moveToEndOfParagraphAndModifySelection:", .Select_Paragraph_End},
		{"moveToRightEndOfLineAndModifySelection:", .Select_Line_End},
		{"moveDownAndModifySelection:", .Select_Down},
		{"selectAll:", .Select_All},
	}
	for c in cases {
		got, ok := composer.command_for_selector(c.selector)
		testing.expectf(t, ok && got == c.command, "%s: got %v, %v", c.selector, got, ok)
	}
	for ignored in ([?]string{"insertTab:", "scrollPageUp:", "noop:", "", "cancelOperation:"}) {
		_, ok := composer.command_for_selector(ignored)
		testing.expectf(t, !ok, "%q should not be a command", ignored)
	}
}

@(test)
copy_and_cut_take_the_selection_and_paste_replaces_it :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "hello world")
	testing.expect_value(t, composer.copy_text(&r.c), "")
	composer.run_command(&r.c, .Move_Home)
	composer.run_command(&r.c, .Select_Word_Right)
	testing.expect_value(t, composer.copy_text(&r.c), "hello")
	testing.expect_value(t, textfield.display(&r.c.field), "hello world")
	testing.expect_value(t, composer.cut_text(&r.c, context.temp_allocator), "hello")
	testing.expect_value(t, textfield.display(&r.c.field), " world")
	composer.insert_text(&r.c, "big")
	testing.expect_value(t, textfield.display(&r.c.field), "big world")
}

@(test)
cut_does_nothing_while_a_turn_runs_but_copy_still_works :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "first")
	_ = composer.submit(&r.c)
	composer.run_command(&r.c, .Select_All)
	testing.expect_value(t, composer.copy_text(&r.c), "first")
	testing.expect_value(t, composer.cut_text(&r.c, context.temp_allocator), "")
	testing.expect_value(t, textfield.display(&r.c.field), "first")
}

@(test)
the_focus_ring_and_caret_follow_the_windows_focus :: proc(t: ^testing.T) {
	v: View_Rig
	view_setup(&v)
	defer view_teardown(&v)
	composer.set_focused(&v.c, true)
	paint(&v)
	testing.expect_value(t, len(quads(&v, .Text)), 1)
	composer.set_focused(&v.c, false)
	paint(&v)
	testing.expect_value(t, len(quads(&v, .Text)), 0)
}

@(test)
a_utf16_range_is_cut_to_the_text_it_names :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a😀")
	// The input method is told which range was really used, so the replies cannot claim more text than exists.
	testing.expect_value(t, composer.clamp_utf16(&r.c, {0, 10}), textfield.Range{0, 3})
	testing.expect_value(t, composer.clamp_utf16(&r.c, {1, 2}), textfield.Range{1, 2})
	testing.expect_value(t, composer.clamp_utf16(&r.c, {5, 9}), textfield.Range{3, 3})
	testing.expect_value(t, composer.clamp_utf16(&r.c, {2, 1}), textfield.Range{2, 2})
	testing.expect_value(t, composer.clamp_utf16(&r.c, {1, max(int)}), textfield.Range{1, 3})
	testing.expect_value(t, composer.clamp_utf16(&r.c, {-4, 2}), textfield.Range{0, 2})
}

@(test)
pasting_nothing_leaves_the_selection_and_the_composition_alone :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "hello")
	composer.run_command(&r.c, .Select_All)
	// An empty clipboard, or one holding only an image, gives no text, and no text must not delete the selection.
	composer.paste_text(&r.c, "")
	testing.expect_value(t, textfield.display(&r.c.field), "hello")
	composer.paste_text(&r.c, "bye")
	testing.expect_value(t, textfield.display(&r.c.field), "bye")

	composer.set_marked_text_utf16(&r.c, "にほ", {2, 2})
	composer.paste_text(&r.c, "")
	_, has := composer.marked_range_utf16(&r.c)
	testing.expect(t, has, "an empty paste ended the composition")
	testing.expect_value(t, textfield.display(&r.c.field), "byeにほ")
}

@(test)
pasting_during_a_composition_leaves_it_and_works_once_committed :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "hello")
	composer.set_marked_text_utf16(&r.c, "あ", {1, 1})
	// "hello" is five UTF-16 units and あ is one, so the composition occupies {5, 6}.
	marked := textfield.Range{5, 6}
	got, has := composer.marked_range_utf16(&r.c)
	testing.expect(t, has)
	testing.expect_value(t, got, marked)
	// Command+V never reaches the input context, so a paste must not replace the marked text or clear the mark.
	composer.paste_text(&r.c, "XY")
	still, still_has := composer.marked_range_utf16(&r.c)
	testing.expect(t, still_has, "a paste ended the composition")
	testing.expect_value(t, still, marked)
	testing.expect_value(t, textfield.display(&r.c.field), "helloあ")
	composer.unmark_text(&r.c)
	composer.paste_text(&r.c, "XY")
	testing.expect_value(t, textfield.display(&r.c.field), "helloあXY")
	_, after := composer.marked_range_utf16(&r.c)
	testing.expect(t, !after)
}

@(test)
a_composition_the_input_method_drops_is_committed_so_enter_submits :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add ")
	composer.set_marked_text_utf16(&r.c, "とけい", {3, 3})
	testing.expect(t, !composer.can_submit(&r.c), "a composition in progress cannot be submitted")
	// A click anywhere else in the popover makes the input method discard its session; the field keeps the text.
	composer.unmark_text(&r.c)
	testing.expect_value(t, textfield.display(&r.c.field), "add とけい")
	testing.expect(t, composer.can_submit(&r.c))
	testing.expect(t, composer.submit(&r.c))
	testing.expect_value(t, len(r.sent), 1)
}
