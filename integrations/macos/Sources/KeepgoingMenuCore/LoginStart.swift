import Foundation

public struct MenuLogin: Decodable, Equatable {
    public let offered: Bool
    public let startAtLogin: Bool
    public let asked: Bool
    public var problem: String? = nil
    public init(offered: Bool, startAtLogin: Bool, asked: Bool, problem: String? = nil) {
        self.offered = offered
        self.startAtLogin = startAtLogin
        self.asked = asked
        self.problem = problem
    }
}

public enum LoginItemStatus: Equatable { case enabled, notRegistered, requiresApproval, notFound, unknown }

public protocol LoginRegistrar {
    var status: LoginItemStatus { get }
    func register() throws
    func unregister() throws
}

public enum LoginChoice: String, Equatable, CaseIterable { case on, off, notNow, systemOff }

public struct LoginView: Equatable {
    public let setting: MenuLogin?
    public let status: LoginItemStatus
    public let limited: Bool
    public let installed: Bool
    public init(setting: MenuLogin?, status: LoginItemStatus, limited: Bool, installed: Bool) {
        self.setting = setting
        self.status = status
        self.limited = limited
        self.installed = installed
    }
}

public enum LoginStart {
    public static let registeredPathKey = "loginItemRegisteredPath"
    public static let question = "Start the Looptender menu when you log in to this Mac?"
    public static let questionMore = "Your loops keep running either way; this only puts the menu in the menu bar for you. You can change it later in the menu or in Studio's Settings."
    public static let turnedOffBySystem = "Start at login was removed in System Settings, so it is now off here too."

    public enum Step: Equatable, Hashable { case nothing, register, unregister, remember, turnSettingOff }

    public struct Input: Equatable {
        public let setting: MenuLogin?
        public let status: LoginItemStatus
        public let bundlePath: String?
        public let registeredPath: String?
        public let tried: Set<Step>
        public init(setting: MenuLogin?, status: LoginItemStatus, bundlePath: String?, registeredPath: String?, tried: Set<Step> = []) {
            self.setting = setting
            self.status = status
            self.bundlePath = bundlePath
            self.registeredPath = registeredPath
            self.tried = tried
        }
    }

    public static func decide(_ input: Input) -> Step {
        guard let setting = input.setting, setting.offered, setting.problem == nil, let bundle = input.bundlePath, !bundle.isEmpty else { return .nothing }
        let once: (Step) -> Step = { input.tried.contains($0) ? .nothing : $0 }
        switch (setting.startAtLogin, input.status) {
        case (_, .unknown), (_, .notFound):
            return .nothing
        case (true, .enabled):
            return input.registeredPath == bundle ? .nothing : .remember
        case (true, .requiresApproval):
            return .nothing
        case (true, .notRegistered):
            return input.registeredPath == bundle ? once(.turnSettingOff) : once(.register)
        case (false, .enabled), (false, .requiresApproval):
            return once(.unregister)
        case (false, .notRegistered):
            return .nothing
        }
    }

    public static func setupRows(_ view: LoginView) -> [MenuRow] {
        guard view.installed, !view.limited, let setting = view.setting, setting.offered, !setting.asked, setting.problem == nil else { return [] }
        return [
            MenuBuilder.status(question),
            MenuBuilder.action("Yes, start at login", .loginStart(.on), symbol: "checkmark.circle", help: questionMore),
            MenuBuilder.action("Not now", .loginStart(.notNow), symbol: "circle", help: "Leaves it off. You are not asked again, and can turn it on later here or in Studio's Settings."),
            MenuBuilder.separator,
        ]
    }

    public static func switchRows(_ view: LoginView) -> [MenuRow] {
        guard view.installed, let setting = view.setting, setting.offered else { return [] }
        if setting.problem != nil {
            return [MenuBuilder.status("Start at login: this looptender cannot read the saved setting, so it was left as it is.")]
        }
        if !setting.startAtLogin, view.limited {
            return [MenuBuilder.status("Start at login: off. Open Looptender yourself to turn it on.")]
        }
        var detail = setting.startAtLogin ? "on" : "off"
        if setting.startAtLogin, view.status == .requiresApproval { detail = "on · allow it under Login Items in System Settings" }
        return [MenuBuilder.action("Start at login", .loginStart(setting.startAtLogin ? .off : .on), symbol: setting.startAtLogin ? "checkmark.circle" : "circle",
                                   help: "When on, this menu is listed under Login Items in System Settings and starts when you log in. Your loops keep running either way.", detail: detail)]
    }

    public static func arguments(_ choice: LoginChoice) -> [String] {
        switch choice {
        case .on: return ["menu", "login", "on", "--from", "menu"]
        case .off: return ["menu", "login", "off", "--from", "menu"]
        case .notNow: return ["menu", "login", "not-now", "--from", "menu"]
        case .systemOff: return ["menu", "login", "off", "--from", "system"]
        }
    }
}
