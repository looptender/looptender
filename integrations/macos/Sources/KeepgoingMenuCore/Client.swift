import Foundation
import Darwin

private final class Capture {
    private let lock = NSLock()
    private var data = Data()
    private var bytes = 0
    private var overflow = false
    private let retain: Bool
    init(retain: Bool) { self.retain = retain }
    func append(_ chunk: Data) -> Bool {
        lock.lock(); defer { lock.unlock() }
        bytes += chunk.count
        if bytes > 1_048_576 { overflow = true; return false }
        if retain { data.append(chunk) }
        return true
    }
    func result() -> (Data, Bool) {
        lock.lock(); defer { lock.unlock() }
        return (data, overflow)
    }
}

public struct LocalClient {
    public let executable: URL
    public let directory: String?
    public let panelDirectory: String?
    public let menuVersion: String?
    public init(executable: URL, directory: String? = nil, panelDirectory: String? = nil, menuVersion: String? = LocalClient.bundleVersion()) {
        self.executable = executable
        self.directory = directory
        self.panelDirectory = panelDirectory
        self.menuVersion = menuVersion.flatMap { LocalClient.validVersion($0) ? $0 : nil }
    }

    public static func bundleVersion(_ bundle: Bundle = .main) -> String? {
        bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
    }

    public static func validVersion(_ v: String) -> Bool {
        guard let first = v.unicodeScalars.first, v.unicodeScalars.count <= 32,
              CharacterSet.alphanumerics.contains(first) else { return false }
        return v.unicodeScalars.allSatisfy { $0.isASCII && (CharacterSet.alphanumerics.contains($0) || ".+-".unicodeScalars.contains($0)) }
    }

    private static let noClientFlag = NSLock()
    private static var refusedClientFlag = Set<String>()
    static func executableIdentity(_ url: URL) -> String? {
        let url = url.resolvingSymlinksInPath()
        guard let a = try? FileManager.default.attributesOfItem(atPath: url.path),
              let size = a[.size] as? NSNumber, let modified = a[.modificationDate] as? Date else { return nil }
        return "\(url.path)|\(size)|\(modified.timeIntervalSince1970)"
    }
    private static func refusesClientFlag(_ id: String?) -> Bool {
        guard let id else { return false }
        noClientFlag.lock(); defer { noClientFlag.unlock() }
        return refusedClientFlag.contains(id)
    }
    private static func markRefusesClientFlag(_ id: String?) {
        guard let id else { return }
        noClientFlag.lock(); defer { noClientFlag.unlock() }
        refusedClientFlag.insert(id)
    }
    public func panelList() throws -> PanelList {
        let arguments = MenuBuilder.arguments(.readList)!
        let id = LocalClient.executableIdentity(executable)
        if let menuVersion, !LocalClient.refusesClientFlag(id) {
            let (data, code) = try run(arguments + ["--client", "macos-menu@" + menuVersion], timeout: 25)
            guard code == 2 && data.isEmpty else { return try Contract.panelList(data, exit: code) }
            let (again, againCode) = try run(arguments, timeout: 25)
            let list = try Contract.panelList(again, exit: againCode)
            LocalClient.markRefusesClientFlag(id)
            return list
        }
        let (data, code) = try run(arguments, timeout: 25)
        return try Contract.panelList(data, exit: code)
    }
    public func panelStatus() throws -> PanelStatus {
        var arguments = MenuBuilder.arguments(.readStatus)!
        if let panelDirectory { arguments += ["--panel-directory", panelDirectory] }
        let (data, code) = try run(arguments, registry: false)
        return try Contract.panelStatus(data, exit: code)
    }
    public func open(_ command: MenuCommand) throws {
        switch command {
        case .openStudio, .openPanel, .openAccount, .openAccountWithChanges, .openLoop, .openWork, .openLoopWithChanges, .openWorkWithChanges, .stopPanel, .notifySet, .notifyHeartbeat, .quitRecorded, .loginStart, .loginReport: break
        default: throw ClientFailure.unavailable
        }
        guard var arguments = MenuBuilder.arguments(command) else { throw ClientFailure.unavailable }
        var takesRegistry = command != .stopPanel
        var timeout: TimeInterval = 20
        switch command { case .notifySet, .notifyHeartbeat, .quitRecorded, .loginStart, .loginReport: takesRegistry = false; default: break }
        if case .quitRecorded = command {
            timeout = MenuQuit.wait
        } else if let panelDirectory {
            arguments += ["--panel-directory", panelDirectory]
        }
        let (_, code) = try run(arguments, timeout: timeout, registry: takesRegistry)
        guard code == 0 else { throw ClientFailure.unavailable }
    }
    public func review(_ action: LoopAction, key: String) throws -> ReviewReading {
        guard let arguments = MenuBuilder.arguments(.review(action, key: key)) else { throw ClientFailure.invalidResponse }
        let (data, code) = try run(arguments, timeout: 25)
        return try Contract.review(data, exit: code, action: action, key: key)
    }
    public func apply(_ command: MenuCommand, review: Review) -> ChangeResult {
        guard case .apply = command, let arguments = MenuBuilder.arguments(command) else {
            return ChangeResult(outcome: "refused", text: LocalClient.notAccepted)
        }
        do {
            let (data, code) = try run(arguments, timeout: 25)
            if let result = try? Contract.applied(data) { return result }
            if code == 2 && data.isEmpty { return ChangeResult(outcome: "refused", text: LocalClient.notAccepted) }
            return ChangeResult(outcome: "uncertain", text: Contract.text(review.lost))
        } catch ClientFailure.unavailable {
            return ChangeResult(outcome: "refused", text: LocalClient.notStarted)
        } catch {
            return ChangeResult(outcome: "uncertain", text: Contract.text(review.lost))
        }
    }
    static let notStarted = "looptender could not be started, so nothing was changed. Check the looptender executable this menu was started with."
    static let notAccepted = "looptender did not accept this request, so nothing ran and nothing was changed. The menu and looptender may be different versions."
    public func reviewAll(_ action: LoopAction) throws -> GroupReading {
        guard let arguments = MenuBuilder.arguments(.reviewAll(action)) else { throw ClientFailure.invalidResponse }
        let (data, code) = try run(arguments, timeout: 25)
        return try Contract.groupReview(data, exit: code, action: action)
    }
    public func applyAll(_ command: MenuCommand, review: GroupReview) -> ChangeResult {
        guard case .applyAll = command, let arguments = MenuBuilder.arguments(command) else {
            return ChangeResult(outcome: "refused", text: LocalClient.notAccepted)
        }
        do {
            let (data, code) = try run(arguments, timeout: 120)
            if let result = try? Contract.groupApplied(data) { return result }
            if code == 2 && data.isEmpty { return ChangeResult(outcome: "refused", text: LocalClient.notAccepted) }
            return ChangeResult(outcome: "uncertain", text: Contract.text(review.lost))
        } catch ClientFailure.unavailable {
            return ChangeResult(outcome: "refused", text: LocalClient.notStarted)
        } catch {
            return ChangeResult(outcome: "uncertain", text: Contract.text(review.lost))
        }
    }
    public func registry() throws -> [Registration] {
        let (data, code) = try run(["registry", "list", "--json"])
        return try Contract.registry(data, exit: code)
    }
    public func status(_ entry: Registration, privateText: Bool) throws -> Status {
        guard Contract.validID(entry.id) else { throw ClientFailure.invalidResponse }
        var args = ["client", "status", "--id", entry.id, "--json"]
        if privateText { args.append("--private") }
        let (data, code) = try run(args)
        return try Contract.status(data, exit: code, entry: entry)
    }

