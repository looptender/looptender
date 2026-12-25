import Foundation

public struct OverdueNotice: Equatable {
    public let identifier: String
    public let title: String
    public let body: String
}

public struct OverdueNotices {
    public static let maxSeparate = 3
    private var told: [String: Date] = [:]
    public init() {}

    public func exportTold() -> String {
        told.map { "\($0.key)=\(Int($0.value.timeIntervalSince1970))" }.sorted().joined(separator: ";")
    }
    public mutating func restoreTold(_ text: String) {
        for pair in text.split(separator: ";") {
            let parts = pair.split(separator: "=")
            if parts.count == 2, Contract.validKey(String(parts[0])), let t = TimeInterval(parts[1]) { told[String(parts[0])] = Date(timeIntervalSince1970: t) }
        }
    }

    public mutating func next(_ reading: MenuReading, format: (Date) -> String = OverdueNotices.when) -> [OverdueNotice] {
        guard case .read(let list, _) = reading else { return [] }
        var fresh: [(PanelLoop, Date)] = []
        for loop in list.loops {
            guard let since = Contract.date(loop.overdueSince) else {
                told[loop.key] = nil
                continue
            }
            if told[loop.key] != since { fresh.append((loop, since)) }
            told[loop.key] = since
        }
        func name(_ loop: PanelLoop) -> String { MenuBuilder.shortened(MenuBuilder.shownName(loop) ?? Contract.text(loop.name), to: MenuBuilder.maxName) }
        func id(_ loop: PanelLoop, _ since: Date) -> String { "keepgoing.overdue.\(loop.key).\(Int(since.timeIntervalSince1970))" }
        if fresh.count <= Self.maxSeparate {
            return fresh.map { loop, since in
                OverdueNotice(identifier: id(loop, since), title: "Checks have stopped: \(name(loop))",
                              body: "No check has run since \(format(since)). The computer may have slept, or the scheduler that runs this loop may have stopped. Open Studio to see what to do.")
            }
        }
        let names = fresh.prefix(2).map { name($0.0) }.joined(separator: ", ")
        return [OverdueNotice(identifier: "keepgoing.overdue.several." + fresh.map { id($0.0, $0.1) }.joined(separator: "+"),
                              title: "Checks have stopped for \(fresh.count) loops",
                              body: "\(names) and \(fresh.count - 2) more have had no check for longer than usual. The computer may have slept, or their schedulers may have stopped. Open Studio to see what to do.")]
    }

    public static func when(_ date: Date) -> String {
        DateFormatter.localizedString(from: date, dateStyle: .short, timeStyle: .short)
    }
}
