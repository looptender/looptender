import XCTest
@testable import KeepgoingMenuCore

extension MenuModel {
    func accountRow(_ title: String) -> MenuRow? {
        rows.first { $0.title == title } ?? rows.first { $0.title == "Accounts" }?.submenu.first { $0.title == title }
    }
}

final class QuotaTests: XCTestCase {
    func windows(_ row: MenuRow) -> [MenuRow] { row.submenu.filter { $0.semanticID?.hasPrefix("quota-window:") == true } }
    let quotaNow = Contract.date("2030-03-04T12:00:00Z")!
    let base = "\"schemaVersion\":1,\"registry\":\"available\",\"complete\":true,\"allClear\":true,\"needsYou\":0,\"unread\":0,\"omitted\":0,\"loops\":[]"
    let summary = #"{"state":"reported","text":"Saved selected context; identity not verified.","source":"codex account/rateLimits/read","observedAt":"2030-03-04T12:00:00Z","freshness":"stale","partial":true,"rows":[{"name":"Codex · 5-hour","text":"37% used · 63% remaining","usedPercent":37,"remainingPercent":63,"resetsAt":"2030-03-04T17:00:00Z"},{"name":"Codex · Credits","text":"Balance 12.75 provider units; currency not reported"}],"failedRefreshAt":"2030-03-04T13:00:00Z","failedRefreshText":"Timed out; earlier evidence retains its time."}"#
    func payload(_ q: String) -> Data { Data(("{" + base + ",\"accountQuotas\":{\"state\":\"available\",\"complete\":true,\"omitted\":0,\"accounts\":[{\"label\":\"Example Codex\",\"provider\":\"codex\",\"summary\":" + q + "}]}}").utf8) }
    func testSavedQuotaMenuAndNoNewRefreshAuthority() throws {
        let list = try Contract.panelList(payload(summary), exit: 0)
        let model = MenuBuilder.build(.read(list, at: quotaNow), now: quotaNow)
        let account = try XCTUnwrap(model.accountRow("Example Codex"))
        XCTAssertTrue(account.detail.contains("63% left"))
        XCTAssertTrue(account.submenu.contains { $0.accessibilityLabel.contains("currency not reported") })
        XCTAssertTrue(account.submenu.contains { $0.accessibilityLabel.contains("Partial quota evidence") })
        XCTAssertTrue(account.submenu.flatMap(\.submenu).contains { $0.accessibilityLabel.contains("2030-03-04T17:00:00Z") })
        XCTAssertEqual(account.submenu.compactMap(\.command), [.openPanel])
        XCTAssertEqual(model.badge, "")
    }
    func testQuotaClocksAdvanceWithoutReplenishingOrAssumingLogin() throws {
        let list = try Contract.panelList(payload(summary), exit: 0)
        let account = try XCTUnwrap(list.accountQuotas?.accounts.first)
        let before = MenuBuilder.quotaAccountRow(account, now: quotaNow)
        XCTAssertTrue(before.detail.contains("63% left"))
        XCTAssertTrue(before.detail.contains("63% left · resets in 5 h"))
        let after = MenuBuilder.quotaAccountRow(account, now: quotaNow.addingTimeInterval(5 * 3600))
        XCTAssertEqual(after.detail, "Reading out of date")
        XCTAssertTrue(after.submenu.flatMap(\.submenu).contains { $0.accessibilityLabel.contains("Last reading: 37% used") })
        XCTAssertTrue(after.submenu.contains { $0.accessibilityLabel.contains("older reading") })
        XCTAssertFalse(after.detail.contains("100%"))
        XCTAssertTrue(MenuBuilder.accountsThatMatter(list.accountQuotas!, now: quotaNow.addingTimeInterval(5 * 3600)).isEmpty)
    }

