import AppKit
import ApplicationServices

// Drives the real popover of a running shell from outside, as a person would: a click on its tray button, and a
// screenshot of its window.
//
//	swift live-popover.swift <shell pid> open            click the tray button if the popover is closed
//	swift live-popover.swift <shell pid> close           click the tray button if the popover is open
//	swift live-popover.swift <shell pid> width           print the open popover's width in points
//	swift live-popover.swift <shell pid> capture <png>   save the popover window, which must be open
//	swift live-popover.swift <shell pid> click <x> <y>   left-click at a point in points from the popover's top-left corner

func fail(_ message: String) -> Never {
    fputs("\(message)\n", stderr)
    exit(1)
}

guard CommandLine.arguments.count >= 3, let pid = pid_t(CommandLine.arguments[1]) else {
    fail("usage: live-popover.swift <shell pid> open|close|capture <png>")
}
let command = CommandLine.arguments[2]

func popoverWindowID() -> CGWindowID? {
    guard let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
        fail("Cannot query onscreen windows")
    }
    let window = windows.first { $0[kCGWindowOwnerPID as String] as? Int == Int(pid) && $0[kCGWindowLayer as String] as? Int == 101 }
    return (window?[kCGWindowNumber as String] as? Int).map { CGWindowID($0) }
}

func popoverBounds() -> CGRect? {
    guard let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]],
          let window = windows.first(where: { $0[kCGWindowOwnerPID as String] as? Int == Int(pid) && $0[kCGWindowLayer as String] as? Int == 101 }),
          let bounds = window[kCGWindowBounds as String] as? NSDictionary else {
        return nil
    }
    return CGRect(dictionaryRepresentation: bounds)
}

func waitForVisibility(_ visible: Bool) {
    let deadline = Date().addingTimeInterval(3)
    while (popoverWindowID() != nil) != visible && Date() < deadline {
        Thread.sleep(forTimeInterval: 0.02)
    }
    guard (popoverWindowID() != nil) == visible else {
        fail("popover visible=\(popoverWindowID() != nil), expected \(visible)")
    }
}

func attribute(_ element: AXUIElement, _ name: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else {
        return nil
    }
    return value
}

func trayButton() -> AXUIElement {
    guard AXIsProcessTrusted(), CGPreflightPostEventAccess() else {
        fail("The live run requires Accessibility and event-posting access")
    }
    let app = AXUIElementCreateApplication(pid)
    var button: AXUIElement?
    let deadline = Date().addingTimeInterval(5)
    while button == nil && Date() < deadline {
        if let menu = attribute(app, "AXExtrasMenuBar"),
           let children = attribute(menu as! AXUIElement, kAXChildrenAttribute) as? [AXUIElement] {
            button = children.first
        }
        if button == nil { Thread.sleep(forTimeInterval: 0.01) }
    }
    guard let button = button else {
        fail("No accessible tray button for shell pid \(pid)")
    }
    return button
}

func trayClick() {
    let button = trayButton()
    // The accessibility action also works when another menu-bar surface covers the button's mouse target.
    if AXUIElementPerformAction(button, kAXPressAction as CFString) == .success {
        return
    }
    guard let position = attribute(button, kAXPositionAttribute),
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
    // Reveal an automatically hidden menu bar without changing system preferences.
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: CGPoint(x: point.x, y: 0), mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 1)
    let hitDeadline = Date().addingTimeInterval(5)
    while true {
        var hit: AXUIElement?
        if AXUIElementCopyElementAtPosition(AXUIElementCreateSystemWide(), Float(point.x), Float(point.y), &hit) == .success,
           let hit = hit, CFEqual(hit, button) {
            break
        }
        guard Date() < hitDeadline else {
            fail("Tray button did not become the mouse target at \(point)")
        }
        Thread.sleep(forTimeInterval: 0.01)
    }
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.2)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseDown, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.05)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseUp, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
}

