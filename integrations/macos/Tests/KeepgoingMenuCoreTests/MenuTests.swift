import AppKit
import XCTest
@testable import KeepgoingMenuCore

final class MenuTests: XCTestCase {
    let now = Date(timeIntervalSince1970: 1_900_000_000)

    func loop(_ index: Int, _ name: String, _ state: String, _ phrase: String, needsYou: Bool = false) -> PanelLoop {
        PanelLoop(key: String(format: "l%012x", index), name: name, state: state, phrase: phrase, needsYou: needsYou)
    }
    func list(_ loops: [PanelLoop], needsYou: Int = 0, unread: Int = 0, complete: Bool = true, registry: String = "available", omitted: Int = 0) -> PanelList {
        PanelList(schemaVersion: 1, registry: registry, complete: complete, allClear: registry == "available" && complete && needsYou == 0, needsYou: needsYou, unread: unread, omitted: omitted, loops: loops)
    }
    var three: PanelList {
        list([loop(1, "example-api", "waiting_for_you", "Waiting for you", needsYou: true),
              loop(2, "example-docs", "supervising", "Supervising"),
              loop(3, "example-site", "paused", "Paused")], needsYou: 1)
    }
    func text(_ model: MenuModel) -> [String] {
        model.rows.map { row in
            switch row.kind {
            case .separator: return "---"
            case .loop: return "\(row.title) | \(row.detail)"
            default: return row.title
            }
        }
    }

    func testRunningLanesShowOneLineUnderTheirCoordinatorThatOpensWork() {
        var coordinator = loop(2, "example-docs", "supervising", "Supervising")
        coordinator.lanesRunning = 2
        var one = loop(4, "example-app", "supervising", "Supervising")
        one.lanesRunning = 1
        var none = loop(5, "example-site", "supervising", "Supervising")
        none.lanesRunning = 0
        let model = MenuBuilder.build(.read(list([coordinator, one, none]), at: now.addingTimeInterval(-130)), now: now)
        let rows = text(model)
        let docs = rows.firstIndex(of: "example-docs | Working")!
        XCTAssertEqual(rows[docs + 1], "2 lanes running")
        let app = rows.firstIndex(of: "example-app | Working")!
        XCTAssertEqual(rows[app + 1], "1 lane running")
        let site = rows.firstIndex(of: "example-site | Working")!
        XCTAssertFalse(rows[site + 1].contains("lane"))
        let lanes = model.rows[docs + 1]
        XCTAssertEqual(lanes.command, .openWork(key: "l000000000002"))
        XCTAssertEqual(lanes.indentation, 1)
        XCTAssertEqual(lanes.accessibilityLabel, "example-docs, 2 lanes running")
        XCTAssertEqual(model.rows[app + 1].accessibilityLabel, "example-app, 1 lane running")
        XCTAssertEqual(MenuBuilder.arguments(.openWork(key: "l000000000002")), ["panel", "--loop", "l000000000002", "--work"])
        XCTAssertNil(MenuBuilder.arguments(.openWork(key: "--no-open")))
        let data = Data(#"{"key":"l000000000002","name":"example-docs","state":"supervising","phrase":"Supervising","needsYou":false,"lanesRunning":3}"#.utf8)
        XCTAssertEqual(try JSONDecoder().decode(PanelLoop.self, from: data).lanesRunning, 3)
    }

    func testThreeLoopsGiveTheAgreedLayout() {
        let model = MenuBuilder.build(.read(three, at: now.addingTimeInterval(-130)), now: now)
        XCTAssertEqual(text(model), [
            "Open Studio",
            "1 loop needs you",
            "---",
            "Needs you",
            "example-api | Needs you",
            "Working",
            "example-docs | Working",
            "Other loops (1)",
            "---",
            "Quit looptender Menu",
            "---",
            "Read 2 min ago",
        ])
        XCTAssertEqual(model.badge, "1")
        XCTAssertEqual(model.iconAccessibilityLabel, "looptender, 1 loop needs you")
        XCTAssertEqual(model.rows.map(\.command), [
            .openStudio, .openStudio, nil, nil,
            .openLoop(key: "l000000000001"), nil, .openLoop(key: "l000000000002"), nil,
            nil, .quit, nil, nil,
        ])
        let api = model.rows[4]
        XCTAssertEqual(api.accessibilityLabel, "example-api, Needs you")
        XCTAssertEqual(api.accessibilityHelp, "Opens this loop in Studio.")
        XCTAssertEqual(model.rows[0].accessibilityLabel, "Open Studio")
        XCTAssertEqual(model.rows[0].accessibilityHelp, "Opens Looptender Studio in your browser: what needs you, loops, lanes and accounts, with full management. Asks before it replaces a running panel with less access. Each change goes through its own review.")
        XCTAssertNil(model.rows.first { $0.command == .openPanel || $0.title == "Open Classic Panel" })
        let other = model.rows[7]
        XCTAssertEqual(other.submenu.map { "\($0.title) | \($0.detail)" }, ["example-site | Paused"])
    }
    func testOnlyTheLastRowCannotBeChosen() {
        let readings: [MenuReading] = [.notRead, .reading, .unsupported, .unavailable, .read(three, at: now), .read(list([]), at: now),
                                       .read(list([], registry: "unavailable"), at: now)]
        for reading in readings {
            for refreshing in [false, true] {
                let model = MenuBuilder.build(reading, now: now, refreshing: refreshing)
                let rows = model.rows.filter { $0.kind != .separator }
                XCTAssertEqual(rows.last?.kind, .status)
                XCTAssertTrue(rows.filter { !$0.isEnabled }.allSatisfy { $0.kind == .status }, "\(reading)")
                XCTAssertEqual(rows.first?.command, .openStudio, "the first row always opens Studio")
                XCTAssertTrue(rows.filter { $0.command == .openPanel }.isEmpty, "Open Studio is the sole top-level panel action")
                XCTAssertNotEqual(model.rows.first?.kind, .separator)
                for (a, b) in zip(model.rows, model.rows.dropFirst()) { XCTAssertFalse(a.kind == .separator && b.kind == .separator) }
                XCTAssertTrue(rows.allSatisfy { !$0.accessibilityLabel.isEmpty && !$0.title.isEmpty })
                XCTAssertTrue(rows.filter { $0.isEnabled }.allSatisfy { !$0.accessibilityHelp.isEmpty && !$0.symbol.isEmpty })
            }
        }
    }
    func testStopRowIsThereOnlyWhileThePanelRuns() {
        func rows(_ panel: PanelStatus?) -> [String] { text(MenuBuilder.build(.read(three, at: now), now: now, panel: panel)) }
        let stopped = PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil)
        XCTAssertEqual(rows(nil), rows(stopped))
        XCTAssertFalse(rows(nil).contains { $0.contains("Stop") })
        let model = MenuBuilder.build(.read(three, at: now), now: now, panel: PanelStatus(schemaVersion: 1, running: true, idleRemainingSeconds: 1380))
        XCTAssertEqual(Array(text(model).suffix(5)), ["---", "Stop the Panel Page", "Quit looptender Menu", "---", "Read just now"])
        let stop = model.rows.first { $0.command == .stopPanel }!
        XCTAssertEqual(stop.detail, "stops by itself in 23 min")
        XCTAssertEqual(stop.accessibilityLabel, "Stop the Panel Page, stops by itself in 23 min")
        XCTAssertEqual(stop.accessibilityHelp, "Stops the panel's background process. Your loops keep running.")
        XCTAssertNotEqual(stop.symbol, MenuBuilder.symbols["stopped"])
        XCTAssertEqual(MenuBuilder.stopsIn(59), "stops by itself in under a minute")
        XCTAssertEqual(MenuBuilder.stopsIn(60), "stops by itself in 1 min")
        XCTAssertEqual(MenuBuilder.stopsIn(7200), "stops by itself in 2 h")
        XCTAssertEqual(MenuBuilder.stopsIn(nil), "running")
        XCTAssertTrue(MenuBuilder.build(.unavailable, now: now, panel: PanelStatus(schemaVersion: 1, running: true, idleRemainingSeconds: 5)).rows.contains { $0.command == .stopPanel })
        XCTAssertEqual(model.rows.last?.kind, .status)
        XCTAssertTrue(model.rows.filter { $0.kind != .separator && !$0.isEnabled }.allSatisfy { $0.kind == .status })
    }

