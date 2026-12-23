// Package platform is the shell's only door to macOS: every AppKit and Objective-C call lives here.
// The rest of the shell receives tray clicks and visibility changes, queries window size and scale, and requests show, hide, or a frame.
// It never sees Objective-C messaging, the run loop, or window flags.
package platform

import "base:intrinsics"
import "base:runtime"
import NSF "core:sys/darwin/Foundation"
import ObjC "core:sys/darwin/ObjectiveC"
import NS "vendor:darwin/AppKit"

// Object is any Objective-C object the platform layer is handed, such as a Core Animation layer.
Object :: NS.Object

// Events is what the platform layer reports, always on the main thread.
// quit, when set, is the user choosing Quit in the status item's context menu.
// visibility_changed reports every change, whether the shell asked for it or the user closed the window with Escape or an outside click.
// ready, when set, is called once, when the window exists and window_size and attach_layer work.
// display_tick, when set, is one display refresh while the display link is started, and never otherwise.
// mouse_pressed and mouse_released, when set, report left pointer phases in the popover at a point in window points from its top left.
Events :: struct {
	data:               rawptr,
	ready:              proc(data: rawptr),
	tray_clicked:       proc(data: rawptr),
	quit:               proc(data: rawptr),
	visibility_changed: proc(data: rawptr, visible: bool),
	display_tick:       proc(data: rawptr),
	mouse_pressed:      proc(data: rawptr, x, y: f32),
	mouse_released:     proc(data: rawptr, x, y: f32),
	// mouse_dragged, when set, is the pointer moving with the left button down, after a mouse_pressed.
	mouse_dragged:      proc(data: rawptr, x, y: f32),
	// scrolled reports wheel movement in points at a point in the popover.
	scrolled:           proc(data: rawptr, x, y, delta: f32),
	// text is the text field the popover's keys and input methods work on.
	text:               Text_Client,
}

foreign import libsystem "system:System"

@(default_calling_convention = "c")
foreign libsystem {
	@(link_name = "_dispatch_main_q")
	main_queue: u8
	dispatch_async_f :: proc(queue: rawptr, ctx: rawptr, work: proc "c" (ctx: rawptr)) ---
}

// POPOVER_SIZE is the popover's size in points.
POPOVER_SIZE :: NS.Size{360, 480}
// MENU_BAR_GAP is the space between the menu bar and the popover, in points.
MENU_BAR_GAP :: 4
// SCREEN_MARGIN keeps the popover off the screen edge, in points.
SCREEN_MARGIN :: 8
CORNER_RADIUS :: 10
TRAY_SYMBOL :: "square.grid.2x2"

@(private)
KEY_ESCAPE :: 53

@(private = "file")
msg_send :: intrinsics.objc_send

@(private)
State :: struct {
	ctx:             runtime.Context,
	events:          Events,
	item:            ^NS.Object,
	button:          ^NS.Object,
	menu:            ^NS.Object,
	panel:           ^NS.Window,
	monitor:         ^NS.Object,
	monitor_handler: ^NSF.Block,
	target:          ^NS.Object,
	display_link:    ^NS.Object,
	// text_view is the first responder of the popover, which takes its key presses.
	text_view:       ^NS.View,
	visible:         bool,
}

@(private)
state: State

@(objc_class = "NSStatusBar")
@(private = "file")
Status_Bar :: struct {
	using _: NS.Object,
}

@(objc_class = "NSImage")
@(private = "file")
Image :: struct {
	using _: NS.Object,
}

@(objc_class = "NSVisualEffectView")
@(private = "file")
Visual_Effect_View :: struct {
	using _: NS.View,
}

@(objc_class = "NSEvent")
@(private)
Event :: struct {
	using _: NS.Object,
}

@(objc_class = "NSColor")
@(private = "file")
Color :: struct {
	using _: NS.Object,
}