func pressKey(_ key: CGKeyCode, flags: CGEventFlags = []) {
    guard CGPreflightPostEventAccess() else { fail("Event posting is not allowed") }
    for down in [true, false] {
        let event = CGEvent(keyboardEventSource: nil, virtualKey: key, keyDown: down)!
        event.flags = flags
        event.postToPid(pid)
    }
    Thread.sleep(forTimeInterval: 0.1)
}

switch command {
case "desktop-state":
    let session = CGSessionCopyCurrentDictionary() as? [String: Any]
    print((session?["CGSSessionScreenIsLocked"] as? Bool == true) ? "locked" : "unlocked")
case "visible":
    waitForVisibility(true)
case "type":
    guard CommandLine.arguments.count == 4 else { fail("type needs text") }
    guard CGPreflightPostEventAccess() else { fail("Event posting is not allowed") }
    let units = Array(CommandLine.arguments[3].utf16)
    for offset in stride(from: 0, to: units.count, by: 16) {
        let chunk = Array(units[offset..<min(offset + 16, units.count)])
        let event = CGEvent(keyboardEventSource: nil, virtualKey: 0, keyDown: true)!
        chunk.withUnsafeBufferPointer { buffer in
            event.keyboardSetUnicodeString(stringLength: buffer.count, unicodeString: buffer.baseAddress!)
        }
        event.postToPid(pid)
    }
    pressKey(36)
case "cmd-q":
    pressKey(12, flags: .maskCommand)
case "menu-quit":
    let button = trayButton()
    guard let position = attribute(button, kAXPositionAttribute),
          let size = attribute(button, kAXSizeAttribute) else { fail("No tray bounds") }
    var origin = CGPoint.zero
    var dimensions = CGSize.zero
    guard AXValueGetValue(position as! AXValue, .cgPoint, &origin),
          AXValueGetValue(size as! AXValue, .cgSize, &dimensions) else { fail("Invalid tray bounds") }
    let point = CGPoint(x: origin.x + dimensions.width / 2, y: origin.y + dimensions.height / 2)
    for kind in [CGEventType.rightMouseDown, .rightMouseUp] {
        CGEvent(mouseEventSource: nil, mouseType: kind, mouseCursorPosition: point, mouseButton: .right)!.post(tap: .cghidEventTap)
    }
    Thread.sleep(forTimeInterval: 0.2)
    pressKey(125)
    pressKey(36)
case "open":
    if popoverWindowID() == nil {
        trayClick()
    }
    waitForVisibility(true)
case "close":
    if popoverWindowID() != nil {
        trayClick()
    }
    waitForVisibility(false)
case "width":
    guard let bounds = popoverBounds() else { fail("the popover is not open") }
    print(bounds.width)
case "capture":
    guard CommandLine.arguments.count == 4 else { fail("capture needs an output path") }
    guard CGPreflightScreenCaptureAccess() else {
        fail("Screen Recording permission is required: enable it for the agent's terminal/app in System Settings > Privacy & Security > Screen Recording, then re-run")
    }
    guard let id = popoverWindowID() else { fail("the popover is not open") }
    // Let the frame the last message asked for reach the screen.
    Thread.sleep(forTimeInterval: 0.5)
    let shot = Process()
    shot.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
    shot.arguments = ["-x", "-o", "-l", String(id), CommandLine.arguments[3]]
    try shot.run()
    shot.waitUntilExit()
    guard shot.terminationStatus == 0 else { fail("screencapture failed") }
case "click":
    guard CommandLine.arguments.count == 5, let x = Double(CommandLine.arguments[3]), let y = Double(CommandLine.arguments[4]) else {
        fail("click needs x and y")
    }
    guard CGPreflightPostEventAccess(), let bounds = popoverBounds() else { fail("the popover is not open or event posting is not allowed") }
    let point = CGPoint(x: bounds.origin.x + x, y: bounds.origin.y + y)
    CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.2)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseDown, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
    Thread.sleep(forTimeInterval: 0.05)
    CGEvent(mouseEventSource: nil, mouseType: .leftMouseUp, mouseCursorPosition: point, mouseButton: .left)!.post(tap: .cghidEventTap)
default:
    fail("unknown command \(command)")
}
