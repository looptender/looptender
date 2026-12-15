import XCTest
@testable import KeepgoingMenuCore

final class MenuBuildTests: XCTestCase {
    func testCapturedMetadataIsNotReplacedByAnActionReceiptOrUnavailableCLI() {
        var info: [String: Any] = ["CFBundleShortVersionString": "0.1.0", "LooptenderSourceRevision": String(repeating: "a", count: 40)]
        let stamp = MenuBuildStamp.capture(info)
        info["LooptenderSourceRevision"] = String(repeating: "b", count: 40)
        let model = MenuBuilder.build(.unavailable, now: Date(), notice: "Example action completed", buildStamp: stamp)
        XCTAssertEqual(model.rows[1].title, "Menu v0.1.0")
        XCTAssertEqual(model.rows[1].toolTip, "Menu 0.1.0 · build aaaaaaaa")
        XCTAssertEqual(model.rows[2].title, "CLI build unavailable")
        XCTAssertEqual(model.rows.last?.title, "Example action completed")
        XCTAssertEqual(MenuBuildStamp.capture([:]).text, "Menu unknown · build unknown")
        XCTAssertEqual(MenuBuildStamp(version: "0.1.0", revision: "not a revision").text, "Menu 0.1.0 · build unknown")
    }

    func testMenuShowsShortVersionsWithTheFullBuildInTheTooltip() {
        XCTAssertEqual(MenuBuildStamp(version: "0.5.0", revision: String(repeating: "a", count: 40), modified: true).shortText, "Menu v0.5.0 · modified")
        XCTAssertEqual(MenuBuildStamp.capture([:]).shortText, "Menu build unknown")
        for (full, short) in [("v0.5.0", "v0.5.0"), ("0.5.0", "v0.5.0"), ("v0.5.0+main.3a9b7712a7ee", "v0.5.0 · preview"), ("v0.5.0-rc.1", "v0.5.0-rc.1 · preview"), ("v0.5.0-rc.1+main.3a9b7712a7ee.dirty", "v0.5.0-rc.1 · preview"), ("dev", "development build · preview"), ("3a9b7712", "development build · preview"), ("v\u{0661}.5.0", "development build · preview")] {
            XCTAssertEqual(BuildLabel.short(full), short, full)
        }
        let json = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"installedBuild":"v0.5.0+main.3a9b7712a7ee","loops":[]}"#
        let list = try! Contract.panelList(Data(json.utf8), exit: 0)
        let now = Date()
        let model = MenuBuilder.build(.read(list, at: now), now: now, buildStamp: MenuBuildStamp(version: "0.5.0", revision: nil))
        let cli = model.rows.first { $0.semanticID == "cli-build" }
        XCTAssertEqual(cli?.title, "CLI v0.5.0 · preview")
        XCTAssertEqual(cli?.toolTip, "CLI v0.5.0+main.3a9b7712a7ee · last read")
    }

    func testInstalledMismatchDefersUnderTrackedMenu() {
        let stamp = MenuBuildStamp(version: "0.1.0", revision: String(repeating: "a", count: 40))
        let now = Date()
        let before = MenuBuilder.build(.notRead, now: now, buildStamp: stamp)
        let after = MenuBuilder.build(.notRead, now: now, update: UpdateOffer(availableLabel: "bbbbbbbb", automatic: false), buildStamp: stamp)
        XCTAssertTrue(after.rows.contains { $0.title == "Installed menu differs · bbbbbbbb" })
        XCTAssertEqual(MenuBuilder.updateMode(shown: before.rows, next: after.rows, itemCount: before.rows.count, menuOpen: true, hasHighlight: true), .deferred)
        XCTAssertEqual(before.rows.first?.command, after.rows.first?.command)
    }
}