// NSStatusItem, NSWindow, NSVisualEffectView, and NSEvent constants, from the AppKit headers.
@(private = "file")
SQUARE_STATUS_ITEM_LENGTH :: NS.Float(-2)
@(private = "file")
STYLE_BORDERLESS_NONACTIVATING :: NS.UInteger(1 << 7)
@(private = "file")
BACKING_BUFFERED :: NS.UInteger(2)
@(private = "file")
POP_UP_MENU_WINDOW_LEVEL :: NS.Integer(101)
// Move to the active space, stay out of window cycling and Exposé, and show over full-screen apps.
@(private = "file")
COLLECTION_BEHAVIOR :: NS.UInteger(1 << 1 | 1 << 3 | 1 << 6 | 1 << 8)
@(private = "file")
MATERIAL_POPOVER :: NS.Integer(6)
@(private = "file")
BLENDING_BEHIND_WINDOW :: NS.Integer(0)
@(private = "file")
EFFECT_STATE_ACTIVE :: NS.Integer(1)
@(private = "file")
MASK_LEFT_MOUSE_DOWN :: NS.UInteger(1 << 1)
@(private = "file")
MASK_RIGHT_MOUSE_DOWN :: NS.UInteger(1 << 3)
// NSEventTypeLeftMouseDown and NSEventTypeRightMouseDown, and NSEventModifierFlagControl.
@(private = "file")
EVENT_LEFT_MOUSE_DOWN :: NS.UInteger(1)
@(private = "file")
EVENT_RIGHT_MOUSE_DOWN :: NS.UInteger(3)
@(private = "file")
MODIFIER_CONTROL :: NS.UInteger(1 << 18)
// QUIT_TITLE is the status item menu's one entry; Cmd+Q is its key equivalent.
@(private = "file")
QUIT_TITLE :: "Quit Daddy Menu"
@(private = "file")
MASK_MOUSE_DOWN :: NS.UInteger(1 << 1 | 1 << 3 | 1 << 25)

// run puts the tray icon in the menu bar and sleeps on the main run loop for the rest of the process.
// It must be called on the main thread.
run :: proc(events: Events) -> ! {
	state.ctx = context
	state.events = events

	app := NS.Application.sharedApplication()
	app->setActivationPolicy(.Accessory)

	target := msg_send(^NS.Object, (^NS.Object)(ObjC.class_createInstance(target_class(), 0)), "init")
	state.target = target

	item := msg_send(^NS.Object, msg_send(^NS.Object, Status_Bar, "systemStatusBar"), "statusItemWithLength:", SQUARE_STATUS_ITEM_LENGTH)
	msg_send(^NS.Object, item, "retain")
	state.item = item
	state.menu = make_menu(target)
	state.button = msg_send(^NS.Object, item, "button")
	ObjC.object_setClass(auto_cast state.button, tray_button_class(ObjC.object_getClass(auto_cast state.button)))
	image := msg_send(^NS.Object, Image, "imageWithSystemSymbolName:accessibilityDescription:", NS.AT(TRAY_SYMBOL), NS.AT("daddy-menu"))
	// A template image is drawn by the menu bar in its own color, crisp in light and dark.
	msg_send(nil, image, "setTemplate:", NS.BOOL(true))
	msg_send(nil, state.button, "setImage:", image)
	msg_send(nil, state.button, "setTarget:", target)
	msg_send(nil, state.button, "setAction:", ObjC.sel_registerName("trayClicked:"))
	msg_send(NS.Integer, state.button, "sendActionOn:", MASK_LEFT_MOUSE_DOWN | MASK_RIGHT_MOUSE_DOWN)

	state.panel = make_panel()
	state.monitor_handler = NSF.Block_createGlobalWithParam(nil, proc "c" (_: rawptr, event: ^Event) {
		context = state.ctx
		if !tray_mouse_down(event) {
			hide()
		}
	})

	if state.events.ready != nil {
		state.events.ready(state.events.data)
	}
	app->run()
	unreachable()
}

