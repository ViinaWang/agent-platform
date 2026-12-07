// Only the exact no-argument Home app is in scope. The observer is read-only;
// supplying the extracted CLI adds a disposable native-session exercise.
// Neither mode prompts for permissions or takes screenshots.
import ApplicationServices
import Darwin
import Foundation

private struct Result: Codable {
    let status: String
    let reason: String
    var window = false
    var offlineHome = false
    var controls: [String] = []
    var stages: [String] = []
    var verifiedRevisions: [Int] = []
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

// An absent AXValue is not proof that the draft is empty. If the exact
// text cannot be read, accept only an explicit native zero-character count.
private func matchesEditableValue(_ element: AXUIElement, _ actual: String?, _ expected: String) -> Bool {
    if let actual { return actual == expected }
    guard expected.isEmpty else { return false }
    var result: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, kAXNumberOfCharactersAttribute as CFString, &result) == .success,
          let result, CFGetTypeID(result) == CFNumberGetTypeID(),
          let count = result as? NSNumber else { return false }
    return count.intValue == 0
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

private struct ListedSessions: Decodable {
    struct Session: Decodable { let id: String; let revision: Int }
    let sessions: [Session]
}

private struct SavedPage: Decodable {
    struct Turn: Decodable {
        let revision: Int
        let user_text: String
        let assistant_text: String
    }
    let session: ListedSessions.Session
    let turns: [Turn]
}

private enum ExerciseFailure: Error, Equatable {
    case unavailable
    case mismatch
    case action(Int32)
    case setter(Int32)
}

private let mockText = "A committed native macOS Home mock turn."
private let dirtyText = "An unsent native macOS Home draft."
private let mockReply = "[mock · local only] This is a fixed fixture reply. No model or tool was called."
private let messageField = "Local message for mock turn"
private let folderField = "Private local session directory"

private func stopProcess(_ process: Process) {
    if process.isRunning {
        process.terminate()
        for _ in 0..<20 where process.isRunning {
            Thread.sleep(forTimeInterval: 0.1)
        }
        if process.isRunning { kill(process.processIdentifier, SIGKILL) }
    }
    process.waitUntilExit()
}

private func cleanEnvironment(_ cwd: URL) -> [String: String] {
    ["HOME": cwd.path, "TMPDIR": cwd.path, "PATH": "/usr/bin:/bin", "LANG": "en_US.UTF-8"]
}

private final class NativeHome {
    private let process: Process
    private let root: AXUIElement

    init(app: URL, cwd: URL) throws {
        let proc = Process()
        proc.executableURL = app.appendingPathComponent("Contents/MacOS/pa-desktop")
        proc.arguments = []
        proc.currentDirectoryURL = cwd
        proc.environment = cleanEnvironment(cwd)
        proc.standardOutput = FileHandle.nullDevice
        proc.standardError = FileHandle.nullDevice
        try proc.run()
        let ax = AXUIElementCreateApplication(proc.processIdentifier)
        var pid: pid_t = 0
        guard AXUIElementGetPid(ax, &pid) == .success && pid == proc.processIdentifier else {
            stopProcess(proc)
            throw ExerciseFailure.unavailable
        }
        AXUIElementSetMessagingTimeout(ax, 0.75)
        process = proc
        root = ax
    }

    func stop() { stopProcess(process) }

    private func find(_ label: String, roles: [String] = [], value: String? = nil,
                      ready: (AXUIElement) -> Bool = { _ in true }) throws -> AXUIElement {
        let deadline = Date().addingTimeInterval(10)
        while Date() < deadline && process.isRunning {
            var todo = children(root, kAXWindowsAttribute, 8).filter {
                attribute($0, kAXTitleAttribute) == windowTitle
            }
            var visited = 0
            while let node = todo.popLast(), visited < 256, Date() < deadline {
                visited += 1
                let role = attribute(node, kAXRoleAttribute) ?? ""
                if roles.isEmpty || roles.contains(role) {
                    let actual = attribute(node, kAXValueAttribute)
                    let names = [
                        attribute(node, kAXTitleAttribute),
                        attribute(node, kAXDescriptionAttribute),
                        actual
                    ]
                    if names.contains(label), value.map({ matchesEditableValue(node, actual, $0) }) ?? true, ready(node) {
                        return node
                    }
                }
                let budget = min(64, 256 - visited - todo.count)
                if budget > 0 {
                    todo.append(contentsOf: children(node, kAXChildrenAttribute, budget))
                }
            }
            Thread.sleep(forTimeInterval: 0.2)
        }
        throw ExerciseFailure.unavailable
    }

    func show(_ label: String) throws {
        _ = try find(label)
    }

    func press(_ label: String, readOnly: Bool = false) throws {
        let control = try find(label, roles: [kAXButtonRole], ready: supportsPress)
        let result = AXUIElementPerformAction(control, kAXPressAction as CFString)
        if result == .success { return }
        // Re-resolve a discarded element once only on read-only navigation.
        // Never retry an ambiguous action or repeat a storage mutation.
        if readOnly && result == .invalidUIElement {
            let fresh = try find(label, roles: [kAXButtonRole], ready: supportsPress)
            let refreshed = AXUIElementPerformAction(fresh, kAXPressAction as CFString)
            if refreshed == .success { return }
            throw ExerciseFailure.action(refreshed.rawValue)
        }
        throw ExerciseFailure.action(result.rawValue)
    }

