import Foundation
import XCTest
@testable import KeepgoingMenuCore

final class LoginStartTests: XCTestCase {
    let bundle = "/example/builds/two/LooptenderMenu.app"
    let earlier = "/example/builds/one/LooptenderMenu.app"
    func setting(on: Bool, asked: Bool = true, offered: Bool = true, problem: String? = nil) -> MenuLogin {
        MenuLogin(offered: offered, startAtLogin: on, asked: asked, problem: problem)
    }
    func step(_ setting: MenuLogin?, _ status: LoginItemStatus, registered: String? = nil, bundle: String? = "/example/builds/two/LooptenderMenu.app", tried: Set<LoginStart.Step> = []) -> LoginStart.Step {
        LoginStart.decide(LoginStart.Input(setting: setting, status: status, bundlePath: bundle, registeredPath: registered, tried: tried))
    }

    func testTheSettingDecidesAndTheSystemsListWins() {
        XCTAssertEqual(step(setting(on: true), .notRegistered), .register, "on and never registered: register")
        XCTAssertEqual(step(setting(on: true), .notRegistered, registered: earlier), .register, "on, and an earlier build's entry is gone: register this build")
        XCTAssertEqual(step(setting(on: true), .notRegistered, registered: bundle), .turnSettingOff, "this build registered and the entry is gone: the person removed it")
        XCTAssertEqual(step(setting(on: true), .enabled, registered: bundle), .nothing)
        XCTAssertEqual(step(setting(on: true), .enabled, registered: earlier), .remember, "an earlier build's entry still counts: note it, and never register again, so an update posts no second system notice")
        XCTAssertEqual(step(setting(on: true), .enabled), .remember)
        XCTAssertEqual(step(setting(on: true), .notRegistered, registered: bundle), .turnSettingOff, "after remembering, a removed entry is the person's removal")
        XCTAssertEqual(step(setting(on: true), .requiresApproval), .nothing, "never argue with an approval the system asks for")
        XCTAssertEqual(step(setting(on: false), .enabled, registered: bundle), .unregister)
        XCTAssertEqual(step(setting(on: false), .requiresApproval), .unregister)
        XCTAssertEqual(step(setting(on: false), .notRegistered, registered: bundle), .nothing)
    }

    func testNothingIsDoneWithoutAUsableSettingAnInstalledAppOrAKnownStatus() {
        for status in [LoginItemStatus.enabled, .notRegistered, .requiresApproval, .notFound, .unknown] {
            XCTAssertEqual(step(nil, status), .nothing, "a looptender that does not report the setting")
            XCTAssertEqual(step(setting(on: true, offered: false), status), .nothing)
            XCTAssertEqual(step(setting(on: true, problem: "newer_version"), status), .nothing)
            XCTAssertEqual(step(setting(on: true), status, bundle: nil), .nothing, "a menu not started from an installed build")
            XCTAssertEqual(step(setting(on: true), status, bundle: ""), .nothing)
        }
        for on in [true, false] {
            XCTAssertEqual(step(setting(on: on), .unknown), .nothing)
            XCTAssertEqual(step(setting(on: on), .notFound), .nothing)
        }
    }

    func testEachStepIsTriedOnceForOneRunOfTheMenu() {
        XCTAssertEqual(step(setting(on: true), .notRegistered, tried: [.register]), .nothing)
        XCTAssertEqual(step(setting(on: false), .enabled, tried: [.unregister]), .nothing)
        XCTAssertEqual(step(setting(on: true), .notRegistered, registered: bundle, tried: [.turnSettingOff]), .nothing)
        XCTAssertEqual(step(setting(on: true), .notRegistered, tried: [.unregister]), .register, "one step tried does not block another")
    }

    func view(_ setting: MenuLogin?, status: LoginItemStatus = .notRegistered, limited: Bool = false, installed: Bool = true) -> LoginView {
        LoginView(setting: setting, status: status, limited: limited, installed: installed)
    }

