import Foundation

public enum LoopGroup: Equatable {
    case needsYou, working, other
}

extension MenuBuilder {
    static func isRetired(_ loop: PanelLoop) -> Bool { loop.superseded == true }

    static func isArchived(_ loop: PanelLoop) -> Bool { loop.archived != nil || loop.state == "archived" }

    static func isInactive(_ loop: PanelLoop) -> Bool { loop.inactive == true }

    static func isThreadIDSlug(_ slug: String) -> Bool { slug.hasPrefix("bb-thr-") || slug.hasPrefix("thr_") }

    public static func group(_ loop: PanelLoop) -> LoopGroup {
        if isArchived(loop) || isRetired(loop) || isInactive(loop) { return .other }
        if loop.needsYou { return .needsYou }
        switch loop.state {
        case "paused", "off", "stopped", "finished": return .other
        default: return .working
        }
    }

    static func shownName(_ loop: PanelLoop) -> String? {
        guard let n = loop.naming else { return nil }
        let short = n.shortName.map(Contract.text) ?? ""
        if !short.isEmpty { return short }
        let display = Contract.text(n.displayName)
        return display.isEmpty ? nil : display
    }

    static func displayName(_ loop: PanelLoop) -> String {
        if let shown = shownName(loop) { return shown }
        let slug = Contract.text(loop.name)
        if isThreadIDSlug(slug) { return "A loop" }
        return slug
    }

    static func middleShortened(_ text: String, to limit: Int, tail: Int) -> String {
        let chars = Array(text)
        guard chars.count > limit, limit > 2, tail > 0, limit - 1 - tail >= 1 else { return shortened(text, to: limit) }
        let head = String(chars.prefix(limit - 1 - tail)).trimmingCharacters(in: .whitespaces)
        let suffix = String(chars.suffix(tail)).trimmingCharacters(in: .whitespaces)
        return head + "…" + suffix
    }

    static func disambiguatedTitles(_ loops: [PanelLoop], limit: Int = maxName) -> [String: String] {
        var fullByKey: [String: String] = [:]
        var baseByKey: [String: String] = [:]
        var keysByBase: [String: [String]] = [:]
        for l in loops {
            let full = displayName(l)
            let base = shortened(full, to: limit)
            fullByKey[l.key] = full
            baseByKey[l.key] = base
            keysByBase[base, default: []].append(l.key)
        }
        var out = baseByKey
        for (_, keys) in keysByBase where keys.count > 1 {
            let longKeys = keys.filter { Array(fullByKey[$0] ?? "").count > limit }
            guard longKeys.count > 1 || (longKeys.count == 1 && keys.count > 1) else { continue }
            for tail in 6...max(6, limit - 4) {
                let candidates = keys.map { middleShortened(fullByKey[$0] ?? "", to: limit, tail: tail) }
                if Set(candidates).count == keys.count {
                    for (k, v) in zip(keys, candidates) { out[k] = v }
                    break
                }
            }
        }
        return out
    }

    static func stateWord(_ loop: PanelLoop) -> String {
        if isArchived(loop) { return "Archived" }
        if isRetired(loop) { return "Replaced" }
        if loop.needsYou {
            switch loop.waiting?.kind {
            case "asked": return "Asked you"
            case "held": return "On hold"
            case "checks": return "Checks stopped"
            case "limit": return "At a limit"
            default: return "Needs you"
            }
        }
        switch loop.state {
        case "supervising": return "Working"
        case "paused": return "Paused"
        case "stopped": return "Stopped"
        case "finished": return "Finished"
        case "off": return "Off"
        case "waiting_on_limit": return "At a limit"
        case "waiting_on_network": return "Offline"
        case "checks_failing": return "Checks failing"
        case "not_checked_recently": return "Not checked"
        case "outside_hours": return "Quiet hours"
        case "waiting_for_you": return "Needs you"
        default: return shortened(Contract.text(loop.phrase), to: 24)
        }
    }

    static func ago(_ date: Date, now: Date) -> String {
        let s = max(0, Int(now.timeIntervalSince(date)))
        if s < 60 { return "just now" }
        if s < 3600 { return "\(s / 60) min ago" }
        if s < 86_400 { return "\(s / 3600) h ago" }
        return "\(s / 86_400) d ago"
    }

