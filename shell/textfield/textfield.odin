// Package textfield is the editing model of a shell text field: its text, caret, selection, and the marked
// text of an input method. It is pure, with no platform types, so the same model serves the platform's text input
// protocol and the test driver, and is tested without a window.
//
// The text is UTF-8 and every offset the model takes or returns is a byte offset into it, except the procs named for
// UTF-16, which speak the offsets the platform's text input protocol uses. The caret and every edit land on grapheme
// cluster boundaries, so one backspace removes one thing a person sees: an accented letter, a flag, a family emoji.
//
// Line breaks and tabs are retained. Other control characters are dropped and invalid UTF-8 becomes U+FFFD.
//
// Marked text is the input method's composition in progress. It sits inside the text, so it is drawn and the caret moves
// within it, but it is not committed: committed returns the text without it. While text is marked, only the input method
// edits: insert, set_marked, unmark, and cancel_marked act, and every other edit waits until the composition ends.
package textfield

import "core:strings"
import "core:unicode"
import "core:unicode/utf8"

// MAX_BYTES is the most text a field holds. Text past it is cut at a character boundary, so a paste cannot grow the
// field, or the request it becomes, without bound.
MAX_BYTES :: 64 * 1024

// Range is a start and an end, with start not after end, in bytes or in UTF-16 units as the proc using it says.
Range :: struct {
	start, end: int,
}

// Move is where move takes the caret.
Move :: enum {
	Left,
	Right,
	Word_Left,
	Word_Right,
	Home,
	End,
}

// Command is a key's meaning to a text field, which the platform maps its own key bindings to.
Command :: enum {
	Submit,
	Newline,
	Delete_Backward,
	Delete_Forward,
	Delete_Word_Backward,
	Delete_To_Start,
	Delete_Line_Start,
	Delete_Line_End,
	Delete_Paragraph_Start,
	Delete_Paragraph_End,
	Move_Line_Start,
	Move_Line_End,
	Move_Paragraph_Start,
	Move_Paragraph_End,
	Select_Line_Start,
	Select_Line_End,
	Select_Paragraph_Start,
	Select_Paragraph_End,
	Move_Left,
	Move_Right,
	Move_Up,
	Move_Down,
	Move_Word_Left,
	Move_Word_Right,
	Move_Home,
	Move_End,
	Select_Left,
	Select_Right,
	Select_Up,
	Select_Down,
	Select_Word_Left,
	Select_Word_Right,
	Select_Home,
	Select_End,
	Select_All,
}

// Field is the editing model. Make one with init and release it with destroy; it must not be copied while in use.
Field :: struct {
	buf:    [dynamic]u8,
	// anchor is the fixed end of the selection and head the end the caret is at. They are equal when nothing is selected.
	anchor: int,
	head:   int,
	marked: Maybe(Range),
}

init :: proc(f: ^Field) {
	f^ = {}
}

destroy :: proc(f: ^Field) {
	delete(f.buf)
	f^ = {}
}

// clear empties the field and drops any composition.
clear :: proc(f: ^Field) {
	builtin_clear(&f.buf)
	f.anchor, f.head, f.marked = 0, 0, nil
}

// set_text makes text the field's whole content, with the caret at its end.
set_text :: proc(f: ^Field, text: string) {
	clear(f)
	insert(f, text)
}

// display is everything the field shows, marked text included. It aliases the field and is valid until the next edit.
display :: proc(f: ^Field) -> string {
	return string(f.buf[:])
}

// committed is the text without the input method's marked text, which is what a submit sends. The caller owns it.
committed :: proc(f: ^Field, allocator := context.allocator) -> string {
	marked, has := f.marked.?
	if !has {
		return strings.clone(display(f), allocator)
	}
	return strings.concatenate({string(f.buf[:marked.start]), string(f.buf[marked.end:])}, allocator)
}

