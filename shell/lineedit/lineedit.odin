// Package lineedit is the single line of text a widget's field edits: the editing model of package textfield with the key
// commands, input method calls, and pasteboard actions of a field that has one line and a value its widget owns.
//
// It is pure, like the model it wraps, so the platform's text input and the test driver drive it through the same procs.
// Its interface is the text and the edits. It hides what the field shows of a secret, the composition of an input
// method, and which values the widget has not yet answered.
//
// A field reports through its host each time it changed, and says whether the committed text did. The committed text is
// what the widget is told: an input method's composition in progress is shown but is not sent until it is committed.
// The widget answers a value with a tree, which sync takes. A tree that holds a value the field already sent is an answer
// to an earlier edit and leaves the text alone, so a keystroke typed while the answer is in flight is not lost. Any other
// value is the widget changing the text, and the field shows it.
package lineedit

import "core:strings"
import "core:unicode/utf8"
import "../composer"
import "../textfield"

// MASK is what a secret field shows for each character the user sees in it.
MASK :: "•"

// MAX_UNANSWERED is how many sent values the field remembers while it waits for the widget to answer them.
@(private)
MAX_UNANSWERED :: 64

// Host is what the field asks of whoever holds it.
Host :: struct {
	data:    rawptr,
	// changed says that what the field draws changed, and whether the committed text did, which the widget is told.
	changed: proc(data: rawptr, text: bool),
}

// Edit is made with init and released with destroy. It must not be copied while in use.
Edit :: struct {
	host:   Host,
	field:  textfield.Field,
	// secret is whether the field shows a mask in place of its text, and keeps its text off the pasteboard.
	secret: bool,
	// scroll is how far the text is moved left so the caret stays inside the field, in points.
	scroll: f32,
	// last is the committed text the host was last told of, and sent the values it was told since the widget last
	// answered one. Both are owned.
	last:   string,
	sent:   [dynamic]string,
}

// init makes an edit of text, with the caret at its end. A line break in text is a space.
init :: proc(e: ^Edit, host: Host, text: string, secret: bool) {
	e^ = Edit {
		host   = host,
		secret = secret,
	}
	textfield.init(&e.field)
	textfield.set_text(&e.field, one_line(text, context.temp_allocator))
	e.last = textfield.committed(&e.field)
}

destroy :: proc(e: ^Edit) {
	textfield.destroy(&e.field)
	delete(e.last)
	for value in e.sent {
		delete(value)
	}
	delete(e.sent)
	e^ = {}
}

// text is everything the field holds, a composition included. It aliases the edit and is valid until the next edit.
text :: proc(e: ^Edit) -> string {
	return textfield.display(&e.field)
}

// committed is the text without a composition in progress. The caller owns it.
committed :: proc(e: ^Edit, allocator := context.allocator) -> string {
	return textfield.committed(&e.field, allocator)
}

// sync takes the value the widget's tree now holds, and reports whether it replaced the text. A composition in progress
// is never replaced: the input method owns the text until it ends.
sync :: proc(e: ^Edit, value: string, secret: bool) -> bool {
	e.secret = secret
	if textfield.has_marked(&e.field) {
		return false
	}
	if value == e.last {
		clear_sent(e)
		return false
	}
	for sent, i in e.sent {
		if sent == value {
			for old in e.sent[:i + 1] {
				delete(old)
			}
			remaining := copy(e.sent[:], e.sent[i + 1:])
			resize(&e.sent, remaining)
			return false
		}
	}
	textfield.set_text(&e.field, one_line(value, context.temp_allocator))
	delete(e.last)
	e.last = textfield.committed(&e.field)
	clear_sent(e)
	e.scroll = 0
	return true
}

@(private)
clear_sent :: proc(e: ^Edit) {
	for value in e.sent {
		delete(value)
	}
	clear(&e.sent)
}

// done tells the host what an edit changed.
@(private)
done :: proc(e: ^Edit) {
	now := textfield.committed(&e.field)
	changed := now != e.last
	if changed {
		delete(e.last)
		e.last = now
		append(&e.sent, strings.clone(now))
		if len(e.sent) > MAX_UNANSWERED {
			delete(e.sent[0])
			ordered_remove(&e.sent, 0)
		}
	} else {
		delete(now)
	}
	if e.host.changed != nil {
		e.host.changed(e.host.data, changed)
	}
}