Post :: struct {
	data: rawptr,
	work: proc(data: rawptr),
}

// post runs work(data) on the main thread, later, from any thread. It costs nothing until it is called.
post :: proc(data: rawptr, work: proc(data: rawptr)) {
	p := new(Post)
	p^ = {data, work}
	dispatch_async_f(&main_queue, p, proc "c" (ctx: rawptr) {
		context = state.ctx
		p := (^Post)(ctx)
		p.work(p.data)
		free(p)
	})
}

// dark_appearance is whether the popover is drawn in the system's dark appearance. Call it on the main thread.
dark_appearance :: proc() -> bool {
	appearance := msg_send(^NS.Object, state.panel, "effectiveAppearance")
	name := msg_send(^NS.String, appearance, "name")
	return bool(msg_send(NS.BOOL, name, "containsString:", NS.AT("Dark")))
}

// show opens the popover under the tray icon and reports it visible. It must be called on the main thread.
show :: proc() {
	if state.visible {
		return
	}
	msg_send(nil, state.panel, "setFrame:display:", popover_frame(), NS.BOOL(false))
	msg_send(nil, state.panel, "makeKeyAndOrderFront:", rawptr(nil))
	if state.text_view != nil {
		msg_send(NS.BOOL, state.panel, "makeFirstResponder:", state.text_view)
	}
	msg_send(nil, state.button, "highlight:", NS.BOOL(true))
	// Clicks in other apps reach this process only while the popover is open, so a closed popover costs nothing.
	state.monitor = msg_send(^NS.Object, Event, "addGlobalMonitorForEventsMatchingMask:handler:", MASK_MOUSE_DOWN, state.monitor_handler)
	msg_send(^NS.Object, state.monitor, "retain")
	state.visible = true
	state.events.visibility_changed(state.events.data, true)
}

// hide closes the popover and reports it hidden. It must be called on the main thread.
hide :: proc() {
	if !state.visible {
		return
	}
	state.visible = false
	if state.text_view != nil {
		// The input method forgets a composition the popover closes on.
		msg_send(nil, msg_send(^NS.Object, state.text_view, "inputContext"), "discardMarkedText")
	}
	msg_send(nil, state.panel, "orderOut:", rawptr(nil))
	msg_send(nil, state.button, "highlight:", NS.BOOL(false))
	msg_send(nil, Event, "removeMonitor:", state.monitor)
	msg_send(nil, state.monitor, "release")
	state.monitor = nil
	state.events.visibility_changed(state.events.data, false)
}

// window_size returns content dimensions in points and backing pixels per point, including while hidden.
// Call on the main thread after run has initialized the window.
window_size :: proc() -> (width, height, scale: f64) {
	view := msg_send(^NS.View, state.panel, "contentView")
	bounds := msg_send(NS.Rect, view, "bounds")
	return f64(bounds.size.width), f64(bounds.size.height), f64(msg_send(NS.Float, state.panel, "backingScaleFactor"))
}

// request_frame invalidates the visible content for an on-demand AppKit draw; hidden requests do nothing.
// Call on the main thread after run has initialized the window. No timer or continuous display link is started.
request_frame :: proc() {
	if !state.visible {
		return
	}
	view := msg_send(^NS.View, state.panel, "contentView")
	msg_send(nil, view, "setNeedsDisplay:", NS.BOOL(true))
}