// substring is the text in r, clamped to the field. It aliases the field and is valid until the next edit.
substring :: proc(f: ^Field, r: Range) -> string {
	start, end := clamp(r.start, 0, len(f.buf)), clamp(r.end, 0, len(f.buf))
	if start >= end {
		return ""
	}
	return string(f.buf[start:end])
}

// selection is the selected range, or the empty range at the caret.
selection :: proc(f: ^Field) -> Range {
	return Range{min(f.anchor, f.head), max(f.anchor, f.head)}
}

// caret is the offset of the caret, the end of the selection that moves.
caret :: proc(f: ^Field) -> int {
	return f.head
}

has_selection :: proc(f: ^Field) -> bool {
	return f.anchor != f.head
}

selected_text :: proc(f: ^Field) -> string {
	return substring(f, selection(f))
}

has_marked :: proc(f: ^Field) -> bool {
	_, has := f.marked.?
	return has
}

// marked_range is the range of the marked text, or the empty range at the caret when nothing is marked.
marked_range :: proc(f: ^Field) -> Range {
	if marked, has := f.marked.?; has {
		return marked
	}
	return Range{f.head, f.head}
}

// insert commits text in place of replace, if given, else of the marked text, else of the selection, and puts the caret
// after it. It ends a composition: it is how an input method delivers its final text.
insert :: proc(f: ^Field, text: string, replace: Maybe(Range) = nil) {
	r := target(f, replace)
	clean := sanitize(text)
	defer delete(clean)
	put := replace_bytes(f, r, clean)
	f.anchor = r.start + len(put)
	f.head = f.anchor
	f.marked = nil
}

// set_marked makes text the marked text, in place of replace, if given, else of the previous marked text, else of the
// selection. selected is the selection inside text, in bytes from the start of text, and is clamped to it. Marking empty
// text ends the composition and removes what it had marked.
set_marked :: proc(f: ^Field, text: string, selected: Range, replace: Maybe(Range) = nil) {
	r := target(f, replace)
	clean := sanitize(text)
	defer delete(clean)
	clean = replace_bytes(f, r, clean)
	if len(clean) == 0 {
		f.anchor, f.head, f.marked = r.start, r.start, nil
		return
	}
	start := rune_floor(clean, clamp(selected.start, 0, len(clean)))
	end := rune_floor(clean, clamp(selected.end, start, len(clean)))
	f.marked = Range{r.start, r.start + len(clean)}
	f.anchor, f.head = r.start + start, r.start + end
}

// unmark commits the marked text as it stands.
unmark :: proc(f: ^Field) {
	f.marked = nil
}

// cancel_marked removes the marked text, leaving the text around it, and puts the caret where it was.
cancel_marked :: proc(f: ^Field) {
	marked, has := f.marked.?
	if !has {
		return
	}
	_ = replace_bytes(f, marked, "")
	f.anchor, f.head, f.marked = marked.start, marked.start, nil
}

// delete_backward removes the selection, or else the grapheme before the caret.
delete_backward :: proc(f: ^Field) {
	if has_marked(f) {
		return
	}
	if !has_selection(f) {
		f.anchor = previous_boundary(f, f.head)
	}
	delete_selection(f)
}

// delete_forward removes the selection, or else the grapheme after the caret.
delete_forward :: proc(f: ^Field) {
	if has_marked(f) {
		return
	}
	if !has_selection(f) {
		f.anchor = next_boundary(f, f.head)
	}
	delete_selection(f)
}

// delete_word_backward removes the selection, or else the word before the caret.
delete_word_backward :: proc(f: ^Field) {
	if has_marked(f) {
		return
	}
	if !has_selection(f) {
		f.anchor = word_start(f, f.head)
	}
	delete_selection(f)
}

// delete_to_start removes the selection, or else everything before the caret.
delete_to_start :: proc(f: ^Field) {
	if has_marked(f) {
		return
	}
	if !has_selection(f) {
		f.anchor = 0
	}
	delete_selection(f)
}

