import Foundation

public enum NotificationPermission: Equatable {
    case notDetermined, denied, authorized, unknown
}

public enum HeartbeatPolicy {
    public static func notifying(running: Bool, canPost: Bool, permission: NotificationPermission) -> Bool {
        running && canPost && permission == .authorized
    }
}

public struct SaidOnce {
    private var failing = false
    public init() {}
    public mutating func shouldLog(failed: Bool) -> Bool {
        defer { failing = failed }
        return failed && !failing
    }
}
