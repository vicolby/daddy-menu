package platform

import "base:intrinsics"
import "core:strings"
import NSF "core:sys/darwin/Foundation"
import ObjC "core:sys/darwin/ObjectiveC"
import NS "vendor:darwin/AppKit"

// Text_Range is a range of the text field's UTF-16 units, from start up to end.
Text_Range :: struct {
	start, end: int,
}

// Text_Client is the shell's text field as the platform's text input system sees it. The platform layer owns the
// view that takes key presses and the calls that talk to the input method, and this is all it asks of the field.
// Strings are the callee's to copy and are valid only for the call. Points are in window points from the top left.
Text_Client :: struct {
	data:        rawptr,
	// insert is final text, which replaces the range or, without one, the composition or the selection.
	insert:      proc(data: rawptr, text: string, replace: Maybe(Text_Range)),
	// mark is a composition in progress; selected is the selection inside text, in UTF-16 units of text.
	mark:        proc(data: rawptr, text: string, selected: Text_Range, replace: Maybe(Text_Range)),
	unmark:      proc(data: rawptr),
	// command is a key's selector name, such as "moveLeft:". It reports whether the field took it.
	command:     proc(data: rawptr, selector: string) -> bool,
	// shortcut is a command-key press, with the key's character, such as "c". It reports whether the field took it.
	shortcut:    proc(data: rawptr, key: string) -> bool,
	selected:    proc(data: rawptr) -> Text_Range,
	marked:      proc(data: rawptr) -> (Text_Range, bool),
	// clamp is the range cut to the text that exists, which is the range an answer about a range is reported for.
	clamp:       proc(data: rawptr, r: Text_Range) -> Text_Range,
	// substring is the text of the range, which is already cut to what exists.
	substring:   proc(data: rawptr, r: Text_Range) -> string,
	// first_rect is where the range is drawn, which the input method puts its candidate window beside.
	first_rect:  proc(data: rawptr, r: Text_Range) -> (x, y, w, h: f32),
	index_at:    proc(data: rawptr, x, y: f32) -> int,
}

// NOT_FOUND is NSNotFound, the location of a range that was not given.
@(private = "file")
NOT_FOUND :: int(max(i64))

@(private = "file")
MODIFIER_COMMAND :: NS.UInteger(1 << 20)
@(private = "file")
MODIFIERS_OTHER :: NS.UInteger((1 << 17) | (1 << 18) | (1 << 19))

@(objc_class = "NSPasteboard")
@(private = "file")
Pasteboard :: struct {
	using _: NS.Object,
}

@(objc_class = "NSAttributedString")
@(private = "file")
Attributed_String :: struct {
	using _: NS.Object,
}

@(objc_class = "NSArray")
@(private = "file")
Array :: struct {
	using _: NS.Object,
}

@(private = "file")
PASTEBOARD_STRING :: "public.utf8-plain-text"

// pasteboard_text is the text on the general pasteboard, or "" if there is none. The caller owns it.
pasteboard_text :: proc(allocator := context.allocator) -> string {
	board := intrinsics.objc_send(^NS.Object, Pasteboard, "generalPasteboard")
	text := intrinsics.objc_send(^NSF.String, board, "stringForType:", NS.AT(PASTEBOARD_STRING))
	if text == nil {
		return ""
	}
	return strings.clone_from_cstring(intrinsics.objc_send(cstring, text, "UTF8String"), allocator)
}

// set_pasteboard_text replaces the general pasteboard's contents with text.
set_pasteboard_text :: proc(text: string) {
	board := intrinsics.objc_send(^NS.Object, Pasteboard, "generalPasteboard")
	value := intrinsics.objc_send(^NSF.String, intrinsics.objc_send(^NS.Object, NSF.String, "alloc"), "initWithBytes:length:encoding:", raw_data(text), NS.UInteger(len(text)), NS.UInteger(4))
	defer intrinsics.objc_send(nil, value, "release")
	intrinsics.objc_send(NS.Integer, board, "clearContents")
	intrinsics.objc_send(NS.BOOL, board, "setString:forType:", value, NS.AT(PASTEBOARD_STRING))
}

