import XCTest
@testable import KeepgoingMenuCore

final class ControlsTests: XCTestCase {
    let key = "l0123456789ab"
    let expect = "r1.1893499320." + String(repeating: "c1", count: 32) + "." + String(repeating: "d2", count: 16)
    let lines = ["Now: Supervising. Last check: 2 min ago.",
                 "The loop's next check carries out the stop; this review cannot confirm that the session stopped. Nothing is sent until it is resumed.",
                 "This stops the conversation only: its lanes, if it has any, keep running.",
                 "This review expires in 2 min (12:02)."]

    func reviewJSON(action: String = "stop", key: String? = nil, expect: String? = nil, stop: String? = nil, extra: String = "") -> Data {
        let body: [String: Any] = ["action": action, "key": key ?? self.key, "title": "Stop example-api?", "lines": lines, "confirm": "Stop example-api",
                                   "expect": expect ?? self.expect, "expiresAt": "2030-01-01T12:02:00Z", "lost": "keepgoing could not confirm whether example-api was stopped. Check its state before doing anything else.",
                                   "refused": "The panel refused this request before doing anything. Nothing was changed.", "expired": "This review expired. Nothing was changed. Review it again."]
        var json = String(data: try! JSONSerialization.data(withJSONObject: ["schemaVersion": 1, "preview": body], options: [.sortedKeys]), encoding: .utf8)!
        if let stop { json = json.replacingOccurrences(of: "\"title\"", with: "\"stop\":\(stop),\"title\"") }
        return Data((json.dropLast() + extra + "}").utf8)
    }
    func review(_ stop: String? = nil, action: LoopAction = .stop) throws -> Review {
        guard case .review(let r) = try Contract.review(reviewJSON(action: action.rawValue, stop: stop), exit: 0, action: action, key: key) else {
            XCTFail("not a review")
            throw ClientFailure.invalidResponse
        }
        return r
    }

    func testAConfirmationNamesTheLoopByItsShownNameNotItsID() throws {
        let named = PanelLoop(key: key, name: "example-api", state: "supervising", phrase: "Supervising", needsYou: false, naming: PanelNaming(displayName: "Example API"))
        let shown = ConfirmationBuilder.build(try review(), loop: named)
        XCTAssertEqual(shown.messageText, "Stop Example API?")
        XCTAssertEqual(shown.buttons.map(\.title), ["Cancel", "Stop Example API"])
        XCTAssertTrue(shown.informativeText.hasSuffix("\n\nLoop ID: example-api"), shown.informativeText)
        let twin = PanelLoop(key: "l0123456789ac", name: "example-api-2", state: "supervising", phrase: "Supervising", needsYou: false, naming: PanelNaming(displayName: "Example API"))
        var twinBody = try JSONSerialization.jsonObject(with: reviewJSON(key: "l0123456789ac")) as! [String: Any]
        var twinPreview = twinBody["preview"] as! [String: Any]
        twinPreview["title"] = "Stop example-api-2?"
        twinPreview["confirm"] = "Stop example-api-2"
        twinBody["preview"] = twinPreview
        guard case .review(let twinReview) = try Contract.review(JSONSerialization.data(withJSONObject: twinBody), exit: 0, action: .stop, key: "l0123456789ac") else { return XCTFail("not a review") }
        let second = ConfirmationBuilder.build(twinReview, loop: twin)
        XCTAssertEqual(second.messageText, shown.messageText)
        XCTAssertNotEqual(second.informativeText, shown.informativeText)
        XCTAssertTrue(second.informativeText.hasSuffix("\n\nLoop ID: example-api-2"), second.informativeText)
        let unnamed = PanelLoop(key: key, name: "example-api", state: "supervising", phrase: "Supervising", needsYou: false)
        XCTAssertEqual(ConfirmationBuilder.build(try review(), loop: unnamed).messageText, "Stop example-api?")
        var threadBody = try JSONSerialization.jsonObject(with: reviewJSON()) as! [String: Any]
        var threadPreview = threadBody["preview"] as! [String: Any]
        threadPreview["title"] = "Stop bb-thr-example1?"
        threadPreview["confirm"] = "Stop bb-thr-example1"
        threadBody["preview"] = threadPreview
        guard case .review(let threadReview) = try Contract.review(JSONSerialization.data(withJSONObject: threadBody), exit: 0, action: .stop, key: key) else { return XCTFail("not a review") }
        let threadNamed = ConfirmationBuilder.build(threadReview, loop: PanelLoop(key: key, name: "bb-thr-example1", state: "supervising", phrase: "Supervising", needsYou: false))
        XCTAssertEqual(threadNamed.messageText, "Stop bb-thr-example1?")
        XCTAssertEqual(threadNamed.buttons.map(\.title), ["Cancel", "Stop bb-thr-example1"])
        let other = PanelLoop(key: "l000000000000", name: "example-api", state: "supervising", phrase: "Supervising", needsYou: false, naming: PanelNaming(displayName: "Another loop"))
        XCTAssertEqual(ConfirmationBuilder.build(try review(), loop: other).messageText, "Stop example-api?")
        XCTAssertEqual(ConfirmationBuilder.build(try review()).buttons.map(\.title), ["Cancel", "Stop example-api"])
    }

