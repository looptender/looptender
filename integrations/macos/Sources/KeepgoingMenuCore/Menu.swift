import Foundation

public struct PanelLoop: Decodable, Equatable {
    public let key: String
    public let name: String
    public let state: String
    public let phrase: String
    public let needsYou: Bool
    public let noProgress: String?
    public var can: [String]? = nil
    public let overdueSince: String?
    public var recordedBuild: String? = nil
    public var buildDiffers: Bool? = nil
    public var provider: String? = nil
    public var model: String? = nil
    public var buildFreshness: PanelFreshness? = nil
    public var naming: PanelNaming? = nil
    public var archived: PanelArchived? = nil
    public var checkedAt: String? = nil
    public var activityAt: String? = nil
    public var reason: String? = nil
    public var waiting: PanelWaiting? = nil

    public var superseded: Bool? = nil
    public var observed: Bool? = nil
    public var observedWakes: Bool? = nil
    public var inactive: Bool? = nil
    public var lanesRunning: Int? = nil

    public init(key: String, name: String, state: String, phrase: String, needsYou: Bool, noProgress: String? = nil, can: [String]? = nil, overdueSince: String? = nil, recordedBuild: String? = nil, buildDiffers: Bool? = nil, provider: String? = nil, model: String? = nil, buildFreshness: PanelFreshness? = nil, naming: PanelNaming? = nil, archived: PanelArchived? = nil, checkedAt: String? = nil, reason: String? = nil, waiting: PanelWaiting? = nil, superseded: Bool? = nil, observed: Bool? = nil, observedWakes: Bool? = nil, inactive: Bool? = nil, activityAt: String? = nil, lanesRunning: Int? = nil) {
        self.lanesRunning = lanesRunning
        self.observed = observed
        self.observedWakes = observedWakes
        self.inactive = inactive
        self.activityAt = activityAt
        self.superseded = superseded
        self.waiting = waiting
        self.naming = naming
        self.archived = archived
        self.checkedAt = checkedAt
        self.reason = reason
        self.buildFreshness = buildFreshness
        self.key = key
        self.name = name
        self.state = state
        self.phrase = phrase
        self.needsYou = needsYou
        self.noProgress = noProgress
        self.can = can
        self.overdueSince = overdueSince
        self.recordedBuild = recordedBuild
        self.buildDiffers = buildDiffers
        self.provider = provider
        self.model = model
    }
}

public struct PanelNaming: Decodable, Equatable {
    public let displayName: String
    public var shortName: String? = nil
    public init(displayName: String, shortName: String? = nil) { self.displayName = displayName; self.shortName = shortName }
}

public struct PanelWaiting: Decodable, Equatable {
    public let kind: String
    public var by: String? = nil
    public init(kind: String, by: String? = nil) { self.kind = kind; self.by = by }
}

public struct PanelArchived: Decodable, Equatable {
    public var at: String? = nil
    public init(at: String? = nil) { self.at = at }
}

public struct PanelFreshness: Decodable, Equatable {
    public let state: String
    public let text: String
    public var detail: String? = nil
    public var action: String? = nil
    public var command: String? = nil

    public init(state: String, text: String, detail: String? = nil, action: String? = nil, command: String? = nil) {
        self.state = state
        self.text = text
        self.detail = detail
        self.action = action
        self.command = command
    }
}

public struct PanelFreshnessSummary: Decodable, Equatable {
    public let text: String
    public init(text: String) { self.text = text }
}

public struct PanelList: Decodable, Equatable {
    public var accountQuotas: AccountQuotaList? = nil
    let schemaVersion: Int
    public let registry: String
    public let complete: Bool
    public let allClear: Bool
    public let needsYou: Int
    public let unread: Int
    public let omitted: Int
    public let loops: [PanelLoop]
    public var canAll: [String]? = nil
    public var installedBuild: String? = nil
    public var notices: [PanelNotice]? = nil
    public var notify: PanelNotify? = nil
    public var menuLogin: MenuLogin? = nil
    public var buildFreshness: PanelFreshnessSummary? = nil
    public var inactive: Int? = nil
}

public struct PanelStatus: Decodable, Equatable {
    let schemaVersion: Int
    public let running: Bool
    public let idleRemainingSeconds: Int?
    public var changesAllowed: Bool? = nil
    public var mode: String? = nil
    public var runningInFullMode: Bool { running && mode == "all" }
    public var requiresManagementRestart: Bool { running && !runningInFullMode }
    public var exposure: String? = nil
}

