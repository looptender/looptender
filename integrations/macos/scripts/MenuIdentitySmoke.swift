import Foundation

@main struct MenuIdentitySmoke {
    static func main() throws {
        let now = Contract.date("2030-03-04T12:00:00Z")!
        let json = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"installedBuild":"v0.3.0","loops":[]}"#
        let list = try Contract.panelList(Data(json.utf8), exit: 0)
        var metadata: [String: Any] = ["CFBundleShortVersionString": "0.1.0", "LooptenderSourceRevision": String(repeating: "a", count: 40), "LooptenderSourceModified": true]
        let stamp = MenuBuildStamp.capture(metadata)
        metadata["LooptenderSourceRevision"] = String(repeating: "b", count: 40)
        precondition(stamp.text == "Menu 0.1.0 · build aaaaaaaa · modified source")
        precondition(MenuBuildStamp.capture([:]).text == "Menu unknown · build unknown")
        precondition(MenuBuildStamp(version: "bad\nvalue", revision: "../private").revision == nil)
        let menu = MenuBuilder.build(.read(list, at: now), now: now, notice: "Example action completed", buildStamp: stamp)
        precondition(menu.rows.first?.command == .openStudio)
        precondition(menu.rows[1].title == "Menu v0.1.0 · modified" && menu.rows[1].toolTip == stamp.text && menu.rows[1].command == nil)
        precondition(menu.rows[2].title == "CLI v0.3.0" && menu.rows[2].toolTip == "CLI v0.3.0 · last read")
        precondition(menu.rows.last?.title == "Example action completed")
        for (full, short) in [("v0.5.0", "v0.5.0"), ("0.5.0", "v0.5.0"), ("v0.5.0+main.3a9b7712a7ee", "v0.5.0 · preview"), ("v0.5.0-rc.1", "v0.5.0-rc.1 · preview"), ("dev", "development build · preview"), ("v\u{0661}.5.0", "development build · preview")] {
            precondition(BuildLabel.short(full) == short)
        }
        precondition(MenuBuildStamp.capture([:]).shortText == "Menu build unknown")
        let failed = MenuBuilder.build(.unavailable, now: now, buildStamp: stamp)
        precondition(failed.rows[1].title == stamp.shortText && failed.rows[2].title == "CLI build unavailable")
        let offer = UpdateOffer(availableLabel: "bbbbbbbb", automatic: false)
        let changed = MenuBuilder.build(.read(list, at: now), now: now, update: offer, buildStamp: stamp)
        precondition(changed.rows.contains { $0.title == "Installed menu differs · bbbbbbbb" })
        precondition(MenuBuilder.updateMode(shown: menu.rows, next: changed.rows, itemCount: menu.rows.count, menuOpen: true, hasHighlight: true) == .deferred)
        let clock = MenuBuilder.build(.read(list, at: now), now: now.addingTimeInterval(60), notice: "Example action completed", buildStamp: stamp)
        precondition(MenuBuilder.sameShape(menu.rows, clock.rows))
        print("Native identity PASS: captured stamp, unknown/invalid metadata, separate receipt, CLI unavailable, installed mismatch, tracking guard and short build labels")
    }
}