// attach_layer puts a Core Animation layer, which a Metal painter presents into, over the popover's content.
// The layer fills the content and follows its backing scale. Call it on the main thread from ready.
attach_layer :: proc(layer: ^Object) {
	background := msg_send(^NS.View, state.panel, "contentView")
	bounds := msg_send(NS.Rect, background, "bounds")
	host := msg_send(^NS.View, msg_send(^NS.Object, NS.View, "alloc"), "initWithFrame:", bounds)
	msg_send(nil, host, "setAutoresizingMask:", NS.UInteger(1 << 1 | 1 << 4))
	msg_send(nil, host, "setLayer:", layer)
	msg_send(nil, host, "setWantsLayer:", NS.BOOL(true))
	msg_send(nil, layer, "setContentsScale:", msg_send(NS.Float, state.panel, "backingScaleFactor"))
	msg_send(nil, background, "addSubview:", host)
	// The text view goes over the layer, so it takes the clicks and the keys.
	state.text_view = make_text_view(bounds)
	msg_send(nil, background, "addSubview:", state.text_view)
	// The view that owns the display link must be in a window, so the link is made here, paused until asked.
	state.display_link = msg_send(^NS.Object, host, "displayLinkWithTarget:selector:", state.target, ObjC.sel_registerName("displayLinkTick:"))
	msg_send(nil, state.display_link, "setPaused:", NS.BOOL(true))
	msg_send(nil, state.display_link, "addToRunLoop:forMode:", NSF.RunLoop.mainRunLoop(), NSF.RunLoopCommonModes)
}

// start_display_link asks for a display_tick on every refresh until stop_display_link. It must be called on the main thread.
start_display_link :: proc() {
	msg_send(nil, state.display_link, "setPaused:", NS.BOOL(false))
}

// stop_display_link stops display ticks, so a link costs nothing while no frame waits. It must be called on the main thread.
stop_display_link :: proc() {
	msg_send(nil, state.display_link, "setPaused:", NS.BOOL(true))
}

// popover_frame centers the popover under the tray icon and keeps it on the icon's screen.
@(private = "file")
popover_frame :: proc() -> NS.Rect {
	icon_window := msg_send(^NS.Object, state.button, "window")
	icon := msg_send(NS.Rect, icon_window, "frame")
	screen := msg_send(NS.Rect, msg_send(^NS.Object, icon_window, "screen"), "visibleFrame")
	x := icon.origin.x + icon.size.width / 2 - POPOVER_SIZE.width / 2
	x = clamp(x, screen.origin.x + SCREEN_MARGIN, screen.origin.x + screen.size.width - SCREEN_MARGIN - POPOVER_SIZE.width)
	y := icon.origin.y - MENU_BAR_GAP - POPOVER_SIZE.height
	return NS.Rect{origin = {x, y}, size = POPOVER_SIZE}
}

@(private = "file")
make_panel :: proc() -> ^NS.Window {
	frame := NS.Rect{size = POPOVER_SIZE}
	panel := msg_send(
		^NS.Window,
		(^NS.Window)(ObjC.class_createInstance(panel_class(), 0)),
		"initWithContentRect:styleMask:backing:defer:",
		frame,
		STYLE_BORDERLESS_NONACTIVATING,
		BACKING_BUFFERED,
		NS.BOOL(false),
	)
	msg_send(nil, panel, "setReleasedWhenClosed:", NS.BOOL(false))
	// Only show and hide change visibility, so the reported state is always the real one.
	msg_send(nil, panel, "setHidesOnDeactivate:", NS.BOOL(false))
	msg_send(nil, panel, "setLevel:", POP_UP_MENU_WINDOW_LEVEL)
	msg_send(nil, panel, "setCollectionBehavior:", COLLECTION_BEHAVIOR)
	msg_send(nil, panel, "setOpaque:", NS.BOOL(false))
	msg_send(nil, panel, "setBackgroundColor:", msg_send(^Color, Color, "clearColor"))
	msg_send(nil, panel, "setHasShadow:", NS.BOOL(true))

	background := msg_send(^NS.View, msg_send(^NS.Object, Visual_Effect_View, "alloc"), "initWithFrame:", frame)
	msg_send(nil, background, "setMaterial:", MATERIAL_POPOVER)
	msg_send(nil, background, "setBlendingMode:", BLENDING_BEHIND_WINDOW)
	msg_send(nil, background, "setState:", EFFECT_STATE_ACTIVE)
	msg_send(nil, background, "setWantsLayer:", NS.BOOL(true))
	layer := msg_send(^NS.Object, background, "layer")
	msg_send(nil, layer, "setCornerRadius:", NS.Float(CORNER_RADIUS))
	msg_send(nil, layer, "setMasksToBounds:", NS.BOOL(true))
	msg_send(nil, panel, "setContentView:", background)
	return panel
}

