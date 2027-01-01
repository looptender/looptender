import Foundation

public enum LoopAction: String, Equatable, CaseIterable {
    case pause, stop, resume, archive, unarchive
}

public struct StopOptions: Decodable, Equatable {
    public let immediately: Bool
    public let options: [StopOption]
    public init(immediately: Bool, options: [StopOption]) { self.immediately = immediately; self.options = options }

    private enum Keys: String, CodingKey { case immediately, options }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: Keys.self)
        let now = try? c.decode(Bool.self, forKey: .immediately)
        immediately = now ?? false
        var list: [StopOption] = []
        if now != nil, var items = try? c.nestedUnkeyedContainer(forKey: .options) {
            while !items.isAtEnd && list.count < 16 {
                if let option = try? items.decode(StopOption.self) {
                    list.append(option)
                } else if (try? items.decode(Skipped.self)) == nil {
                    break
                }
            }
        }
        options = list
    }

    public var offered: [StopOption] {
        var seen = Set<String>(), out: [StopOption] = []
        for o in options where o.understood && !Contract.text(o.label).isEmpty && Contract.text(o.label).count <= 60 && (!o.dropsQueued || o.lanes) {
            if out.count < 4, seen.insert("\(o.lanes) \(o.dropsQueued)").inserted { out.append(o) }
        }
        return out
    }
}

private struct Skipped: Decodable {
    init(from decoder: Decoder) throws {}
}

private struct AnyKey: CodingKey {
    let stringValue: String
    var intValue: Int? { nil }
    init(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}

public struct StopOption: Decodable, Equatable {
    public let label: String
    public let lanes: Bool
    public let dropQueued: Bool?
    public let understood: Bool
    public var dropsQueued: Bool { dropQueued == true }
    public init(label: String, lanes: Bool, dropQueued: Bool? = nil) {
        self.label = label; self.lanes = lanes; self.dropQueued = dropQueued; understood = true
    }

    static let known: Set<String> = ["label", "lanes", "dropQueued"]
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: AnyKey.self)
        var ok = c.allKeys.allSatisfy { StopOption.known.contains($0.stringValue) }
        let label = try? c.decode(String.self, forKey: AnyKey(stringValue: "label"))
        let lanes = try? c.decode(Bool.self, forKey: AnyKey(stringValue: "lanes"))
        var drop: Bool? = nil
        if c.contains(AnyKey(stringValue: "dropQueued")) {
            drop = try? c.decode(Bool.self, forKey: AnyKey(stringValue: "dropQueued"))
            ok = ok && drop != nil
        }
        ok = ok && label != nil && lanes != nil
        self.label = label ?? ""
        self.lanes = lanes ?? false
        self.dropQueued = drop
        self.understood = ok
    }
}

public struct Review: Decodable, Equatable {
    public let action: String
    public let key: String
    public let title: String
    public let lines: [String]
    public let confirm: String
    public let expect: String
    public let expiresAt: Date
    public let lost: String
    public let refused: String
    public let expired: String
    public var stop: StopOptions? = nil
}

public struct ChangeResult: Decodable, Equatable {
    public let outcome: String
    public let text: String
    public var retry: Bool? = nil
    public var lines: [String]? = nil
    public init(outcome: String, text: String, retry: Bool? = nil, lines: [String]? = nil) {
        self.outcome = outcome; self.text = text; self.retry = retry; self.lines = lines
    }
}

private struct ReviewReply: Decodable {
    let schemaVersion: Int
    var preview: Review? = nil
    var result: ChangeResult? = nil
}

public enum ReviewReading: Equatable {
    case review(Review)
    case refused(ChangeResult)
}

extension Contract {
    static let outcomes: Set<String> = ["done", "partial", "refused", "review_again", "uncertain"]
    static func validExpect(_ value: String) -> Bool {
        value.range(of: "^r1\\.[0-9]{1,12}\\.[0-9a-f]{64}\\.[0-9a-f]{32}$", options: .regularExpression) != nil
    }

