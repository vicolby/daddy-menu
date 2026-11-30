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

@(objc_class = "NSNotificationCenter")
Notification_Center :: struct { using _: NS.Object }
@(objc_class = "CALayer")
Layer :: struct { using _: NS.Object }
@(objc_class = "NSEvent")
Key_Event :: struct { using _: NS.Object }

saved_context: runtime.Context
c: composer.Composer
sent: string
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
		},
	})
}

press :: proc(view: ^NS.Object, code: u16, flags: NS.UInteger) {
	event := msg_send(^NS.Object, Key_Event, "keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:", NS.UInteger(10), NS.Point{}, flags, f64(0), NS.Integer(0), rawptr(nil), NS.AT("\r"), NS.AT("\r"), NS.BOOL(false), code)
	assert(event != nil)
	msg_send(nil, view, "keyDown:", event)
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