    func testReviewContract() throws {
        let r = try review()
        XCTAssertEqual(r.title, "Stop example-api?")
        XCTAssertEqual(r.lines, lines)
        XCTAssertEqual(r.expiresAt, Date(timeIntervalSince1970: 1_893_499_320))
        XCTAssertNil(r.stop, "today's CLI offers no stop options")
        XCTAssertNoThrow(try Contract.review(reviewJSON(extra: ",\"addedLater\":true"), exit: 0, action: .stop, key: key))
        let refused = Data("{\"schemaVersion\":1,\"result\":{\"outcome\":\"refused\",\"text\":\"keepgoing is in the middle of a check on this loop. Nothing was changed.\",\"retry\":true}}".utf8)
        XCTAssertEqual(try Contract.review(refused, exit: 1, action: .stop, key: key),
                       .refused(ChangeResult(outcome: "refused", text: "keepgoing is in the middle of a check on this loop. Nothing was changed.", retry: true)))
        XCTAssertThrowsError(try Contract.review(Data("{\"schemaVersion\":2}".utf8), exit: 0, action: .stop, key: key)) { XCTAssertEqual(String(describing: $0), "unsupported") }
        let invalid: [(Data, Int32, LoopAction)] = [
            (reviewJSON(key: "l000000000000"), 0, .stop), (reviewJSON(action: "pause"), 0, .stop), (reviewJSON(expect: "abc"), 0, .stop),
            (reviewJSON(expect: String(repeating: "C1", count: 32)), 0, .stop), (reviewJSON(), 1, .stop), (refused, 0, .stop),
            (reviewJSON(action: "pause", stop: conversation), 0, .pause),
            (reviewJSON(expect: String(repeating: "c1", count: 32)), 0, .stop),
            (Data("{\"schemaVersion\":1,\"result\":{\"outcome\":\"maybe\",\"text\":\"x\"}}".utf8), 1, .stop),
            (Data("fictional-private-bad-json".utf8), 0, .stop), (Data(), 0, .stop),
        ]
        for (data, exit, action) in invalid {
            XCTAssertThrowsError(try Contract.review(data, exit: exit, action: action, key: key)) { error in
                XCTAssertEqual(String(describing: error), "invalidResponse", String(data: data, encoding: .utf8) ?? "")
            }
        }
    }

    func testAStopConfirmationShowsTheReviewWithCancelAsDefault() throws {
        let c = ConfirmationBuilder.build(try review())
        XCTAssertEqual(c.messageText, "Stop example-api?")
        XCTAssertEqual(c.informativeText, lines.joined(separator: "\n\n"))
        XCTAssertEqual(c.buttons, [
            ConfirmButton(title: "Cancel", destructive: false, command: nil),
            ConfirmButton(title: "Stop example-api", destructive: true, command: .apply(.stop, key: key, expect: expect, lanes: false, immediately: false)),
        ])
        XCTAssertNil(c.defaultButton.command)
        XCTAssertNotNil(MenuBuilder.arguments(c.buttons[1].command!))
    }

    let conversation = "{\"immediately\":true,\"options\":[{\"label\":\"Stop the Conversation\",\"lanes\":false},{\"label\":\"Stop It and Its 3 Lanes\",\"lanes\":true}]}"