public enum ReadSchedule {
    public static let normal: TimeInterval = 60
    public static let afterFailures: TimeInterval = 300
    public static let failuresBeforeSlowing = 3
    public static func interval(consecutiveFailures: Int, lowPower: Bool) -> TimeInterval? {
        if lowPower { return nil }
        return consecutiveFailures >= failuresBeforeSlowing ? afterFailures : normal
    }
}

extension Contract {
    public static func panelStatus(_ data: Data, exit: Int32) throws -> PanelStatus {
        guard exit == 0, data.count <= 4096 else { throw ClientFailure.unavailable }
        guard let result = try? JSONDecoder().decode(PanelStatus.self, from: data) else { throw ClientFailure.invalidResponse }
        guard result.schemaVersion == 1 else { throw ClientFailure.unsupported }
        guard (result.idleRemainingSeconds ?? 0) >= 0 else { throw ClientFailure.invalidResponse }
        if let exposure = result.exposure, panelAuthority(exposure) == nil { throw ClientFailure.invalidResponse }
        return result
    }

    static func validKey(_ key: String) -> Bool {
        key.range(of: "^l[0-9a-f]{12}$", options: .regularExpression) != nil
    }

    public static func panelList(_ data: Data, exit: Int32) throws -> PanelList {
        guard data.count <= 1_048_576 else { throw ClientFailure.outputLimit }
        let result: PanelList
        do {
            try QuotaJSON.validateProvenanceKeys(data)
            result = try JSONDecoder().decode(PanelList.self, from: data)
        }
        catch { throw ClientFailure.invalidResponse }
        guard result.schemaVersion == 1 else { throw ClientFailure.unsupported }
        guard (result.registry == "available" && exit == 0) || (result.registry == "unavailable" && exit == 1),
              result.loops.count <= 128, result.needsYou >= 0, result.unread >= 0, result.unread <= result.needsYou, result.omitted >= 0,
              Set(result.loops.map(\.key)).count == result.loops.count,
              (result.accountQuotas == nil || validQuotas(result.accountQuotas!)),
              result.loops.allSatisfy({ validKey($0.key) && !text($0.name).isEmpty && !text($0.phrase).isEmpty }) else {
            throw ClientFailure.invalidResponse
        }
        return result
    }
}

public enum MenuCommand: Equatable {
    case readList
    case readStatus
    case openStudio
    case openPanel
    case openAccount(id: String)
    case connectAccount(id: String)
    case openAccountWithChanges(id: String)
    case openLoop(key: String)
    case openWork(key: String)
    case openLoopWithChanges(key: String)
    case openWorkWithChanges(key: String)
    case stopPanel
    case toggleNoticeKind(String)
    case notifySet(kind: String, on: Bool)
    case notifyHeartbeat(notifying: Bool, pid: Int32)
    case quitRecorded(pid: Int32)
    case relaunchMenu
    case toggleAutoUpdate
    case loginStart(LoginChoice)
    case loginReport(LoginReport)
    case review(LoopAction, key: String)
    case apply(LoopAction, key: String, expect: String, lanes: Bool, immediately: Bool, dropQueued: Bool = false)
    case reviewAll(LoopAction)
    case applyAll(LoopAction, expects: [LoopExpect], lanes: Bool = false)
    case quit

    public func fullManagementOpening(launchWarning: String?) -> MenuCommand? {
        guard launchWarning == nil else { return nil }
        switch self {
        case .openStudio, .openPanel: return .openStudio
        case .openLoop(let key): return .openLoopWithChanges(key: key)
        case .openWork(let key): return .openWorkWithChanges(key: key)
        case .openAccount(let id): return .openAccountWithChanges(id: id)
        default: return nil
        }
    }
}

public enum Tone: Equatable {
    case supervising
    case needsYou
    case limit
    case failing
    case quiet
}

public struct MenuRow: Equatable {
    public enum Kind: Equatable { case action, loop, status, separator }
    public let kind: Kind
    public let title: String
    public let detail: String
    public let symbol: String
    public let accessibilityLabel: String
    public let accessibilityHelp: String
    public let toolTip: String
    public let command: MenuCommand?
    public var submenu: [MenuRow] = []
    public var tone: Tone = .quiet
    public var semanticID: String? = nil
    public var indentation: Int = 0
    public var isEnabled: Bool { command != nil || !submenu.isEmpty }
}

