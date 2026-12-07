import Foundation
import KeepgoingMenuCore
import UserNotifications

final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    var onUpdateClick: (() -> Void)?
    var onNoticeClick: ((String) -> Void)?
    private var rule = OverdueNotices()
    private let center: UNUserNotificationCenter?
    var canPost: Bool { center != nil }
    private(set) var permission: NotificationPermission = .unknown
    var onPermissionChange: (() -> Void)?

    func refreshPermission() {
        guard let center else { return }
        center.getNotificationSettings { [weak self] settings in
            let now: NotificationPermission
            switch settings.authorizationStatus {
            case .authorized, .provisional: now = .authorized
            case .denied: now = .denied
            case .notDetermined: now = .notDetermined
            default: now = .unknown
            }
            DispatchQueue.main.async {
                guard let self, now != self.permission else { return }
                self.permission = now
                self.onPermissionChange?()
            }
        }
    }

    init(enabled: Bool) {
        guard enabled else {
            center = nil
            super.init()
            return
        }
        guard Bundle.main.bundleIdentifier != nil else {
            center = nil
            super.init()
            fputs("KeepgoingMenu: not running from an app bundle, so it cannot post notifications; build one with integrations/macos/scripts/make-app.sh\n", stderr)
            return
        }
        center = UNUserNotificationCenter.current()
        super.init()
        center?.delegate = self
        center?.requestAuthorization(options: [.alert]) { [weak self] _, _ in self?.refreshPermission() }
        refreshPermission()
    }

    func exportTold() -> String { rule.exportTold() }
    func restoreTold(_ text: String) { rule.restoreTold(text) }

    func post(notice: PostedNotice) {
        guard let center else { return }
        let content = UNMutableNotificationContent()
        content.title = "looptender"
        content.body = notice.body
        content.userInfo = ["loop": notice.loop ?? ""]
        center.add(UNNotificationRequest(identifier: notice.identifier, content: content, trigger: nil))
    }

    static let updateIdentifier = "menu-update-available"

    func post(update text: String, clickable: Bool) {
        guard let center else { return }
        let content = UNMutableNotificationContent()
        content.title = text
        content.userInfo = clickable ? ["relaunch": true] : [:]
        center.add(UNNotificationRequest(identifier: clickable ? Self.updateIdentifier : "menu-updated", content: content, trigger: nil))
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        let info = response.notification.request.content.userInfo
        if info["relaunch"] as? Bool == true {
            DispatchQueue.main.async { [weak self] in self?.onUpdateClick?() }
        } else if let loop = info["loop"] as? String {
            DispatchQueue.main.async { [weak self] in self?.onNoticeClick?(loop) }
        }
        completionHandler()
    }

    func update(_ reading: MenuReading) {
        guard let center else { return }
        if case .read(let list, _) = reading, list.notices != nil { return }
        for notice in rule.next(reading) {
            let content = UNMutableNotificationContent()
            content.title = notice.title
            content.body = notice.body
            center.add(UNNotificationRequest(identifier: notice.identifier, content: content, trigger: nil))
        }
    }
}