    func fill(_ label: String, with text: String) throws {
        let control = try find(label, roles: [kAXTextFieldRole, kAXTextAreaRole], ready: { element in
            var settable = DarwinBoolean(false)
            return AXUIElementIsAttributeSettable(element, kAXValueAttribute as CFString, &settable) == .success &&
                settable.boolValue
        })
        let result = AXUIElementSetAttributeValue(control, kAXValueAttribute as CFString, text as CFString)
        guard result == .success else { throw ExerciseFailure.setter(result.rawValue) }
        try requireField(label, value: text)
    }

    func requireField(_ label: String, value: String) throws {
        _ = try find(label, roles: [kAXTextFieldRole, kAXTextAreaRole], value: value)
    }
}

// The extracted CLI is an independent read-only oracle, not the source of
// setup, edits or confirmations. Keep its output in a private scratch file
// and do not upload the file or expose the raw on-screen or stored text.
private func readCLI<T: Decodable>(_ cli: URL, cwd: URL, args: [String], decoding: T.Type) throws -> T {
    let capture = cwd.appendingPathComponent(UUID().uuidString)
    let fs = FileManager.default
    guard fs.createFile(atPath: capture.path, contents: nil, attributes: [.posixPermissions: 0o600]) else {
        throw ExerciseFailure.unavailable
    }
    defer { try? fs.removeItem(at: capture) }
    let output = try FileHandle(forWritingTo: capture)
    defer { try? output.close() }

    let proc = Process()
    proc.executableURL = cli
    proc.arguments = args
    proc.currentDirectoryURL = cwd
    proc.environment = cleanEnvironment(cwd)
    proc.standardOutput = output
    proc.standardError = FileHandle.nullDevice
    try proc.run()
    defer { stopProcess(proc) }
    let deadline = Date().addingTimeInterval(10)
    while proc.isRunning && Date() < deadline {
        Thread.sleep(forTimeInterval: 0.1)
    }
    guard !proc.isRunning, proc.terminationStatus == 0 else { throw ExerciseFailure.unavailable }
    let input = try FileHandle(forReadingFrom: capture)
    defer { try? input.close() }
    guard let bytes = try input.read(upToCount: 32769), bytes.count <= 32768 else {
        throw ExerciseFailure.mismatch
    }
    return try JSONDecoder().decode(T.self, from: bytes)
}

private func listedSession(cli: URL, cwd: URL, state: URL) throws -> String {
    let row = try readCLI(cli, cwd: cwd, args: ["sessions", "-action=list", "-state=" + state.path],
                          decoding: ListedSessions.self)
    guard row.sessions.count == 1, let picked = row.sessions.first, picked.revision == 0,
          picked.id.utf8.count == 17, picked.id.first == "s",
          picked.id.dropFirst().allSatisfy({ "0123456789abcdef".contains($0) }) else {
        throw ExerciseFailure.mismatch
    }
    return picked.id
}

private func assertSaved(cli: URL, cwd: URL, state: URL, id: String, revision: Int) throws {
    let row = try readCLI(cli, cwd: cwd, args: ["sessions", "-action=read", "-state=" + state.path, "-session-id=" + id],
                          decoding: SavedPage.self)
    guard row.session.id == id, row.session.revision == revision, row.turns.count == revision else {
        throw ExerciseFailure.mismatch
    }
    if revision == 1 {
        guard let turn = row.turns.first, turn.revision == 1,
              turn.user_text == mockText, turn.assistant_text == mockReply else {
            throw ExerciseFailure.mismatch
        }
    }
}

private func openSessions(_ app: NativeHome, state: URL, initialize: Bool) throws {
    try app.show("Offline Home")
    try app.press("Sessions", readOnly: true)
    try app.show("Home / Sessions")
    try app.fill(folderField, with: state.path)
    try app.press(initialize ? "Initialize empty private directory" : "Open local sessions")
    try app.show("Private local sessions opened.")
}

private func exercise(app: URL, cwd: URL, cli: URL, observed: Result) -> Result {
    var milestones = ["exact_offline_home_observed"]
    var revisionChecks: [Int] = []
    var step = "private fixture preparation"
    let state = cwd.appendingPathComponent("private-session", isDirectory: true)
    do {
        try FileManager.default.createDirectory(at: state, withIntermediateDirectories: false,
                                                 attributes: [.posixPermissions: 0o700])
        let first = try NativeHome(app: app, cwd: cwd)
        defer { first.stop() }
        try first.show("Offline Home")
        guard try FileManager.default.contentsOfDirectory(atPath: state.path).isEmpty else {
            throw ExerciseFailure.mismatch
        }
        step = "native session setup"
        try openSessions(first, state: state, initialize: true)
        milestones.append("explicit_private_initialization")

        step = "create and verify committed revision zero"
        try first.press("Create local session")
        try first.show("Created a local session.")
        let id = try listedSession(cli: cli, cwd: cwd, state: state)
        try first.press("Open Local " + id, readOnly: true)
        try first.show("Saved turns through revision 0")
        try assertSaved(cli: cli, cwd: cwd, state: state, id: id, revision: 0)
        revisionChecks.append(0)
        milestones.append("created_one_session_read_revision_zero")

        step = "native mock draft and independent pre-save read"
        try first.fill(messageField, with: mockText)
        try first.show("Discard local draft")
        try assertSaved(cli: cli, cwd: cwd, state: state, id: id, revision: 0)
        revisionChecks.append(0)
        milestones.append("draft_observed_without_presave_write")
        step = "native mock commit and independent read"
        try first.press("Commit mock turn")
        try first.show("Mock turn committed locally.")
        try first.show("Saved turns through revision 1")
        try assertSaved(cli: cli, cwd: cwd, state: state, id: id, revision: 1)
        revisionChecks.append(1)
        milestones.append("exact_mock_pair_committed_and_read")

        step = "enter the dirty draft in the native editor"
        try first.fill(messageField, with: dirtyText)
        // The application offers this real local action only once its
        // bound input is nonempty. It is observed, never invoked.
        step = "observe the draft-bound control before navigation"
        try first.show("Discard local draft")
        step = "ask to leave the dirty draft"
        try first.press("Home")
        step = "observe the first dirty navigation prompt"
        try first.show("Discard the unsaved draft?")
        step = "choose Keep editing"
        try first.press("Keep editing")
        step = "read the exact kept draft"
        try first.requireField(messageField, value: dirtyText)
        milestones.append("dirty_draft_keep_editing_preserved")

        step = "observe the kept draft before requesting discard"
        try first.show("Discard local draft")
        try first.press("Home")
        step = "observe the second dirty navigation prompt"
        try first.show("Discard the unsaved draft?")
        step = "choose explicit Discard draft and continue"
        try first.press("Discard draft and continue")
        step = "read revision one after explicit discard"
        try first.show("Offline Home")
        try assertSaved(cli: cli, cwd: cwd, state: state, id: id, revision: 1)
        revisionChecks.append(1)
        milestones.append("discard_returned_home_without_commit")

        step = "fresh process launch and Offline Home"
        first.stop()
        let fresh = try NativeHome(app: app, cwd: cwd)
        defer { fresh.stop() }
        try fresh.show("Offline Home")
        milestones.append("fresh_process_reached_offline_home")
        step = "fresh Sessions navigation"
        try fresh.press("Sessions", readOnly: true)
        try fresh.show("Home / Sessions")
        step = "fresh private folder input"
        try fresh.fill(folderField, with: state.path)
        step = "fresh open existing private state"
        try fresh.press("Open local sessions", readOnly: true)
        try fresh.show("Private local sessions opened.")
        milestones.append("fresh_process_opened_existing_private_state")
        step = "fresh selection of the same saved session"
        try fresh.press("Open Local " + id, readOnly: true)
        try fresh.show("Saved turns through revision 1")
        step = "fresh independent read of the same exact committed pair"
        try assertSaved(cli: cli, cwd: cwd, state: state, id: id, revision: 1)
        revisionChecks.append(1)
        milestones.append("fresh_process_reopened_same_turn")
        step = "fresh editor has zero draft characters"
        try fresh.requireField(messageField, value: "")
        milestones.append("fresh_editor_has_no_dirty_draft")
        return Result(status: "COMPLETE", reason: "Native actions and independent packaged CLI reads verified the local workflow.",
                      window: observed.window, offlineHome: observed.offlineHome, controls: observed.controls,
                      stages: milestones, verifiedRevisions: revisionChecks)
    } catch {
        let detail: String
        switch error as? ExerciseFailure {
        case .action(let code)?: detail = "native AXPress returned code " + String(code)
        case .setter(let code)?: detail = "native AXValue setter returned code " + String(code)
        case .unavailable?: detail = "required stable native view or independent read unavailable"
        default: detail = "workflow assertion or I/O did not verify"
        }
        return Result(status: "PARTIAL", reason: step + ": " + detail,
                      window: observed.window, offlineHome: observed.offlineHome, controls: observed.controls,
                      stages: milestones, verifiedRevisions: revisionChecks)
    }
}

private let result: Result
if CommandLine.arguments.count == 3 || CommandLine.arguments.count == 4 {
    let app = URL(fileURLWithPath: CommandLine.arguments[1])
    let cwd = URL(fileURLWithPath: CommandLine.arguments[2])
    let observed = probe(app: app, cwd: cwd)
    if observed.status == "OBSERVED", CommandLine.arguments.count == 4 {
        result = exercise(app: app, cwd: cwd, cli: URL(fileURLWithPath: CommandLine.arguments[3]), observed: observed)
    } else {
        result = observed
    }
} else {
    result = Result(status: "FAILED", reason: "Missing extracted app or disposable execution directory.")
}
let encoder = JSONEncoder()
encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
let evidence = try encoder.encode(result)
print(String(decoding: evidence, as: UTF8.self))
exit(result.status == "FAILED" || result.status == "PARTIAL" ? 1 : 0)