public struct MenuModel: Equatable {
    public let rows: [MenuRow]
    public let badge: String
    public let iconAccessibilityLabel: String
}

public enum MenuReading: Equatable {
    case notRead
    case reading
    case read(PanelList, at: Date)
    case unsupported
    case unavailable
}

public struct NoticeView: Equatable {
    public let recent: [RecentNotice]
    public let on: [String: Bool]
    public init(recent: [RecentNotice], on: [String: Bool]) { self.recent = recent; self.on = on }
}

public struct UpdateOffer: Equatable {
    public let availableLabel: String?
    public let automatic: Bool
    public let failure: String?
    public let noMenuLabel: String?
    public init(availableLabel: String?, automatic: Bool, failure: String? = nil, noMenuLabel: String? = nil) {
        self.availableLabel = availableLabel
        self.automatic = automatic
        self.failure = failure
        self.noMenuLabel = noMenuLabel
    }
}

public enum MenuBuilder {
    static let maxName = 32
    static let maxPhrase = 40
    static let maxLoops = 25

    static let symbols: [String: String] = [
        "waiting_for_you": "exclamationmark.circle.fill", "unknown": "questionmark.circle", "checks_failing": "exclamationmark.triangle",
        "not_checked_recently": "questionmark.circle", "waiting_on_limit": "hourglass", "supervising": "circle.inset.filled",
        "outside_hours": "moon", "paused": "pause.circle", "off": "circle", "stopped": "stop.circle", "finished": "checkmark.circle",
    ]

    public static let tones: [String: Tone] = [
        "waiting_for_you": .needsYou, "unknown": .quiet, "checks_failing": .failing,
        "not_checked_recently": .quiet, "waiting_on_limit": .limit, "supervising": .supervising,
        "outside_hours": .quiet, "paused": .quiet, "off": .quiet, "stopped": .quiet, "finished": .quiet,
    ]

    static func shortened(_ text: String, to limit: Int) -> String {
        let characters = Array(text)
        guard characters.count > limit, limit > 1 else { return text }
        return String(characters.prefix(limit - 1)).trimmingCharacters(in: .whitespaces) + "…"
    }

    static func age(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        if s < 60 { return "Read just now" }
        if s < 3600 { return "Read \(s / 60) min ago" }
        if s < 86_400 { return "Read \(s / 3600) h ago" }
        return "Read more than a day ago"
    }

    static func needsLine(held: Int, unread: Int) -> String? {
        var parts: [String] = []
        if held > 0 { parts.append(held == 1 ? "1 loop needs you" : "\(held) loops need you") }
        if unread > 0 {
            parts.append(parts.isEmpty ? (unread == 1 ? "1 loop can't be read" : "\(unread) loops can't be read") : "\(unread) can't be read")
        }
        return parts.isEmpty ? nil : parts.joined(separator: ", ")
    }

    static func action(_ title: String, _ command: MenuCommand, symbol: String, help: String, detail: String = "", tone: Tone = .quiet) -> MenuRow {
        MenuRow(kind: .action, title: title, detail: detail, symbol: symbol, accessibilityLabel: detail.isEmpty ? title : title + ", " + detail,
                accessibilityHelp: help, toolTip: "", command: command, tone: tone)
    }
    static let separator = MenuRow(kind: .separator, title: "", detail: "", symbol: "", accessibilityLabel: "", accessibilityHelp: "", toolTip: "", command: nil)
    static func status(_ text: String) -> MenuRow {
        MenuRow(kind: .status, title: text, detail: "", symbol: "", accessibilityLabel: text, accessibilityHelp: "", toolTip: "", command: nil)
    }

