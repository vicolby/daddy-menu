package composer

import "core:strings"
import "../layout"
import "../textfield"

// The platform text input protocol, as the composer sees it. A platform text input client speaks UTF-16 ranges of the
// whole text, which includes the text of a composition in progress, and key presses as selector names. This file is
// the range and selector translation; native Return modifiers are handled in platform/text.odin before dispatch.

// selected_range_utf16 is the selection in UTF-16 units, or the caret as an empty range.
selected_range_utf16 :: proc(c: ^Composer) -> textfield.Range {
	return textfield.range_to_utf16(&c.field, textfield.selection(&c.field))
}

// marked_range_utf16 is the composition in UTF-16 units, and whether there is one.
marked_range_utf16 :: proc(c: ^Composer) -> (textfield.Range, bool) {
	if !textfield.has_marked(&c.field) {
		return {}, false
	}
	return textfield.range_to_utf16(&c.field, textfield.marked_range(&c.field)), true
}

// clamp_utf16 is a UTF-16 range cut to the text: the range an input method is told it was answered for, so it never
// takes a short answer for a long one. A range that ends before it starts is empty at its start.
clamp_utf16 :: proc(c: ^Composer, r: textfield.Range) -> textfield.Range {
	total := textfield.to_utf16(&c.field, len(textfield.display(&c.field)))
	start := clamp(r.start, 0, total)
	return {start, clamp(r.end, start, total)}
}

// substring_utf16 is the text in a UTF-16 range, cut to what exists. It aliases the composer.
substring_utf16 :: proc(c: ^Composer, r: textfield.Range) -> string {
	bytes := textfield.range_from_utf16(&c.field, r)
	if bytes.end <= bytes.start {
		return ""
	}
	return textfield.substring(&c.field, bytes)
}

// insert_text_utf16 is an input method's final text. replace is the range it replaces in UTF-16 units; without one it
// replaces the composition, or else the selection.
insert_text_utf16 :: proc(c: ^Composer, text: string, replace: Maybe(textfield.Range)) {
	insert_text(c, text, bytes_of(c, replace))
}

// set_marked_text_utf16 is an input method's composition in progress. selected is the selection inside text, in UTF-16
// units of text, and replace the range of the field's text it takes the place of, in UTF-16 units of the field.
set_marked_text_utf16 :: proc(c: ^Composer, text: string, selected: textfield.Range, replace: Maybe(textfield.Range) = nil) {
	inside := textfield.Range{textfield.utf16_to_bytes(text, selected.start), textfield.utf16_to_bytes(text, selected.end)}
	set_marked_text(c, text, inside, bytes_of(c, replace))
}

// first_rect_utf16 is where the UTF-16 range is drawn in the popover, which the input method places its candidate
// window beside.
first_rect_utf16 :: proc(c: ^Composer, r: textfield.Range) -> layout.Rect {
	return range_rect(c, textfield.range_from_utf16(&c.field, r))
}

// index_at_utf16 is the UTF-16 index of the character boundary nearest to (x, y), a point in the popover.
index_at_utf16 :: proc(c: ^Composer, x, y: f32) -> int {
	return textfield.to_utf16(&c.field, offset_at(c, x, y))
}

@(private)
bytes_of :: proc(c: ^Composer, r: Maybe(textfield.Range)) -> Maybe(textfield.Range) {
	if units, has := r.?; has {
		return textfield.range_from_utf16(&c.field, units)
	}
	return nil
}

// command_for_selector is the command a text input client's selector name asks for, and false for a selector the
// composer has no use for. Up and down navigate visual lines.
command_for_selector :: proc(selector: string) -> (command: textfield.Command, ok: bool) {
	switch selector {
	case "insertNewline:":
		return .Submit, true
	case "insertLineBreak:", "insertNewlineIgnoringFieldEditor:":
		return .Newline, true
	case "deleteBackward:", "deleteBackwardByDecomposingPreviousCharacter:":
		return .Delete_Backward, true
	case "deleteForward:":
		return .Delete_Forward, true
	case "deleteWordBackward:":
		return .Delete_Word_Backward, true
	case "deleteToBeginningOfLine:":
		return .Delete_Line_Start, true
	case "deleteToEndOfLine:":
		return .Delete_Line_End, true
	case "deleteToBeginningOfParagraph:":
		return .Delete_Paragraph_Start, true
	case "deleteToEndOfParagraph:":
		return .Delete_Paragraph_End, true
	case "moveLeft:", "moveBackward:":
		return .Move_Left, true
	case "moveRight:", "moveForward:":
		return .Move_Right, true
	case "moveWordLeft:", "moveWordBackward:":
		return .Move_Word_Left, true
	case "moveWordRight:", "moveWordForward:":
		return .Move_Word_Right, true
	case "moveToBeginningOfLine:", "moveToLeftEndOfLine:":
		return .Move_Line_Start, true
	case "moveToBeginningOfParagraph:":
		return .Move_Paragraph_Start, true
	case "moveToBeginningOfDocument:":
		return .Move_Home, true
	case "moveToEndOfLine:", "moveToRightEndOfLine:":
		return .Move_Line_End, true
	case "moveToEndOfParagraph:":
		return .Move_Paragraph_End, true
	case "moveToEndOfDocument:":
		return .Move_End, true
	case "moveLeftAndModifySelection:", "moveBackwardAndModifySelection:":
		return .Select_Left, true
	case "moveRightAndModifySelection:", "moveForwardAndModifySelection:":
		return .Select_Right, true
	case "moveWordLeftAndModifySelection:", "moveWordBackwardAndModifySelection:":
		return .Select_Word_Left, true
	case "moveWordRightAndModifySelection:", "moveWordForwardAndModifySelection:":
		return .Select_Word_Right, true
	case "moveToBeginningOfLineAndModifySelection:", "moveToLeftEndOfLineAndModifySelection:":
		return .Select_Line_Start, true
	case "moveToBeginningOfParagraphAndModifySelection:":
		return .Select_Paragraph_Start, true
	case "moveToBeginningOfDocumentAndModifySelection:":
		return .Select_Home, true
	case "moveToEndOfLineAndModifySelection:", "moveToRightEndOfLineAndModifySelection:":
		return .Select_Line_End, true
	case "moveToEndOfParagraphAndModifySelection:":
		return .Select_Paragraph_End, true
	case "moveToEndOfDocumentAndModifySelection:":
		return .Select_End, true
	case "moveUp:":
		return .Move_Up, true
	case "moveDown:":
		return .Move_Down, true
	case "moveUpAndModifySelection:":
		return .Select_Up, true
	case "moveDownAndModifySelection:":
		return .Select_Down, true
	case "selectAll:":
		return .Select_All, true
	}
	return {}, false
}

// copy_text is the selection, for the pasteboard, or "" when nothing is selected. It aliases the composer.
copy_text :: proc(c: ^Composer) -> string {
	return textfield.selected_text(&c.field)
}

// cut_text is the selection, for the pasteboard, and deletes it. The caller owns the result. While a turn runs, or a
// composition is in progress, the text cannot change, so it takes nothing and returns "".
cut_text :: proc(c: ^Composer, allocator := context.allocator) -> string {
	if !editable(c) || textfield.has_marked(&c.field) || !textfield.has_selection(&c.field) {
		return ""
	}
	text := strings.clone(textfield.selected_text(&c.field), allocator)
	run_command(c, .Delete_Backward)
	return text
}
