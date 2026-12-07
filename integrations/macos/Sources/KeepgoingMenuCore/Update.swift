import Foundation

public struct BuildIdentity: Equatable {
    public let path: String
    public let stamp: String
    public let label: String
    public init(path: String, stamp: String, label: String) {
        self.path = path
        self.stamp = stamp
        self.label = label
    }
    public var id: String { path + "#" + stamp }
}

public enum InstalledBuild {
    public static func identity(of path: String, fileManager: FileManager = .default) -> BuildIdentity? {
        let real = URL(fileURLWithPath: path).resolvingSymlinksInPath().path
        guard let attrs = try? fileManager.attributesOfItem(atPath: real), (attrs[.type] as? FileAttributeType) == .typeRegular else { return nil }
        let size = (attrs[.size] as? NSNumber)?.intValue ?? 0
        let time = (attrs[.modificationDate] as? Date)?.timeIntervalSince1970 ?? 0
        return BuildIdentity(path: real, stamp: "\(size)-\(Int(time))", label: label(forRealPath: real))
    }

    static func label(forRealPath real: String) -> String {
        let parts = real.split(separator: "/").map(String.init)
        if let i = parts.lastIndex(of: "builds"), i + 1 < parts.count - 1 { return parts[i + 1] }
        if let i = parts.lastIndex(where: { $0.hasSuffix(".app") }) {
            let plist = "/" + parts[0...i].joined(separator: "/") + "/Contents/Info.plist"
            if let info = NSDictionary(contentsOfFile: plist), let v = info["CFBundleShortVersionString"] as? String, !v.isEmpty { return v }
        }
        return "the installed build"
    }

    static let appNames: [(app: String, program: String)] = [("LooptenderMenu.app", "LooptenderMenu"), ("KeepgoingMenu.app", "KeepgoingMenu")]

    static func alternatives(_ rest: String) -> [String] {
        let parts = rest.split(separator: "/").map(String.init)
        guard let i = parts.firstIndex(where: { $0.hasSuffix(".app") }), parts.count == i + 4, parts[i + 1] == "Contents", parts[i + 2] == "MacOS",
              appNames.contains(where: { $0.app == parts[i] }) else { return [rest] }
        return [rest] + appNames.filter { $0.app != parts[i] }.map { (parts[..<i] + [$0.app, "Contents", "MacOS", $0.program]).joined(separator: "/") }
    }

    public enum State: Equatable {
        case same
        case newer(BuildIdentity)
        case noMenu(label: String)
    }

    public static func state(launchPath: String, running: BuildIdentity, fileManager: FileManager = .default) -> State {
        if let found = current(launchPath: launchPath, running: running, fileManager: fileManager) { return .newer(found) }
        let parts = running.path.split(separator: "/").map(String.init)
        guard let i = parts.lastIndex(of: "builds"), i + 2 < parts.count else { return .same }
        let root = "/" + parts[0..<i].joined(separator: "/")
        let link = root == "/" ? "/current" : root + "/current"
        let target = URL(fileURLWithPath: link).resolvingSymlinksInPath().path
        let mine = "/" + parts[0...(i + 1)].joined(separator: "/")
        var isDir: ObjCBool = false
        guard target != mine, fileManager.fileExists(atPath: target, isDirectory: &isDir), isDir.boolValue else { return .same }
        let rest = parts[(i + 2)...].joined(separator: "/")
        guard alternatives(rest).allSatisfy({ identity(of: target + "/" + $0, fileManager: fileManager) == nil }) else { return .same }
        return .noMenu(label: label(forRealPath: target + "/" + rest))
    }

    public static func current(launchPath: String, running: BuildIdentity, fileManager: FileManager = .default) -> BuildIdentity? {
        var candidates: [String] = [launchPath]
        let parts = running.path.split(separator: "/").map(String.init)
        if let i = parts.lastIndex(of: "builds"), i + 2 < parts.count {
            let root = "/" + parts[0..<i].joined(separator: "/")
            let rest = parts[(i + 2)...].joined(separator: "/")
            let link = root == "/" ? "/current" : root + "/current"
            let target = URL(fileURLWithPath: link).resolvingSymlinksInPath().path
            candidates += alternatives(rest).map { target + "/" + $0 }
        }
        for candidate in candidates {
            if let found = identity(of: candidate, fileManager: fileManager), found.id != running.id { return found }
        }
        return nil
    }
}

public protocol UpdateStore: AnyObject {
    func string(forKey key: String) -> String?
    func set(_ value: String?, forKey key: String)
}

public struct RelaunchFailure: Error, Equatable {
    public let reason: String
    public init(_ reason: String) { self.reason = reason }
}

public enum UpdateStep: Equatable {
    case nothing
    case offer(label: String, notify: Bool)
    case relaunch(label: String)
}

public final class MenuUpdater {
    static let autoKey = "updateAutomatically"
    static let notifiedKey = "updateNotifiedBuild"
    static let attemptsKey = "updateAttempts"
    static let relaunchedKey = "updateRelaunchedTo"
    static let toldKey = "updateToldGaps"
    static let oldPIDKey = "updateOldPID"
    public static let maxAttemptsPerHour = 3

    public let running: BuildIdentity
    private let store: UpdateStore
    public private(set) var lastFailure: String?

    public init(running: BuildIdentity, store: UpdateStore) {
        self.running = running
        self.store = store
    }

    public var automatic: Bool {
        get { store.string(forKey: Self.autoKey) != "off" }
        set { store.set(newValue ? nil : "off", forKey: Self.autoKey) }
    }