    static func noticeRows(_ view: NoticeView, now: Date, limited: Bool = MenuLimit.active) -> [MenuRow] {
        var rows: [MenuRow] = []
        if !view.recent.isEmpty {
            let items = view.recent.prefix(NoticeTracker.maxRecent).map { r in status(r.text + " · " + age(now.timeIntervalSince(r.at)).replacingOccurrences(of: "Read ", with: "")) }
            rows.append(MenuRow(kind: .action, title: "Recent", detail: "", symbol: "clock", accessibilityLabel: "Recent", accessibilityHelp: "Shows the last events.", toolTip: "", command: nil, submenu: items))
        }
        let toggles = NoticeKinds.all.map { entry -> MenuRow in
            let on = view.on[entry.kind] ?? false
            if limited { return status(entry.label + " · " + (on ? "on" : "off")) }
            return action(entry.label, .toggleNoticeKind(entry.kind), symbol: on ? "checkmark.circle" : "circle",
                          help: "Turns the notification for this on or off. It is still listed under Recent.", detail: on ? "on" : "off")
        }
        let parent = MenuRow(kind: .action, title: "Notify me when…", detail: "", symbol: "bell", accessibilityLabel: "Notify me when",
                             accessibilityHelp: "Chooses which events are pushed as notifications.", toolTip: "", command: nil, submenu: toggles)
        rows.append(parent)
        return rows
    }

    static func updateRows(_ update: UpdateOffer) -> [MenuRow] {
        var rows: [MenuRow] = []
        if let label = update.availableLabel.map(Contract.text) {
            rows.append(action("Update available: relaunch to use \(label)", .relaunchMenu, symbol: "arrow.down.circle",
                               help: "Starts the installed build of this menu and quits this one. Your loops are not affected, and Start at login moves to the new build."))
            if let why = update.failure.map(Contract.text), !why.isEmpty { rows.append(status("The last automatic relaunch did not happen: " + why + ".")) }
        }
        if let label = update.noMenuLabel.map(Contract.text), !label.isEmpty, update.availableLabel == nil {
            rows.append(status("The installed build (" + label + ") has no menu app, so this menu cannot update to it."))
        }
        rows.append(action("Update the menu automatically", .toggleAutoUpdate, symbol: update.automatic ? "checkmark.circle" : "circle",
                           help: "When on, the menu relaunches itself from the installed build while it is closed and no change is being made. Turning it on does not relaunch under an open menu; it happens once the menu is closed.", detail: update.automatic ? "on" : "off"))
        return rows
    }

    static func stopsIn(_ seconds: Int?) -> String {
        guard let seconds else { return "running" }
        if seconds < 60 { return "stops by itself in under a minute" }
        if seconds < 5400 { return "stops by itself in \(seconds / 60) min" }
        return "stops by itself in \(seconds / 3600) h"
    }

    public static func launchEnvironmentWarning(_ environment: [String: String], arguments: [String] = []) -> String? {
        MenuLimit.limited(arguments: arguments, environment: environment) ? MenuLimit.firstLine : nil
    }