// move takes the caret to where m says. Without extend the selection ends there, and Left and Right with a selection
// collapse to its edge instead of moving. With extend the anchor stays and the selection grows or shrinks to the caret.
move :: proc(f: ^Field, m: Move, extend := false) {
	if has_marked(f) {
		return
	}
	sel := selection(f)
	to: int
	switch m {
	case .Left:
		to = sel.start if has_selection(f) && !extend else previous_boundary(f, f.head)
	case .Right:
		to = sel.end if has_selection(f) && !extend else next_boundary(f, f.head)
	case .Word_Left:
		to = word_start(f, f.head)
	case .Word_Right:
		to = word_end(f, f.head)
	case .Home:
		to = 0
	case .End:
		to = len(f.buf)
	}
	f.head = to
	if !extend {
		f.anchor = to
	}
}

// set_caret_at puts the caret at the grapheme boundary at or before offset, and with extend keeps the anchor so the
// selection runs from it. A click and a drag use it.
set_caret_at :: proc(f: ^Field, offset: int, extend := false) {
	if has_marked(f) {
		return
	}
	f.head = boundary_floor(f, clamp(offset, 0, len(f.buf)))
	if !extend {
		f.anchor = f.head
	}
}

// select_all selects the whole text.
select_all :: proc(f: ^Field) {
	if has_marked(f) {
		return
	}
	f.anchor, f.head = 0, len(f.buf)
}

// to_utf16 is the UTF-16 offset of the byte offset, clamped to the text. An offset inside a character counts the
// characters before it.
to_utf16 :: proc(f: ^Field, offset: int) -> int {
	end := clamp(offset, 0, len(f.buf))
	units := 0
	for i := 0; i < end; {
		r, width := utf8.decode_rune(f.buf[i:])
		units += 2 if r >= 0x10000 else 1
		i += width
	}
	return units
}

// from_utf16 is the byte offset of a UTF-16 offset, clamped to the text. An offset inside a surrogate pair rounds down
// to the start of the character.
from_utf16 :: proc(f: ^Field, units: int) -> int {
	return utf16_to_bytes(string(f.buf[:]), units)
}

// utf16_to_bytes is from_utf16 for any text, such as the text of a composition an input method hands over.
utf16_to_bytes :: proc(text: string, units: int) -> int {
	if units <= 0 {
		return 0
	}
	seen := 0
	for i := 0; i < len(text); {
		r, width := utf8.decode_rune_in_string(text[i:])
		step := 2 if r >= 0x10000 else 1
		if seen + step > units {
			return i
		}
		seen += step
		i += width
		if seen == units {
			return i
		}
	}
	return len(text)
}

// utf16_len is the length of the text in UTF-16 units.
utf16_len :: proc(f: ^Field) -> int {
	return to_utf16(f, len(f.buf))
}

// range_to_utf16 is a byte range as UTF-16 units.
range_to_utf16 :: proc(f: ^Field, r: Range) -> Range {
	return Range{to_utf16(f, r.start), to_utf16(f, r.end)}
}

// range_from_utf16 is a range of UTF-16 units as bytes.
range_from_utf16 :: proc(f: ^Field, r: Range) -> Range {
	return Range{from_utf16(f, r.start), from_utf16(f, r.end)}
}

// boundaries is the byte offset of the start of every grapheme and then the length of the text. The caller owns it.
boundaries :: proc(f: ^Field, allocator := context.allocator) -> []int {
	graphemes, _, _, _ := utf8.decode_grapheme_clusters(display(f))
	defer delete(graphemes)
	out := make([]int, len(graphemes) + 1, allocator)
	for g, i in graphemes {
		out[i] = g.byte_index
	}
	out[len(graphemes)] = len(f.buf)
	return out
}

@(private)
builtin_clear :: proc(buf: ^[dynamic]u8) {
	resize(buf, 0)
}

// target is the range an edit replaces: replace, else the marked text, else the selection.
@(private)
target :: proc(f: ^Field, replace: Maybe(Range)) -> Range {
	if r, has := replace.?; has {
		start := rune_floor(display(f), clamp(r.start, 0, len(f.buf)))
		end := rune_floor(display(f), clamp(r.end, start, len(f.buf)))
		return Range{start, end}
	}
	if marked, has := f.marked.?; has {
		return marked
	}
	return selection(f)
}

