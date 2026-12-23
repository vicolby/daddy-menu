package main

import "base:intrinsics"
import "base:runtime"
import "core:os"
import "core:strings"
import NSF "core:sys/darwin/Foundation"
import ObjC "core:sys/darwin/ObjectiveC"
import NS "vendor:darwin/AppKit"
import "../../../../shell/composer"
import "../../../../shell/platform"
import "../../../../shell/textfield"

msg_send :: intrinsics.objc_send

foreign import carbon "system:Carbon.framework"
foreign import core_foundation "system:CoreFoundation.framework"

@(default_calling_convention = "c")
foreign carbon {
	kTISPropertyInputSourceID: rawptr
	TISCopyCurrentASCIICapableKeyboardLayoutInputSource :: proc() -> rawptr ---
	TISGetInputSourceProperty :: proc(source: rawptr, key: rawptr) -> rawptr ---
}

@(default_calling_convention = "c")
foreign core_foundation {
	CFRelease :: proc(object: rawptr) ---
}

@(objc_class = "NSNotificationCenter")
Notification_Center :: struct { using _: NS.Object }
@(objc_class = "CALayer")
Layer :: struct { using _: NS.Object }
@(objc_class = "NSEvent")
Key_Event :: struct { using _: NS.Object }

saved_context: runtime.Context
c: composer.Composer
sent: string
shortcuts: [dynamic]string
ime_events: int
ime: ^NS.Object

main :: proc() {
	saved_context = context
	block := NSF.Block_createGlobalWithParam(nil, proc "c" (_: rawptr, _: rawptr) {
		context = saved_context
		exercise_keys()
		os.exit(0)
	})
	center := msg_send(^NS.Object, Notification_Center, "defaultCenter")
	msg_send(^NS.Object, center, "addObserverForName:object:queue:usingBlock:", NS.AT("NSApplicationDidFinishLaunchingNotification"), rawptr(nil), rawptr(nil), block)
	platform.run({
		ready = proc(_: rawptr) { platform.attach_layer(msg_send(^platform.Object, Layer, "layer")) },
		tray_clicked = proc(_: rawptr) {},
		visibility_changed = proc(_: rawptr, _: bool) {},
		text = {
			insert = proc(_: rawptr, text: string, _: Maybe(platform.Text_Range)) { composer.insert_text(&c, text) },
			command = proc(_: rawptr, selector: string) -> bool {
				command, ok := composer.command_for_selector(selector)
				if ok { composer.run_command(&c, command) }
				return ok
			},
			marked = proc(_: rawptr) -> (platform.Text_Range, bool) {
				r, has := composer.marked_range_utf16(&c)
				return {r.start, r.end}, has
			},
			selected = proc(_: rawptr) -> platform.Text_Range {
				r := composer.selected_range_utf16(&c)
				return {r.start, r.end}
			},
			shortcut = proc(_: rawptr, key: string) -> bool {
				append(&shortcuts, strings.clone(key))
				return true
			},
		},
	})
}

press :: proc(view: ^NS.Object, code: u16, flags: NS.UInteger) {
	event := msg_send(^NS.Object, Key_Event, "keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:", NS.UInteger(10), NS.Point{}, flags, f64(0), NS.Integer(0), rawptr(nil), NS.AT("\r"), NS.AT("\r"), NS.BOOL(false), code)
	assert(event != nil)
	msg_send(nil, view, "keyDown:", event)
}

// command_key sends a command-key press whose characters are what the active keyboard layout makes of the key.
command_key :: proc(view: ^NS.Object, code: u16, characters: string) -> bool {
	text := msg_send(^NS.Object, msg_send(^NS.Object, NS.String, "alloc"), "initWithBytes:length:encoding:", raw_data(characters), NS.UInteger(len(characters)), NS.UInteger(4))
	event := msg_send(^NS.Object, Key_Event, "keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:", NS.UInteger(10), NS.Point{}, NS.UInteger(1 << 20), f64(0), NS.Integer(0), rawptr(nil), text, text, NS.BOOL(false), code)
	assert(event != nil)
	return bool(msg_send(NS.BOOL, view, "performKeyEquivalent:", event))
}

