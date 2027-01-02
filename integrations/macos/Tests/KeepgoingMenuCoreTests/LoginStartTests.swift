import Foundation
import XCTest
@testable import KeepgoingMenuCore

final class LoginStartTests: XCTestCase {
    func setting(on: Bool, asked: Bool = true, offered: Bool = true, problem: String? = nil, register: String? = nil, registerError: String? = nil, offRequested: Bool? = nil) -> MenuLogin {
        MenuLogin(offered: offered, startAtLogin: on, asked: asked, problem: problem, register: register, registerError: registerError, offRequested: offRequested)
    }
    func step(_ setting: MenuLogin?, _ status: LoginItemStatus, bundle: String? = "/example/builds/two/LooptenderMenu.app", tried: Set<LoginStart.Step> = []) -> LoginStart.Step {
        LoginStart.decide(LoginStart.Input(setting: setting, status: status, bundlePath: bundle, tried: tried))
    }

    func testTheSettingDecidesAndTheSystemsListWins() {
        XCTAssertEqual(step(setting(on: true, register: "pending"), .notRegistered), .register, "a person just turned it on: the one registration")
        XCTAssertEqual(step(setting(on: true), .notRegistered), .turnSettingOff, "on with no entry and nothing pending: the person removed it, so turn the setting off")
        XCTAssertEqual(step(setting(on: true), .enabled), .nothing)
        XCTAssertEqual(step(setting(on: true, register: "pending"), .enabled), .confirm, "the entry is already listed: note it and register nothing")
        XCTAssertEqual(step(setting(on: true, register: "pending"), .requiresApproval), .confirm)
        XCTAssertEqual(step(setting(on: true), .requiresApproval), .nothing, "never argue with an approval the system asks for")
        XCTAssertEqual(step(setting(on: false), .enabled), .unregister)
        XCTAssertEqual(step(setting(on: false), .requiresApproval), .unregister)
        XCTAssertEqual(step(setting(on: false), .notRegistered), .nothing)
    }

    func testAnEntryThePersonRemovedIsNeverPutBackEvenByANewBuild() {
        for bundle in ["/example/builds/one/LooptenderMenu.app", "/example/builds/two/LooptenderMenu.app", "/example/builds/three/LooptenderMenu.app"] {
            XCTAssertEqual(step(setting(on: true), .notRegistered, bundle: bundle), .turnSettingOff, "the system keeps one entry for the identifier, so on without an entry always means it was removed")
            XCTAssertEqual(step(setting(on: true), .notRegistered, bundle: bundle, tried: [.turnSettingOff]), .nothing)
        }
        for register in [nil, "failed", "unconfirmed", "example"] as [String?] {
            XCTAssertNotEqual(step(setting(on: true, register: register), .notRegistered), .register, "only a pending choice registers")
        }
    }

    func testAFailedOrUnconfirmedRegistrationIsLeftForThePerson() {
        XCTAssertEqual(step(setting(on: true, register: "failed", registerError: "service-management 4"), .notRegistered), .nothing, "no retry and no turning off behind the person's back")
        XCTAssertEqual(step(setting(on: true, register: "unconfirmed"), .notRegistered), .nothing, "not called a removal")
        XCTAssertEqual(step(setting(on: true, register: "failed"), .enabled), .confirm, "the entry appeared after all")
        XCTAssertEqual(step(setting(on: true, register: "unconfirmed"), .enabled), .confirm)
        XCTAssertEqual(LoginStart.afterRegister(error: nil, status: .enabled), .registered)
        XCTAssertEqual(LoginStart.afterRegister(error: nil, status: .requiresApproval), .registered)
        XCTAssertEqual(LoginStart.afterRegister(error: nil, status: .notRegistered), .unconfirmed)
        XCTAssertEqual(LoginStart.afterRegister(error: nil, status: .unknown), .unconfirmed)
        XCTAssertEqual(LoginStart.afterRegister(error: nil, status: .notFound), .unconfirmed)
        XCTAssertEqual(LoginStart.afterRegister(error: (true, 4), status: .enabled), .failed(serviceManagement: true, code: 4), "a thrown error is reported even if the entry is listed")
        XCTAssertEqual(LoginStart.afterRegister(error: (false, -1), status: .notRegistered), .failed(serviceManagement: false, code: -1))
    }

