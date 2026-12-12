import XCTest
@testable import KeepgoingMenuCore

final class LoopSectionTests: XCTestCase {
    let now = Date(timeIntervalSince1970: 1_900_000_000)

    func loop(_ i: Int, _ state: String, needs: Bool = false, archived: Bool = false, superseded: Bool? = nil, inactive: Bool? = nil) -> PanelLoop {
        PanelLoop(key: String(format: "l%012x", i), name: "example-loop-\(i)", state: state, phrase: state, needsYou: needs,
                  archived: archived ? PanelArchived(at: "2030-01-01T00:00:00Z") : nil, superseded: superseded, inactive: inactive)
    }

    func list(_ loops: [PanelLoop]) -> PanelList {
        let n = loops.filter { MenuBuilder.group($0) == .needsYou }.count
        return PanelList(schemaVersion: 1, registry: "available", complete: true, allClear: n == 0, needsYou: n, unread: 0, omitted: 0, loops: loops)
    }

    func testEachLoopLandsInOneSection() {
        let cases: [(String, PanelLoop, LoopSection)] = [
            ("held for a person", loop(1, "waiting_for_you", needs: true), .needsYou),
            ("paused and also waiting", loop(2, "paused", needs: true), .needsYou),
            ("supervising", loop(3, "supervising"), .working),
            ("at a limit", loop(4, "waiting_on_limit"), .working),
            ("checks failing", loop(5, "checks_failing"), .working),
            ("a state from a newer build", loop(6, "a_newer_state"), .working),
            ("paused", loop(7, "paused"), .paused),
            ("off", loop(8, "off"), .paused),
            ("finished", loop(9, "finished"), .finished),
            ("stopped", loop(10, "stopped"), .finished),
            ("replaced", loop(11, "supervising", superseded: true), .finished),
            ("replaced and waiting", loop(12, "waiting_for_you", needs: true, superseded: true), .finished),
            ("archived", loop(13, "archived", archived: true), .archived),
            ("archived and replaced", loop(14, "archived", archived: true, superseded: true), .archived),
            ("archived record with a live state", loop(15, "paused", archived: true), .archived),
            ("idle 3+ days, not checked", loop(16, "not_checked_recently", inactive: true), .inactive),
            ("idle 3+ days, stale ask", loop(17, "waiting_for_you", needs: true, inactive: true), .inactive),
            ("idle 3+ days, supervising", loop(18, "supervising", inactive: true), .inactive),
            ("idle 3+ days but paused", loop(19, "paused", inactive: true), .paused),
            ("idle 3+ days but off", loop(20, "off", inactive: true), .paused),
            ("idle 3+ days but finished", loop(21, "finished", inactive: true), .finished),
        ]
        for (name, l, want) in cases {
            XCTAssertEqual(MenuBuilder.section(l), want, name)
            XCTAssertEqual(MenuBuilder.group(l) == .other, ![.needsYou, .working].contains(want), name + ": the top two groups and the badge are unchanged")
        }
    }

    func testSectionsKeepTheirOrderAndHideEmptyOnes() {
        let cases: [(String, [PanelLoop], [LoopSection])] = [
            ("nothing", [], []),
            ("only archived", [loop(1, "archived", archived: true)], [.archived]),
            ("every kind, given backwards", [loop(1, "archived", archived: true), loop(2, "not_checked_recently", inactive: true), loop(3, "finished"),
                                            loop(4, "paused"), loop(5, "supervising"), loop(6, "waiting_for_you", needs: true)],
             [.needsYou, .working, .paused, .finished, .inactive, .archived]),
            ("working and finished", [loop(1, "stopped"), loop(2, "supervising")], [.working, .finished]),
        ]
        for (name, loops, want) in cases {
            XCTAssertEqual(MenuBuilder.sections(loops).map(\.0), want, name)
        }
    }