    public static func build(_ reading: MenuReading, now: Date, notice: String? = nil, refreshing: Bool = false, panel: PanelStatus? = nil, update: UpdateOffer? = nil, notices: NoticeView? = nil, buildStamp: MenuBuildStamp? = nil, launchWarning: String? = nil, login: LoginView? = nil) -> MenuModel {
        var rows = [action("Open Studio", .openStudio, symbol: "macwindow", help: "Opens Looptender Studio in your browser: what needs you, loops, lanes and accounts, with full management. Asks before it replaces a running panel with less access. Each change goes through its own review.")]
        if let launchWarning, !launchWarning.isEmpty { rows += [status(launchWarning), status(MenuLimit.liftHint)] }
        if let login { rows.append(contentsOf: LoginStart.setupRows(login)) }
        if let buildStamp { rows.append(contentsOf: identityRows(buildStamp, reading: reading, update: update)) }
        var badge = ""
        var iconLabel = "looptender"
        var line: String
        switch reading {
        case .notRead:
            line = "Not read yet"
        case .reading:
            line = "Reading…"
        case .unsupported:
            line = "The menu and looptender are different versions. Use Studio."
            badge = "?"
            iconLabel = "looptender, can't be read"
        case .unavailable:
            line = "Can't reach looptender. Run keepgoing doctor."
            badge = "?"
            iconLabel = "looptender, can't be read"
        case .read(let list, let at):
            let stale = list.loops.filter { $0.needsYou && group($0) == .other }.count
            let held = max(0, list.needsYou - list.unread - stale)
            if let needs = needsLine(held: held, unread: list.unread) {
                rows.append(action(needs, .openStudio, symbol: held > 0 ? "exclamationmark.circle.fill" : "questionmark.circle", help: "Opens Studio on what needs you.", tone: held > 0 ? .needsYou : .quiet))
                let count = max(0, list.needsYou - stale)
                badge = count > 99 ? "99+" : String(count)
                iconLabel = "looptender, " + needs
            } else if !list.allClear && !(stale > 0 && list.needsYou == stale && list.complete && list.omitted == 0 && list.registry == "available") {
                badge = "?"
                iconLabel = list.registry == "available" ? "looptender, not every loop was read" : "looptender, the list of loops can't be read"
            }
            let installed = list.installedBuild.map(Contract.text)
            let ordered = loopsByActivity(list.loops, now: now)
            let groups: [(String, [PanelLoop])] = [("Needs you", ordered.filter { group($0) == .needsYou }), ("Working", ordered.filter { group($0) == .working })]
            let others = ordered.filter { group($0) == .other }
            let listedLoops = groups.flatMap { $0.1.prefix(maxLoops) } + others.prefix(maxLoops * 2)
            let names = disambiguatedTitles(listedLoops)
            if let quota = list.accountQuotas {
                let all = quotaRows(quota, now: now)
                let matter = accountsThatMatter(quota, now: now)
                if !matter.isEmpty || !all.isEmpty {
                    rows.append(separator)
                    rows.append(contentsOf: matter)
                    rows.append(MenuRow(kind: .action, title: "Accounts", detail: "", symbol: "person.2", accessibilityLabel: "Accounts",
                                        accessibilityHelp: "Shows saved quota for the selected accounts.", toolTip: "", command: nil, submenu: all))
                }
            }
            let behind = notOnInstalledCount(list.loops)
            if behind > 0 { rows.append(status(behind == 1 ? "1 supervisor not on the installed build" : "\(behind) supervisors not on the installed build")) }
            if !list.loops.isEmpty { rows.append(separator) }
            for (title, loops) in groups where !loops.isEmpty {
                rows.append(status(title))
                for loop in loops.prefix(maxLoops) {
                    rows.append(loopRow(loop, title: names[loop.key], installed: installed, now: now))
                    if let lanes = lanesRow(loop) { rows.append(lanes) }
                }
            }
            if !others.isEmpty {
                rows.append(MenuRow(kind: .action, title: "Other loops (\(others.count))", detail: "", symbol: "tray.full", accessibilityLabel: "Other loops, \(others.count)",
                                    accessibilityHelp: "Shows paused, off, stopped, finished and archived loops.", toolTip: "", command: nil,
                                    submenu: others.prefix(maxLoops * 2).map { loopRow($0, title: names[$0.key], installed: installed, now: now) }))
            }
            if list.canAll?.contains("pause") == true {
                rows.append(separator)
                rows.append(action("Pause All Loops…", .reviewAll(.pause), symbol: "pause.circle",
                                   help: "Shows which loops pausing every loop changes, then asks you to confirm."))
            }
            if list.canAll?.contains("stop") == true {
                rows.append(action("Stop All Loops…", .reviewAll(.stop), symbol: "stop.circle",
                                   help: "Shows which loops stopping every loop changes, then asks you to confirm."))
            }
            let total = list.loops.count + list.omitted
            if total > listedLoops.count {
                rows.append(action("All \(total) Loops in Studio", .openStudio, symbol: "ellipsis.circle", help: "Opens Studio, which lists every loop."))
            }
            var facts: [String] = []
            if list.registry != "available" {
                facts.append("The list of loops could not be read.")
            } else if list.loops.isEmpty {
                facts.append("No loops are registered.")
            } else if !list.complete {
                facts.append("Not every loop was read.")
            }
            let read = age(now.timeIntervalSince(at))
            line = facts.isEmpty ? read : (facts + [read + "."]).joined(separator: " ")
            if let installed = list.installedBuild.map(Contract.text), !installed.isEmpty { line += " · looptender " + installed }
        }
        rows.append(separator)
        if let panel, panel.running {
            rows.append(action("Stop the Panel Page", .stopPanel, symbol: "xmark.circle", help: "Stops the panel's background process. Your loops keep running.", detail: stopsIn(panel.idleRemainingSeconds)))
        }
        if let notices { rows.append(contentsOf: noticeRows(notices, now: now)) }
        if let login { rows.append(contentsOf: LoginStart.switchRows(login)) }
        if let update { rows.append(contentsOf: updateRows(update)) }
        rows.append(action("Quit looptender Menu", .quit, symbol: "power", help: "Quits this menu. Supervision keeps running."))
        rows.append(separator)
        rows.append(status(notice ?? (refreshing ? "Reading…" : line)))
        return MenuModel(rows: rows, badge: badge, iconAccessibilityLabel: iconLabel)
    }

