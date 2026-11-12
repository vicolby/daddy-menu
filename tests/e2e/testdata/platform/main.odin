package main

import "base:intrinsics"
import "base:runtime"
import "core:mem"
import "core:os"
import NSF "core:sys/darwin/Foundation"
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
	panel := msg_send(^NS.Object, app, "keyWindow")
	assert(panel != nil)
	view := msg_send(^NS.Object, panel, "contentView")
	width, height, scale := platform.window_size()
	bounds := msg_send(NS.Rect, view, "bounds")
	assert(width == f64(bounds.size.width) && height == f64(bounds.size.height))
	assert(width == 360 && height == 480)
	assert(scale == f64(msg_send(NS.Float, panel, "backingScaleFactor")) && scale > 0)
	msg_send(nil, view, "setNeedsDisplay:", NS.BOOL(false))
	platform.request_frame()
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
	platform.request_frame()
	assert(!bool(msg_send(NS.BOOL, view, "needsDisplay")))
	allocations := tracking.total_allocation_count
	for _ in 0 ..< 20 {
		platform.show()
		platform.hide()
	}
	assert(shown == 21 && hidden == 21)
	assert(tracking.total_allocation_count == allocations)
	platform.show()
	delegate := msg_send(^NS.Object, panel, "delegate")
	msg_send(nil, delegate, "windowDidResignKey:", rawptr(nil))
	assert(!bool(msg_send(NS.BOOL, panel, "isVisible")))
	assert(shown == 22 && hidden == 22)
}