    func testTheFoldDefaultsAndRemembersChoices() {
        let fresh = SectionFold()
        let open: [(LoopSection, Bool)] = [(.needsYou, true), (.working, true), (.paused, false), (.finished, false), (.inactive, false), (.archived, false)]
        for (s, want) in open { XCTAssertEqual(fresh.isOpen(s), want, s.rawValue) }

        let cases: [(String, [LoopSection], LoopSection, Bool)] = [
            ("fold working", [.working], .working, false),
            ("open archived", [.archived], .archived, true),
            ("open then fold archived", [.archived, .archived], .archived, false),
            ("needs you never folds", [.needsYou], .needsYou, true),
            ("needs you never folds, twice", [.needsYou, .needsYou], .needsYou, true),
            ("other sections untouched", [.paused], .finished, false),
        ]
        for (name, taps, check, want) in cases {
            let after = taps.reduce(fresh) { $0.toggled($1) }
            XCTAssertEqual(after.isOpen(check), want, name)
            XCTAssertEqual(SectionFold(saved: after.saved), after, name + ": survives a save and a read")
        }
        XCTAssertEqual(SectionFold().toggled(.needsYou).saved, [:])
    }

    func testASavedFoldIgnoresWhatItDoesNotKnow() {
        let cases: [(String, [String: Bool], LoopSection, Bool)] = [
            ("empty", [:], .working, true),
            ("a known choice", ["archived": true], .archived, true),
            ("an unknown key", ["otherLoops": true], .archived, false),
            ("needs you can't be saved shut", ["needsYou": false], .needsYou, true),
        ]
        for (name, saved, check, want) in cases {
            let fold = SectionFold(saved: saved)
            XCTAssertEqual(fold.isOpen(check), want, name)
            XCTAssertNil(fold.saved["otherLoops"], name)
            XCTAssertNil(fold.saved["needsYou"], name)
        }
    }

    func testOpenAndFoldedSectionsInTheMenu() {
        let loops = [loop(1, "waiting_for_you", needs: true), loop(2, "supervising"), loop(3, "paused"), loop(4, "archived", archived: true)]
        func headers(_ fold: SectionFold) -> [String] {
            MenuBuilder.build(.read(list(loops), at: now), now: now, fold: fold).rows
                .filter { $0.semanticID?.hasPrefix("section.") == true }
                .map { "\($0.title) \($0.symbol.isEmpty ? "-" : $0.symbol) \($0.submenu.filter { $0.kind == .loop }.count)" }
        }
        let cases: [(String, SectionFold, [String])] = [
            ("default", SectionFold(), ["Needs you (1) - 0", "Working (1) chevron.down 0", "Paused (1) chevron.right 1", "Archived (1) chevron.right 1"]),
            ("working folded", SectionFold().toggled(.working), ["Needs you (1) - 0", "Working (1) chevron.right 1", "Paused (1) chevron.right 1", "Archived (1) chevron.right 1"]),
            ("archived open", SectionFold().toggled(.archived), ["Needs you (1) - 0", "Working (1) chevron.down 0", "Paused (1) chevron.right 1", "Archived (1) chevron.down 0"]),
        ]
        for (name, fold, want) in cases { XCTAssertEqual(headers(fold), want, name) }

        let opened = MenuBuilder.build(.read(list(loops), at: now), now: now, fold: SectionFold().toggled(.archived))
        XCTAssertEqual(opened.rows.filter { $0.kind == .loop }.map(\.title), ["example-loop-1", "example-loop-2", "example-loop-4"])
        let archived = opened.rows.first { $0.semanticID == "section.archived" }!
        XCTAssertEqual(archived.command, .toggleSection("archived"))
        XCTAssertEqual(archived.accessibilityLabel, "Archived, 1")
        let folded = MenuBuilder.build(.read(list(loops), at: now), now: now).rows.first { $0.semanticID == "section.paused" }!
        XCTAssertNil(folded.command)
        XCTAssertEqual(folded.submenu.last?.title, "Show in Menu")
        XCTAssertEqual(folded.submenu.last?.command, .toggleSection("paused"))
        XCTAssertNil(MenuBuilder.arguments(.toggleSection("paused")), "folding runs no command")
    }

    func testANeverEndingArchiveStaysBounded() {
        let loops = (1...60).map { loop($0, "archived", archived: true) }
        let m = MenuBuilder.build(.read(list(loops), at: now), now: now)
        XCTAssertEqual(m.rows.first { $0.semanticID == "section.archived" }?.title, "Archived (60)")
        XCTAssertEqual(m.rows.first { $0.semanticID == "section.archived" }?.submenu.filter { $0.kind == .loop }.count, MenuBuilder.maxLoops)
        XCTAssertEqual(m.rows.first { $0.title == "All 60 Loops in Studio" }?.command, .openStudio)
    }
}
