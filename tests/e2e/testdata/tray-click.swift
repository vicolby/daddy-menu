import AppKit
import ApplicationServices

func fail(_ message: String) -> Never {
    fputs("\(message)\n", stderr)
    exit(1)
}

guard AXIsProcessTrusted(), CGPreflightPostEventAccess() else {
    fail("Native tray regression requires Accessibility and event-posting access")
}
let pid = pid_t(CommandLine.arguments[1])!
let app = AXUIElementCreateApplication(pid)
// An inert window supplies an outside-click target owned by this test process.
let application = NSApplication.shared
application.setActivationPolicy(.accessory)
let outside = NSWindow(contentRect: NSRect(x: 40, y: 100, width: 120, height: 80), styleMask: [.titled], backing: .buffered, defer: false)
application.finishLaunching()
outside.orderFrontRegardless()

func attribute(_ element: AXUIElement, _ name: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else {
        return nil
    }
    return value
}

var button: AXUIElement?
let deadline = Date().addingTimeInterval(5)
while button == nil && Date() < deadline {
    if let menu = attribute(app, "AXExtrasMenuBar"),
       let children = attribute(menu as! AXUIElement, kAXChildrenAttribute) as? [AXUIElement] {
        button = children.first
    }
    if button == nil { Thread.sleep(forTimeInterval: 0.01) }
}
guard let button = button,
      let position = attribute(button, kAXPositionAttribute),
      let size = attribute(button, kAXSizeAttribute) else {
    fail("No accessible tray button for shell pid \(pid)")
}
var origin = CGPoint.zero
var dimensions = CGSize.zero
guard AXValueGetValue(position as! AXValue, .cgPoint, &origin),
      AXValueGetValue(size as! AXValue, .cgSize, &dimensions) else {
    fail("Cannot read tray button bounds")
}
let point = CGPoint(x: origin.x + dimensions.width / 2, y: origin.y + dimensions.height / 2)
print("Tray button origin=\(origin), size=\(dimensions), click=\(point)")

var firstClick = true
func trayClick() {
    // Reveal an automatically hidden menu bar without changing system preferences.
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: CGPoint(x: point.x, y: 0), mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 1)
    if firstClick {
        // AX can expose the item before the menu bar can receive its clicks.
        // Check the actual input target once, before posting the first click.
        // Later clicks include one with the shell suspended, when AX cannot reply.
        let deadline = Date().addingTimeInterval(5)
        while true {
            var hit: AXUIElement?
            if AXUIElementCopyElementAtPosition(AXUIElementCreateSystemWide(), Float(point.x), Float(point.y), &hit) == .success,
               let hit = hit, CFEqual(hit, button) {
                break
            }
            guard Date() < deadline else {
                fail("Tray button did not become the mouse target at \(point)")
            }
            RunLoop.current.run(until: Date().addingTimeInterval(0.01))
        }
        firstClick = false
    }
    click()
}

func click(at location: CGPoint = point) {
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: location, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.2)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseDown, mouseCursorPosition: location, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.05)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseUp, mouseCursorPosition: location, mouseButton: .left)!.post(tap: .cghidEventTap)
}

func popoverIsVisible() -> Bool {
    guard let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
        fail("Cannot query onscreen windows")
    }
    return windows.contains { window in
        window[kCGWindowOwnerPID as String] as? Int == Int(pid) &&
        window[kCGWindowLayer as String] as? Int == 101
    }
}

func expectVisibility(_ visible: Bool) {
    let deadline = Date().addingTimeInterval(3)
    while popoverIsVisible() != visible && Date() < deadline {
        while let event = application.nextEvent(matching: .any, until: Date(), inMode: .default, dequeue: true) {
            application.sendEvent(event)
        }
        Thread.sleep(forTimeInterval: 0.01)
    }
    guard popoverIsVisible() == visible else {
        fail("After tray click: popover visible=\(popoverIsVisible()), expected \(visible)")
    }
    // Observe after both mouse events have been dispatched, including a possible
    // erroneous close/reopen caused by key resignation during the same click.
    Thread.sleep(forTimeInterval: 0.25)
    guard popoverIsVisible() == visible else {
        fail("Popover did not stay visible=\(visible) after one tray click")
    }
}

trayClick()
expectVisibility(true)
trayClick()
expectVisibility(false)
print("Tray toggle passed")

trayClick()
expectVisibility(true)
guard kill(pid, SIGSTOP) == 0 else {
    fail("Cannot suspend shell pid \(pid)")
}
do {
    defer { kill(pid, SIGCONT) }
    Thread.sleep(forTimeInterval: 0.1)
    trayClick()
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: CGPoint(x: 80, y: 200), mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.2)
    guard NSEvent.pressedMouseButtons & 1 == 0 else {
        fail("Queued tray click did not finish before shell resumed")
    }
}
expectVisibility(false)
print("Queued tray toggle passed")

// Outside-click dismissal must still work without treating every loss of key
// status as a dismissal. Use an inert window owned by this test process.
trayClick()
expectVisibility(true)
let screenHeight = NSScreen.screens[0].frame.height
click(at: CGPoint(x: 80, y: screenHeight - 140))
expectVisibility(false)
print("Outside click passed")
outside.orderOut(nil)

trayClick()
expectVisibility(true)
CGEvent(keyboardEventSource: nil, virtualKey: 53, keyDown: true)!.post(tap: .cghidEventTap)
CGEvent(keyboardEventSource: nil, virtualKey: 53, keyDown: false)!.post(tap: .cghidEventTap)
expectVisibility(false)
print("Escape passed")
