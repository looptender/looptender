import XCTest
@testable import KeepgoingMenuCore

/// The brand guide's menu order and the quota wording that goes with it.
final class BrandOrderTests: XCTestCase {
    let now = Contract.date("2030-03-04T12:00:00Z")!

    func testPercentNeverRoundsToAnEndItIsNotAt() {
        XCTAssertEqual(MenuBuilder.quotaPercent(0), "0%")
        XCTAssertEqual(MenuBuilder.quotaPercent(0.04), "<0.1%", "a non-zero remainder is never 0%")
        XCTAssertEqual(MenuBuilder.quotaPercent(0.05), "0.1%")
        XCTAssertEqual(MenuBuilder.quotaPercent(7.5), "7.5%")
        XCTAssertEqual(MenuBuilder.quotaPercent(90), "90%")
        XCTAssertEqual(MenuBuilder.quotaPercent(99.94), "99.9%")
        XCTAssertEqual(MenuBuilder.quotaPercent(99.96), "99.9%", "less than full is never 100%")
        XCTAssertEqual(MenuBuilder.quotaPercent(100), "100%")
    }

    func testTheAccountsSubmenuHasNoHeaderAndEachAccountSaysWhatItIs() throws {
        let account = #"{"label":"Example Codex","provider":"codex","summary":{"state":"reported","text":"Saved selected context; identity not verified.","source":"codex account/rateLimits/read","observedAt":"2030-03-04T12:00:00Z","freshness":"fresh","rows":[{"name":"5-hour","text":"10% used · 90% remaining","usedPercent":10,"remainingPercent":90,"resetsAt":"2030-03-04T14:00:00Z"}]}}"#
        let list = try Contract.panelList(Data((#"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"loops":[],"accountQuotas":{"state":"available","complete":true,"omitted":0,"accounts":["# + account + "]}}").utf8), exit: 0)
        let rows = MenuBuilder.quotaRows(list.accountQuotas, now: now)
        XCTAssertEqual(rows.first?.title, "Example Codex", "the parent item says Accounts; no header row repeats it")
        XCTAssertFalse(rows.contains { $0.title == "Accounts" || $0.title.contains("not live thread identity") })
        let row = try XCTUnwrap(rows.first)
        let note = MenuBuilder.quotaAccountNote
        XCTAssertEqual(note, "This account is saved in looptender. It does not show which account a thread is running on.")
        XCTAssertTrue(row.toolTip.contains(note), "the caveat is the row's tooltip")
        XCTAssertTrue(row.accessibilityHelp.contains(note), "and its accessibility help")
        XCTAssertEqual(row.submenu.last?.title, note, "and the last line of its submenu")
    }

    func testAccountsAndTheBuildLineComeBeforeTheLoopList() throws {
        let account = #"{"label":"Example Codex","provider":"codex","summary":{"state":"reported","text":"Saved selected context; identity not verified.","source":"codex account/rateLimits/read","observedAt":"2030-03-04T12:00:00Z","freshness":"fresh","rows":[{"name":"5-hour","text":"92% used · 8% remaining","usedPercent":92,"remainingPercent":8,"resetsAt":"2030-03-04T14:00:00Z"}]}}"#
        let json = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"installedBuild":"v0.4.0","loops":[{"key":"l000000000001","name":"example-api","state":"supervising","phrase":"Supervising","needsYou":false,"buildFreshness":{"state":"different","text":"v0.3.0"}}],"accountQuotas":{"state":"available","complete":true,"omitted":0,"accounts":["# + account + #"]}}"#
        let model = MenuBuilder.build(.read(try Contract.panelList(Data(json.utf8), exit: 0), at: now), now: now)
        let titles = model.rows.map(\.title)
        let accountAtTop = try XCTUnwrap(titles.firstIndex(of: "Example Codex"))
        let accounts = try XCTUnwrap(titles.firstIndex(of: "Accounts"))
        let build = try XCTUnwrap(titles.firstIndex(of: "1 supervisor not on the installed build"))
        let loop = try XCTUnwrap(model.rows.firstIndex { $0.kind == .loop })
        XCTAssertLessThan(accountAtTop, loop, "an account at a limit comes before the loop list")
        XCTAssertLessThan(accounts, loop, "Accounts comes before the loop list")
        XCTAssertLessThan(build, loop, "the build summary comes before the loop list")
        XCTAssertLessThan(accounts, build, "account quotas come before the build summary")
    }
}