    func testAStopWithLanesOffersTheCLIsOptionsAndRunsImmediately() throws {
        let c = ConfirmationBuilder.build(try review(conversation))
        XCTAssertEqual(c.buttons.map(\.title), ["Cancel", "Stop the Conversation", "Stop It and Its 3 Lanes"])
        XCTAssertEqual(c.buttons.map(\.destructive), [false, true, true])
        XCTAssertEqual(c.buttons[1].command, .apply(.stop, key: key, expect: expect, lanes: false, immediately: true))
        XCTAssertEqual(c.buttons[2].command, .apply(.stop, key: key, expect: expect, lanes: true, immediately: true))
        XCTAssertEqual(MenuBuilder.arguments(c.buttons[2].command!), ["client", "apply", "stop", "--loop", key, "--expect", expect, "--lanes", "--immediately", "--json"])
        let other = ConfirmationBuilder.build(try review("{\"immediately\":true,\"options\":[{\"label\":\"Fictional words A\",\"lanes\":false},{\"label\":\"Fictional words B\",\"lanes\":true}]}"))
        XCTAssertEqual(other.buttons.map(\.title), ["Cancel", "Fictional words A", "Fictional words B"])
        let none = ConfirmationBuilder.build(try review("{\"immediately\":true,\"options\":[{\"label\":\"Stop example-api\",\"lanes\":false}]}"))
        XCTAssertEqual(none.buttons.map(\.title), ["Cancel", "Stop example-api"])
        XCTAssertEqual(none.buttons[1].command, .apply(.stop, key: key, expect: expect, lanes: false, immediately: true))
    }

    func testTheDropQueuedOptionAloneDropsQueuedMessages() throws {
        let three = "{\"lanes\":2,\"queued\":4,\"immediately\":true,\"options\":[{\"label\":\"Stop the Conversation\",\"lanes\":false},{\"label\":\"Stop It and Its 2 Lanes\",\"lanes\":true},{\"label\":\"Stop It, Its Lanes and Their 4 Queued Messages\",\"lanes\":true,\"dropQueued\":true}]}"
        let c = ConfirmationBuilder.build(try review(three))
        XCTAssertEqual(c.buttons.map(\.title), ["Cancel", "Stop the Conversation", "Stop It and Its 2 Lanes", "Stop It, Its Lanes and Their 4 Queued Messages"])
        XCTAssertEqual(c.buttons.map(\.destructive), [false, true, true, true])
        XCTAssertNil(c.defaultButton.command)
        let args = c.buttons.dropFirst().map { MenuBuilder.arguments($0.command!)! }
        XCTAssertEqual(args[0], ["client", "apply", "stop", "--loop", key, "--expect", expect, "--immediately", "--json"])
        XCTAssertEqual(args[1], ["client", "apply", "stop", "--loop", key, "--expect", expect, "--lanes", "--immediately", "--json"])
        XCTAssertEqual(args[2], ["client", "apply", "stop", "--loop", key, "--expect", expect, "--lanes", "--immediately", "--drop-queued", "--json"])
        XCTAssertEqual(args.filter { $0.contains("--drop-queued") }.count, 1)
        XCTAssertNil(MenuBuilder.arguments(.apply(.stop, key: key, expect: expect, lanes: false, immediately: true, dropQueued: true)))
        XCTAssertNil(MenuBuilder.arguments(.apply(.pause, key: key, expect: expect, lanes: false, immediately: false, dropQueued: true)))
    }