    static func lanesRow(_ loop: PanelLoop) -> MenuRow? {
        guard let n = loop.lanesRunning, n > 0, n <= 999 else { return nil }
        let title = n == 1 ? "1 lane running" : "\(n) lanes running"
        var row = MenuRow(kind: .action, title: title, detail: "", symbol: "arrow.triangle.branch", accessibilityLabel: displayName(loop) + ", " + title,
                          accessibilityHelp: "Opens Studio's Work page on this loop and its lanes.", toolTip: "", command: .openWork(key: loop.key))
        row.indentation = 1
        return row
    }

    static func targetText(_ loop: PanelLoop) -> String {
        guard let provider = loop.provider.map(Contract.text), !provider.isEmpty else { return "" }
        guard let model = loop.model.map(Contract.text), !model.isEmpty else { return provider }
        return provider + " " + model
    }

    static func buildText(_ loop: PanelLoop, installed: String?) -> String {
        guard let running = loop.recordedBuild.map(Contract.text), !running.isEmpty else { return "" }
        if loop.buildDiffers == true, let installed = installed.map(Contract.text), !installed.isEmpty {
            return "last check ran \(running) · installed \(installed)"
        }
        return running
    }

    static func freshnessMark(_ loop: PanelLoop) -> String {
        guard let f = loop.buildFreshness, f.state != "current" else { return "" }
        return Contract.text(f.text)
    }

    static func freshnessRows(_ loop: PanelLoop) -> [MenuRow] {
        guard let f = loop.buildFreshness, f.state != "current" else { return [] }
        var rows: [MenuRow] = []
        if let detail = f.detail.map(Contract.text), !detail.isEmpty { rows.append(status(detail)) }
        if let action = f.action.map(Contract.text), !action.isEmpty { rows.append(status(action)) }
        if let command = f.command.map(Contract.text), !command.isEmpty { rows.append(status("Run: " + command)) }
        return rows.isEmpty ? [] : [separator] + rows
    }

    static func loopChoices(_ loop: PanelLoop, limited: Bool = MenuLimit.active) -> [MenuRow] {
        let rows = [action("Open in Studio", .openLoop(key: loop.key), symbol: "macwindow", help: "Opens this loop in Studio.")]
        let can = Set(loop.can ?? [])
        let obs = loop.observed == true
        var changes: [MenuRow] = []
        if can.contains("pause") {
            changes.append(action(obs ? "Pause checking…" : "Pause…", .review(.pause, key: loop.key), symbol: "pause.circle",
                                  help: obs ? "Shows what pausing checking does, then asks you to confirm." : "Shows what pausing does, then asks you to confirm."))
        }
        if can.contains("resume"), !limited {
            changes.append(action(obs ? "Resume checking…" : "Resume…", .review(.resume, key: loop.key), symbol: "play.circle",
                                  help: obs ? "Shows what resuming checking clears, then asks you to confirm." : "Shows what resuming clears, then asks you to confirm."))
        }
        if !obs && can.contains("stop") {
            changes.append(action("Stop…", .review(.stop, key: loop.key), symbol: "stop.circle", help: "Shows what stopping does, then asks you to confirm."))
        }
        if !isArchived(loop) && can.contains("archive") {
            changes.append(action("Archive…", .review(.archive, key: loop.key), symbol: "archivebox", help: "Shows what archiving does without deleting files, then asks you to confirm."))
        }
        if isArchived(loop) && can.contains("unarchive") {
            changes.append(action("Unarchive…", .review(.unarchive, key: loop.key), symbol: "tray.and.arrow.up", help: "Shows what unarchiving does without resuming, then asks you to confirm."))
        }
        return changes.isEmpty ? rows : rows + [separator] + changes
    }