    private struct Attempt: Codable { let id: String; let at: TimeInterval }
    private func attempts(now: Date) -> [Attempt] {
        guard let raw = store.string(forKey: Self.attemptsKey), let list = try? JSONDecoder().decode([Attempt].self, from: Data(raw.utf8)) else { return [] }
        return list
    }
    private func save(_ list: [Attempt]) {
        let data = try? JSONEncoder().encode(list)
        store.set(list.isEmpty ? nil : data.flatMap { String(data: $0, encoding: .utf8) }, forKey: Self.attemptsKey)
    }
    private func mayAttempt(_ installed: BuildIdentity, now: Date) -> Bool {
        let list = attempts(now: now)
        return !list.contains { $0.id == installed.id } && list.filter { now.timeIntervalSince1970 - $0.at < 3600 }.count < Self.maxAttemptsPerHour
    }

    public func step(installed: BuildIdentity?, menuOpen: Bool, controlInFlight: Bool, now: Date = Date()) -> UpdateStep {
        guard let installed, installed.id != running.id else { return .nothing }
        if automatic, mayAttempt(installed, now: now) {
            if menuOpen || controlInFlight { return .offer(label: installed.label, notify: false) }
            return .relaunch(label: installed.label)
        }
        let notify = store.string(forKey: Self.notifiedKey) != installed.id
        if notify { store.set(installed.id, forKey: Self.notifiedKey) }
        return .offer(label: installed.label, notify: notify)
    }

    public func beginAttempt(_ installed: BuildIdentity, now: Date = Date()) -> Bool {
        guard mayAttempt(installed, now: now) else { return false }
        save(attempts(now: now).filter { now.timeIntervalSince1970 - $0.at < 3600 } + [Attempt(id: installed.id, at: now.timeIntervalSince1970)])
        store.set(installed.id, forKey: Self.relaunchedKey)
        return true
    }

    public func postponeAttempt(_ installed: BuildIdentity) {
        save(attempts(now: Date()).filter { $0.id != installed.id })
        store.set(nil, forKey: Self.relaunchedKey)
    }

    public func relaunchByRequest(installed: BuildIdentity) {
        store.set(nil, forKey: Self.relaunchedKey)
    }

    public func attemptFailed(_ failure: RelaunchFailure) {
        lastFailure = failure.reason
        store.set(nil, forKey: Self.relaunchedKey)
    }

    public struct PendingUpdate: Equatable {
        public let text: String
        public let oldPID: Int32?
    }
    public func pendingUpdate() -> PendingUpdate? {
        guard store.string(forKey: Self.relaunchedKey) == running.id else { return nil }
        return PendingUpdate(text: "looptender menu updated to \(running.label)", oldPID: store.string(forKey: Self.oldPIDKey).flatMap { Int32($0) })
    }
    public func finishUpdate() {
        store.set(nil, forKey: Self.relaunchedKey)
        store.set(nil, forKey: Self.oldPIDKey)
    }
    public func handOverPID(_ pid: Int32?) { store.set(pid.map(String.init), forKey: Self.oldPIDKey) }

    public static func availableNotice(_ label: String) -> String { "looptender menu: update available (\(label))" }

    public func handOverTold(_ told: String?) { store.set(told, forKey: Self.toldKey) }
    public func takeTold() -> String? {
        defer { store.set(nil, forKey: Self.toldKey) }
        return store.string(forKey: Self.toldKey)
    }
}

public final class BusyCounter {
    private var open: Set<Int> = []
    private var next = 0
    public init() {}
    public func begin() -> Int {
        next += 1
        open.insert(next)
        return next
    }
    public func end(_ token: Int) { open.remove(token) }
    public var count: Int { open.count }
    public func isBusy(menuOpen: Bool) -> Bool { menuOpen || !open.isEmpty }
}

public enum RelaunchGate {
    public static let busyMessage = "Finish or cancel the open action first; the menu will not quit under it."

    public enum Start: Equatable { case go, busy, changed }
    public static func beforeStart(busy: Bool, checked: BuildIdentity, now: BuildIdentity?) -> Start {
        if busy { return .busy }
        return now?.id == checked.id ? .go : .changed
    }

    public enum Quit: Equatable { case quit, abort, failed(String) }
    public static func beforeQuit(busy: Bool, newMenuRunning: Bool, exitStatus: Int32) -> Quit {
        if !newMenuRunning { return .failed("the new menu exited at once (status \(exitStatus))") }
        return busy ? .abort : .quit
    }
}

public enum RelaunchCheck {
    public static func verify(_ build: BuildIdentity, runningPath: String, fileManager: FileManager = .default, verifySignature: (String) -> String?) -> RelaunchFailure? {
        guard fileManager.isExecutableFile(atPath: build.path) else { return RelaunchFailure("the new menu program is missing or not runnable") }
        let parts = build.path.split(separator: "/").map(String.init)
        if let i = parts.lastIndex(where: { $0.hasSuffix(".app") }) {
            let bundle = "/" + parts[0...i].joined(separator: "/")
            guard let info = NSDictionary(contentsOfFile: bundle + "/Contents/Info.plist") else { return RelaunchFailure("the new app has no readable Info.plist") }
            if let exec = info["CFBundleExecutable"] as? String, exec != parts.last { return RelaunchFailure("the new app's Info.plist names a different program") }
            let runParts = runningPath.split(separator: "/").map(String.init)
            if let j = runParts.lastIndex(where: { $0.hasSuffix(".app") }),
               let mine = NSDictionary(contentsOfFile: "/" + runParts[0...j].joined(separator: "/") + "/Contents/Info.plist"),
               let a = mine["CFBundleIdentifier"] as? String, let b = info["CFBundleIdentifier"] as? String, a != b {
                return RelaunchFailure("the new app has a different bundle identifier")
            }
            if let why = verifySignature(bundle) { return RelaunchFailure("the new app's signature does not verify: \(why)") }
        }
        return nil
    }
}