// text_view_class is the view that is the popover's first responder: it takes key presses, hands them to the input
// context, and answers the NSTextInputClient protocol for the shell's text field.
@(private)
text_view_class :: proc() -> ObjC.Class {
	cls := ObjC.objc_allocateClassPair(ObjC.objc_lookUpClass("NSView"), "DMTextView", 0)
	add :: proc(cls: ObjC.Class, name: cstring, imp: rawptr, types: cstring) {
		ObjC.class_addMethod(cls, ObjC.sel_registerName(name), auto_cast imp, types)
	}
	add(cls, "acceptsFirstResponder", rawptr(accepts_first_responder), "B@:")
	add(cls, "keyDown:", rawptr(text_key_down), "v@:@")
	add(cls, "performKeyEquivalent:", rawptr(perform_key_equivalent), "B@:@")
	add(cls, "mouseDown:", rawptr(text_mouse_down), "v@:@")
	add(cls, "mouseUp:", rawptr(mouse_up), "v@:@")
	add(cls, "mouseDragged:", rawptr(text_mouse_dragged), "v@:@")
	add(cls, "scrollWheel:", rawptr(text_scrolled), "v@:@")
	add(cls, "insertText:replacementRange:", rawptr(insert_text), "v@:@{_NSRange=QQ}")
	add(cls, "setMarkedText:selectedRange:replacementRange:", rawptr(set_marked_text), "v@:@{_NSRange=QQ}{_NSRange=QQ}")
	add(cls, "unmarkText", rawptr(unmark_text), "v@:")
	add(cls, "selectedRange", rawptr(selected_range), "{_NSRange=QQ}@:")
	add(cls, "markedRange", rawptr(marked_range), "{_NSRange=QQ}@:")
	add(cls, "hasMarkedText", rawptr(has_marked_text), "B@:")
	add(cls, "attributedSubstringForProposedRange:actualRange:", rawptr(attributed_substring), "@@:{_NSRange=QQ}^{_NSRange=QQ}")
	add(cls, "validAttributesForMarkedText", rawptr(valid_attributes), "@@:")
	add(cls, "firstRectForCharacterRange:actualRange:", rawptr(first_rect), "{CGRect={CGPoint=dd}{CGSize=dd}}@:{_NSRange=QQ}^{_NSRange=QQ}")
	add(cls, "characterIndexForPoint:", rawptr(character_index), "Q@:{CGPoint=dd}")
	add(cls, "doCommandBySelector:", rawptr(do_command), "v@::")
	ObjC.class_addProtocol(cls, ObjC.objc_getProtocol("NSTextInputClient"))
	ObjC.objc_registerClassPair(cls)
	return cls
}

// make_text_view is the text view, over the whole content area, which makes it the target of every click.
@(private)
make_text_view :: proc(frame: NS.Rect) -> ^NS.View {
	view := intrinsics.objc_send(^NS.View, (^NS.Object)(ObjC.class_createInstance(text_view_class(), 0)), "initWithFrame:", frame)
	intrinsics.objc_send(nil, view, "setAutoresizingMask:", NS.UInteger(1 << 1 | 1 << 4))
	return view
}

@(private = "file")
client :: proc() -> ^Text_Client {
	return &state.events.text
}

// to_text_range reads an NSRange, which has no location when it is NSNotFound.
@(private = "file")
to_text_range :: proc(r: NSF.Range) -> Maybe(Text_Range) {
	// A location past NSNotFound cannot be a text offset either, and as an int it would be negative.
	if r.location >= NS.UInteger(NOT_FOUND) {
		return nil
	}
	// A length of NSNotFound or more than the range can hold saturates, so the sum cannot overflow.
	start := int(r.location)
	length := int(min(r.length, NS.UInteger(max(int) - start)))
	return Text_Range{start, start + length}
}

@(private = "file")
to_ns_range :: proc(r: Text_Range) -> NSF.Range {
	return NSF.Range{location = NS.UInteger(r.start), length = NS.UInteger(max(r.end - r.start, 0))}
}