    func testUnaskedReadsAreSlowAndBackOff() {
        XCTAssertEqual(ReadSchedule.interval(consecutiveFailures: 0, lowPower: false), 60)
        XCTAssertEqual(ReadSchedule.interval(consecutiveFailures: 2, lowPower: false), 60)
        XCTAssertEqual(ReadSchedule.interval(consecutiveFailures: 3, lowPower: false), 300)
        XCTAssertEqual(ReadSchedule.interval(consecutiveFailures: 40, lowPower: false), 300)
        XCTAssertNil(ReadSchedule.interval(consecutiveFailures: 0, lowPower: true))
        XCTAssertNil(ReadSchedule.interval(consecutiveFailures: 5, lowPower: true))
    }

    func testPanelStatusContract() throws {
        XCTAssertEqual(try Contract.panelStatus(Data("{\"schemaVersion\":1,\"running\":false}".utf8), exit: 0), PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil))
        let running = try Contract.panelStatus(Data("{\"schemaVersion\":1,\"running\":true,\"startedAt\":\"2030-01-01T12:00:00Z\",\"port\":49152,\"idleSeconds\":1800,\"idleRemainingSeconds\":1380}".utf8), exit: 0)
        XCTAssertEqual(running, PanelStatus(schemaVersion: 1, running: true, idleRemainingSeconds: 1380))
        XCTAssertThrowsError(try Contract.panelStatus(Data("{\"schemaVersion\":2,\"running\":true}".utf8), exit: 0)) { XCTAssertEqual(String(describing: $0), "unsupported") }
        for (body, exit) in [("{\"schemaVersion\":1,\"running\":true}", Int32(1)), ("fictional-private-bad-json", 0), ("{\"schemaVersion\":1,\"running\":true,\"idleRemainingSeconds\":-4}", 0), ("{\"schemaVersion\":1}", 0)] {
            XCTAssertThrowsError(try Contract.panelStatus(Data(body.utf8), exit: exit)) { error in
                XCTAssertFalse(String(describing: error).contains("fictional-private"))
            }
        }
    }

    func testCommandsRunOnlyTheAllowList() {
        let key = "l0123456789ab", expect = "r1.1893499320." + String(repeating: "ab", count: 32) + "." + String(repeating: "cd", count: 16)
        XCTAssertEqual(MenuBuilder.arguments(.readList), ["panel", "list", "--json"])
        XCTAssertEqual(MenuBuilder.arguments(.readStatus), ["panel", "status", "--json"])
        let accountID = "0123456789abcdef0123456789abcdef"
        XCTAssertEqual(MenuBuilder.arguments(.openStudio), ["panel", "--allow-changes", "--studio"])
        XCTAssertEqual(MenuBuilder.arguments(.openAccountWithChanges(id: accountID)), ["panel", "--allow-changes", "--studio", "--account", accountID])
        XCTAssertEqual(MenuBuilder.arguments(.connectAccount(id: accountID)), ["panel", "--studio", "--account", accountID])
        XCTAssertEqual(MenuBuilder.arguments(.openPanel), ["panel"])
        XCTAssertEqual(MenuBuilder.arguments(.openLoop(key: key)), ["panel", "--loop", key])
        XCTAssertEqual(MenuBuilder.arguments(.stopPanel), ["panel", "stop"])
        for action in LoopAction.allCases {
            XCTAssertEqual(MenuBuilder.arguments(.review(action, key: key)), ["client", "review", action.rawValue, "--loop", key, "--json"])
            XCTAssertEqual(MenuBuilder.arguments(.apply(action, key: key, expect: expect, lanes: false, immediately: false)),
                           ["client", "apply", action.rawValue, "--loop", key, "--expect", expect, "--json"])
        }
        XCTAssertEqual(MenuBuilder.arguments(.apply(.stop, key: key, expect: expect, lanes: true, immediately: true)),
                       ["client", "apply", "stop", "--loop", key, "--expect", expect, "--lanes", "--immediately", "--json"])
        XCTAssertEqual(MenuBuilder.arguments(.apply(.stop, key: key, expect: expect, lanes: false, immediately: true)),
                       ["client", "apply", "stop", "--loop", key, "--expect", expect, "--immediately", "--json"])
        XCTAssertNil(MenuBuilder.arguments(.quit))
        XCTAssertNil(MenuBuilder.arguments(.apply(.pause, key: key, expect: expect, lanes: true, immediately: false)))
        XCTAssertNil(MenuBuilder.arguments(.apply(.resume, key: key, expect: expect, lanes: false, immediately: true)))
        for bad in ["", "--idle", "l0123", "example-api", "l0123456789ab --no-open", "L0123456789AB"] {
            XCTAssertNil(MenuBuilder.arguments(.openLoop(key: bad)), bad)
            XCTAssertNil(MenuBuilder.arguments(.review(.stop, key: bad)), bad)
            XCTAssertNil(MenuBuilder.arguments(.apply(.stop, key: bad, expect: expect, lanes: false, immediately: false)), bad)
        }
        for bad in ["", "--immediately", String(repeating: "ab", count: 32), String(repeating: "AB", count: 32), "r1.1." + String(repeating: "a", count: 63) + "." + String(repeating: "c", count: 32), expect + " --lanes"] {
            XCTAssertNil(MenuBuilder.arguments(.apply(.stop, key: key, expect: bad, lanes: false, immediately: false)), bad)
        }
    }

    func testLoopRowsOfferWhatTheirFlagsAllow() {
        func loop(_ can: [String]?) -> PanelLoop {
            var l = PanelLoop(key: "l000000000001", name: "example-api", state: "supervising", phrase: "Supervising", needsYou: false)
            l.can = can
            return l
        }
        func choices(_ can: [String]?) -> [String] {
            let row = MenuBuilder.build(.read(list([loop(can)]), at: now), now: now).rows.first { $0.kind == .loop }!
            return row.submenu.map { $0.kind == .separator ? "---" : $0.title }
        }
        XCTAssertEqual(choices(["pause", "stop"]), ["Open in Studio", "---", "Pause…", "Stop…"])
        XCTAssertEqual(choices(["stop", "resume"]), ["Open in Studio", "---", "Resume…", "Stop…"])
        XCTAssertEqual(choices(["pause", "resume"]), ["Open in Studio", "---", "Pause…", "Resume…"])
        XCTAssertEqual(choices(["resume", "enable", "take-over"]), ["Open in Studio", "---", "Resume…"], "a change this menu does not know is not offered")
        for can in [nil, [], ["enable"]] as [[String]?] {
            XCTAssertEqual(choices(can), [], "\(String(describing: can))")
            let row = MenuBuilder.build(.read(list([loop(can)]), at: now), now: now).rows.first { $0.kind == .loop }!
            XCTAssertEqual(row.command, .openLoop(key: "l000000000001"))
        }
        let row = MenuBuilder.build(.read(list([loop(["pause", "stop"])]), at: now), now: now).rows.first { $0.kind == .loop }!
        XCTAssertNil(row.command)
        XCTAssertTrue(row.isEnabled)
        XCTAssertEqual(row.accessibilityHelp, "Shows this loop's details and what you can do with it.")
        XCTAssertEqual(row.submenu.compactMap(\.command), [.openLoop(key: "l000000000001"), .review(.pause, key: "l000000000001"), .review(.stop, key: "l000000000001")])
        XCTAssertTrue(row.submenu.filter { $0.kind != .separator }.allSatisfy { !$0.accessibilityHelp.isEmpty && !$0.symbol.isEmpty })
        XCTAssertFalse(row.submenu.contains { if case .apply = $0.command { return true }; return false })
        let other = MenuBuilder.build(.read(list([loop(["stop", "resume"])]), at: now), now: now).rows
        XCTAssertFalse(MenuBuilder.sameShape(MenuBuilder.build(.read(list([loop(["pause", "stop"])]), at: now), now: now).rows, other))
    }

    func testTopLevelMenuOpensStudioAndOmitsManagementButton() {
        var status = PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil)
        status.exposure = "While changes are allowed, anyone who can use this browser window can pause, stop and resume loops."
        let model = MenuBuilder.build(.read(three, at: now), now: now, panel: status)
        XCTAssertEqual(model.rows.first?.command, .openStudio)
        XCTAssertFalse(model.rows.contains { $0.title.contains("Management") })
        XCTAssertFalse(model.rows.contains { $0.command == .openPanel || $0.title == "Open Classic Panel" })
    }

    func testBadgeAndNeedsLine() {
        func model(_ needs: Int, _ unread: Int) -> MenuModel { MenuBuilder.build(.read(list([], needsYou: needs, unread: unread), at: now), now: now) }
        XCTAssertEqual(model(0, 0).badge, "")
        XCTAssertEqual(model(0, 0).iconAccessibilityLabel, "looptender")
        XCTAssertFalse(text(model(0, 0)).contains { $0.contains("need") })
        XCTAssertEqual(text(model(3, 0))[1], "3 loops need you")
        XCTAssertEqual(text(model(1, 1))[1], "1 loop can't be read")
        XCTAssertEqual(text(model(3, 2))[1], "1 loop needs you, 2 can't be read")
        XCTAssertEqual(model(1, 1).rows[1].symbol, "questionmark.circle")
        XCTAssertEqual(model(3, 2).rows[1].symbol, "exclamationmark.circle.fill")
        XCTAssertEqual(model(3, 2).badge, "3")
        XCTAssertEqual(model(250, 0).badge, "99+")
        func badge(_ l: PanelList) -> String { MenuBuilder.build(.read(l, at: now), now: now).badge }
        XCTAssertEqual(badge(list(three.loops)), "")
        XCTAssertEqual(badge(list([])), "", "no loops registered, read completely, is all clear")
        XCTAssertEqual(badge(list([], registry: "unavailable")), "?")
        XCTAssertEqual(MenuBuilder.build(.read(list([], registry: "unavailable"), at: now), now: now).iconAccessibilityLabel, "looptender, the list of loops can't be read")
        XCTAssertEqual(badge(list(three.loops, complete: false)), "?")
        XCTAssertEqual(MenuBuilder.build(.read(list(three.loops, complete: false), at: now), now: now).iconAccessibilityLabel, "looptender, not every loop was read")
        XCTAssertEqual(badge(PanelList(schemaVersion: 1, registry: "available", complete: true, allClear: false, needsYou: 0, unread: 0, omitted: 3, loops: three.loops)), "?",
                       "a list that leaves loops out cannot say all clear unless the CLI does")
        XCTAssertEqual(badge(list(three.loops, needsYou: 2, complete: false)), "2", "a count is shown whenever there is one")
        for reading in [MenuReading.notRead, .reading] {
            XCTAssertEqual(MenuBuilder.build(reading, now: now).badge, "")
        }
        for reading in [MenuReading.unsupported, .unavailable] {
            XCTAssertEqual(MenuBuilder.build(reading, now: now).badge, "?")
            XCTAssertEqual(MenuBuilder.build(reading, now: now).iconAccessibilityLabel, "looptender, can't be read")
        }
    }

    func testStatusLineSaysWhatWasRead() {
        func last(_ reading: MenuReading, notice: String? = nil, refreshing: Bool = false) -> String {
            MenuBuilder.build(reading, now: now, notice: notice, refreshing: refreshing).rows.last!.title
        }
        XCTAssertEqual(last(.read(three, at: now)), "Read just now")
        XCTAssertEqual(last(.read(three, at: now.addingTimeInterval(-59))), "Read just now")
        XCTAssertEqual(last(.read(three, at: now.addingTimeInterval(-3599))), "Read 59 min ago")
        XCTAssertEqual(last(.read(three, at: now.addingTimeInterval(-7300))), "Read 2 h ago")
        XCTAssertEqual(last(.read(three, at: now.addingTimeInterval(-200_000))), "Read more than a day ago")
        XCTAssertEqual(last(.read(three, at: now.addingTimeInterval(30))), "Read just now", "a clock that moved back is not a negative age")
        XCTAssertEqual(last(.read(list([]), at: now)), "No loops are registered. Read just now.")
        XCTAssertEqual(last(.read(list([], registry: "unavailable"), at: now)), "The list of loops could not be read. Read just now.")
        XCTAssertEqual(last(.read(list(three.loops, needsYou: 1, complete: false), at: now)), "Not every loop was read. Read just now.")
        XCTAssertEqual(last(.read(list(three.loops, omitted: 4), at: now)), "Read just now")
        XCTAssertTrue(MenuBuilder.build(.read(list(three.loops, omitted: 4), at: now), now: now).rows.contains { $0.title == "All 7 Loops in Studio" && $0.command == .openStudio })
        XCTAssertEqual(last(.unsupported), "The menu and looptender are different versions. Use Studio.")
        XCTAssertEqual(last(.unavailable), "Can't reach looptender. Run keepgoing doctor.")
        XCTAssertEqual(last(.read(three, at: now), refreshing: true), "Reading…")
        XCTAssertEqual(last(.read(three, at: now), notice: "The panel could not be opened. Run keepgoing panel in a terminal."), "The panel could not be opened. Run keepgoing panel in a terminal.")
        XCTAssertEqual(MenuBuilder.build(.read(three, at: now), now: now, refreshing: true).rows.filter { $0.kind == .loop }.count, 2)
    }

    func testLongNamesHundredLoopsAndUnknownStates() {
        let long = "example-monorepo-migration-of-the-billing-service-phase-one"
        let sibling = "example-monorepo-migration-of-the-billing-service-phase-two"
        let hostile = "example\u{0007}-loop\nsecond\u{2028}line"
        var loops = [loop(1, long, "supervising", "Supervising"), loop(2, sibling, "supervising", "Supervising"),
                     loop(3, hostile, "a_state_from_a_newer_build", String(repeating: "A very long phrase from a newer build ", count: 4))]
        for i in 4...100 { loops.append(loop(i, "example-loop-\(i)", "off", "Off")) }
        let model = MenuBuilder.build(.read(list(loops), at: now), now: now)
        let rows = model.rows.filter { $0.kind == .loop }
        XCTAssertEqual(rows.count, 3)
        let other = model.rows.first { $0.title.hasPrefix("Other loops") }
        XCTAssertEqual(other?.title, "Other loops (97)")
        XCTAssertEqual(other?.submenu.count, MenuBuilder.maxLoops * 2)
        XCTAssertEqual(model.rows.first { $0.title == "All 100 Loops in Studio" }?.command, .openStudio)
        XCTAssertNil(MenuBuilder.build(.read(list(Array(loops.prefix(25))), at: now), now: now).rows.first { $0.title.hasPrefix("All ") })
        XCTAssertEqual(MenuBuilder.build(.read(list(Array(loops.prefix(10)), omitted: 30), at: now), now: now).rows.first { $0.title.hasPrefix("All ") }?.title, "All 40 Loops in Studio")
        let singleLong = MenuBuilder.build(.read(list([loop(1, long, "supervising", "Supervising")]), at: now), now: now).rows.first { $0.kind == .loop }!
        XCTAssertEqual(singleLong.title.count, MenuBuilder.maxName)
        XCTAssertTrue(singleLong.title.hasSuffix("…"))
        XCTAssertTrue(singleLong.title.hasPrefix("example-monorepo-migration-"))
        XCTAssertFalse(singleLong.title.contains("phase"), "the end is what is cut")
        XCTAssertEqual(rows[0].title.count, MenuBuilder.maxName)
        XCTAssertEqual(rows[1].title.count, MenuBuilder.maxName)
        XCTAssertNotEqual(rows[0].title, rows[1].title)
        XCTAssertTrue(rows[0].title.hasPrefix("example-monorepo-migrati"))
        XCTAssertTrue(rows[0].title.hasSuffix("one"))
        XCTAssertTrue(rows[1].title.hasSuffix("two"))
        XCTAssertEqual(rows[0].toolTip, long, "the full name is still reachable")
        XCTAssertEqual(rows[1].toolTip, sibling)
        XCTAssertEqual(rows[0].accessibilityLabel, long + ", Working")
        XCTAssertEqual(rows[2].title, "example-loopsecondline", "control characters and line separators never reach the menu")
        XCTAssertEqual(rows[2].symbol, "questionmark.circle", "a state this build does not know gets the unknown symbol")
        XCTAssertEqual(rows[2].detail.count, 24, "a phrase cannot set the menu's width")
        XCTAssertTrue(rows.allSatisfy { $0.isEnabled && !$0.symbol.isEmpty })
        XCTAssertEqual(Contract.text("a\u{200D}b\u{200C}c\u{200B}\u{0000}"), "a\u{200D}b\u{200C}c")
        for state in ["waiting_for_you", "unknown", "checks_failing", "not_checked_recently", "waiting_on_limit", "supervising", "outside_hours", "paused", "off", "stopped", "finished"] {
            XCTAssertNotNil(MenuBuilder.symbols[state], state)
        }
        XCTAssertEqual(MenuBuilder.symbols.values.filter { $0.hasSuffix(".fill") }, ["exclamationmark.circle.fill"])
    }
    func testAnOpenMenuCanBeUpdatedInPlaceOnlyWhenItsRowsAreTheSame() {
        let before = MenuBuilder.build(.read(three, at: now.addingTimeInterval(-600)), now: now)
        let reading = MenuBuilder.build(.read(three, at: now.addingTimeInterval(-600)), now: now, refreshing: true)
        let after = MenuBuilder.build(.read(three, at: now), now: now)
        XCTAssertTrue(MenuBuilder.sameShape(before.rows, reading.rows))
        XCTAssertTrue(MenuBuilder.sameShape(before.rows, after.rows))
        var changed = three.loops
        changed.removeLast()
        XCTAssertFalse(MenuBuilder.sameShape(before.rows, MenuBuilder.build(.read(list(changed, needsYou: 1), at: now), now: now).rows))
        XCTAssertFalse(MenuBuilder.sameShape(before.rows, MenuBuilder.build(.read(list(three.loops), at: now), now: now).rows))
        XCTAssertFalse(MenuBuilder.sameShape(before.rows, MenuBuilder.build(.read(three, at: now), now: now, panel: PanelStatus(schemaVersion: 1, running: true, idleRemainingSeconds: 60)).rows))
    }

    func testPanelListContract() throws {
        func reply(_ loops: String, version: Int = 1, registry: String = "available", needs: Int = 1, unread: Int = 0, extra: String = "") -> Data {
            Data("{\"schemaVersion\":\(version),\"readAt\":\"2030-01-01T12:00:00Z\",\"registry\":\"\(registry)\",\"complete\":true,\"allClear\":false,\"needsYou\":\(needs),\"unread\":\(unread),\"omitted\":0,\"loops\":[\(loops)]\(extra)}".utf8)
        }
        let one = "{\"key\":\"l0123456789ab\",\"name\":\"example-api\",\"state\":\"waiting_for_you\",\"phrase\":\"Waiting for you\",\"needsYou\":true,\"addedLater\":1}"
        let parsed = try Contract.panelList(reply(one, extra: ",\"addedLater\":true"), exit: 0)
        XCTAssertEqual(parsed.loops, [PanelLoop(key: "l0123456789ab", name: "example-api", state: "waiting_for_you", phrase: "Waiting for you", needsYou: true)])
        XCTAssertNil(parsed.loops[0].can, "a CLI from before can is still read")
        let withCan = try Contract.panelList(reply(one.replacingOccurrences(of: "\"addedLater\":1", with: "\"can\":[\"pause\",\"stop\"]")), exit: 0)
        XCTAssertEqual(withCan.loops[0].can, ["pause", "stop"])
        XCTAssertEqual(try Contract.panelList(reply("", registry: "unavailable", needs: 0), exit: 1).loops, [])
        XCTAssertThrowsError(try Contract.panelList(reply(one, version: 2), exit: 0)) { XCTAssertEqual(String(describing: $0), "unsupported") }
        let invalid: [(Data, Int32)] = [
            (reply(one), 1), (reply("", registry: "unavailable", needs: 0), 0), (reply(one + "," + one), 0),
            (reply(one.replacingOccurrences(of: "l0123456789ab", with: "loop_0123456789abcdef0123456789abcdef")), 0),
            (reply(one.replacingOccurrences(of: "example-api", with: "")), 0), (reply(one.replacingOccurrences(of: "example-api", with: "\\u0007\\u2028")), 0),
            (reply(one, needs: 0, unread: 1), 0),
            (Data("fictional-private-bad-json".utf8), 0), (Data(), 0),
        ]
        for (data, exit) in invalid {
            XCTAssertThrowsError(try Contract.panelList(data, exit: exit)) { error in
                XCTAssertEqual(String(describing: error), "invalidResponse")
            }
        }
    }

    func testNoProgressIsShownOnTheRowAndIsNeverANeed() throws {
        let json = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"loops":[{"key":"l0123456789ab","name":"example-api","state":"supervising","phrase":"Supervising","needsYou":false,"noProgress":"No progress: 8 messages with no recorded change to its repositories in 3 h."},{"key":"l0123456789ac","name":"example-web","state":"supervising","phrase":"Supervising","needsYou":false}]}"#
        let list = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        XCTAssertEqual(list.loops[0].noProgress, "No progress: 8 messages with no recorded change to its repositories in 3 h.")
        XCTAssertNil(list.loops[1].noProgress)
        let model = MenuBuilder.build(.read(list, at: now), now: now)
        let rows = model.rows.filter { $0.kind == .loop }
        XCTAssertEqual(rows.map { $0.detail }, ["Working", "Working"])
        XCTAssertEqual(rows[0].accessibilityLabel, "example-api, Working")
        XCTAssertTrue(rows[0].submenu.contains { $0.title == "No progress: 8 messages with no recorded change to its repositories in 3 h." })
        XCTAssertTrue(rows[1].submenu.isEmpty || !rows[1].submenu.contains { $0.title.hasPrefix("No progress") })
        XCTAssertEqual(model.badge, "")
    }

    func testFreshnessIsShownInTheCLIsWordsAndOffersNothingToRun() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,
         "installedBuild":"v0.2.0","buildFreshness":{"text":"Build v0.2.0 installed 3 h ago · 1 supervisor on it · 2 not on it","onIt":1,"notOnIt":2},
         "loops":[{"key":"l000000000001","name":"example-api","state":"supervising","phrase":"Supervising","needsYou":false,"buildFreshness":{"state":"current","text":"v0.2.0"}},
                  {"key":"l000000000002","name":"example-docs","state":"supervising","phrase":"Supervising","needsYou":false,"buildFreshness":{"state":"pending","text":"Update pending · switches at next check"}},
                  {"key":"l000000000003","name":"example-site","state":"paused","phrase":"Paused","needsYou":false,"can":["resume"],"buildFreshness":{"state":"older","text":"Older build · restart the supervisor to update","detail":"Runs v0.1.0.","action":"This ends the supervisor and starts nothing, so until you start it again the loop has no supervisor. The loop stays held; this does not resume it.","command":"looptender daemon-shutdown -c CONFIG"}}]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)
        let lines = text(model)
        XCTAssertTrue(lines.contains("2 supervisors not on the installed build"))
        XCTAssertFalse(lines.contains { $0.hasPrefix("Build v0.2.0 installed") })
        XCTAssertTrue(lines.contains("example-api | Working"))
        XCTAssertTrue(lines.contains("example-docs | Working"), "the build is in the submenu, not on the row")
        let docs = try XCTUnwrap(model.rows.first { $0.title == "example-docs" })
        XCTAssertTrue(docs.submenu.contains { $0.title == "Update pending · switches at next check" })
        let other = try XCTUnwrap(model.rows.first { $0.title.hasPrefix("Other loops") })
        let older = try XCTUnwrap(other.submenu.first { $0.title == "example-site" })
        XCTAssertEqual(older.detail, "Paused")
        XCTAssertEqual(older.submenu.filter { $0.kind == .status }.map(\.title), ["Older build · restart the supervisor to update", "Runs v0.1.0.", "This ends the supervisor and starts nothing, so until you start it again the loop has no supervisor. The loop stays held; this does not resume it.", "Run: looptender daemon-shutdown -c CONFIG"])
        XCTAssertEqual(older.submenu.compactMap(\.command), [.openLoop(key: "l000000000003"), .review(.resume, key: "l000000000003")])
        let plain = MenuBuilder.build(.read(three, at: now.addingTimeInterval(-130)), now: now)
        XCTAssertFalse(text(plain).contains { $0.contains("installed") || $0.contains("Older build") })
    }
    func testBuildsAreShownPerLoopAndOnceAtTheFoot() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,
         "installedBuild":"v0.2.0","futureField":1,
         "loops":[{"key":"l000000000001","name":"example-api","state":"supervising","phrase":"Supervising","needsYou":false,"recordedBuild":"v0.1.0","buildDiffers":true},
                  {"key":"l000000000002","name":"example-docs","state":"supervising","phrase":"Supervising","needsYou":false,"recordedBuild":"v0.2.0","buildDiffers":false},
                  {"key":"l000000000003","name":"example-site","state":"supervising","phrase":"Supervising","needsYou":false}]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)
        XCTAssertEqual(text(model), [
            "Open Studio", "---", "Working",
            "example-api | Working", "example-docs | Working", "example-site | Working",
            "---", "Quit looptender Menu", "---", "Read just now · looptender v0.2.0"])
        XCTAssertEqual(model.rows.first { $0.title == "example-api" }?.submenu.first?.title, "last check ran v0.1.0 · installed v0.2.0")
        XCTAssertEqual(model.rows.first { $0.title == "example-docs" }?.submenu.first?.title, "v0.2.0")
        XCTAssertTrue(model.rows.first { $0.title == "example-site" }!.submenu.isEmpty)
        let plain = MenuBuilder.build(.read(three, at: now.addingTimeInterval(-130)), now: now)
        XCTAssertFalse(text(plain).contains { $0.contains("looptender v") || $0.contains("last check ran") })
    }
    func testProviderModelAndAMovedHoldAreInTheSubmenu() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":false,"needsYou":2,"unread":0,"omitted":0,
         "loops":[{"key":"l000000000001","name":"example-codex-loop","state":"waiting_for_you","phrase":"Moved: resume to start","needsYou":true,"provider":"claude-code","model":"example-model","reason":"It was moved to a new thread and waits for you to resume it.",
                   "moved":{"held":true,"text":"Moved to its new thread. Resuming it is the one action needed."}},
                  {"key":"l000000000002","name":"example-docs","state":"waiting_for_you","phrase":"Waiting for you","needsYou":true,"provider":"codex"},
                  {"key":"l000000000003","name":"example-site","state":"supervising","phrase":"Supervising","needsYou":false}]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)
        let rows = text(model)
        XCTAssertTrue(rows.contains("example-codex-loop | Needs you"))
        XCTAssertTrue(rows.contains("example-docs | Needs you"))
        let moved = try XCTUnwrap(model.rows.first { $0.title == "example-codex-loop" })
        XCTAssertEqual(moved.submenu.prefix(2).map(\.title), ["It was moved to a new thread and waits for you to resume it.", "claude-code example-model"])
        XCTAssertTrue(try XCTUnwrap(model.rows.first { $0.title == "example-docs" }).submenu.contains { $0.title == "codex" })
        XCTAssertEqual(moved.accessibilityLabel, "example-codex-loop, Needs you")
        XCTAssertTrue(rows.contains("example-site | Working"))
    }
    func testAPausedLoopThatStillWaitsForYouHasTheNeedsYouSymbol() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":false,"needsYou":1,"unread":0,"omitted":0,
         "loops":[{"key":"l000000000001","name":"example-paused-waiting","state":"paused","phrase":"Paused \u{00B7} also waiting for you","needsYou":true},
                  {"key":"l000000000002","name":"example-paused","state":"paused","phrase":"Paused","needsYou":false}]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)
        let rows = model.rows.filter { $0.kind == .loop }
        XCTAssertEqual(rows.count, 1)
        XCTAssertEqual(rows[0].symbol, "exclamationmark.circle.fill")
        XCTAssertEqual(rows[0].tone, .needsYou)
        XCTAssertEqual(rows[0].detail, "Needs you")
        let inside = try XCTUnwrap(model.rows.first { $0.title.hasPrefix("Other loops") }).submenu
        XCTAssertEqual(inside.map(\.symbol), ["pause.circle"])
        XCTAssertEqual(inside.map(\.tone), [.quiet])
    }
    func testEveryStateHasAToneAndOnlyWaitingForYouIsNeedsYou() {
        XCTAssertEqual(Set(MenuBuilder.tones.keys), Set(MenuBuilder.symbols.keys))
        for state in MenuBuilder.symbols.keys {
            XCTAssertNotNil(MenuBuilder.tones[state], state)
        }
        XCTAssertEqual(MenuBuilder.tones.filter { $0.value == .needsYou }.map(\.key), ["waiting_for_you"])
        XCTAssertEqual(MenuBuilder.tones["supervising"], .supervising)
        XCTAssertEqual(MenuBuilder.tones["waiting_on_limit"], .limit)
        XCTAssertEqual(MenuBuilder.tones["checks_failing"], .failing)
        for quiet in ["unknown", "not_checked_recently", "outside_hours", "paused", "off", "stopped", "finished"] {
            XCTAssertEqual(MenuBuilder.tones[quiet], .quiet, quiet)
        }
        let model = MenuBuilder.build(.read(three, at: now), now: now)
        XCTAssertEqual(model.rows[0].tone, .quiet)
        XCTAssertEqual(model.rows[1].tone, .needsYou)
        let loops = model.rows.filter { $0.kind == .loop }
        XCTAssertEqual(loops.map(\.tone), [.needsYou, .supervising])
        XCTAssertEqual(model.rows.first { $0.title.hasPrefix("Other loops") }?.submenu.map(\.tone), [.quiet])
        let unreadOnly = MenuBuilder.build(.read(list([], needsYou: 1, unread: 1), at: now), now: now)
        XCTAssertEqual(unreadOnly.rows[1].tone, .quiet)
    }

    func testBrandMarkIsATemplateImageAtTheRequestedSize() {
        let standard = BrandMark.image(size: 18)
        XCTAssertTrue(standard.isTemplate)
        XCTAssertEqual(standard.size, NSSize(width: 18, height: 18))
        let larger = BrandMark.image(size: 24)
        XCTAssertTrue(larger.isTemplate)
        XCTAssertEqual(larger.size, NSSize(width: 24, height: 24))
    }

    func testObservedSessionpipeLoopsShowRoleLabelCheckingActionsAndOmitStop() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":false,"needsYou":1,"unread":0,"omitted":0,
         "loops":[
           {"key":"l000000000001","name":"observed-claude-code-11111111","state":"supervising","phrase":"Supervising","needsYou":false,"can":["pause","stop"],"observed":true,"observedWakes":false,"provider":"sessionpipe"},
           {"key":"l000000000002","name":"observed-claude-code-22222222","state":"waiting_for_you","phrase":"Waiting for you","needsYou":true,"can":["pause","resume","stop"],"observed":true,"observedWakes":true,"provider":"sessionpipe","reason":"It is held for a person."}
         ]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)

        let neverWoken = try XCTUnwrap(model.rows.first { $0.title == "observed-claude-code-11111111" })
        XCTAssertTrue(neverWoken.submenu.contains { $0.title == "Observed, never woken" })
        XCTAssertTrue(neverWoken.submenu.contains { $0.title == "Pause checking…" && $0.command == .review(.pause, key: "l000000000001") })
        XCTAssertFalse(neverWoken.submenu.contains { $0.title.hasPrefix("Stop") || $0.command == .review(.stop, key: "l000000000001") })

        let wakeOnly = try XCTUnwrap(model.rows.first { $0.title == "observed-claude-code-22222222" })
        XCTAssertTrue(wakeOnly.submenu.contains { $0.title == "Observed, wakes enabled" })
        XCTAssertTrue(wakeOnly.submenu.contains { $0.title == "Pause checking…" })
        XCTAssertTrue(wakeOnly.submenu.contains { $0.title == "Resume checking…" && $0.command == .review(.resume, key: "l000000000002") })
        XCTAssertFalse(wakeOnly.submenu.contains { $0.title.hasPrefix("Stop") || $0.command == .review(.stop, key: "l000000000002") })
    }

    func testMenuOffersArchiveForActiveAndUnarchiveForArchivedLoopsAndFoldsInactive() throws {
        let json = """
        {"schemaVersion":1,"readAt":"2030-01-01T12:00:00Z","registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"archived":1,"inactive":1,
         "loops":[
           {"key":"l000000000001","name":"example-active","state":"supervising","phrase":"Supervising","needsYou":false,"can":["pause","stop","archive"]},
           {"key":"l000000000002","name":"example-stale","state":"not_checked_recently","phrase":"Not checked recently","needsYou":false,"inactive":true,"can":["pause","stop","archive"]},
           {"key":"l000000000003","name":"example-old","state":"archived","phrase":"Archived","needsYou":false,"archived":{"at":"2030-01-01T00:00:00Z","hold":"paused"},"can":["unarchive"]}
         ]}
        """
        let decoded = try JSONDecoder().decode(PanelList.self, from: Data(json.utf8))
        let model = MenuBuilder.build(.read(decoded, at: now), now: now)
        let top = model.rows.filter { $0.kind == .loop }
        XCTAssertEqual(top.map(\.title), ["example-active"])
        let activeSubmenu = try XCTUnwrap(top.first?.submenu)
        XCTAssertEqual(activeSubmenu.last?.title, "Archive…")
        XCTAssertEqual(activeSubmenu.last?.command, .review(.archive, key: "l000000000001"))

        let other = try XCTUnwrap(model.rows.first { $0.title.hasPrefix("Other loops") })
        XCTAssertEqual(other.title, "Other loops (2)")
        let staleRow = try XCTUnwrap(other.submenu.first { $0.title == "example-stale" })
        XCTAssertTrue(staleRow.submenu.contains { $0.title == "Inactive for 3+ days" })
        XCTAssertTrue(staleRow.submenu.contains { $0.title == "Archive…" && $0.command == .review(.archive, key: "l000000000002") })

        let archRow = try XCTUnwrap(other.submenu.first { $0.title == "example-old" })
        XCTAssertTrue(archRow.submenu.contains { $0.title == "Unarchive…" && $0.command == .review(.unarchive, key: "l000000000003") })
        XCTAssertFalse(archRow.submenu.contains { $0.title == "Archive…" })
        XCTAssertNil(MenuBuilder.arguments(.reviewAll(.archive)))
        XCTAssertNil(MenuBuilder.arguments(.reviewAll(.unarchive)))
    }

    func testLaunchEnvironmentWarningSurfacesWithoutLeakingIdentifiers() {
        XCTAssertNil(MenuBuilder.launchEnvironmentWarning([:]))
        XCTAssertNil(MenuBuilder.launchEnvironmentWarning(["HOME": "/private/example"]))
        for marker in ["BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP", "LOOPTENDER_MENU_ORIGIN"] {
            XCTAssertEqual(MenuBuilder.launchEnvironmentWarning([marker: ""]), "Opened at an agent's request · limited", marker)
        }

        let bbWarning = MenuBuilder.launchEnvironmentWarning(["BB_THREAD_ID": "thr_example_secret"])
        XCTAssertEqual(bbWarning, "Opened at an agent's request · limited")
        XCTAssertFalse(bbWarning?.contains("thr_example_secret") ?? true)

        let supervisedWarning = MenuBuilder.launchEnvironmentWarning(["LOOPTENDER_SUPERVISED_LOOP": "/private/example/state"])
        XCTAssertEqual(supervisedWarning, bbWarning)
        XCTAssertFalse(supervisedWarning?.contains("/private/example/state") ?? true)

        let bothWarning = MenuBuilder.launchEnvironmentWarning([
            "BB_THREAD_ID": "thr_example_secret",
            "LOOPTENDER_SUPERVISED_LOOP": "/private/example/state",
        ])
        XCTAssertEqual(bothWarning, bbWarning)
        XCTAssertEqual(MenuBuilder.launchEnvironmentWarning([:], arguments: ["/example/LooptenderMenu", "--opened-for-agent"]), bbWarning)
        XCTAssertEqual(MenuBuilder.launchEnvironmentWarning(["LOOPTENDER_MENU_ORIGIN": ""]), bbWarning)
        XCTAssertNil(MenuBuilder.launchEnvironmentWarning([:], arguments: ["/example/LooptenderMenu", "--opened-for-agents"]))

        let model = MenuBuilder.build(.read(three, at: now), now: now, launchWarning: bbWarning)
        XCTAssertEqual(model.rows[0].title, "Open Studio")
        XCTAssertEqual(model.rows[1].kind, .status)
        XCTAssertEqual(model.rows[1].title, bbWarning)
        XCTAssertFalse(model.rows[1].isEnabled)
        XCTAssertNil(model.rows[1].command)
        XCTAssertEqual(model.rows[2].kind, .status)
        XCTAssertEqual(model.rows[2].title, "Quit and open Looptender yourself for full controls")
        XCTAssertNil(model.rows[2].command)
    }

    func testALimitedMenuOfEitherKindMarksItsCommandsAndOffersNoResume() {
        let kinds: [(name: String, arguments: [String], environment: [String: String])] = [
            ("opened at an agent's request", ["/example/LooptenderMenu", "--opened-for-agent"], ["HOME": "/private/example"]),
            ("started from a BB thread", ["/example/LooptenderMenu"], ["HOME": "/private/example", "BB_THREAD_ID": "thr_example0001"]),
            ("started from a supervised loop", ["/example/LooptenderMenu"], ["HOME": "/private/example", "LOOPTENDER_SUPERVISED_LOOP": "/private/example/state"]),
            ("started from a supervised loop, older name", ["/example/LooptenderMenu"], ["HOME": "/private/example", "KEEPGOING_SUPERVISED_LOOP": "/private/example/state"]),
            ("relaunched by a limited menu's command", ["/example/LooptenderMenu"], ["HOME": "/private/example", "LOOPTENDER_MENU_ORIGIN": "agent-request"]),
        ]
        let held = PanelLoop(key: "l000000000001", name: "example-api", state: "awaiting_user", phrase: "Waiting for you", needsYou: true, can: ["pause", "resume", "stop"])
        for kind in kinds {
            let limited = MenuLimit.limited(arguments: kind.arguments, environment: kind.environment)
            XCTAssertTrue(limited, kind.name)
            let env = LocalClient.environment(kind.environment, limited: limited)
            XCTAssertEqual(env, ["HOME": "/private/example", "PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LOOPTENDER_MENU_ORIGIN": "agent-request"], kind.name)
            let titles = MenuBuilder.loopChoices(held, limited: limited).map(\.title)
            XCTAssertTrue(titles.contains("Pause…") && titles.contains("Stop…"), kind.name)
            XCTAssertFalse(titles.contains { $0.hasPrefix("Resume") }, kind.name)
            let warning = MenuBuilder.launchEnvironmentWarning(kind.environment, arguments: kind.arguments)
            XCTAssertEqual(warning, "Opened at an agent's request · limited", kind.name)
            XCTAssertNil(MenuCommand.openStudio.fullManagementOpening(launchWarning: warning), kind.name)
            let toggles = MenuBuilder.noticeRows(NoticeView(recent: [], on: ["limit": true]), now: now, limited: limited).last?.submenu ?? []
            XCTAssertFalse(toggles.isEmpty, kind.name)
            XCTAssertTrue(toggles.allSatisfy { $0.command == nil && $0.kind == .status }, kind.name)
        }
        XCTAssertTrue(MenuLimit.limited(arguments: ["/example/LooptenderMenu"], environment: ["HOME": "/private/example", "BB_THREAD_ID": ""]))
        let person = MenuLimit.limited(arguments: ["/example/LooptenderMenu"], environment: ["HOME": "/private/example"])
        XCTAssertFalse(person)
        XCTAssertEqual(LocalClient.environment(["HOME": "/private/example"], limited: person), ["HOME": "/private/example", "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"])
        XCTAssertTrue(MenuBuilder.loopChoices(held, limited: person).contains { $0.title == "Resume…" })
        XCTAssertTrue((MenuBuilder.noticeRows(NoticeView(recent: [], on: [:]), now: now, limited: person).last?.submenu ?? []).allSatisfy { $0.command != nil })
    }
}