// replace_bytes puts text in place of r, cutting it to fit MAX_BYTES, and returns what it put.
@(private)
replace_bytes :: proc(f: ^Field, r: Range, text: string) -> string {
	room := MAX_BYTES - (len(f.buf) - (r.end - r.start))
	put := text
	if len(put) > room {
		put = put[:rune_floor(put, max(room, 0))]
	}
	old := len(f.buf)
	tail := old - r.end
	size := r.start + len(put) + tail
	if size > old {
		resize(&f.buf, size)
	}
	copy(f.buf[r.start + len(put):size], f.buf[r.end:r.end + tail])
	copy(f.buf[r.start:], put)
	if size < old {
		resize(&f.buf, size)
	}
	return put
}

@(private)
delete_selection :: proc(f: ^Field) {
	sel := selection(f)
	_ = replace_bytes(f, sel, "")
	f.anchor, f.head = sel.start, sel.start
}

// sanitize retains line breaks and tabs, drops other control characters, and replaces invalid UTF-8 with U+FFFD.
// The caller owns it.
@(private)
sanitize :: proc(text: string) -> string {
	out := make([dynamic]u8, 0, len(text))
	i := 0
	for i < len(text) {
		r, width := utf8.decode_rune_in_string(text[i:])
		invalid := r == utf8.RUNE_ERROR && width == 1
		i += width
		switch {
		case invalid:
			append(&out, "�")
		case r == '\n', r == '\r', r == '\t':
			append(&out, text[i - width:i])
		case r < 0x20, r >= 0x7F && r < 0xA0:
		case:
			append(&out, text[i - width:i])
		}
	}
	return string(out[:])
}

// rune_floor is the start of the character offset is in, or offset if it starts one.
@(private)
rune_floor :: proc(text: string, offset: int) -> int {
	i := clamp(offset, 0, len(text))
	for i > 0 && i < len(text) && !utf8.rune_start(text[i]) {
		i -= 1
	}
	return i
}

@(private)
boundary_floor :: proc(f: ^Field, offset: int) -> int {
	all := boundaries(f)
	defer delete(all)
	best := 0
	for b in all {
		if b > offset {
			break
		}
		best = b
	}
	return best
}

@(private)
previous_boundary :: proc(f: ^Field, offset: int) -> int {
	all := boundaries(f)
	defer delete(all)
	best := 0
	for b in all {
		if b >= offset {
			break
		}
		best = b
	}
	return best
}

@(private)
next_boundary :: proc(f: ^Field, offset: int) -> int {
	all := boundaries(f)
	defer delete(all)
	for b in all {
		if b > offset {
			return b
		}
	}
	return len(f.buf)
}

// word_start is the start of the word at or before offset: back over whitespace, then back over the word.
@(private)
word_start :: proc(f: ^Field, offset: int) -> int {
	text := display(f)
	i := offset
	for i > 0 {
		r, width := utf8.decode_last_rune_in_string(text[:i])
		if !unicode.is_space(r) {
			break
		}
		i -= width
	}
	for i > 0 {
		r, width := utf8.decode_last_rune_in_string(text[:i])
		if unicode.is_space(r) {
			break
		}
		i -= width
	}
	return boundary_floor(f, i)
}

// word_end is the end of the word at or after offset: forward over whitespace, then forward over the word.
@(private)
word_end :: proc(f: ^Field, offset: int) -> int {
	text := display(f)
	i := offset
	for i < len(text) {
		r, width := utf8.decode_rune_in_string(text[i:])
		if !unicode.is_space(r) {
			break
		}
		i += width
	}
	for i < len(text) {
		r, width := utf8.decode_rune_in_string(text[i:])
		if unicode.is_space(r) {
			break
		}
		i += width
	}
	return boundary_floor(f, i)
}