    func testAnOptionTheMenuDoesNotUnderstandIsNotOfferedAndTheReviewStillIs() throws {
        func titles(_ stop: String) throws -> [String] { ConfirmationBuilder.build(try review(stop)).buttons.map(\.title) }
        let base = "{\"label\":\"Stop the Conversation\",\"lanes\":false}"
        XCTAssertEqual(try titles("{\"immediately\":true,\"options\":[\(base),{\"label\":\"Stop It and Forget Its History\",\"lanes\":true,\"dropHistory\":true}]}"), ["Cancel", "Stop the Conversation"])
        XCTAssertEqual(try titles("{\"immediately\":true,\"options\":[\(base),{\"label\":\"B\",\"lanes\":\"yes\"},{\"label\":\"C\",\"lanes\":true,\"dropQueued\":1},{\"label\":\"D\"}]}"), ["Cancel", "Stop the Conversation"])
        XCTAssertEqual(try titles("{\"immediately\":true,\"options\":[\"fictional\",\(base),7]}"), ["Cancel", "Stop the Conversation"])
        XCTAssertEqual(try titles("{\"immediately\":true,\"options\":[{\"label\":\"X\",\"lanes\":false,\"dropQueued\":true},{\"label\":\"\\u0007\",\"lanes\":true},\(base),{\"label\":\"Again\",\"lanes\":false}]}"), ["Cancel", "Stop the Conversation"])
        for stop in ["{\"immediately\":true,\"options\":[{\"label\":\"Z\",\"lanes\":true,\"future\":1}]}", "{\"immediately\":true,\"options\":[]}", "{\"immediately\":true}"] {
            let c = ConfirmationBuilder.build(try review(stop))
            XCTAssertEqual(c.buttons.map(\.title), ["Cancel", "Stop example-api"], stop)
            XCTAssertEqual(c.buttons[1].command, .apply(.stop, key: key, expect: expect, lanes: false, immediately: true))
        }
        let unreadable = ConfirmationBuilder.build(try review("{\"immediately\":\"soon\",\"options\":[\(base)]}"))
        XCTAssertEqual(unreadable.buttons.map(\.title), ["Cancel", "Stop example-api"])
        XCTAssertEqual(unreadable.buttons[1].command, .apply(.stop, key: key, expect: expect, lanes: false, immediately: false))
        XCTAssertEqual(ConfirmationBuilder.build(try review("{\"immediately\":true,\"options\":[{\"x\":1}]}")).informativeText, lines.joined(separator: "\n\n"))
    }

    func testPauseAndResumeAreNotStyledAsDestructive() throws {
        for action in [LoopAction.pause, .resume] {
            let c = ConfirmationBuilder.build(try review(action: action))
            XCTAssertEqual(c.buttons.map(\.destructive), [false, false])
            XCTAssertEqual(c.buttons[1].command, .apply(action, key: key, expect: expect, lanes: false, immediately: false))
        }
    }

    func testAnExpiredReviewIsNotApplied() throws {
        let r = try review()
        XCTAssertTrue(ConfirmationBuilder.current(r, now: r.expiresAt.addingTimeInterval(-1)))
        XCTAssertFalse(ConfirmationBuilder.current(r, now: r.expiresAt))
    }

    func testAppliedContract() throws {
        let done = Data("{\"schemaVersion\":1,\"result\":{\"outcome\":\"done\",\"text\":\"Stop requested: the next check carries it out.\"}}".utf8)
        XCTAssertEqual(try Contract.applied(done), ChangeResult(outcome: "done", text: "Stop requested: the next check carries it out."))
        XCTAssertEqual(Contract.unfinishedTitle(ChangeResult(outcome: "partial", text: "Example.")), "The stop is saved, but not everything is stopped yet")
        XCTAssertEqual(Contract.unfinishedTitle(ChangeResult(outcome: "uncertain", text: "Example.")), "looptender could not confirm the change")
        XCTAssertEqual(Contract.unfinishedTitle(ChangeResult(outcome: "refused", text: "Example.")), "Nothing was changed")
        for bad in ["{\"schemaVersion\":1}", "{\"schemaVersion\":1,\"result\":{\"outcome\":\"ok\",\"text\":\"x\"}}", "{\"schemaVersion\":1,\"result\":{\"outcome\":\"done\",\"text\":\"\\u0007\"}}", "x"] {
            XCTAssertThrowsError(try Contract.applied(Data(bad.utf8)), bad)
        }
    }

