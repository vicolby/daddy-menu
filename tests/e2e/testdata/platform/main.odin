package main

import "base:intrinsics"
import "base:runtime"
import "core:mem"
import "core:os"
import NSF "core:sys/darwin/Foundation"
import ObjC "core:sys/darwin/ObjectiveC"
import NS "vendor:darwin/AppKit"
import "../../../../shell/platform"

msg_send :: intrinsics.objc_send

@(objc_class = "NSNotificationCenter")
Notification_Center :: struct {
	using _: NS.Object,
}

saved_context: runtime.Context
tracking: mem.Tracking_Allocator
shown, hidden: int
frame_requests: int
original_set_needs_display: proc "c" (ObjC.id, ObjC.SEL, NS.BOOL)

// Observe explicit invalidation requests. AppKit can keep a hidden view dirty even
// after setNeedsDisplay(false), so needsDisplay is not a hidden-frame counter.
set_needs_display :: proc "c" (view: ObjC.id, selector: ObjC.SEL, dirty: NS.BOOL) {
	context = saved_context
	if dirty {
		frame_requests += 1
	}
	original_set_needs_display(view, selector, dirty)
}

main :: proc() {
	mem.tracking_allocator_init(&tracking, context.allocator)
	context.allocator = mem.tracking_allocator(&tracking)
	saved_context = context
	block := NSF.Block_createGlobalWithParam(nil, proc "c" (_: rawptr, _: rawptr) {
		context = saved_context
		exercise_window()
		os.exit(0)
	})
	center := msg_send(^NS.Object, Notification_Center, "defaultCenter")
	msg_send(^NS.Object, center, "addObserverForName:object:queue:usingBlock:", NS.AT("NSApplicationDidFinishLaunchingNotification"), rawptr(nil), rawptr(nil), block)
	platform.run({
		tray_clicked = proc(_: rawptr) {},
		visibility_changed = proc(_: rawptr, visible: bool) {
			if visible {
				shown += 1
			} else {
				hidden += 1
			}
		},
	})
}

exercise_window :: proc() {
	platform.hide()
	platform.request_frame()
	assert(shown == 0 && hidden == 0)
	platform.show()
	app := NS.Application.sharedApplication()
	// A nonactivating panel can be visible without owning keyboard focus.
	windows := msg_send(^NS.Object, app, "windows")
	panel: ^NS.Object
	for i: NS.UInteger = 0; i < msg_send(NS.UInteger, windows, "count"); i += 1 {
		window := msg_send(^NS.Object, windows, "objectAtIndex:", i)
		if bool(msg_send(NS.BOOL, window, "isKindOfClass:", ObjC.objc_lookUpClass("NSPanel"))) && bool(msg_send(NS.BOOL, window, "isVisible")) {
			assert(panel == nil)
			panel = window
		}
	}
	assert(panel != nil)
	view := msg_send(^NS.Object, panel, "contentView")
	view_class := ObjC.object_getClass(auto_cast view)
	selector := ObjC.sel_registerName("setNeedsDisplay:")
	original_set_needs_display = auto_cast ObjC.class_getMethodImplementation(view_class, selector)
	observed_class := ObjC.objc_allocateClassPair(view_class, "DMObservedBackground", 0)
	assert(ObjC.class_addMethod(observed_class, selector, auto_cast set_needs_display, "v@:B"))
	ObjC.objc_registerClassPair(observed_class)
	ObjC.object_setClass(auto_cast view, observed_class)
	width, height, scale := platform.window_size()
	bounds := msg_send(NS.Rect, view, "bounds")
	assert(width == f64(bounds.size.width) && height == f64(bounds.size.height))
	assert(width == 360 && height == 480)
	assert(scale == f64(msg_send(NS.Float, panel, "backingScaleFactor")) && scale > 0)
	msg_send(nil, view, "setNeedsDisplay:", NS.BOOL(false))
	before_visible_request := frame_requests
	platform.request_frame()
	assert(frame_requests == before_visible_request + 1)
	assert(bool(msg_send(NS.BOOL, view, "needsDisplay")))
	platform.show()
	assert(shown == 1)
	platform.hide()
	assert(!bool(msg_send(NS.BOOL, panel, "isVisible")))
	assert(hidden == 1)
	hidden_width, hidden_height, hidden_scale := platform.window_size()
	assert(hidden_width == width && hidden_height == height && hidden_scale == scale)
	platform.hide()
	assert(hidden == 1)
	msg_send(nil, view, "setNeedsDisplay:", NS.BOOL(false))
	before_hidden_request := frame_requests
	platform.request_frame()
	assert(frame_requests == before_hidden_request)
	allocations := tracking.total_allocation_count
	for _ in 0 ..< 20 {
		platform.show()
		platform.hide()
	}
	assert(shown == 21 && hidden == 21)
	assert(tracking.total_allocation_count == allocations)
	platform.show()
	msg_send(nil, panel, "resignKeyWindow")
	assert(bool(msg_send(NS.BOOL, panel, "isVisible")))
	assert(shown == 22 && hidden == 21)
	msg_send(nil, panel, "cancelOperation:", rawptr(nil))
	assert(!bool(msg_send(NS.BOOL, panel, "isVisible")))
	assert(shown == 22 && hidden == 22)
}
