import Foundation

public struct MenuLogin: Decodable, Equatable {
    public let offered: Bool
    public let startAtLogin: Bool
    public let asked: Bool
    public var problem: String? = nil
    public var register: String? = nil
    public var registerError: String? = nil
    public var offRequested: Bool? = nil
    public init(offered: Bool, startAtLogin: Bool, asked: Bool, problem: String? = nil, register: String? = nil, registerError: String? = nil, offRequested: Bool? = nil) {
        self.offered = offered
        self.startAtLogin = startAtLogin
        self.asked = asked
        self.problem = problem
        self.register = register
        self.registerError = registerError
        self.offRequested = offRequested
    }
}

public enum LoginItemStatus: Equatable { case enabled, notRegistered, requiresApproval, notFound, unknown }

public protocol LoginRegistrar {
    var status: LoginItemStatus { get }
    func register() throws
    func unregister() throws
}

public enum LoginChoice: String, Equatable, CaseIterable { case on, off, notNow, systemOff }

public enum LoginReport: Equatable {
    case registered
    case failed(serviceManagement: Bool, code: Int)
    case unconfirmed
}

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
    public static let question = "Start the Looptender menu when you log in to this Mac?"
    public static let questionMore = "Your loops keep running either way; this only puts the menu in the menu bar for you. You can change it later in the menu or in Studio's Settings."
    public static let turnedOffBySystem = "Start at login was removed in System Settings, so it is now off here too."
    public static let couldNotRegister = "macOS did not add this menu to Login Items. Start at login is not registered."
    public static let couldNotConfirm = "macOS does not list this menu under Login Items yet, so Start at login could not be confirmed."

    public static let pending = "pending"
    public static let failed = "failed"
    public static let unconfirmed = "unconfirmed"

    public enum Step: Equatable, Hashable { case nothing, register, unregister, confirm, turnSettingOff }

    public struct Input: Equatable {
        public let setting: MenuLogin?
        public let status: LoginItemStatus
        public let bundlePath: String?
        public let tried: Set<Step>
        public init(setting: MenuLogin?, status: LoginItemStatus, bundlePath: String?, tried: Set<Step> = []) {
            self.setting = setting
            self.status = status
            self.bundlePath = bundlePath
            self.tried = tried
        }
    }

    public static func decide(_ input: Input) -> Step {
        guard let setting = input.setting, setting.offered, let bundle = input.bundlePath, !bundle.isEmpty else { return .nothing }
        let once: (Step) -> Step = { input.tried.contains($0) ? .nothing : $0 }
        let listed = input.status == .enabled || input.status == .requiresApproval
        if setting.problem != nil {
            return setting.offRequested == true && listed ? once(.unregister) : .nothing
        }
        switch (setting.startAtLogin, input.status) {
        case (_, .unknown), (_, .notFound):
            return .nothing
        case (true, .enabled):
            return setting.register == nil ? .nothing : once(.confirm)
        case (true, .requiresApproval):
            return setting.register == pending ? once(.confirm) : .nothing
        case (true, .notRegistered):
            switch setting.register {
            case nil: return once(.turnSettingOff)
            case pending: return once(.register)
            default: return .nothing
            }
        case (false, .enabled), (false, .requiresApproval):
            return once(.unregister)
        case (false, .notRegistered):
            return .nothing
        }
    }

    public static func afterRegister(error: (serviceManagement: Bool, code: Int)?, status: LoginItemStatus) -> LoginReport {
        if let error { return .failed(serviceManagement: error.serviceManagement, code: error.code) }
        return status == .enabled || status == .requiresApproval ? .registered : .unconfirmed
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
            let unreadable = MenuBuilder.status("Start at login: this looptender cannot read the saved setting, so it was left as it is.")
            guard view.status == .enabled || view.status == .requiresApproval else { return [unreadable] }
            if setting.offRequested == true { return [unreadable, MenuBuilder.status("Removing this menu from Login Items…")] }
            return [unreadable, MenuBuilder.action("Remove this menu from Login Items", .loginStart(.off), symbol: "minus.circle",
                                                   help: "Stops this menu starting when you log in. The saved setting is left as it is, because this looptender cannot read it.")]
        }
        if setting.startAtLogin, setting.register == failed {
            return [MenuBuilder.action("Start at login", .loginStart(.off), symbol: "exclamationmark.triangle",
                                       help: "macOS did not add this menu to Login Items. Choose this to turn the setting off, then turn it on again to try once more.",
                                       detail: "not registered · macOS error " + (setting.registerError ?? "unknown"))]
        }
        if setting.startAtLogin, setting.register == unconfirmed {
            return [MenuBuilder.action("Start at login", .loginStart(.off), symbol: "exclamationmark.triangle",
                                       help: "This menu asked macOS to add it to Login Items, and macOS does not list it. Look under Login Items in System Settings, or turn this off and on again.",
                                       detail: "not confirmed by macOS")]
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

    public static func arguments(_ report: LoginReport) -> [String] {
        switch report {
        case .registered: return ["menu", "login", "registered", "--from", "system"]
        case .unconfirmed: return ["menu", "login", "register-unconfirmed", "--from", "system"]
        case .failed(let serviceManagement, let code):
            return ["menu", "login", "register-failed", "--from", "system", "--error", (serviceManagement ? "service-management:" : "other:") + String(max(-999_999_999, min(999_999_999, code)))]
        }
    }
}