    public static func arguments(_ command: MenuCommand) -> [String]? {
        switch command {
        case .readList: return ["panel", "list", "--json"]
        case .readStatus: return ["panel", "status", "--json"]
        case .openStudio: return ["panel", "--allow-changes", "--studio"]
        case .openPanel: return ["panel"]
        case .openAccountWithChanges(let id): return id.count == 32 && id.allSatisfy { "0123456789abcdef".contains($0) } ? ["panel", "--allow-changes", "--studio", "--account", id] : nil
        case .connectAccount(let id): return id.count == 32 && id.allSatisfy { "0123456789abcdef".contains($0) } ? ["panel", "--studio", "--account", id] : nil
        case .openAccount(let id): return id.count == 32 && id.allSatisfy { "0123456789abcdef".contains($0) } ? ["panel", "--account", id] : nil
        case .openLoop(let key): return Contract.validKey(key) ? ["panel", "--loop", key] : nil
        case .openWork(let key): return Contract.validKey(key) ? ["panel", "--loop", key, "--work"] : nil
        case .openLoopWithChanges(let key): return Contract.validKey(key) ? ["panel", "--allow-changes", "--studio", "--loop", key] : nil
        case .openWorkWithChanges(let key): return Contract.validKey(key) ? ["panel", "--allow-changes", "--studio", "--loop", key, "--work"] : nil
        case .stopPanel: return ["panel", "stop"]
        case .review(let action, let key): return Contract.validKey(key) ? ["client", "review", action.rawValue, "--loop", key, "--json"] : nil
        case .apply(let action, let key, let expect, let lanes, let immediately, let dropQueued):
            guard Contract.validKey(key), Contract.validExpect(expect), action == .stop || (!lanes && !immediately && !dropQueued), !dropQueued || lanes else { return nil }
            return ["client", "apply", action.rawValue, "--loop", key, "--expect", expect] + (lanes ? ["--lanes"] : []) + (immediately ? ["--immediately"] : [])
                + (dropQueued ? ["--drop-queued"] : []) + ["--json"]
        case .reviewAll(let action): return (action == .pause || action == .stop) ? ["client", "review", action.rawValue, "--all", "--json"] : nil
        case .applyAll(let action, let expects, let lanes):
            let keys = expects.map(\.key)
            guard (action == .pause || action == .stop), !lanes || action == .stop, (1...128).contains(expects.count), Set(keys).count == keys.count,
                  expects.allSatisfy({ Contract.validKey($0.key) && Contract.validExpect($0.expect) }) else { return nil }
            var arguments: [String] = ["client", "apply", action.rawValue, "--all"]
            for e in expects { arguments += ["--expect", e.key + "=" + e.expect] }
            if lanes { arguments.append("--lanes") }
            return arguments + ["--json"]
        case .notifySet(let kind, let on):
            return NoticeKinds.all.contains { $0.kind == kind } ? ["panel", "notify", "set", "--kind", kind, on ? "--on" : "--off"] : nil
        case .notifyHeartbeat(let notifying, let pid): return pid > 0 ? ["panel", "notify", "heartbeat", "--notifying=" + (notifying ? "true" : "false"), "--pid=" + String(pid)] : nil
        case .quitRecorded(let pid): return pid > 0 ? ["menu", "quit-recorded", "--pid=" + String(pid)] : nil
        case .loginStart(let choice): return LoginStart.arguments(choice)
        case .loginReport(let report): return LoginStart.arguments(report)
        case .quit, .relaunchMenu, .toggleAutoUpdate, .toggleNoticeKind: return nil
        }
    }

    public static func deferStructuralUpdate(menuOpen: Bool, hasHighlightedItem: Bool) -> Bool {
        menuOpen && hasHighlightedItem
    }

    public enum UpdateMode: Equatable { case inPlace, rebuild, deferred }

    public static func updateMode(shown: [MenuRow], next: [MenuRow], itemCount: Int, menuOpen: Bool, hasHighlight: Bool) -> UpdateMode {
        if itemCount == next.count && sameShape(shown, next) { return .inPlace }
        return deferStructuralUpdate(menuOpen: menuOpen, hasHighlightedItem: hasHighlight) ? .deferred : .rebuild
    }

    public static func sameShape(_ a: [MenuRow], _ b: [MenuRow]) -> Bool {
        a.count == b.count && zip(a, b).allSatisfy { $0.kind == $1.kind && $0.command == $1.command && $0.semanticID == $1.semanticID && sameShape($0.submenu, $1.submenu) }
    }
}