// insert_text commits text, as typing and pasting and an input method's final text do. replace, if given, is the byte
// range it replaces, and otherwise it replaces the composition or the selection.
insert_text :: proc(e: ^Edit, value: string, replace: Maybe(textfield.Range) = nil) {
	textfield.insert(&e.field, one_line(value, context.temp_allocator), replace)
	done(e)
}

// paste_text commits text from the pasteboard. A composition in progress refuses a paste, and so does a pasteboard with
// no text, since inserting nothing would still delete the selection.
paste_text :: proc(e: ^Edit, value: string) {
	if value == "" || textfield.has_marked(&e.field) {
		return
	}
	insert_text(e, value)
}

// set_marked_text is an input method's composition in progress. selected is the selection inside value, in bytes.
set_marked_text :: proc(e: ^Edit, value: string, selected: textfield.Range, replace: Maybe(textfield.Range) = nil) {
	textfield.set_marked(&e.field, one_line(value, context.temp_allocator), selected, replace)
	done(e)
}

// unmark_text commits the composition as it stands.
unmark_text :: proc(e: ^Edit) {
	if !textfield.has_marked(&e.field) {
		return
	}
	textfield.unmark(&e.field)
	done(e)
}

// cancel_marked_text drops the composition.
cancel_marked_text :: proc(e: ^Edit) {
	if !textfield.has_marked(&e.field) {
		return
	}
	textfield.cancel_marked(&e.field)
	done(e)
}

// run_command is a key command. A line has no second row to move to, so up and down go to its ends, and a line break
// and Enter do nothing.
run_command :: proc(e: ^Edit, command: composer.Command) {
	f := &e.field
	#partial switch command {
	case .Submit, .Newline:
		return
	case .Delete_Backward:
		textfield.delete_backward(f)
	case .Delete_Forward:
		textfield.delete_forward(f)
	case .Delete_Word_Backward:
		textfield.delete_word_backward(f)
	case .Delete_To_Start, .Delete_Line_Start, .Delete_Paragraph_Start:
		textfield.delete_to_start(f)
	case .Delete_Line_End, .Delete_Paragraph_End:
		if !textfield.has_marked(f) {
			if !textfield.has_selection(f) {
				textfield.move(f, .End, extend = true)
			}
			textfield.delete_backward(f)
		}
	case .Move_Left:
		textfield.move(f, .Left)
	case .Move_Right:
		textfield.move(f, .Right)
	case .Move_Word_Left:
		textfield.move(f, .Word_Left)
	case .Move_Word_Right:
		textfield.move(f, .Word_Right)
	case .Move_Home, .Move_Line_Start, .Move_Paragraph_Start, .Move_Up:
		textfield.move(f, .Home)
	case .Move_End, .Move_Line_End, .Move_Paragraph_End, .Move_Down:
		textfield.move(f, .End)
	case .Select_Left:
		textfield.move(f, .Left, extend = true)
	case .Select_Right:
		textfield.move(f, .Right, extend = true)
	case .Select_Word_Left:
		textfield.move(f, .Word_Left, extend = true)
	case .Select_Word_Right:
		textfield.move(f, .Word_Right, extend = true)
	case .Select_Home, .Select_Line_Start, .Select_Paragraph_Start, .Select_Up:
		textfield.move(f, .Home, extend = true)
	case .Select_End, .Select_Line_End, .Select_Paragraph_End, .Select_Down:
		textfield.move(f, .End, extend = true)
	case .Select_All:
		textfield.select_all(f)
	}
	done(e)
}

// set_caret_at puts the caret at the character boundary at or before offset, and with extend keeps the anchor.
set_caret_at :: proc(e: ^Edit, offset: int, extend := false) {
	textfield.set_caret_at(&e.field, offset, extend)
	done(e)
}

// copy_text is the selection, for the pasteboard. A secret field gives none, and nor does nothing selected. It aliases
// the edit.
copy_text :: proc(e: ^Edit) -> string {
	if e.secret {
		return ""
	}
	return textfield.selected_text(&e.field)
}