    func testRemainingOnlyActiveWindowSummaryAndAccountOrder() throws {
        let past = AccountQuotaRow(name: "5-hour", text: "100% used", usedPercent: 100, remainingPercent: nil, resetsAt: "2030-03-04T11:00:00Z", ended: nil)
        let active = AccountQuotaRow(name: "Individual limit", text: "87.5% remaining · provider units", usedPercent: nil, remainingPercent: 87.5, resetsAt: "2030-03-04T14:00:00Z", ended: nil)
        let sample = try XCTUnwrap(Contract.panelList(payload(summary), exit: 0).accountQuotas?.accounts.first)
        func account(_ rows: [AccountQuotaRow], label: String) -> AccountQuota {
            AccountQuota(id: nil, label: label, provider: sample.provider, summary: AccountQuotaSummary(state: "reported", text: sample.summary.text, source: sample.summary.source, observedAt: sample.summary.observedAt, retrievedAt: nil, freshness: "fresh", rows: rows, partial: false, omitted: 0, failedRefreshAt: nil, failedRefreshText: nil))
        }
        let mixed = MenuBuilder.quotaAccountRow(account([past, active], label: "Example mixed"), now: quotaNow)
        XCTAssertTrue(mixed.detail.contains("87.5% left"))
        XCTAssertFalse(mixed.detail.contains("reset passed"))
        XCTAssertEqual(windows(mixed)[0].title, "Individual limit")
        let list = AccountQuotaList(state: "available", complete: true, accounts: [account([past], label: "Example history"), account([active], label: "Example active")], omitted: 0)
        XCTAssertTrue(Contract.validQuotas(list))
        XCTAssertEqual(MenuBuilder.quotaRows(list, now: quotaNow)[0].title, "Example active")
        XCTAssertNil(active.usedPercent)
    }

    func testResetReorderDefersWhileTrackingAndKeepsWindowTargets() throws {
        let sample = try XCTUnwrap(Contract.panelList(payload(summary), exit: 0).accountQuotas?.accounts.first)
        let first = AccountQuotaRow(name: "5-hour", text: "40% used · 60% remaining", usedPercent: 40, remainingPercent: 60, resetsAt: "2030-03-04T13:00:00Z", ended: nil)
        let second = AccountQuotaRow(name: "7-day", text: "80% used · 20% remaining", usedPercent: 80, remainingPercent: 20, resetsAt: "2030-03-04T14:00:00Z", ended: nil)
        let account = AccountQuota(id: nil, label: sample.label, provider: sample.provider, summary: AccountQuotaSummary(state: "reported", text: sample.summary.text, source: sample.summary.source, observedAt: sample.summary.observedAt, retrievedAt: nil, freshness: "fresh", rows: [first, second], partial: false, omitted: 0, failedRefreshAt: nil, failedRefreshText: nil))
        let before = MenuBuilder.quotaAccountRow(account, now: quotaNow)
        let ticking = MenuBuilder.quotaAccountRow(account, now: quotaNow.addingTimeInterval(60))
        let after = MenuBuilder.quotaAccountRow(account, now: quotaNow.addingTimeInterval(3600))
        XCTAssertEqual(windows(before)[0].title, "5-hour")
        XCTAssertEqual(windows(after)[0].title, "7-day")
        XCTAssertFalse(MenuBuilder.sameShape([before], [after]))
        XCTAssertEqual(windows(before)[0].semanticID, windows(after)[1].semanticID)
        XCTAssertEqual(windows(before)[1].semanticID, windows(after)[0].semanticID)
        XCTAssertEqual(MenuBuilder.updateMode(shown: [before], next: [after], itemCount: 1, menuOpen: true, hasHighlight: true), .deferred)
        XCTAssertEqual(MenuBuilder.updateMode(shown: [before], next: [ticking], itemCount: 1, menuOpen: true, hasHighlight: true), .inPlace)
        XCTAssertEqual(MenuBuilder.updateMode(shown: [before], next: [after], itemCount: 1, menuOpen: false, hasHighlight: false), .rebuild)
        XCTAssertEqual(before.submenu.first?.command, after.submenu.first?.command)
    }