// plain_text is the characters of an NSString or an NSAttributedString, which input methods hand over as either.
@(private = "file")
plain_text :: proc(value: ^NS.Object) -> string {
	if value == nil {
		return ""
	}
	text := value
	if intrinsics.objc_send(NS.BOOL, value, "isKindOfClass:", ObjC.objc_lookUpClass("NSAttributedString")) {
		text = intrinsics.objc_send(^NS.Object, value, "string")
	}
	return strings.clone_from_cstring(intrinsics.objc_send(cstring, text, "UTF8String"), context.temp_allocator)
}

@(private = "file")
accepts_first_responder :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NS.BOOL {
	return true
}

// AppKit's default bindings do not distinguish Shift+Return from Return, so text_key_down normalizes them here.
// Marked compositions stay with the input context so Return can confirm them without submitting the request.
@(private = "file")
text_key_down :: proc "c" (self: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	defer free_all(context.temp_allocator)
	key := intrinsics.objc_send(u16, event, "keyCode")
	flags := intrinsics.objc_send(NS.UInteger, event, "modifierFlags")
	if (key == 36 || key == 76) && flags & NS.UInteger((1 << 18) | (1 << 19) | (1 << 20)) == 0 && !has_marked_text(nil, nil) {
		selector := "insertLineBreak:" if flags & NS.UInteger(1 << 17) != 0 else "insertNewline:"
		if client().command != nil && client().command(client().data, selector) {
			return
		}
	}
	input := intrinsics.objc_send(^NS.Object, (^NS.Object)(self), "inputContext")
	if input != nil && intrinsics.objc_send(NS.BOOL, input, "handleEvent:", event) {
		return
	}
	// A key the input context does not take, such as Escape with no composition, still closes the popover.
	if intrinsics.objc_send(u16, event, "keyCode") == KEY_ESCAPE {
		hide()
	}
}

// perform_key_equivalent takes the editing shortcuts, since an accessory app has no menu that would.
@(private = "file")
perform_key_equivalent :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) -> NS.BOOL {
	context = state.ctx
	defer free_all(context.temp_allocator)
	flags := intrinsics.objc_send(NS.UInteger, event, "modifierFlags")
	if flags & MODIFIER_COMMAND == 0 || flags & MODIFIERS_OTHER != 0 || client().shortcut == nil {
		return false
	}
	characters := intrinsics.objc_send(^NS.Object, event, "charactersIgnoringModifiers")
	key := shortcut_key(plain_text(characters), intrinsics.objc_send(u16, event, "keyCode"))
	return NS.BOOL(client().shortcut(client().data, key))
}

@(private = "file")
text_mouse_down :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	// A click leaves the composition: the input method forgets it, and the shell's mouse handler commits the field's
	// text whether the click lands in the field or anywhere else in the popover.
	if has_marked_text(nil, nil) {
		input := intrinsics.objc_send(^NS.Object, state.text_view, "inputContext")
		intrinsics.objc_send(nil, input, "discardMarkedText")
	}
	mouse_down(nil, nil, event)
}

@(private = "file")
text_mouse_dragged :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	if state.events.mouse_dragged == nil {
		return
	}
	at := intrinsics.objc_send(NS.Point, event, "locationInWindow")
	_, height, _ := window_size()
	state.events.mouse_dragged(state.events.data, f32(at.x), f32(height - f64(at.y)))
}

@(private = "file")
insert_text :: proc "c" (_: ObjC.id, _: ObjC.SEL, text: ^NS.Object, replacement: NSF.Range) {
	context = state.ctx
	defer free_all(context.temp_allocator)
	if client().insert != nil {
		client().insert(client().data, plain_text(text), to_text_range(replacement))
	}
}

@(private = "file")
set_marked_text :: proc "c" (_: ObjC.id, _: ObjC.SEL, text: ^NS.Object, selected: NSF.Range, replacement: NSF.Range) {
	context = state.ctx
	defer free_all(context.temp_allocator)
	if client().mark != nil {
		inside, _ := to_text_range(selected).?
		client().mark(client().data, plain_text(text), inside, to_text_range(replacement))
	}
}

@(private = "file")
unmark_text :: proc "c" (_: ObjC.id, _: ObjC.SEL) {
	context = state.ctx
	if client().unmark != nil {
		client().unmark(client().data)
	}
}