    private static func reply(_ data: Data) throws -> ReviewReply {
        guard data.count <= 65_536 else { throw ClientFailure.outputLimit }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { d in
            let raw = try d.singleValueContainer().decode(String.self)
            guard let date = Contract.date(raw) else { throw ClientFailure.invalidResponse }
            return date
        }
        let r: ReviewReply
        do { r = try decoder.decode(ReviewReply.self, from: data) } catch { throw ClientFailure.invalidResponse }
        guard r.schemaVersion == 1 else { throw ClientFailure.unsupported }
        return r
    }

    private static func validResult(_ r: ChangeResult) -> Bool {
        outcomes.contains(r.outcome) && !text(r.text).isEmpty
    }

    public static func review(_ data: Data, exit: Int32, action: LoopAction, key: String) throws -> ReviewReading {
        let r = try reply(data)
        if let p = r.preview, r.result == nil, exit == 0 {
            guard p.action == action.rawValue, p.key == key, validExpect(p.expect), !text(p.title).isEmpty, !text(p.confirm).isEmpty,
                  p.lines.count <= 40, p.lines.allSatisfy({ !text($0).isEmpty }), !text(p.lost).isEmpty, !text(p.refused).isEmpty, !text(p.expired).isEmpty,
                  action == .stop || p.stop == nil else {
                throw ClientFailure.invalidResponse
            }
            return .review(p)
        }
        if let res = r.result, r.preview == nil, exit != 0, validResult(res) {
            return .refused(res)
        }
        throw ClientFailure.invalidResponse
    }

    public static func unfinishedTitle(_ result: ChangeResult) -> String {
        switch result.outcome {
        case "partial": return "The stop is saved, but not everything is stopped yet"
        case "uncertain": return "looptender could not confirm the change"
        default: return "Nothing was changed"
        }
    }

    public static func applied(_ data: Data) throws -> ChangeResult {
        let r = try reply(data)
        guard let res = r.result, r.preview == nil, validResult(res) else { throw ClientFailure.invalidResponse }
        return res
    }
}

public struct ConfirmButton: Equatable {
    public let title: String
    public let destructive: Bool
    public let command: MenuCommand?
}

public struct Confirmation: Equatable {
    public let messageText: String
    public let informativeText: String
    public let buttons: [ConfirmButton]
    public var defaultButton: ConfirmButton { buttons[0] }
}

public enum ConfirmationBuilder {
    static func shownName(in text: String, ending: String, review: Review, loop: PanelLoop?) -> String {
        guard let loop, loop.key == review.key, let shown = MenuBuilder.shownName(loop) else { return Contract.text(text) }
        let id = " " + loop.name + ending
        guard text.hasSuffix(id) else { return Contract.text(text) }
        return Contract.text(String(text.dropLast(id.count))) + " " + MenuBuilder.shortened(shown, to: 80) + ending
    }

    public static func build(_ review: Review, loop: PanelLoop? = nil) -> Confirmation {
        let name = review.action == "resume" ? "Resume" : shownName(in: review.confirm, ending: "", review: review, loop: loop)
        var buttons = [ConfirmButton(title: "Cancel", destructive: false, command: nil)]
        guard let action = LoopAction(rawValue: review.action) else {
            return Confirmation(messageText: Contract.text(review.title), informativeText: "", buttons: buttons)
        }
        var lines = review.action == "resume" ? resumeLines(review.lines) : review.lines.map(Contract.text)
        if let loop, loop.key == review.key { lines.append("Loop ID: " + Contract.text(loop.name)) }
        if action == .stop {
            let immediately = review.stop?.immediately ?? false
            if let options = review.stop?.offered, !options.isEmpty {
                for option in options {
                    buttons.append(ConfirmButton(title: Contract.text(option.label), destructive: true,
                                                 command: .apply(.stop, key: review.key, expect: review.expect, lanes: option.lanes, immediately: immediately, dropQueued: option.dropsQueued)))
                }
            } else {
                buttons.append(ConfirmButton(title: name, destructive: true,
                                             command: .apply(.stop, key: review.key, expect: review.expect, lanes: false, immediately: immediately)))
            }
        } else {
            buttons.append(ConfirmButton(title: name, destructive: false,
                                         command: .apply(action, key: review.key, expect: review.expect, lanes: false, immediately: false)))
        }
        var title = shownName(in: review.title, ending: "?", review: review, loop: loop)
        if action == .resume, let loop, loop.key == review.key {
            let verb = review.title.hasPrefix("Resume checking ") ? "Resume checking" : "Resume"
            title = "\(verb) \(MenuBuilder.shortened(MenuBuilder.displayName(loop), to: 80))?"
        }
        return Confirmation(messageText: title, informativeText: lines.joined(separator: action == .resume ? "\n" : "\n\n"), buttons: buttons)
    }

