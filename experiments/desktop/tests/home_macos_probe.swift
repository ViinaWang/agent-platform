// Observes only the exact no-argument Home app launched by this probe. No UI
// event is performed, permissions are not requested, and no screenshot is taken.
import ApplicationServices
import Darwin
import Foundation

private struct Result: Codable {
    let status: String
    let reason: String
    var window = false
    var offlineHome = false
    var controls: [String] = []
}

private let windowTitle = "Personal Agent - Home"
private let expected = ["Sessions", "Workspace", "Reviews"]
private let prohibited = ["Provider review", "Confirm this send", "Approve workbench draft", "Apply exact workbench draft"]

private func attribute(_ element: AXUIElement, _ name: String) -> String? {
    var result: CFTypeRef?
    if AXUIElementCopyAttributeValue(element, name as CFString, &result) != .success {
        return nil
    }
    return result as? String
}

private func children(_ element: AXUIElement, _ key: String, _ limit: Int) -> [AXUIElement] {
    var result: CFArray?
    if AXUIElementCopyAttributeValues(element, key as CFString, 0, limit, &result) != .success {
        return []
    }
    return result as? [AXUIElement] ?? []
}

private func supportsPress(_ element: AXUIElement) -> Bool {
    var actions: CFArray?
    if AXUIElementCopyActionNames(element, &actions) != .success {
        return false
    }
    return (actions as? [String])?.contains(kAXPressAction) == true
}

// The native tree can differ in whether static display text lives in a title,
// description or value. Read only those fixed attributes on the launched PID.
private func inspect(_ window: AXUIElement, deadline: Date) -> (Bool, [String], Bool) {
    var visited = 0
    var todo = [window]
    var marker = false
    var buttons = Set<String>()
    var unexpected = false
    while let element = todo.popLast(), visited < 256, Date() < deadline {
        visited += 1
        let role = attribute(element, kAXRoleAttribute)
        let labels = Set([
            attribute(element, kAXTitleAttribute),
            attribute(element, kAXDescriptionAttribute),
            attribute(element, kAXValueAttribute)
        ].compactMap { $0 })
        if labels.contains("Offline Home") { marker = true }
        if !labels.isDisjoint(with: prohibited) { unexpected = true }
        if role == kAXButtonRole && !labels.isDisjoint(with: expected) && supportsPress(element) {
            for title in expected where labels.contains(title) {
                buttons.insert(title)
            }
        }
        let budget = min(64, 256 - visited - todo.count)
        if budget > 0 {
            todo.append(contentsOf: children(element, kAXChildrenAttribute, budget))
        }
    }
    return (marker, expected.filter(buttons.contains), unexpected)
}

private func probe(app: URL, cwd: URL) -> Result {
    // Unlike a trust check with a prompt option, this API only reports the
    // existing authorization. Abort before touching the app when untrusted.
    if !AXIsProcessTrusted() {
        return Result(status: "NOT_RUN", reason: "Hosted runner has not authorized this probe process for Accessibility; no prompt or permission change attempted.")
    }
    let process = Process()
    process.executableURL = app.appendingPathComponent("Contents/MacOS/pa-desktop")
    process.arguments = []
    process.currentDirectoryURL = cwd
    process.environment = [
        "HOME": cwd.path, "TMPDIR": cwd.path, "PATH": "/usr/bin:/bin",
        "LANG": "en_US.UTF-8"
    ]
    process.standardOutput = FileHandle.nullDevice
    process.standardError = FileHandle.nullDevice
    do {
        try process.run()
    } catch {
        return Result(status: "FAILED", reason: "Could not launch the exact extracted app.")
    }
    defer {
        if process.isRunning {
            process.terminate()
            for _ in 0..<20 where process.isRunning {
                Thread.sleep(forTimeInterval: 0.1)
            }
            if process.isRunning { kill(process.processIdentifier, SIGKILL) }
        }
        process.waitUntilExit()
    }

    let pid = process.processIdentifier
    let root = AXUIElementCreateApplication(pid)
    var owner: pid_t = 0
    guard AXUIElementGetPid(root, &owner) == .success && owner == pid else {
        return Result(status: "FAILED", reason: "Accessibility did not bind to the launched app PID.")
    }
    AXUIElementSetMessagingTimeout(root, 0.75)
    let deadline = Date().addingTimeInterval(12)
    var observed = Result(status: "FAILED", reason: "Required native Home window and controls were not fully observed.")
    while Date() < deadline && process.isRunning {
        for window in children(root, kAXWindowsAttribute, 8) {
            if attribute(window, kAXTitleAttribute) != windowTitle { continue }
            observed.window = true
            let (marker, buttons, unexpected) = inspect(window, deadline: deadline)
            observed.offlineHome = marker
            observed.controls = buttons
            if unexpected {
                return Result(status: "FAILED", reason: "Offline Home exposed an action that must not be present.", window: true,
                              offlineHome: marker, controls: buttons)
            }
            if marker && buttons == expected {
                return Result(status: "OBSERVED", reason: "Exact no-argument Home and role-labelled actionable controls observed; no controls invoked.",
                              window: true, offlineHome: true, controls: buttons)
            }
        }
        Thread.sleep(forTimeInterval: 0.2)
    }
    return observed
}

private let result: Result
if CommandLine.arguments.count == 3 {
    result = probe(app: URL(fileURLWithPath: CommandLine.arguments[1]), cwd: URL(fileURLWithPath: CommandLine.arguments[2]))
} else {
    result = Result(status: "FAILED", reason: "Missing extracted app or disposable execution directory.")
}
let encoder = JSONEncoder()
encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
let evidence = try encoder.encode(result)
print(String(decoding: evidence, as: UTF8.self))
exit(result.status == "FAILED" ? 1 : 0)