    func testQuotaDecoderRejectsMalformedEvidence() {
        for bad in [summary.replacingOccurrences(of: "\"usedPercent\":37", with: "\"usedPercent\":101"),
                    summary.replacingOccurrences(of: "\"remainingPercent\":63", with: "\"remainingPercent\":0"),
                    summary.replacingOccurrences(of: "2030-03-04T12:00:00Z", with: "not-a-date"),
                    summary.replacingOccurrences(of: "Codex · Credits", with: "bad\\nname"),
                    summary.replacingOccurrences(of: "codex account/rateLimits/read", with: "unsupported-source")] {
            XCTAssertThrowsError(try Contract.panelList(payload(bad), exit: 0))
        }
        XCTAssertThrowsError(try Contract.panelList(payload(summary).dropLast(), exit: 0))
    }
    func testOldCLIAndUnknownQuotaDoNotBecomeZero() throws {
        let old = try Contract.panelList(Data(("{" + base + "}").utf8), exit: 0)
        XCTAssertNil(old.accountQuotas)
        let no = #"{"state":"unavailable","text":"No supported model-free source.","freshness":"unavailable","rows":[]}"#
        let list = try Contract.panelList(payload(no), exit: 0)
        let account = try XCTUnwrap(MenuBuilder.build(.read(list, at: quotaNow), now: quotaNow).accountRow("Example Codex"))
        XCTAssertEqual(account.detail, "Quota unavailable")
        XCTAssertFalse(account.submenu.contains { $0.title.contains("0%") })
    }
    func testQuotaBoundsAndAuthorityLimitsRemainSeparate() throws {
        let long = summary.replacingOccurrences(of: "Codex · Credits", with: String(repeating: "A", count: 161))
        XCTAssertThrowsError(try Contract.panelList(payload(long), exit: 0))
        XCTAssertEqual(Contract.text(String(repeating: "x", count: 200)).count, 180)
        XCTAssertNotNil(Contract.panelAuthority(String(repeating: "x", count: 231)))
    }
    func testClaudeRetrievalNeverBecomesFreshProviderEvidence() throws {
        let q = #"{"state":"reported","text":"Provider freshness unknown; may be cached or seeded.","source":"claude:get_usage","retrievedAt":"2030-03-04T12:00:00Z","freshness":"provider_unknown","rows":[{"name":"5-hour","text":"0% used · 100% remaining","usedPercent":0,"remainingPercent":100}]}"#
        func claude(_ value: String) -> Data {
            Data(String(decoding: payload(value), as: UTF8.self).replacingOccurrences(of: "Example Codex", with: "Example Claude").replacingOccurrences(of: #""provider":"codex""#, with: #""provider":"claude-code""#).utf8)
        }
        let list = try Contract.panelList(claude(q), exit: 0)
        let row = try XCTUnwrap(MenuBuilder.build(.read(list, at: quotaNow), now: quotaNow).accountRow("Example Claude"))
        XCTAssertTrue(row.detail.contains("100% left"))
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("Last successful fetch 2030-03-04T12:00:00Z") })
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("provider freshness unknown") })
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("cached or seeded") })
        XCTAssertFalse(row.submenu.contains { $0.accessibilityLabel.contains("saved snapshot") })
        XCTAssertEqual(row.submenu.compactMap(\.command), [.openPanel])
        for bad in [q.replacingOccurrences(of: "provider_unknown", with: "fresh"),
                    q.replacingOccurrences(of: "retrievedAt", with: "observedAt"),
                    q.replacingOccurrences(of: "2030-03-04T12:00:00Z", with: "not-a-date"),
                    q.replacingOccurrences(of: "claude:get_usage", with: "codex account/rateLimits/read"),
                    q.replacingOccurrences(of: #""retrievedAt":"2030-03-04T12:00:00Z",""#, with: "")] {
            XCTAssertThrowsError(try Contract.panelList(claude(bad), exit: 0))
        }
        XCTAssertThrowsError(try Contract.panelList(payload(q), exit: 0))
        let mixedTimes = q.replacingOccurrences(of: #""freshness":"provider_unknown""#, with: #""observedAt":"2030-03-04T11:00:00Z","freshness":"provider_unknown""#)
        XCTAssertThrowsError(try Contract.panelList(claude(mixedTimes), exit: 0))
    }
    func testUnavailableQuotaOpensOnlyTheSelectedAccountAndOldCLIRemainsReadable() throws {
        let id = String(repeating: "a", count: 32)
        let no = #"{"state":"unavailable","text":"Usage could not be read.","freshness":"unavailable","rows":[]}"#
        let raw = String(decoding: payload(no), as: UTF8.self).replacingOccurrences(of: #""label":"Example Codex""#, with: #""id":""# + id + #"","label":"Example Codex""#)
        let list = try Contract.panelList(Data(raw.utf8), exit: 0)
        let row = try XCTUnwrap(MenuBuilder.build(.read(list, at: quotaNow), now: quotaNow).accountRow("Example Codex"))
        XCTAssertEqual(row.detail, "Quota unavailable")
        XCTAssertNil(row.command)
        XCTAssertEqual(row.submenu.compactMap(\.command), [.openAccount(id: id), .connectAccount(id: id)])
        let manage = try XCTUnwrap(row.submenu.first { $0.command == .connectAccount(id: id) })
        XCTAssertEqual(manage.title, "Manage Account in Studio…")
        XCTAssertEqual(manage.accessibilityLabel, "Manage account Example Codex in Studio")
        XCTAssertFalse(row.submenu.contains { $0.title.contains("Classic Panel") })
        XCTAssertEqual(MenuBuilder.arguments(.openAccount(id: id)), ["panel", "--account", id])
        XCTAssertEqual(MenuBuilder.arguments(.connectAccount(id: id)), ["panel", "--studio", "--account", id])
        XCTAssertEqual(MenuBuilder.arguments(.openAccountWithChanges(id: id)), ["panel", "--allow-changes", "--studio", "--account", id])
        XCTAssertNil(MenuBuilder.arguments(.openAccount(id: "../other")))
        XCTAssertThrowsError(try Contract.panelList(Data(raw.replacingOccurrences(of: id, with: "../other").utf8), exit: 0))
        XCTAssertEqual(list.accountQuotas?.accounts.first?.summary.state, "unavailable")
    }

    func testAntigravityRetrievalNeverBecomesFreshProviderEvidence() throws {
        let q = #"{"state":"reported","text":"Provider freshness unknown; may be cached or seeded.","source":"agy:/usage","retrievedAt":"2030-03-04T12:00:00Z","freshness":"provider_unknown","rows":[{"name":"Gemini · 5-hour","text":"0% used · 100% remaining","usedPercent":0,"remainingPercent":100}]}"#
        func antigravity(_ value: String) -> Data {
            Data(String(decoding: payload(value), as: UTF8.self).replacingOccurrences(of: "Example Codex", with: "Example Antigravity").replacingOccurrences(of: #""provider":"codex""#, with: #""provider":"antigravity""#).utf8)
        }
        let list = try Contract.panelList(antigravity(q), exit: 0)
        let row = try XCTUnwrap(MenuBuilder.build(.read(list, at: quotaNow), now: quotaNow).accountRow("Example Antigravity"))
        XCTAssertTrue(row.detail.contains("100% left"))
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("Last successful fetch 2030-03-04T12:00:00Z") })
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("provider freshness unknown") })
        XCTAssertTrue(row.submenu.contains { $0.accessibilityLabel.contains("cached or seeded") })
        XCTAssertFalse(row.submenu.contains { $0.accessibilityLabel.contains("saved snapshot") })
        XCTAssertEqual(row.submenu.compactMap(\.command), [.openPanel])
        for bad in [q.replacingOccurrences(of: "provider_unknown", with: "fresh"),
                    q.replacingOccurrences(of: "retrievedAt", with: "observedAt"),
                    q.replacingOccurrences(of: "agy:/usage", with: "claude:get_usage"),
                    q.replacingOccurrences(of: #""retrievedAt":"2030-03-04T12:00:00Z",""#, with: "")] {
            XCTAssertThrowsError(try Contract.panelList(antigravity(bad), exit: 0))
        }
        XCTAssertThrowsError(try Contract.panelList(payload(q), exit: 0))
    }

    func testGrokBuildShowsOnlyAReportedFigure() throws {
        let reported = #"{"state":"reported","text":"Provider freshness unknown.","source":"grok:usage","retrievedAt":"2030-03-04T12:00:00Z","freshness":"provider_unknown","rows":[{"name":"Grok Build · 7-day","text":"85% used · 15% remaining","usedPercent":85,"remainingPercent":15,"resetsAt":"2030-03-06T12:00:00Z"}]}"#
        let none = #"{"state":"unavailable","text":"Quota reading unavailable.","freshness":"unavailable","rows":[]}"#
        func grok(_ q: String, provider: String = "cursor") -> Data {
            Data(("{" + base + ",\"accountQuotas\":{\"state\":\"available\",\"complete\":true,\"omitted\":0,\"accounts\":[],\"grokAccounts\":[{\"label\":\"Example Builder\",\"provider\":\"" + provider + "\",\"summary\":" + q + "}]}}").utf8)
        }
        let list = try Contract.panelList(grok(reported), exit: 0)
        XCTAssertTrue(try XCTUnwrap(MenuBuilder.quotaRows(list.accountQuotas, now: quotaNow).first).detail.contains("15% left"))
        XCTAssertEqual(MenuBuilder.accountsThatMatter(list.accountQuotas!, now: quotaNow).map(\.title), ["Example Builder"])
        let missing = try XCTUnwrap(MenuBuilder.quotaRows(try Contract.panelList(grok(none), exit: 0).accountQuotas, now: quotaNow).first)
        XCTAssertEqual(missing.detail, "Not reported")
        XCTAssertFalse(missing.accessibilityLabel.contains("%"))
        for bad in [grok(reported, provider: "codex"), grok(reported.replacingOccurrences(of: "grok:usage", with: "agy:/usage")), grok(reported.replacingOccurrences(of: "provider_unknown", with: "fresh"))] {
            XCTAssertThrowsError(try Contract.panelList(bad, exit: 0))
        }
    }
}
