import AppKit
import ApplicationServices
import Vision

// Drives the real popover of a running shell from outside, as a person would: a click on its tray button, and a
// screenshot of its window.
//
//	swift live-popover.swift <shell pid> open            click the tray button if the popover is closed
//	swift live-popover.swift <shell pid> close           click the tray button if the popover is open
//	swift live-popover.swift <shell pid> width           print the open popover's width in points
//	swift live-popover.swift <shell pid> capture <png>   save the popover window, which must be open
//	swift live-popover.swift <shell pid> read-text <png> print text recognized in a screenshot
//	swift live-popover.swift <shell pid> click <x> <y>   left-click at a point in points from the popover's top-left corner
//	swift live-popover.swift <shell pid> scroll <lines> <count>   scroll the open popover's widget column with real wheel events, then restore the pointer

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

// trayMenuItems are the items of the tray button's context menu while it is on the screen, or nil while it is closed.
// The menu's accessible element outlives the menu, so the menu counts as open only while a window of the shell covers
// its frame.
func trayMenuItems(_ button: AXUIElement) -> [(title: String, element: AXUIElement)]? {
    guard let menus = attribute(button, kAXChildrenAttribute) as? [AXUIElement],
          let menu = menus.first(where: { attribute($0, kAXRoleAttribute) as? String == kAXMenuRole }),
          let position = attribute(menu, kAXPositionAttribute),
          let size = attribute(menu, kAXSizeAttribute) else {
        return nil
    }
    var frame = CGRect.zero
    guard AXValueGetValue(position as! AXValue, .cgPoint, &frame.origin),
          AXValueGetValue(size as! AXValue, .cgSize, &frame.size),
          let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]],
          windows.contains(where: { window in
              guard window[kCGWindowOwnerPID as String] as? Int == Int(pid),
                    let bounds = window[kCGWindowBounds as String] as? NSDictionary,
                    let rect = CGRect(dictionaryRepresentation: bounds) else {
                  return false
              }
              return rect.integral == frame.integral
          }) else {
        return nil
    }
    let items = attribute(menu, kAXChildrenAttribute) as? [AXUIElement] ?? []
    return items.map { (attribute($0, kAXTitleAttribute) as? String ?? "", $0) }
}

func waitForTrayMenu(_ button: AXUIElement, open: Bool) {
    let deadline = Date().addingTimeInterval(5)
    while (trayMenuItems(button) != nil) != open && Date() < deadline {
        Thread.sleep(forTimeInterval: 0.01)
    }
    guard (trayMenuItems(button) != nil) == open else {
        fail("tray menu open=\(!open), expected \(open)")
    }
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
case "read-text":
    guard CommandLine.arguments.count == 4 else { fail("read-text needs a screenshot path") }
    let request = VNRecognizeTextRequest()
    request.recognitionLevel = .accurate
    request.recognitionLanguages = ["en-US", "ru-RU"]
    request.usesLanguageCorrection = false
    do {
        try VNImageRequestHandler(url: URL(fileURLWithPath: CommandLine.arguments[3])).perform([request])
    } catch {
        fail("Cannot read screenshot text: \(error)")
    }
    for observation in request.results ?? [] {
        if let candidate = observation.topCandidates(1).first {
            print(candidate.string)
        }
    }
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
    // The accessibility Show Menu action opens the same menu a right-click does, without a click the menu bar may not
    // pass on, and pressing the item chooses it as a click would. The next command starts after the menu has closed.
    let button = trayButton()
    guard AXUIElementPerformAction(button, kAXShowMenuAction as CFString) == .success else {
        fail("The tray button has no accessible Show Menu action")
    }
    waitForTrayMenu(button, open: true)
    guard let items = trayMenuItems(button), items.map({ $0.title }) == ["Quit Daddy Menu"] else {
        fail("tray menu items \(trayMenuItems(button)?.map { $0.title } ?? []), expected [Quit Daddy Menu]")
    }
    // A Quit that ends the shell ends it inside the press, so the press may report that it could not complete.
    _ = AXUIElementPerformAction(items[0].element, kAXPressAction as CFString)
    waitForTrayMenu(button, open: false)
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
case "scroll":
    // The pointer is warped over the widget column for the scroll and put back, so the run leaves the desktop as it was.
    guard CommandLine.arguments.count == 5, let lines = Int32(CommandLine.arguments[3]), let count = Int(CommandLine.arguments[4]) else {
        fail("scroll needs lines and count")
    }
    guard CGPreflightPostEventAccess(), let bounds = popoverBounds() else { fail("the popover is not open or event posting is not allowed") }
    let saved = CGEvent(source: nil)!.location
    CGWarpMouseCursorPosition(CGPoint(x: bounds.midX, y: bounds.midY + 60))
    Thread.sleep(forTimeInterval: 0.1)
    for _ in 0..<count {
        CGEvent(scrollWheelEvent2Source: nil, units: .line, wheelCount: 1, wheel1: lines, wheel2: 0, wheel3: 0)!.post(tap: .cghidEventTap)
        Thread.sleep(forTimeInterval: 0.03)
    }
    Thread.sleep(forTimeInterval: 0.1)
    CGWarpMouseCursorPosition(saved)
default:
    fail("unknown command \(command)")
}