// make_menu is the status item's context menu: Quit, whose action ends the shell through Events.quit.
@(private = "file")
make_menu :: proc(target: ^NS.Object) -> ^NS.Object {
	menu := msg_send(^NS.Object, msg_send(^NS.Object, NS.Menu, "alloc"), "init")
	entry := msg_send(
		^NS.Object,
		msg_send(^NS.Object, NS.MenuItem, "alloc"),
		"initWithTitle:action:keyEquivalent:",
		NS.AT(QUIT_TITLE),
		ObjC.sel_registerName("quitSelected:"),
		NS.AT("q"),
	)
	msg_send(nil, entry, "setTarget:", target)
	msg_send(nil, menu, "addItem:", entry)
	return menu
}

// target_class is the tray button's target.
@(private = "file")
target_class :: proc() -> ObjC.Class {
	cls := ObjC.objc_allocateClassPair(ObjC.objc_lookUpClass("NSObject"), "DMPlatformTarget", 0)
	ObjC.class_addMethod(cls, ObjC.sel_registerName("trayClicked:"), auto_cast tray_clicked, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("quitSelected:"), auto_cast quit_selected, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("showMenu:"), auto_cast show_menu_selected, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("displayLinkTick:"), auto_cast display_link_tick, "v@:@")
	ObjC.objc_registerClassPair(cls)
	return cls
}

// tray_button_class is the status item's button with the accessibility Show Menu action, so the context menu, and its
// Quit, can be reached without a pointer.
@(private = "file")
tray_button_class :: proc(base: ObjC.Class) -> ObjC.Class {
	cls := ObjC.objc_allocateClassPair(base, "DMPlatformTrayButton", 0)
	ObjC.class_addMethod(cls, ObjC.sel_registerName("accessibilityPerformShowMenu"), auto_cast tray_show_menu, "B@:")
	ObjC.objc_registerClassPair(cls)
	return cls
}

// panel_class is a borderless panel that can take key status, so Escape reaches it.
@(private = "file")
panel_class :: proc() -> ObjC.Class {
	cls := ObjC.objc_allocateClassPair(ObjC.objc_lookUpClass("NSPanel"), "DMPlatformPanel", 0)
	ObjC.class_addMethod(cls, ObjC.sel_registerName("canBecomeKeyWindow"), auto_cast can_become_key_window, "B@:")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("keyDown:"), auto_cast key_down, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("mouseDown:"), auto_cast mouse_down, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("mouseUp:"), auto_cast mouse_up, "v@:@")
	ObjC.class_addMethod(cls, ObjC.sel_registerName("cancelOperation:"), auto_cast cancel_operation, "v@:@")
	ObjC.objc_registerClassPair(cls)
	return cls
}

@(private = "file")
tray_clicked :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ObjC.id) {
	context = state.ctx
	app := NS.Application.sharedApplication()
	event := msg_send(^Event, app, "currentEvent")
	if event != nil && opens_menu(event) {
		// A right click, or a control-click, opens the context menu where a left click opens the popover.
		show_menu()
		return
	}
	state.events.tray_clicked(state.events.data)
}

// show_menu closes the popover and opens the status item's context menu, returning once the menu has closed.
@(private = "file")
show_menu :: proc() {
	hide()
	msg_send(nil, state.item, "setMenu:", state.menu)
	msg_send(nil, state.button, "performClick:", rawptr(nil))
	msg_send(nil, state.item, "setMenu:", rawptr(nil))
}

