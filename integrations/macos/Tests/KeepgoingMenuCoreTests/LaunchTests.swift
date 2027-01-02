import XCTest
@testable import KeepgoingMenuCore

final class LaunchTests: XCTestCase {
    let app = "/opt/example/builds/0b4e12399667/LooptenderMenu.app"

    func testThePlainOpenDecisionTable() {
        let installed = MenuLaunch.Installed(executable: "/opt/example/builds/0b4e12399667/looptender", bundle: app, program: "LooptenderMenu")
        let cases: [(name: String, arguments: [String], path: String, want: MenuLaunch.Decision)] = [
            ("explicit arguments win in an install", ["--executable", "/usr/local/bin/looptender"], app + "/Contents/MacOS/LooptenderMenu",
             .arguments(["--executable", "/usr/local/bin/looptender"])),
            ("explicit arguments win elsewhere", ["--executable", "/x/looptender", "--dark"], "/Users/example/menu/KeepgoingMenu",
             .arguments(["--executable", "/x/looptender", "--dark"])),
            ("invalid arguments are still the parser's", ["--bogus"], app + "/Contents/MacOS/LooptenderMenu", .arguments(["--bogus"])),
            ("no arguments in an install", [], app + "/Contents/MacOS/LooptenderMenu", .installed(installed)),
            ("a Finder process-serial argument is no argument", ["-psn_0_12345"], app + "/Contents/MacOS/LooptenderMenu", .installed(installed)),
            ("the word of a menu an agent asked for is no argument", ["--opened-for-agent"], app + "/Contents/MacOS/LooptenderMenu", .installed(installed)),
            ("the word beside real arguments is left out of them", ["--executable", "/example/looptender", "--opened-for-agent"], app + "/Contents/MacOS/LooptenderMenu", .arguments(["--executable", "/example/looptender"])),
            ("the earlier app name in an install", [], "/opt/example/builds/0b4e12399667/KeepgoingMenu.app/Contents/MacOS/KeepgoingMenu",
             .installed(.init(executable: "/opt/example/builds/0b4e12399667/looptender", bundle: "/opt/example/builds/0b4e12399667/KeepgoingMenu.app", program: "KeepgoingMenu"))),
            ("an install at the file system root", [], "/builds/a1/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .installed(.init(executable: "/builds/a1/looptender", bundle: "/builds/a1/LooptenderMenu.app", program: "LooptenderMenu"))),
            ("a development build", [], "/Users/example/src/integrations/macos/.build/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/Users/example/src/integrations/macos/.build/LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("a bare executable", [], "/Users/example/src/integrations/macos/.build/debug/KeepgoingMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/Users/example/src/integrations/macos/.build/debug/KeepgoingMenu"))),
            ("an app copied into Applications", [], "/Applications/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/Applications/LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("an app one folder deeper than the build", [], "/opt/example/builds/0b4e12399667/apps/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/opt/example/builds/0b4e12399667/apps/LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("the app directly in builds", [], "/opt/example/builds/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/opt/example/builds/LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("an app of another name", [], "/opt/example/builds/0b4e12399667/Other.app/Contents/MacOS/Other",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/opt/example/builds/0b4e12399667/Other.app/Contents/MacOS/Other"))),
            ("a program name that is not the app's", [], app + "/Contents/MacOS/KeepgoingMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: app + "/Contents/MacOS/KeepgoingMenu"))),
            ("a dot-dot build", [], "/opt/example/builds/../LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/opt/example/builds/../LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("an empty path segment", [], "/opt/example/builds//LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "/opt/example/builds//LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
            ("a relative path", [], "builds/a1/LooptenderMenu.app/Contents/MacOS/LooptenderMenu",
             .explain(MenuLaunch.notInstalled(realProgramPath: "builds/a1/LooptenderMenu.app/Contents/MacOS/LooptenderMenu"))),
        ]
        for c in cases {
            XCTAssertEqual(MenuLaunch.decide(arguments: c.arguments, realProgramPath: c.path), c.want, c.name)
        }
    }

    func testTheAlertSaysWhatIsMissingAndHowToStart() {
        let alert = MenuLaunch.notInstalled(realProgramPath: "/Users/example/LooptenderMenu.app/Contents/MacOS/LooptenderMenu")
        XCTAssertEqual(alert.title, "looptender Menu needs the looptender program")
        XCTAssertTrue(alert.text.contains("without --executable"))
        XCTAssertTrue(alert.text.contains("builds/<id>/"))
        XCTAssertTrue(alert.text.hasSuffix("/Users/example/LooptenderMenu.app/Contents/MacOS/LooptenderMenu --executable /path/to/looptender"))
        let failed = MenuLaunch.checksFailed("the app has a different bundle identifier", realProgramPath: app + "/Contents/MacOS/LooptenderMenu")
        XCTAssertTrue(failed.text.contains("but the app has a different bundle identifier, so it will quit"))
        XCTAssertTrue(failed.text.hasSuffix(app + "/Contents/MacOS/LooptenderMenu --executable /path/to/looptender"))
    }

    func withBuild(_ body: (URL) throws -> Void) throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("menu-launch-" + UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        try body(root.resolvingSymlinksInPath().appendingPathComponent("builds/a1"))
    }

    func makeBuild(_ build: URL, identifier: String? = MenuLaunch.bundleIdentifier, exec: String = "LooptenderMenu",
                   sibling: String? = "#!/bin/sh\n", siblingMode: Int = 0o755) throws -> MenuLaunch.Installed {
        let macos = build.appendingPathComponent("LooptenderMenu.app/Contents/MacOS")
        try FileManager.default.createDirectory(at: macos, withIntermediateDirectories: true)
        let program = macos.appendingPathComponent("LooptenderMenu")
        try "x".write(to: program, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: program.path)
        if let identifier {
            let plist = "<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>CFBundleIdentifier</key><string>\(identifier)</string><key>CFBundleExecutable</key><string>\(exec)</string></dict></plist>"
            try plist.write(to: macos.deletingLastPathComponent().appendingPathComponent("Info.plist"), atomically: true, encoding: .utf8)
        }
        let beside = build.appendingPathComponent("looptender")
        if let sibling {
            try sibling.write(to: beside, atomically: true, encoding: .utf8)
            try FileManager.default.setAttributes([.posixPermissions: siblingMode], ofItemAtPath: beside.path)
        }
        guard case .installed(let found) = MenuLaunch.decide(arguments: [], realProgramPath: program.path) else {
            XCTFail("not an installed layout: \(program.path)")
            return MenuLaunch.Installed(executable: "", bundle: "", program: "")
        }
        XCTAssertEqual(found.executable, beside.path)
        return found
    }

    func testTheSiblingIsUsedOnlyAfterTheRelaunchChecks() throws {
        let cases: [(name: String, identifier: String?, exec: String, sibling: String?, mode: Int, signature: String?, want: String?)] = [
            ("an intact install", MenuLaunch.bundleIdentifier, "LooptenderMenu", "#!/bin/sh\n", 0o755, nil, nil),
            ("no program beside", MenuLaunch.bundleIdentifier, "LooptenderMenu", nil, 0o755, nil, "there is no looptender program beside the app"),
            ("a program that is not runnable", MenuLaunch.bundleIdentifier, "LooptenderMenu", "#!/bin/sh\n", 0o644, nil, "the looptender program beside the app is not runnable"),
            ("no Info.plist", nil, "LooptenderMenu", "#!/bin/sh\n", 0o755, nil, "the app has no readable Info.plist"),
            ("another app's identifier", "example.other", "LooptenderMenu", "#!/bin/sh\n", 0o755, nil, "the app has a different bundle identifier"),
            ("another program name", MenuLaunch.bundleIdentifier, "Other", "#!/bin/sh\n", 0o755, nil, "the app's Info.plist names a different program"),
            ("a broken seal", MenuLaunch.bundleIdentifier, "LooptenderMenu", "#!/bin/sh\n", 0o755, "a sealed resource is missing", "the app's signature does not verify: a sealed resource is missing"),
        ]
        for c in cases {
            try withBuild { build in
                let found = try makeBuild(build, identifier: c.identifier, exec: c.exec, sibling: c.sibling, siblingMode: c.mode)
                var asked: [String] = []
                let got = MenuLaunch.verify(found, verifySignature: { asked.append($0); return c.signature })
                XCTAssertEqual(got, c.want, c.name)
                if c.want == nil || c.signature != nil { XCTAssertEqual(asked, [found.bundle], c.name) }
            }
        }
    }

    func testAFolderNamedLooptenderIsNotAProgram() throws {
        try withBuild { build in
            let found = try makeBuild(build, sibling: nil)
            try FileManager.default.createDirectory(atPath: found.executable, withIntermediateDirectories: true)
            XCTAssertEqual(MenuLaunch.verify(found, verifySignature: { _ in nil }), "there is no looptender program beside the app")
        }
    }

    func testARelaunchFromAPlainOpenNeedsTheNewBuildsProgramToo() throws {
        try withBuild { build in
            let found = try makeBuild(build)
            let target = BuildIdentity(path: build.appendingPathComponent("LooptenderMenu.app/Contents/MacOS/LooptenderMenu").path, stamp: "1-1", label: "a1")
            XCTAssertNil(MenuLaunch.relaunchProblem(target, verifySignature: { _ in nil }))
            try FileManager.default.removeItem(atPath: found.executable)
            XCTAssertEqual(MenuLaunch.relaunchProblem(target, verifySignature: { _ in nil }),
                           RelaunchFailure("in the new build, there is no looptender program beside the app"))
            let elsewhere = BuildIdentity(path: "/Applications/LooptenderMenu.app/Contents/MacOS/LooptenderMenu", stamp: "1-1", label: "0.2.0")
            XCTAssertEqual(MenuLaunch.relaunchProblem(elsewhere, verifySignature: { _ in nil }),
                           RelaunchFailure("the new menu is not in an installed build folder, and this one was opened without --executable"))
        }
    }
}