// cut_text is the selection, for the pasteboard, and deletes it. A secret field, a composition in progress, and nothing
// selected take nothing and give "". The caller owns the result.
cut_text :: proc(e: ^Edit, allocator := context.allocator) -> string {
	if e.secret || textfield.has_marked(&e.field) || !textfield.has_selection(&e.field) {
		return ""
	}
	value := strings.clone(textfield.selected_text(&e.field), allocator)
	run_command(e, .Delete_Backward)
	return value
}

// selected_range_utf16 is the selection in UTF-16 units, or the caret as an empty range.
selected_range_utf16 :: proc(e: ^Edit) -> textfield.Range {
	return textfield.range_to_utf16(&e.field, textfield.selection(&e.field))
}

// marked_range_utf16 is the composition in UTF-16 units, and whether there is one.
marked_range_utf16 :: proc(e: ^Edit) -> (textfield.Range, bool) {
	if !textfield.has_marked(&e.field) {
		return {}, false
	}
	return textfield.range_to_utf16(&e.field, textfield.marked_range(&e.field)), true
}

// clamp_utf16 is a UTF-16 range cut to the text, which is the range an input method is told it was answered for.
clamp_utf16 :: proc(e: ^Edit, r: textfield.Range) -> textfield.Range {
	total := textfield.utf16_len(&e.field)
	start := clamp(r.start, 0, total)
	return {start, clamp(r.end, start, total)}
}

// substring_utf16 is the text in a UTF-16 range, cut to what exists. It aliases the edit.
substring_utf16 :: proc(e: ^Edit, r: textfield.Range) -> string {
	bytes := textfield.range_from_utf16(&e.field, r)
	if bytes.end <= bytes.start {
		return ""
	}
	return textfield.substring(&e.field, bytes)
}

// insert_text_utf16 is an input method's final text. replace is the range it replaces in UTF-16 units.
insert_text_utf16 :: proc(e: ^Edit, value: string, replace: Maybe(textfield.Range)) {
	insert_text(e, value, bytes_of(e, replace))
}

// set_marked_text_utf16 is an input method's composition in progress. selected is in UTF-16 units of value, and replace
// the range of the field's text it takes the place of, in UTF-16 units of the field.
set_marked_text_utf16 :: proc(e: ^Edit, value: string, selected: textfield.Range, replace: Maybe(textfield.Range) = nil) {
	inside := textfield.Range{textfield.utf16_to_bytes(value, selected.start), textfield.utf16_to_bytes(value, selected.end)}
	set_marked_text(e, value, inside, bytes_of(e, replace))
}

@(private)
bytes_of :: proc(e: ^Edit, r: Maybe(textfield.Range)) -> Maybe(textfield.Range) {
	if units, has := r.?; has {
		return textfield.range_from_utf16(&e.field, units)
	}
	return nil
}

// shown is what the field draws for value: value itself, or one mask for each character of a secret. The caller owns it.
shown :: proc(value: string, secret: bool, allocator := context.allocator) -> string {
	if !secret {
		return value
	}
	count, _, _ := utf8.grapheme_count(value)
	return strings.repeat(MASK, count, allocator)
}

// shown_offset is where the byte offset of value lands in shown(value, secret).
shown_offset :: proc(value: string, secret: bool, offset: int) -> int {
	if !secret {
		return offset
	}
	count, _, _ := utf8.grapheme_count(value[:clamp(offset, 0, len(value))])
	return count * len(MASK)
}

// one_line is value with each line break and tab a space, since a field has one line. The result is the caller's, in
// allocator, and is value itself when it has none.
@(private)
one_line :: proc(value: string, allocator := context.allocator) -> string {
	if !strings.contains_any(value, "\r\n\t") {
		return value
	}
	out := make([dynamic]u8, 0, len(value), allocator)
	for i := 0; i < len(value); i += 1 {
		switch value[i] {
		case '\r':
			if i + 1 < len(value) && value[i + 1] == '\n' {
				i += 1
			}
			append(&out, ' ')
		case '\n', '\t':
			append(&out, ' ')
		case:
			append(&out, value[i])
		}
	}
	return string(out[:])
}