    func testOffStillWorksWhenTheSavedSettingCannotBeRead() {
        XCTAssertEqual(step(setting(on: false, problem: "newer_version", offRequested: true), .enabled), .unregister)
        XCTAssertEqual(step(setting(on: false, problem: "unreadable", offRequested: true), .requiresApproval), .unregister)
        XCTAssertEqual(step(setting(on: false, problem: "unreadable", offRequested: true), .enabled, tried: [.unregister]), .nothing)
        XCTAssertEqual(step(setting(on: false, problem: "unreadable", offRequested: true), .notRegistered), .nothing)
        XCTAssertEqual(step(setting(on: false, problem: "unreadable"), .enabled), .nothing, "an unreadable setting alone removes nothing")
        let rows = LoginStart.switchRows(view(setting(on: false, problem: "unreadable"), status: .enabled))
        XCTAssertEqual(rows.map(\.command), [nil, .loginStart(.off)])
        XCTAssertEqual(rows[1].title, "Remove this menu from Login Items")
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: false, problem: "unreadable"), status: .enabled, limited: true)).map(\.command), [nil, .loginStart(.off)], "anyone may turn it off")
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: false, problem: "unreadable", offRequested: true), status: .enabled)).map(\.command), [nil, nil])
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: false, problem: "unreadable"), status: .notRegistered)).map(\.command), [nil])
    }

    func testNothingIsDoneWithoutAUsableSettingAnInstalledAppOrAKnownStatus() {
        for status in [LoginItemStatus.enabled, .notRegistered, .requiresApproval, .notFound, .unknown] {
            XCTAssertEqual(step(nil, status), .nothing, "a looptender that does not report the setting")
            XCTAssertEqual(step(setting(on: true, offered: false), status), .nothing)
            XCTAssertEqual(step(setting(on: true, problem: "newer_version"), status), .nothing)
            XCTAssertEqual(step(setting(on: true, register: "pending"), status, bundle: nil), .nothing, "a menu not started from an installed build")
            XCTAssertEqual(step(setting(on: true, register: "pending"), status, bundle: ""), .nothing)
        }
        for on in [true, false] {
            XCTAssertEqual(step(setting(on: on, register: on ? "pending" : nil), .unknown), .nothing)
            XCTAssertEqual(step(setting(on: on, register: on ? "pending" : nil), .notFound), .nothing)
        }
    }

    func testEachStepIsTriedOnceForOneRunOfTheMenu() {
        XCTAssertEqual(step(setting(on: true, register: "pending"), .notRegistered, tried: [.register]), .nothing)
        XCTAssertEqual(step(setting(on: true, register: "pending"), .enabled, tried: [.confirm]), .nothing)
        XCTAssertEqual(step(setting(on: false), .enabled, tried: [.unregister]), .nothing)
        XCTAssertEqual(step(setting(on: true), .notRegistered, tried: [.turnSettingOff]), .nothing)
        XCTAssertEqual(step(setting(on: true, register: "pending"), .notRegistered, tried: [.unregister]), .register, "one step tried does not block another")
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
        let failed = LoginStart.switchRows(view(setting(on: true, register: "failed", registerError: "service-management 4")))
        XCTAssertEqual(failed.map(\.detail), ["not registered · macOS error service-management 4"], "a failed registration is not shown as on")
        XCTAssertEqual(failed[0].command, .loginStart(.off))
        let unconfirmed = LoginStart.switchRows(view(setting(on: true, register: "unconfirmed")))
        XCTAssertEqual(unconfirmed.map(\.detail), ["not confirmed by macOS"])
        XCTAssertFalse(LoginStart.couldNotConfirm.contains("removed"))
        XCTAssertEqual(LoginStart.switchRows(view(setting(on: true, register: "pending")))[0].detail, "on")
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
        XCTAssertEqual(MenuBuilder.arguments(.loginReport(.registered)), ["menu", "login", "registered", "--from", "system"])
        XCTAssertEqual(MenuBuilder.arguments(.loginReport(.unconfirmed)), ["menu", "login", "register-unconfirmed", "--from", "system"])
        XCTAssertEqual(MenuBuilder.arguments(.loginReport(.failed(serviceManagement: true, code: 4))), ["menu", "login", "register-failed", "--from", "system", "--error", "service-management:4"])
        XCTAssertEqual(MenuBuilder.arguments(.loginReport(.failed(serviceManagement: false, code: -67_062))), ["menu", "login", "register-failed", "--from", "system", "--error", "other:-67062"])
        XCTAssertEqual(MenuBuilder.arguments(.loginReport(.failed(serviceManagement: false, code: Int.max))), ["menu", "login", "register-failed", "--from", "system", "--error", "other:999999999"])
    }

    func testTheListCarriesTheSettingAndAnOlderListDoesNot() throws {
        let base = #"{"schemaVersion":1,"registry":"available","complete":true,"allClear":true,"needsYou":0,"unread":0,"omitted":0,"loops":[]"#
        let with = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":true,"asked":true}}"#).utf8))
        XCTAssertEqual(with.menuLogin, MenuLogin(offered: true, startAtLogin: true, asked: true))
        let problem = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":false,"asked":false,"problem":"newer_version"}}"#).utf8))
        XCTAssertEqual(problem.menuLogin?.problem, "newer_version")
        let failed = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":true,"asked":true,"register":"failed","registerError":"service-management 4"}}"#).utf8))
        XCTAssertEqual(failed.menuLogin, MenuLogin(offered: true, startAtLogin: true, asked: true, register: "failed", registerError: "service-management 4"))
        let off = try JSONDecoder().decode(PanelList.self, from: Data((base + #","menuLogin":{"offered":true,"startAtLogin":false,"asked":false,"problem":"unreadable","offRequested":true}}"#).utf8))
        XCTAssertEqual(off.menuLogin?.offRequested, true)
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