// tray_show_menu is the accessibility Show Menu action, which opens the menu a right-click opens. The menu opens on the
// next turn of the main run loop, so the action answers before the menu's tracking loop starts. A run-loop timer, not
// the main queue, opens it: the main queue runs nothing else while one of its blocks is in the tracking loop, and post
// must keep delivering while the menu is open.
@(private = "file")
tray_show_menu :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NS.BOOL {
	context = state.ctx
	msg_send(nil, state.target, "performSelector:withObject:afterDelay:", ObjC.sel_registerName("showMenu:"), rawptr(nil), f64(0))
	return true
}

@(private = "file")
show_menu_selected :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ObjC.id) {
	context = state.ctx
	show_menu()
}

@(private = "file")
opens_menu :: proc(event: ^Event) -> bool {
	kind := msg_send(NS.UInteger, event, "type")
	if kind == EVENT_RIGHT_MOUSE_DOWN {
		return true
	}
	return kind == EVENT_LEFT_MOUSE_DOWN && msg_send(NS.UInteger, event, "modifierFlags") & MODIFIER_CONTROL != 0
}

@(private = "file")
quit_selected :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ObjC.id) {
	context = state.ctx
	if state.events.quit != nil {
		state.events.quit(state.events.data)
	}
}

@(private = "file")
display_link_tick :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ObjC.id) {
	context = state.ctx
	if state.events.display_tick != nil {
		state.events.display_tick(state.events.data)
	}
}

@(private = "file")
tray_mouse_down :: proc(event: ^Event) -> bool {
	if msg_send(NS.UInteger, event, "type") != 1 {
		return false
	}
	icon_window := msg_send(^NS.Object, state.button, "window")
	icon_bounds := msg_send(NS.Rect, state.button, "bounds")
	icon_in_window := msg_send(NS.Rect, state.button, "convertRect:toView:", icon_bounds, rawptr(nil))
	icon := msg_send(NS.Rect, icon_window, "convertRectToScreen:", icon_in_window)
	mouse := msg_send(NS.Point, event, "locationInWindow")
	if event_window := msg_send(^NS.Object, event, "window"); event_window != nil {
		mouse = msg_send(NS.Point, event_window, "convertPointToScreen:", mouse)
	}
	return mouse.x >= icon.origin.x && mouse.x < icon.origin.x + icon.size.width &&
	       mouse.y >= icon.origin.y && mouse.y < icon.origin.y + icon.size.height
}

@(private = "file")
can_become_key_window :: proc "c" (_: ObjC.id, _: ObjC.SEL) -> NS.BOOL {
	return true
}

// key_down handles Escape for a window with no text view as its first responder.
@(private = "file")
key_down :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	if msg_send(u16, event, "keyCode") == KEY_ESCAPE {
		hide()
	}
}

// mouse_down reports pointer down in the popover. AppKit measures y up from the bottom of the window; the shell measures it
// down from the top.
@(private)
mouse_down :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	if state.events.mouse_pressed == nil {
		return
	}
	at := msg_send(NS.Point, event, "locationInWindow")
	_, height, _ := window_size()
	state.events.mouse_pressed(state.events.data, f32(at.x), f32(height - f64(at.y)))
}

@(private = "file")
cancel_operation :: proc "c" (_: ObjC.id, _: ObjC.SEL, _: ObjC.id) {
	context = state.ctx
	hide()
}

@(private)
mouse_up :: proc "c" (_: ObjC.id, _: ObjC.SEL, event: ^Event) {
	context = state.ctx
	if state.events.mouse_released == nil {
		return
	}
	at := msg_send(NS.Point, event, "locationInWindow")
	_, height, _ := window_size()
	state.events.mouse_released(state.events.data, f32(at.x), f32(height - f64(at.y)))
}
