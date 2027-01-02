import Foundation

public enum MenuLaunch {
    public static let bundleIdentifier = "local.keepgoing.menu-preview"
    public static let programName = "looptender"

    public struct Installed: Equatable {
        public let executable: String
        public let bundle: String
        public let program: String
        public init(executable: String, bundle: String, program: String) {
            self.executable = executable
            self.bundle = bundle
            self.program = program
        }
    }

    public enum Decision: Equatable {
        case arguments([String])
        case installed(Installed)
        case explain(Alert)
    }

    public struct Alert: Equatable {
        public let title: String
        public let text: String
        public init(title: String, text: String) {
            self.title = title
            self.text = text
        }
    }

    public static func decide(arguments: [String], realProgramPath: String) -> Decision {
        let given = arguments.filter { !$0.hasPrefix("-psn_") && $0 != MenuLimit.word }
        if !given.isEmpty { return .arguments(given) }
        if let found = installed(realProgramPath: realProgramPath) { return .installed(found) }
        return .explain(notInstalled(realProgramPath: realProgramPath))
    }

    public static func installed(realProgramPath: String) -> Installed? {
        guard realProgramPath.hasPrefix("/") else { return nil }
        let parts = realProgramPath.split(separator: "/", omittingEmptySubsequences: false).dropFirst().map(String.init)
        guard parts.count >= 6, !parts.contains(""), !parts.contains("."), !parts.contains("..") else { return nil }
        let n = parts.count
        let build = parts[n - 5], app = parts[n - 4], program = parts[n - 1]
        guard parts[n - 6] == "builds", parts[n - 3] == "Contents", parts[n - 2] == "MacOS",
              InstalledBuild.appNames.contains(where: { $0.app == app && $0.program == program }),
              !build.isEmpty else { return nil }
        let folder = "/" + parts[..<(n - 4)].joined(separator: "/")
        return Installed(executable: folder + "/" + programName, bundle: folder + "/" + app, program: program)
    }

    public static func verify(_ installed: Installed, fileManager: FileManager = .default, verifySignature: (String) -> String?) -> String? {
        var isDir: ObjCBool = false
        guard fileManager.fileExists(atPath: installed.executable, isDirectory: &isDir), !isDir.boolValue else {
            return "there is no \(programName) program beside the app"
        }
        guard fileManager.isExecutableFile(atPath: installed.executable) else { return "the \(programName) program beside the app is not runnable" }
        guard let info = NSDictionary(contentsOfFile: installed.bundle + "/Contents/Info.plist") else { return "the app has no readable Info.plist" }
        guard info["CFBundleExecutable"] as? String == installed.program else { return "the app's Info.plist names a different program" }
        guard info["CFBundleIdentifier"] as? String == bundleIdentifier else { return "the app has a different bundle identifier" }
        if let why = verifySignature(installed.bundle) { return "the app's signature does not verify: \(why)" }
        return nil
    }

    public static func relaunchProblem(_ target: BuildIdentity, fileManager: FileManager = .default, verifySignature: (String) -> String?) -> RelaunchFailure? {
        guard let found = installed(realProgramPath: target.path) else {
            return RelaunchFailure("the new menu is not in an installed build folder, and this one was opened without --executable")
        }
        return verify(found, fileManager: fileManager, verifySignature: verifySignature).map { RelaunchFailure("in the new build, " + $0) }
    }

    static let startHint = "To start it, open it from an installed build folder (builds/<id>/) that also holds the looptender program, or run it from Terminal:"

    public static func notInstalled(realProgramPath: String) -> Alert {
        Alert(title: "looptender Menu needs the looptender program",
              text: "It was opened without --executable, and it is not in an installed build folder beside a looptender program, so it has nothing to read and will quit. \(startHint)\n\n\(realProgramPath) --executable /path/to/looptender")
    }

    public static func checksFailed(_ reason: String, realProgramPath: String) -> Alert {
        Alert(title: "looptender Menu could not use the program beside it",
              text: "It was opened without --executable from an installed build folder, but \(reason), so it will quit. Nothing was started. Run it from Terminal with the program to use:\n\n\(realProgramPath) --executable /path/to/looptender")
    }
}