    public static func environment(_ from: [String: String], limited: Bool = MenuLimit.active) -> [String: String] {
        var env = ["PATH": "/usr/bin:/bin:/usr/sbin:/sbin"]
        for name in ["HOME", "USER", "LOGNAME", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"] {
            if let value = from[name] { env[name] = value }
        }
        return MenuLimit.mark(env, limited: limited)
    }

    private func run(_ arguments: [String], timeout: TimeInterval = 5, registry: Bool = true) throws -> (Data, Int32) {
        guard executable.isFileURL, executable.path.hasPrefix("/"),
              FileManager.default.isExecutableFile(atPath: executable.path) else { throw ClientFailure.unavailable }
        let process = Process()
        process.executableURL = executable
        process.arguments = arguments + (registry ? (directory.map { ["--directory", $0] } ?? []) : [])
        process.environment = LocalClient.environment(ProcessInfo.processInfo.environment)
        let output = Pipe(), errors = Pipe()
        process.standardOutput = output
        process.standardError = errors
        process.standardInput = FileHandle.nullDevice
        let stdout = Capture(retain: true), stderr = Capture(retain: false)
        let finished = DispatchSemaphore(value: 0)
        let drained = DispatchGroup()
        for (pipe, capture) in [(output, stdout), (errors, stderr)] {
            drained.enter()
            pipe.fileHandleForReading.readabilityHandler = { handle in
                let chunk = (try? handle.read(upToCount: 8192)) ?? Data()
                if chunk.isEmpty {
                    handle.readabilityHandler = nil
                    drained.leave()
                } else if !capture.append(chunk), process.isRunning {
                    kill(process.processIdentifier, SIGKILL)
                }
            }
        }
        defer {
            output.fileHandleForReading.readabilityHandler = nil
            errors.fileHandleForReading.readabilityHandler = nil
            try? output.fileHandleForReading.close()
            try? errors.fileHandleForReading.close()
        }
        process.terminationHandler = { _ in finished.signal() }
        do { try process.run() } catch { throw ClientFailure.unavailable }
        let deadline = DispatchTime.now() + timeout
        if finished.wait(timeout: deadline) != .success {
            if process.isRunning { kill(process.processIdentifier, SIGKILL) }
            _ = finished.wait(timeout: .now() + 1)
            _ = drained.wait(timeout: .now() + 1)
            throw ClientFailure.timedOut
        }
        guard drained.wait(timeout: deadline) == .success else { throw ClientFailure.timedOut }
        let (data, tooLarge) = stdout.result()
        guard !tooLarge, !stderr.result().1 else { throw ClientFailure.outputLimit }
        return (data, process.terminationReason == .exit ? process.terminationStatus : -1)
    }
}