    static func resumeLines(_ raw: [String]) -> [String] {
        let omitted: Set<String> = [
            "Confirming prepares this resume's own ticket, so a resume another client prepared and has not used yet can no longer be used.",
            "If the loop's control record changes before you confirm, nothing is changed and you are asked to review again.",
            "Its current route: BB thread · model not configured."
        ]
        let replacements = [
            "Resume does not turn supervision on or start a turn; the next check decides what to send.": "No turn starts now; the next check decides what to send.",
            "This loop is supervised for a conversation. Resuming here clears the holds that conversation or looptender set; it does not answer any question the conversation asked.": "This does not answer a question in the conversation.",
            "It also removes the record of the question that was open for a person when the loop was marked finished.": "The saved pending-question record is also cleared. This does not answer the question."
        ]
        return raw.compactMap { value in
            let text = Contract.text(value)
            guard value == text else { return text }
            if omitted.contains(text) { return nil }
            let supported = [
                #"\ANow: (?:Waiting for you|Supervising|Paused|Stopped|Off|Finished)\. Last check: checked; sent nothing · (?:just now|(?:[1-9]|[1-5][0-9]) min ago)\.\z"#,
                #"\AThis review expires in (?:under a minute|(?:[1-9]|[1-5][0-9]) min) \((?:[01][0-9]|2[0-3]):[0-5][0-9] (?:UTC|[+-](?:0[0-9]|1[0-4])(?::[0-5][0-9])?)\)\.\z"#
            ]
            if supported.contains(where: { text.range(of: $0, options: .regularExpression) != nil }) { return nil }
            return replacements[text] ?? text
        }
    }

    public static func current(_ review: Review, now: Date) -> Bool { now < review.expiresAt }

    static func runningAccess(_ status: PanelStatus) -> String {
        switch status.mode {
        case "controls": return "The running panel has loop controls only, without account or route management."
        case "read_only": return "The running panel is read-only."
        default: return "The access of the running panel is unknown."
        }
    }

    public static func replaceWeakerPanel(_ status: PanelStatus?, opening: MenuCommand) -> Confirmation? {
        if let status, !status.requiresManagementRestart { return nil }
        let access = status.map(runningAccess) ?? "The panel's status could not be read. One with less access may be running."
        let authority = status?.exposure.flatMap(Contract.panelAuthority)
            ?? "Full management adds account and route changes to pause, stop and resume. Anyone using that browser window can make them, each after its own review."
        let stops = status == nil ? "If so, it is stopped first; pages open on it will disconnect." : "It is stopped first; pages open on it will disconnect."
        return Confirmation(
            messageText: status == nil ? "Open Studio for management?" : "Restart the panel for management?",
            informativeText: [access, stops, authority, "Opening does not sign in or run a model probe. Stop the Panel Page turns management off."].joined(separator: " "),
            buttons: [ConfirmButton(title: "Cancel", destructive: false, command: nil),
                      ConfirmButton(title: status == nil ? "Open Studio for Management" : "Restart for Management", destructive: false, command: opening)])
    }

    public static func openWithControls(_ status: PanelStatus, accountID: String) -> Confirmation? {
        guard let raw = status.exposure, let exposure = Contract.panelAuthority(raw) else { return nil }
        guard MenuBuilder.arguments(.openAccountWithChanges(id: accountID)) != nil else { return nil }
        if status.runningInFullMode { return nil }
        let restart = status.requiresManagementRestart
        let what = exposure + " Opening does not sign in or run a model probe. Stop the Panel Page turns management off."
        return Confirmation(
            messageText: restart ? "Restart the panel for management?" : "Open Studio for management?",
            informativeText: restart ? "The current panel is stopped first; pages open on it will disconnect. " + what : what,
            buttons: [ConfirmButton(title: "Cancel", destructive: false, command: nil),
                      ConfirmButton(title: restart ? "Restart for Management" : "Open Studio for Management", destructive: false, command: .openAccountWithChanges(id: accountID))])
    }
}