    static func observedRole(_ loop: PanelLoop) -> String {
        guard loop.observed == true else { return "" }
        return loop.observedWakes == true ? "Observed, woken only when idle" : "Observed, never woken"
    }

    static func loopFacts(_ loop: PanelLoop, installed: String?, now: Date) -> [MenuRow] {
        var rows: [MenuRow] = []
        let flag = loop.noProgress.map(Contract.text) ?? ""
        let reason = loop.reason.map(Contract.text) ?? ""
        if !reason.isEmpty { rows.append(status(reason)) }
        if !isArchived(loop) && isInactive(loop) { rows.append(status("Inactive for 3+ days")) }
        if !flag.isEmpty { rows.append(status(flag)) }
        let role = observedRole(loop)
        if !role.isEmpty { rows.append(status(role)) }
        let target = targetText(loop)
        if !target.isEmpty { rows.append(status(target)) }
        let build = buildText(loop, installed: installed)
        if !build.isEmpty { rows.append(status(build)) }
        if let f = loop.buildFreshness, f.state != "current" { rows.append(status(Contract.text(f.text))) }
        if let at = Contract.date(loop.checkedAt) { rows.append(status("Checked " + ago(at, now: now))) }
        return rows.isEmpty ? [] : rows + [separator]
    }

    static func loopRow(_ loop: PanelLoop, title: String? = nil, installed: String?, now: Date) -> MenuRow {
        let full = displayName(loop), name = title ?? shortened(full, to: maxName)
        let word = stateWord(loop)
        let facts = loopFacts(loop, installed: installed, now: now)
        let choices = loopChoices(loop) + freshnessRows(loop)
        let submenu = facts.isEmpty && choices.count <= 1 ? [] : facts + choices
        let stateKey = loop.needsYou && loop.state == "paused" ? "waiting_for_you" : loop.state
        let tone: Tone = group(loop) == .other ? .quiet : (tones[stateKey] ?? .quiet)
        let symbol = group(loop) == .other && stateKey == "waiting_for_you" ? "pause.circle" : (symbols[stateKey] ?? "questionmark.circle")
        return MenuRow(kind: .loop, title: name, detail: word, symbol: symbol,
                       accessibilityLabel: "\(full), \(word)",
                       accessibilityHelp: submenu.isEmpty ? "Opens this loop in Studio." : "Shows this loop's details and what you can do with it.",
                       toolTip: name == full ? "" : full, command: submenu.isEmpty ? .openLoop(key: loop.key) : nil, submenu: submenu, tone: tone)
    }

    static func needsYouCount(_ loops: [PanelLoop]) -> Int { loops.filter { group($0) == .needsYou }.count }

    static func notOnInstalledCount(_ loops: [PanelLoop]) -> Int {
        loops.filter { !isArchived($0) && !isRetired($0) && !isInactive($0) }.filter {
            guard let s = $0.buildFreshness?.state else { return false }
            return s != "current" && s != "updated"
        }.count
    }

    static func loopsByActivity(_ loops: [PanelLoop], now: Date) -> [PanelLoop] {
        let ranked = loops.map { loop -> (PanelLoop, Date?) in
            let at = Contract.date(loop.activityAt).flatMap { $0 <= now ? $0 : nil }
            return (loop, at)
        }
        return ranked.sorted { lhs, rhs in
            switch (lhs.1, rhs.1) {
            case let (a?, b?) where a != b: return a > b
            case (_?, nil): return true
            case (nil, _?): return false
            default: return lhs.0.key < rhs.0.key
            }
        }.map { $0.0 }
    }

    static func accountsThatMatter(_ quota: AccountQuotaList, now: Date = Date()) -> [MenuRow] {
        guard quota.state == "available" else { return [] }
        let candidates: [(index: Int, account: AccountQuota, peak: Double)] = quota.accounts.enumerated().compactMap { index, account in
            guard account.summary.state == "reported" else { return nil }
            let peak = account.summary.rows
                .filter { !quotaEnded($0, now: now) }
                .compactMap(\.usedPercent)
                .max()
            guard let peak, peak >= 80 else { return nil }
            return (index, account, peak)
        }
        let sorted = candidates.sorted { lhs, rhs in
            if lhs.peak != rhs.peak { return lhs.peak > rhs.peak }
            return lhs.index < rhs.index
        }
        return sorted.prefix(2).map { quotaAccountRow($0.account, now: now) }
    }
}