// qwerty_latin_layout is whether the ASCII-capable layout a command-key press is read through is US or ABC, both QWERTY.
qwerty_latin_layout :: proc() -> bool {
	source := TISCopyCurrentASCIICapableKeyboardLayoutInputSource()
	if source == nil {
		return false
	}
	defer CFRelease(source)
	id := (^NS.String)(TISGetInputSourceProperty(source, kTISPropertyInputSourceID))
	return id != nil && (bool(msg_send(NS.BOOL, id, "isEqualToString:", NS.AT("com.apple.keylayout.US"))) || bool(msg_send(NS.BOOL, id, "isEqualToString:", NS.AT("com.apple.keylayout.ABC"))))
}

exercise_keys :: proc() {
	platform.show()
	app := NS.Application.sharedApplication()
	windows := msg_send(^NS.Object, app, "windows")
	view: ^NS.Object
	for i: NS.UInteger = 0; i < msg_send(NS.UInteger, windows, "count"); i += 1 {
		panel := msg_send(^NS.Object, windows, "objectAtIndex:", i)
		candidate := msg_send(^NS.Object, panel, "firstResponder")
		if candidate != nil && bool(msg_send(NS.BOOL, candidate, "isKindOfClass:", ObjC.objc_lookUpClass("DMTextView"))) { view = candidate }
	}
	assert(view != nil)
	Press :: struct {
		code:       u16,
		characters: string,
		shortcut:   string,
	}
	// Cmd+Q, Cmd+A and Cmd+C under a Latin layout name their own characters.
	presses: [dynamic]Press
	append(&presses, Press{12, "q", "q"}, Press{0, "a", "a"}, Press{8, "c", "c"})
	// Russian ЙЦУКЕН types "й", "ф" and "с" on the keys QWERTY types "q", "a" and "c" on. The shortcut is the key's Latin
	// character, as the menu's Cmd+Q and every Mac app's are, so it is known only when the Latin layout is QWERTY.
	if qwerty_latin_layout() {
		append(&presses, Press{12, "й", "q"}, Press{0, "ф", "a"}, Press{8, "с", "c"})
	}
	for press in presses {
		clear(&shortcuts)
		assert(command_key(view, press.code, press.characters))
		assert(len(shortcuts) == 1 && shortcuts[0] == press.shortcut)
	}
	for code in ([?]u16{36, 76}) {
		composer.init(&c, {send = proc(_: rawptr, text: string) -> bool { sent = strings.clone(text); return true }})
		composer.paste_text(&c, "  first\r\nsecond\n\nlast  ")
		press(view, code, 1 << 17)
		assert(textfield.display(&c.field) == "  first\r\nsecond\n\nlast  \n")
		assert(composer.state(&c) == .Idle && sent == "")
		press(view, code, 0)
		assert(sent == "  first\r\nsecond\n\nlast  \n")
		assert(composer.state(&c) == .Sending)
		delete(sent)
		sent = ""
		composer.destroy(&c)
	}
	composer.init(&c, {})
	composer.set_marked_text(&c, "日本", {6, 6})
	cls := ObjC.objc_allocateClassPair(ObjC.objc_lookUpClass("NSObject"), "DMTestInputContext", 0)
	assert(ObjC.class_addMethod(cls, ObjC.sel_registerName("handleEvent:"), auto_cast ime_handle, "B@:@"))
	ObjC.objc_registerClassPair(cls)
	ime = msg_send(^NS.Object, (^NS.Object)(ObjC.class_createInstance(cls, 0)), "init")
	view_cls := ObjC.objc_allocateClassPair(ObjC.object_getClass(auto_cast view), "DMTestCompositionView", 0)
	assert(ObjC.class_addMethod(view_cls, ObjC.sel_registerName("inputContext"), auto_cast ime_context, "@@:"))
	ObjC.objc_registerClassPair(view_cls)
	ObjC.object_setClass(auto_cast view, view_cls)
	for code in ([?]u16{36, 76}) {
		press(view, code, 1 << 17)
		press(view, code, 0)
	}
	assert(ime_events == 4)
	assert(textfield.display(&c.field) == "日本" && textfield.has_marked(&c.field))
	assert(composer.state(&c) == .Idle)
}

ime_context :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> ^NS.Object { return ime }
ime_handle :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ^NS.Object) -> NS.BOOL {
	context = saved_context
	ime_events += 1
	return true
}