@(private = "file")
selected_range :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NSF.Range {
	context = state.ctx
	if client().selected == nil {
		return NSF.Range{location = NS.UInteger(NOT_FOUND)}
	}
	return to_ns_range(client().selected(client().data))
}

@(private = "file")
marked_range :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NSF.Range {
	context = state.ctx
	if client().marked != nil {
		if r, has := client().marked(client().data); has {
			return to_ns_range(r)
		}
	}
	return NSF.Range{location = NS.UInteger(NOT_FOUND)}
}

@(private = "file")
has_marked_text :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NS.BOOL {
	context = state.ctx
	if client().marked == nil {
		return false
	}
	_, has := client().marked(client().data)
	return NS.BOOL(has)
}

@(private = "file")
attributed_substring :: proc "c" (_: ObjC.id, _: ObjC.SEL, proposed: NSF.Range, actual: ^NSF.Range) -> ^NS.Object {
	context = state.ctx
	defer free_all(context.temp_allocator)
	range, given := to_text_range(proposed).?
	if !given || client().substring == nil {
		return nil
	}
	if client().clamp != nil {
		range = client().clamp(client().data, range)
	}
	text := client().substring(client().data, range)
	if actual != nil {
		actual^ = to_ns_range(range)
	}
	value := intrinsics.objc_send(^NSF.String, intrinsics.objc_send(^NS.Object, NSF.String, "alloc"), "initWithBytes:length:encoding:", raw_data(text), NS.UInteger(len(text)), NS.UInteger(4))
	defer intrinsics.objc_send(nil, value, "release")
	result := intrinsics.objc_send(^NS.Object, intrinsics.objc_send(^NS.Object, Attributed_String, "alloc"), "initWithString:", value)
	return intrinsics.objc_send(^NS.Object, result, "autorelease")
}

@(private = "file")
valid_attributes :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> ^NS.Object {
	context = state.ctx
	return intrinsics.objc_send(^NS.Object, Array, "array")
}

// first_rect answers in screen coordinates, where the input method places its candidate window.
@(private = "file")
first_rect :: proc "c" (_: ObjC.id, _: ObjC.SEL, range: NSF.Range, actual: ^NSF.Range) -> NS.Rect {
	context = state.ctx
	if client().first_rect == nil {
		return {}
	}
	r, _ := to_text_range(range).?
	if client().clamp != nil {
		r = client().clamp(client().data, r)
	}
	x, y, w, h := client().first_rect(client().data, r)
	if actual != nil {
		actual^ = to_ns_range(r)
	}
	_, height, _ := window_size()
	in_window := NS.Rect{origin = {f64(x), height - f64(y + h)}, size = {f64(w), f64(h)}}
	return intrinsics.objc_send(NS.Rect, state.panel, "convertRectToScreen:", in_window)
}

@(private = "file")
character_index :: proc "c" (_: ObjC.id, _: ObjC.SEL, screen: NS.Point) -> NS.UInteger {
	context = state.ctx
	if client().index_at == nil {
		return NS.UInteger(NOT_FOUND)
	}
	rect := intrinsics.objc_send(NS.Rect, state.panel, "convertRectFromScreen:", NS.Rect{origin = screen})
	_, height, _ := window_size()
	return NS.UInteger(client().index_at(client().data, f32(rect.origin.x), f32(height - rect.origin.y)))
}

@(private = "file")
do_command :: proc "c" (_: ObjC.id, _: ObjC.SEL, selector: ObjC.SEL) {
	context = state.ctx
	defer free_all(context.temp_allocator)
	name := string(ObjC.sel_getName(selector))
	if client().command != nil && client().command(client().data, name) {
		return
	}
	if name == "cancelOperation:" {
		hide()
	}
}

@(private = "file")
text_scrolled :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	if state.events.scrolled == nil {
		return
	}
	at := intrinsics.objc_send(NS.Point, event, "locationInWindow")
	_, height, _ := window_size()
	delta := f32(intrinsics.objc_send(f64, event, "scrollingDeltaY"))
	if !intrinsics.objc_send(NS.BOOL, event, "hasPreciseScrollingDeltas") {
		delta *= 16
	}
	state.events.scrolled(state.events.data, f32(at.x), f32(height - f64(at.y)), -delta)
}