    func testOpenWithControlsAsksFirstAndSaysWhoCanMakeChanges() throws {
        let accountID = "0123456789abcdef0123456789abcdef"
        let exposure = "While changes are allowed, anyone who can use this browser window can pause, stop and resume loops."
        let reply = "{\"schemaVersion\":1,\"running\":true,\"changesAllowed\":false,\"exposure\":\"\(exposure)\"}"
        let readOnly = try Contract.panelStatus(Data(reply.utf8), exit: 0)
        XCTAssertEqual(readOnly.exposure, exposure)
        let restart = try XCTUnwrap(ConfirmationBuilder.openWithControls(readOnly, accountID: accountID))
        XCTAssertEqual(restart.messageText, "Restart the panel for management?")
        XCTAssertTrue(restart.informativeText.hasPrefix("The current panel is stopped first"))
        XCTAssertTrue(restart.informativeText.contains(exposure))
        XCTAssertEqual(restart.buttons.map(\.title), ["Cancel", "Restart for Management"])
        XCTAssertNil(restart.defaultButton.command)
        XCTAssertEqual(restart.buttons[1].command, .openAccountWithChanges(id: accountID))
        var stopped = PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil)
        stopped.exposure = exposure
        let open = try XCTUnwrap(ConfirmationBuilder.openWithControls(stopped, accountID: accountID))
        XCTAssertEqual(open.messageText, "Open Studio for management?")
        XCTAssertEqual(open.buttons.map(\.title), ["Cancel", "Open Studio for Management"])
        XCTAssertTrue(open.informativeText.contains(exposure))
        XCTAssertFalse(open.informativeText.contains("read-only"))
        var allowing = readOnly
        allowing.changesAllowed = true
        allowing.mode = "all"
        XCTAssertNil(ConfirmationBuilder.openWithControls(allowing, accountID: accountID))
        XCTAssertNil(ConfirmationBuilder.openWithControls(PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil), accountID: accountID))
        XCTAssertNil(ConfirmationBuilder.openWithControls(stopped, accountID: "../invalid"))
    }
    func testCombinedRoutesAndQuotaAuthorityIsComplete() throws {
        let accountID = "0123456789abcdef0123456789abcdef"
        let exposure = "While changes are allowed, anyone who can use this browser window can pause, stop and resume loops, replace the file that runs a loop's checks with this panel's build, edit preferred routes and their account selections, and read selected-context Codex subscription quota."
        XCTAssertGreaterThan(exposure.count, 180)
        let data = try JSONSerialization.data(withJSONObject: ["schemaVersion": 1, "running": false, "exposure": exposure])
        let status = try Contract.panelStatus(data, exit: 0)
        let confirmation = try XCTUnwrap(ConfirmationBuilder.openWithControls(status, accountID: accountID))
        XCTAssertTrue(confirmation.informativeText.contains(exposure))
        XCTAssertTrue(confirmation.informativeText.contains("edit preferred routes"))
        XCTAssertTrue(confirmation.informativeText.contains("Codex subscription quota"))
        XCTAssertNil(confirmation.defaultButton.command)
        XCTAssertEqual(confirmation.buttons[1].command, .openAccountWithChanges(id: accountID))
        XCTAssertEqual(Contract.text(exposure).count, 180)
        XCTAssertNotEqual(Contract.text(exposure), exposure)
    }

    func testInvalidPanelAuthorityCannotOfferControls() throws {
        let accountID = "0123456789abcdef0123456789abcdef"
        for exposure in ["", "   ", "Permission\nwith a hidden line", "Permission\u{0000}suffix", "Permission\u{2028}suffix", String(repeating: "a", count: 1025)] {
            let data = try JSONSerialization.data(withJSONObject: ["schemaVersion": 1, "running": false, "exposure": exposure])
            XCTAssertThrowsError(try Contract.panelStatus(data, exit: 0))
            var status = PanelStatus(schemaVersion: 1, running: false, idleRemainingSeconds: nil)
            status.exposure = exposure
            XCTAssertNil(ConfirmationBuilder.openWithControls(status, accountID: accountID))
        }
        XCTAssertEqual(Contract.panelAuthority(String(repeating: "a", count: 1024)), String(repeating: "a", count: 1024))
        XCTAssertNil(Contract.panelAuthority(String(repeating: "é", count: 513)))
    }

    func testArchiveAndUnarchiveConfirmationsAreReviewedAndNotDestructive() throws {
        let archReview = try review(action: .archive)
        let archConf = ConfirmationBuilder.build(archReview)
        XCTAssertNil(archConf.defaultButton.command)
        XCTAssertEqual(archConf.buttons[1].destructive, false)
        XCTAssertEqual(archConf.buttons[1].command, .apply(.archive, key: key, expect: expect, lanes: false, immediately: false))
        XCTAssertEqual(MenuBuilder.arguments(archConf.buttons[1].command!), ["client", "apply", "archive", "--loop", key, "--expect", expect, "--json"])

        let unarchReview = try review(action: .unarchive)
        let unarchConf = ConfirmationBuilder.build(unarchReview)
        XCTAssertEqual(unarchConf.buttons[1].destructive, false)
        XCTAssertEqual(unarchConf.buttons[1].command, .apply(.unarchive, key: key, expect: expect, lanes: false, immediately: false))
        XCTAssertEqual(MenuBuilder.arguments(unarchConf.buttons[1].command!), ["client", "apply", "unarchive", "--loop", key, "--expect", expect, "--json"])
    }

}