    func testTheSetupQuestionIsShownOnceToAPersonsMenuOnly() {
        let rows = LoginStart.setupRows(view(setting(on: false, asked: false)))
        XCTAssertEqual(rows.map(\.title), [LoginStart.question, "Yes, start at login", "Not now", ""])
        XCTAssertEqual(rows.map(\.command), [nil, .loginStart(.on), .loginStart(.notNow), nil])
        XCTAssertEqual(rows[1].accessibilityHelp, LoginStart.questionMore)
        XCTAssertTrue(LoginStart.setupRows(view(setting(on: false, asked: true))).isEmpty, "asked once")
        XCTAssertTrue(LoginStart.setupRows(view(setting(on: false, asked: false), limited: true)).isEmpty, "hidden in a limited menu, not shown disabled")
        XCTAssertTrue(LoginStart.setupRows(view(setting(on: false, asked: false), installed: false)).isEmpty)
        XCTAssertTrue(LoginStart.setupRows(view(setting(on: false, asked: false, offered: false))).isEmpty)
        XCTAssertTrue(LoginStart.setupRows(view(setting(on: false, asked: false, problem: "unreadable"))).isEmpty)
        XCTAssertTrue(LoginStart.setupRows(view(nil)).isEmpty)
    }

    func testTheSwitchTurnsOnOnlyInAPersonsMenuAndOffInAny() {
        let off = LoginStart.switchRows(view(setting(on: false)))
        XCTAssertEqual(off.map(\.title), ["Start at login"])
        XCTAssertEqual(off[0].command, .loginStart(.on))
        XCTAssertEqual(off[0].detail, "off")
        let on = LoginStart.switchRows(view(setting(on: true), status: .enabled))
        XCTAssertEqual(on[0].command, .loginStart(.off))
        XCTAssertEqual(on[0].detail, "on")
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: true), status: .requiresApproval))[0].detail, "on · allow it under Login Items in System Settings")
        let limitedOff = LoginStart.switchRows(view(setting(on: false), limited: true))
        XCTAssertEqual(limitedOff.map(\.command), [nil], "a limited menu cannot turn it on")
        XCTAssertEqual(limitedOff[0].title, "Start at login: off. Open Looptender yourself to turn it on.")
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: true), status: .enabled, limited: true))[0].command, .loginStart(.off), "anyone may turn it off")
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: true, problem: "newer_version"))).map(\.command), [nil])
        XCTAssertTrue(LoginStart.switchRows(view(setting(on: true), installed: false)).isEmpty)
        XCTAssertTrue(LoginStart.switchRows(view(setting(on: true, offered: false))).isEmpty)
        XCTAssertTrue(LoginStart.switchRows(view(nil)).isEmpty, "a looptender that does not report the setting shows no switch")
    }

    func testTheMenuRunsOnlyTheseFixedCommands() {
        XCTAssertEqual(MenuBuilder.arguments(.loginStart(.on)), ["menu", "login", "on", "--from", "menu"])
        XCTAssertEqual(MenuBuilder.arguments(.loginStart(.off)), ["menu", "login", "off", "--from", "menu"])
        XCTAssertEqual(MenuBuilder.arguments(.loginStart(.notNow)), ["menu", "login", "not-now", "--from", "menu"])
        XCTAssertEqual(MenuBuilder.arguments(.loginStart(.systemOff)), ["menu", "login", "off", "--from", "system"])
        XCTAssertEqual(LoginChoice.allCases.count, 4)
    }

    func testTheListCarriesTheSettingAndAnOlderListDoesNot() throws {
        let base = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"loops":[]"#
        let with = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":true,"asked":true}}"#).utf8))
        XCTAssertEqual(with.menuLogin, MenuLogin(offered: true, startAtLogin: true, asked: true))
        let problem = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":false,"asked":false,"problem":"newer_version"}}"#).utf8))
        XCTAssertEqual(problem.menuLogin?.problem, "newer_version")
        XCTAssertNil(try JSONDecoder().decode(PanelList.self, from: Data((base + "}").utf8)).menuLogin)
    }

    func testTheMenuShowsTheQuestionAtTheTopAndTheSwitchAboveQuit() {
        let list = PanelList(schemaVersion: 1, registry: "available", complete: true, allClear: true, needsYou: 0, unread: 0, omitted: 0, loops: [])
        let now = Date(timeIntervalSince1970: 1_900_000_000)
        let asking = MenuBuilder.build(.read(list, at: now), now: now, login: view(setting(on: false, asked: false))).rows.map(\.title)
        XCTAssertEqual(Array(asking.prefix(4)), ["Open Studio", LoginStart.question, "Yes, start at login", "Not now"])
        XCTAssertLessThan(asking.firstIndex(of: "Start at login")!, asking.firstIndex(of: "Quit looptender Menu")!)
        let none = MenuBuilder.build(.read(list, at: now), now: now).rows.map(\.title)
        XCTAssertFalse(none.contains("Start at login"))
        XCTAssertFalse(none.contains(LoginStart.question))
    }
}
