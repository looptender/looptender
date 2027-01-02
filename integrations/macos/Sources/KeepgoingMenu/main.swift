import AppKit
import KeepgoingMenuCore
import ServiceManagement

let usage = "Usage: KeepgoingMenu --executable /absolute/path/to/keepgoing [--registry-directory /absolute/path] [--panel-directory /absolute/path] [--no-notifications]\n       KeepgoingMenu ... --render-menu /absolute/path.png [--dark]   draw the menu's rows to a picture and quit\n       KeepgoingMenu   with no arguments, from an installed builds/<id>/ folder: use the looptender program beside the app\n"
let argv0 = CommandLine.arguments[0]
let launchPath = argv0.contains("/") ? URL(fileURLWithPath: argv0).standardizedFileURL.path : (Bundle.main.executablePath ?? argv0)
let realProgramPath = URL(fileURLWithPath: launchPath).resolvingSymlinksInPath().path

func refuseToStart(_ alert: MenuLaunch.Alert) -> Never {
    fputs(usage, stderr)
    let app = NSApplication.shared
    app.setActivationPolicy(.accessory)
    app.activate(ignoringOtherApps: true)
    let box = NSAlert()
    box.alertStyle = .warning
    box.messageText = alert.title
    box.informativeText = alert.text
    box.addButton(withTitle: "Quit")
    box.runModal()
    exit(2)
}

let args: [String]
let startedFromInstall: Bool
let installedBundlePath: String?
switch MenuLaunch.decide(arguments: Array(CommandLine.arguments.dropFirst()), realProgramPath: realProgramPath) {
case .arguments(let given):
    args = given
    startedFromInstall = false
    installedBundlePath = nil
case .installed(let found):
    if let why = MenuLaunch.verify(found, verifySignature: MenuApp.signatureProblem) {
        refuseToStart(MenuLaunch.checksFailed(why, realProgramPath: realProgramPath))
    }
    args = ["--executable", found.executable]
    startedFromInstall = true
    installedBundlePath = found.bundle
case .explain(let alert):
    refuseToStart(alert)
}
MenuLimit.active = MenuLimit.limited(arguments: CommandLine.arguments, environment: ProcessInfo.processInfo.environment)
let options = ["--executable", "--registry-directory", "--panel-directory", "--render-menu"]
var values: [String: String] = [:]
var dark = false
var notifications = true
var index = 0
var valid = true
while index < args.count {
    let name = args[index]
    if name == "--dark", !dark {
        dark = true
        index += 1
    } else if name == "--no-notifications", notifications {
        notifications = false
        index += 1
    } else if options.contains(name), values[name] == nil, args.indices.contains(index + 1), args[index + 1].hasPrefix("/") {
        values[name] = args[index + 1]
        index += 2
    } else {
        valid = false
        break
    }
}
guard valid, let path = values["--executable"] else {
    fputs(usage, stderr)
    exit(2)
}

func rowText(_ row: MenuRow, column: CGFloat?, drawn: Bool) -> NSAttributedString {
    let style = NSMutableParagraphStyle()
    style.baseWritingDirection = .leftToRight
    style.lineBreakMode = .byTruncatingTail
    if let column { style.tabStops = [NSTextTab(textAlignment: .left, location: column)] }
    var title: [NSAttributedString.Key: Any] = [.font: NSFont.menuFont(ofSize: 0), .paragraphStyle: style]
    if drawn { title[.foregroundColor] = NSColor.labelColor }
    let text = NSMutableAttributedString(string: "\u{2068}" + row.title + "\u{2069}", attributes: title)
    if !row.detail.isEmpty {
        text.append(NSAttributedString(string: (column == nil ? "   " : "\t") + row.detail,
                                       attributes: [.font: NSFont.monospacedDigitSystemFont(ofSize: NSFont.menuFont(ofSize: 0).pointSize - 1, weight: .regular), .foregroundColor: NSColor.secondaryLabelColor, .paragraphStyle: style]))
    }
    return text
}

func stateColumn(_ rows: [MenuRow]) -> CGFloat {
    let widest = rows.filter { $0.kind == .loop }.map { ($0.title as NSString).size(withAttributes: [.font: NSFont.menuFont(ofSize: 0)]).width }.max() ?? 0
    return ceil(widest) + 18
}

func srgb(_ hex: UInt32) -> NSColor {
    NSColor(
        srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
        green: CGFloat((hex >> 8) & 0xFF) / 255,
        blue: CGFloat(hex & 0xFF) / 255,
        alpha: 1
    )
}

func toneColor(_ tone: Tone) -> NSColor? {
    let pair: (light: UInt32, dark: UInt32)
    switch tone {
    case .supervising: pair = (0x0B658C, 0x56C2F0)
    case .needsYou:    pair = (0x8D4C00, 0xF0B14C)
    case .limit:       pair = (0x3B4DA8, 0x99AAFF)
    case .failing:     pair = (0xAD2620, 0xF77E77)
    case .quiet:       return nil
    }
    return NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? srgb(pair.dark) : srgb(pair.light)
    }
}

func palette(for tone: Tone, _ color: NSColor) -> [NSColor] {
    guard tone == .needsYou else { return [color] }
    let ground = NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? srgb(0x0D1014) : srgb(0xFFFFFF)
    }
    return [ground, color]
}

func rowImage(_ row: MenuRow) -> NSImage? {
    guard !row.symbol.isEmpty,
          let base = NSImage(systemSymbolName: row.symbol, accessibilityDescription: nil) else {
        return nil
    }
    if let color = toneColor(row.tone),
       let tinted = base.withSymbolConfiguration(NSImage.SymbolConfiguration(paletteColors: palette(for: row.tone, color))) {
        tinted.isTemplate = false
        return tinted
    }
    base.isTemplate = true
    return base
}

final class Backdrop: NSView {
    override func draw(_ dirtyRect: NSRect) {
        NSColor.windowBackgroundColor.setFill()
        dirtyRect.fill()
    }
}

final class MenuApp: NSObject, NSApplicationDelegate, NSMenuDelegate {
    let client: LocalClient
    let buildStamp = MenuBuildStamp.capture(Bundle.main.infoDictionary ?? [:])
    let launchWarning = MenuBuilder.launchEnvironmentWarning(ProcessInfo.processInfo.environment, arguments: CommandLine.arguments)
    let notifier: Notifier
    let renderPath: String?
    let renderDark: Bool
    let menu = NSMenu()
    var item: NSStatusItem!
    var reading: MenuReading = .notRead
    var panel: PanelStatus?
    var failures = 0
    var timer: Timer?
    var shown: [MenuRow] = []
    var menuOpen = false
    var notice: String?
    var loading = false
    lazy var usageWorker = MenuUsageWorker { [client] in try client.startUsageWorker() }
    var flow: UpdateFlow?
    let launchPath: String
    let updater: MenuUpdater?
    var tracker = NoticeTracker()
    var heartbeatSaid = SaidOnce()
    let loginItem: LoginRegistrar = SystemLoginItem()
    var loginStatus: LoginItemStatus = .unknown
    var loginTried: Set<LoginStart.Step> = []
    var loginWorking = false
    var menuLogin: MenuLogin? { if case .read(let list, _) = reading { return list.menuLogin }; return nil }
    var notify: PanelNotify? { if case .read(let list, _) = reading { return list.notify }; return nil }
    var busy: BusyCounter { flow?.busy ?? spareBusy }
    private let spareBusy = BusyCounter()
    init(client: LocalClient, notifier: Notifier, renderPath: String?, renderDark: Bool, launchPath: String, updater: MenuUpdater?) {
        self.launchPath = launchPath
        self.updater = updater
        self.client = client
        self.notifier = notifier
        self.renderPath = renderPath
        self.renderDark = renderDark
        super.init()
        notifier.onUpdateClick = { [weak self] in self?.flow?.relaunch(byRequest: true) }
        notifier.onPermissionChange = { [weak self] in self?.sendHeartbeat(true) }
        notifier.onNoticeClick = { [weak self] loop in self?.run(loop.isEmpty ? .openStudio : .openLoop(key: loop)) }
    }

    func renderMenu(to path: String) {
        let model = MenuBuilder.build(reading, now: Date(), panel: panel, buildStamp: buildStamp, launchWarning: launchWarning)
        let appearance = NSAppearance(named: renderDark ? .darkAqua : .aqua)!
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 0
        stack.edgeInsets = NSEdgeInsets(top: 6, left: 0, bottom: 6, right: 0)
        func label(_ text: NSAttributedString) -> NSTextField {
            let field = NSTextField(labelWithAttributedString: text)
            field.lineBreakMode = .byTruncatingTail
            return field
        }
        func line(image: NSImage?, text: NSAttributedString, height: CGFloat = 24, indentation: Int = 0) -> NSView {
            let icon = NSImageView()
            icon.image = image
            icon.contentTintColor = image?.isTemplate == true ? .labelColor : nil
            icon.widthAnchor.constraint(equalToConstant: 18).isActive = true
            let row = NSStackView(views: [icon, label(text)])
            row.spacing = 7
            row.edgeInsets = NSEdgeInsets(top: 0, left: 14 + 10 * CGFloat(indentation), bottom: 0, right: 18)
            row.heightAnchor.constraint(equalToConstant: height).isActive = true
            return row
        }
        let bar = NSMutableAttributedString(string: model.badge.isEmpty ? "" : model.badge, attributes: [.font: NSFont.menuBarFont(ofSize: 0), .foregroundColor: NSColor.labelColor])
        bar.append(NSAttributedString(string: "      menu bar item", attributes: [.font: NSFont.systemFont(ofSize: 10), .foregroundColor: NSColor.tertiaryLabelColor]))
        stack.addArrangedSubview(line(image: BrandMark.image(size: 18), text: bar, height: 26))
        func rule() {
            let box = NSBox()
            box.boxType = .separator
            stack.addArrangedSubview(box)
            box.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
            stack.setCustomSpacing(5, after: box)
            if let before = stack.arrangedSubviews.dropLast().last { stack.setCustomSpacing(5, after: before) }
        }
        rule()
        let column = stateColumn(model.rows)
        for row in model.rows {
            switch row.kind {
            case .separator:
                rule()
            case .status:
                stack.addArrangedSubview(line(image: nil, text: NSAttributedString(string: row.title, attributes: [.font: NSFont.menuFont(ofSize: NSFont.smallSystemFontSize), .foregroundColor: NSColor.secondaryLabelColor])))
            case .loop:
                stack.addArrangedSubview(line(image: rowImage(row), text: rowText(row, column: column, drawn: true)))
            case .action:
                stack.addArrangedSubview(line(image: rowImage(row), text: rowText(row, column: nil, drawn: true), indentation: row.indentation))
            }
        }
        let backdrop = Backdrop()
        backdrop.appearance = appearance
        backdrop.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.leadingAnchor.constraint(equalTo: backdrop.leadingAnchor), stack.trailingAnchor.constraint(equalTo: backdrop.trailingAnchor),
                                     stack.topAnchor.constraint(equalTo: backdrop.topAnchor), stack.bottomAnchor.constraint(equalTo: backdrop.bottomAnchor),
                                     stack.widthAnchor.constraint(greaterThanOrEqualToConstant: 300)])
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 300, height: 100), styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = appearance
        window.contentView = backdrop
        backdrop.layoutSubtreeIfNeeded()
        let size = backdrop.fittingSize
        window.setContentSize(size)
        backdrop.layoutSubtreeIfNeeded()
        if let rep = backdrop.bitmapImageRepForCachingDisplay(in: backdrop.bounds) {
            backdrop.cacheDisplay(in: backdrop.bounds, to: rep)
            try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
        }
        NSApplication.shared.terminate(nil)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item.button?.image = BrandMark.image(size: 18)
        item.button?.imagePosition = .imageLeading
        item.menu = menu
        menu.autoenablesItems = false
        menu.delegate = self
        render()
        let workspace = NSWorkspace.shared.notificationCenter
        workspace.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in self?.timer?.invalidate(); self?.usageWorker.stop() }
        workspace.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in self?.refresh() }
        NotificationCenter.default.addObserver(forName: .NSProcessInfoPowerStateDidChange, object: nil, queue: .main) { [weak self] _ in
            self?.scheduleNextRead()
            if ProcessInfo.processInfo.isLowPowerModeEnabled { self?.usageWorker.stop() }
            else { self?.refresh() }
        }
        if let told = updater?.takeTold() { notifier.restoreTold(told) }
        flow?.confirmUpdateAfterStart()
        checkForUpdate()
        refresh()
    }
    func menuWillOpen(_ menu: NSMenu) {
        menuOpen = true
        render()
        refresh()
    }
    func menuDidClose(_ menu: NSMenu) {
        menuOpen = false
        notice = nil
        render()
        checkForUpdate()
    }

    func scheduleNextRead() {
        timer?.invalidate()
        timer = nil
        guard renderPath == nil, let interval = ReadSchedule.interval(consecutiveFailures: failures, lowPower: ProcessInfo.processInfo.isLowPowerModeEnabled) else { return }
        let next = Timer(timeInterval: interval, repeats: false) { [weak self] _ in self?.refresh() }
        next.tolerance = interval / 10
        RunLoop.main.add(next, forMode: .common)
        timer = next
    }

    func render() {
        let offer = updater.map { UpdateOffer(availableLabel: flow?.installed?.label, automatic: $0.automatic, failure: $0.lastFailure, noMenuLabel: flow?.noMenuLabel) }
        let model = MenuBuilder.build(reading, now: Date(), notice: notice, refreshing: loading, panel: panel, update: renderPath == nil ? offer : nil,
                                       notices: renderPath == nil ? NoticeView(recent: tracker.recent, on: NoticeSettings.map(notify)) : nil, buildStamp: buildStamp, launchWarning: launchWarning,
                                       login: renderPath == nil ? LoginView(setting: menuLogin, status: loginStatus, limited: launchWarning != nil, installed: installedBundlePath != nil) : nil)
        if let button = item.button {
            let mark = flow?.installed != nil && renderPath == nil ? "\u{2022}" : ""
            let title = [model.badge, mark].filter { !$0.isEmpty }.joined(separator: " ")
            button.title = title.isEmpty ? "" : " " + title
            button.setAccessibilityLabel(model.iconAccessibilityLabel + (mark.isEmpty ? "" : ", menu update available"))
        }
        let column = stateColumn(model.rows)
        switch MenuBuilder.updateMode(shown: shown, next: model.rows, itemCount: menu.items.count, menuOpen: menuOpen, hasHighlight: menu.highlightedItem != nil) {
        case .inPlace:
            for (entry, row) in zip(menu.items, model.rows) where row.kind != .separator { fill(entry, row, column: column) }
        case .deferred:
            return
        case .rebuild:
            build(menu, model.rows, column: column)
        }
        shown = model.rows
    }

    func build(_ target: NSMenu, _ rows: [MenuRow], column: CGFloat?) {
        target.removeAllItems()
        target.autoenablesItems = false
        for row in rows {
            if row.kind == .separator {
                target.addItem(.separator())
                continue
            }
            let entry = NSMenuItem(title: "", action: nil, keyEquivalent: "")
            fill(entry, row, column: column ?? 0)
            target.addItem(entry)
        }
    }

    func fill(_ entry: NSMenuItem, _ row: MenuRow, column: CGFloat) {
        entry.title = row.title
        entry.representedObject = row.command.map(Command.init)
        entry.action = row.command == nil ? nil : #selector(choose(_:))
        entry.target = self
        entry.isEnabled = row.isEnabled
        entry.indentationLevel = row.indentation
        entry.image = rowImage(row)
        switch row.kind {
        case .loop:
            entry.attributedTitle = rowText(row, column: column, drawn: false)
        case .action:
            entry.attributedTitle = row.detail.isEmpty ? nil : rowText(row, column: nil, drawn: false)
        case .status:
            entry.attributedTitle = NSAttributedString(string: row.title, attributes: [.font: NSFont.menuFont(ofSize: NSFont.smallSystemFontSize), .foregroundColor: NSColor.secondaryLabelColor])
        case .separator:
            break
        }
        entry.setAccessibilityLabel(row.accessibilityLabel)
        entry.setAccessibilityHelp(row.accessibilityHelp.isEmpty ? nil : row.accessibilityHelp)
        entry.toolTip = row.toolTip.isEmpty ? nil : row.toolTip
        if row.submenu.isEmpty {
            entry.submenu = nil
        } else if let open = entry.submenu, open.items.count == row.submenu.count {
            for (item, sub) in zip(open.items, row.submenu) where sub.kind != .separator { fill(item, sub, column: 0) }
        } else {
            let sub = NSMenu()
            build(sub, row.submenu, column: nil)
            entry.submenu = sub
        }
    }

    @objc func choose(_ sender: NSMenuItem) {
        guard let command = (sender.representedObject as? Command)?.value else { return }
        switch command {
        case .quit:
            do {
                try client.open(.quitRecorded(pid: ProcessInfo.processInfo.processIdentifier))
            } catch {
                fputs(MenuQuit.notRecorded + "\n", stderr)
            }
            NSApplication.shared.terminate(nil)
            return
        case .relaunchMenu:
            flow?.relaunch(byRequest: true)
            return
        case .toggleNoticeKind(let kind):
            guard !MenuLimit.active else { return }
            let turnOn = !NoticeSettings.isOn(kind, notify)
            DispatchQueue.global(qos: .userInitiated).async { [self] in
                try? client.open(.notifySet(kind: kind, on: turnOn))
                DispatchQueue.main.async { [self] in refresh() }
            }
            return
        case .toggleAutoUpdate:
            if let updater { updater.automatic.toggle() }
            render()
            return
        case .loginStart:
            loginTried = []
            DispatchQueue.global(qos: .userInitiated).async { [self] in
                let failed = (try? client.open(command)) == nil
                DispatchQueue.main.async { [self] in
                    if failed { notice = "Start at login could not be changed. Run looptender menu login status in a terminal to see why." }
                    refresh()
                }
            }
            return
        case .review(let action, let key):
            review(action, key: key)
            return
        case .reviewAll(let action):
            reviewAll(action)
            return
        case .connectAccount(let id):
            openWithControls(accountID: id)
            return
        default:
            break
        }
        if let opening = command.fullManagementOpening(launchWarning: launchWarning) {
            openWithFullManagement(opening)
            return
        }
        run(command)
    }

    func ask(_ confirmation: Confirmation) -> MenuCommand? {
        let alert = NSAlert()
        alert.messageText = confirmation.messageText
        alert.informativeText = confirmation.informativeText
        alert.alertStyle = confirmation.buttons.contains { $0.destructive } ? .warning : .informational
        for b in confirmation.buttons {
            let button = alert.addButton(withTitle: b.title)
            button.hasDestructiveAction = b.destructive
            if b.command == nil {
                button.keyEquivalent = "\r"
            } else {
                button.keyEquivalent = ""
            }
        }
        let escape = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            if event.keyCode == 53 { NSApp.abortModal(); return nil }
            return event
        }
        NSApp.activate(ignoringOtherApps: true)
        let response = alert.runModal()
        if let escape { NSEvent.removeMonitor(escape) }
        let index = response.rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
        guard confirmation.buttons.indices.contains(index) else { return nil }
        return confirmation.buttons[index].command
    }

    func tell(_ title: String, _ text: String) {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = text
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }

    func review(_ action: LoopAction, key: String) {
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let reading = try? client.review(action, key: key)
            DispatchQueue.main.async { [self] in
                switch reading {
                case .none:
                    tell("looptender could not prepare this review", "Nothing was changed. Run keepgoing client review \(action.rawValue) --loop \(key) in a terminal to see why.")
                    busy.end(work)
                case .refused(let result):
                    tell("Nothing was changed", Contract.text(result.text))
                    busy.end(work)
                case .review(let review):
                    let namedLoop: PanelLoop?
                    if case .read(let list, _) = self.reading {
                        namedLoop = list.loops.first { $0.key == review.key }
                    } else { namedLoop = nil }
                    guard let command = ask(ConfirmationBuilder.build(review, loop: namedLoop)) else { busy.end(work); return }
                    guard ConfirmationBuilder.current(review, now: Date()) else {
                        tell("Nothing was changed", Contract.text(review.expired))
                        busy.end(work)
                        return
                    }
                    DispatchQueue.global(qos: .userInitiated).async { [self] in
                        let result = client.apply(command, review: review)
                        DispatchQueue.main.async { [self] in
                            defer { busy.end(work) }
                            if result.outcome == "done" {
                                notice = Contract.text(result.text)
                            } else {
                                tell(Contract.unfinishedTitle(result), Contract.text(result.text))
                            }
                            refresh()
                        }
                    }
                }
            }
        }
    }

    func reviewAll(_ action: LoopAction) {
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let reading = try? client.reviewAll(action)
            DispatchQueue.main.async { [self] in
                switch reading {
                case .none:
                    tell("looptender could not prepare this review", "Nothing was changed. Run keepgoing client review \(action.rawValue) --all in a terminal to see why.")
                    busy.end(work)
                case .refused(let result):
                    tell("Nothing was changed", Contract.text(result.text))
                    busy.end(work)
                case .review(let review):
                    guard let command = ask(ConfirmationBuilder.build(review)) else { busy.end(work); return }
                    guard ConfirmationBuilder.current(review, now: Date()) else {
                        tell("Nothing was changed", Contract.text(review.expired))
                        busy.end(work)
                        return
                    }
                    DispatchQueue.global(qos: .userInitiated).async { [self] in
                        let result = client.applyAll(command, review: review)
                        DispatchQueue.main.async { [self] in
                            defer { busy.end(work) }
                            tell(Contract.text(result.text), (result.lines ?? []).map(Contract.text).joined(separator: "\n"))
                            refresh()
                        }
                    }
                }
            }
        }
    }

    func openWithControls(accountID: String) {
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let fresh = try? client.panelStatus()
            DispatchQueue.main.async { [self] in
                panel = fresh
                render()
                guard let status = fresh, status.exposure != nil else {
                    tell("The looptender panel could not be read", "Nothing was started. Run keepgoing panel status in a terminal to see why. Your loops are not affected.")
                    busy.end(work)
                    return
                }
                if let confirmation = ConfirmationBuilder.openWithControls(status, accountID: accountID) {
                    guard ask(confirmation) != nil else { busy.end(work); return }
                }
                let restart = status.requiresManagementRestart
                DispatchQueue.global(qos: .userInitiated).async { [self] in
                    if restart, (try? client.open(.stopPanel)) == nil {
                        DispatchQueue.main.async { [self] in
                            tell("The looptender panel could not be stopped", "Run keepgoing panel stop in a terminal to see why, then keepgoing panel --allow-changes --studio --account \(accountID). Your loops are not affected.")
                            busy.end(work)
                            refresh()
                        }
                        return
                    }
                    DispatchQueue.main.async { [self] in
                        run(.openAccountWithChanges(id: accountID))
                        busy.end(work)
                    }
                }
            }
        }
    }

    func openWithFullManagement(_ opening: MenuCommand) {
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let fresh = try? client.panelStatus()
            DispatchQueue.main.async { [self] in
                defer { busy.end(work) }
                panel = fresh
                render()
                if let confirmation = ConfirmationBuilder.replaceWeakerPanel(fresh, opening: opening), ask(confirmation) == nil { return }
                run(opening)
            }
        }
    }

    func run(_ command: MenuCommand) {
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let failed = (try? client.open(command)) == nil
            DispatchQueue.main.async { [self] in
                defer { busy.end(work) }
                if failed {
                    let stopping = command == .stopPanel
                    let opener = (["looptender"] + (MenuBuilder.arguments(command) ?? ["panel"])).joined(separator: " ")
                    notice = stopping ? "The panel could not be stopped. Run keepgoing panel stop in a terminal." : "The panel could not be opened. Run \(opener) in a terminal."
                    let alert = NSAlert()
                    alert.messageText = stopping ? "The looptender panel could not be stopped" : "The looptender panel could not be opened"
                    alert.informativeText = stopping ? "Run keepgoing panel stop in a terminal to see why. Your loops are not affected." : "Run \(opener) in a terminal to see why. Your loops are not affected."
                    NSApp.activate(ignoringOtherApps: true)
                    alert.runModal()
                }
                refresh()
            }
        }
    }

    func checkForUpdate() {
        guard renderPath == nil else { return }
        flow?.check()
    }

    func sendHeartbeat(_ running: Bool) {
        notifier.refreshPermission()
        let notifying = HeartbeatPolicy.notifying(running: running, canPost: notifier.canPost, permission: notifier.permission)
        let pid = ProcessInfo.processInfo.processIdentifier
        DispatchQueue.global(qos: .utility).async { [client] in
            let failed = (try? client.open(.notifyHeartbeat(notifying: notifying, pid: pid))) == nil
            DispatchQueue.main.async { [self] in
                if heartbeatSaid.shouldLog(failed: failed) {
                    fputs("KeepgoingMenu: the heartbeat could not be saved, so the panel may not know this menu is notifying (run: looptender panel notify heartbeat)\n", stderr)
                }
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        usageWorker.stop()
        let pid = ProcessInfo.processInfo.processIdentifier
        try? client.open(.notifyHeartbeat(notifying: false, pid: pid))
    }

    func refresh() {
        guard !loading else { return }
        loading = true
        render()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let result: MenuReading
            var failed = false
            do {
                result = .read(try client.panelList(), at: Date())
            } catch ClientFailure.unsupported {
                result = .unsupported
                failed = true
            } catch {
                result = .unavailable
                failed = true
            }
            let status = try? client.panelStatus()
            DispatchQueue.main.async { [self] in
                if renderPath == nil, case .read(let list, _) = result {
                    usageWorker.update(eligible: list.accountQuotas?.workerEligible == true, suspended: ProcessInfo.processInfo.isLowPowerModeEnabled, now: Date())
                }
                reading = result
                panel = status
                failures = failed ? failures + 1 : 0
                loading = false
                scheduleNextRead()
                render()
                notifier.update(result)
                if renderPath == nil {
                    let settings = notify
                    for posted in tracker.next(result, now: Date(), isOn: { NoticeSettings.isOn($0, settings) }) { notifier.post(notice: posted) }
                    render()
                    if !failed { sendHeartbeat(true) }
                    if !failed { reconcileLoginStart() }
                }
                checkForUpdate()
                if let path = renderPath { renderMenu(to: path) }
            }
        }
    }
}

struct SystemLoginItem: LoginRegistrar {
    var status: LoginItemStatus {
        switch SMAppService.mainApp.status {
        case .enabled: return .enabled
        case .notRegistered: return .notRegistered
        case .requiresApproval: return .requiresApproval
        case .notFound: return .notFound
        @unknown default: return .unknown
        }
    }
    func register() throws { try SMAppService.mainApp.register() }
    func unregister() throws { try SMAppService.mainApp.unregister() }
}

extension MenuApp {
    func reconcileLoginStart() {
        guard let bundle = installedBundlePath, !loginWorking else { return }
        let setting = menuLogin
        let tried = loginTried
        loginWorking = true
        DispatchQueue.global(qos: .utility).async { [self] in
            let status = loginItem.status
            let step = LoginStart.decide(LoginStart.Input(setting: setting, status: status, bundlePath: bundle, tried: tried))
            var said: String? = nil
            var reported = false
            switch step {
            case .nothing:
                break
            case .register:
                var failure: (serviceManagement: Bool, code: Int)? = nil
                do {
                    try loginItem.register()
                } catch {
                    let problem = error as NSError
                    failure = (problem.domain.contains("SMAppService"), problem.code)
                }
                let report = LoginStart.afterRegister(error: failure, status: loginItem.status)
                reported = (try? client.open(.loginReport(report))) != nil
                switch report {
                case .registered: break
                case .failed: said = LoginStart.couldNotRegister
                case .unconfirmed: said = LoginStart.couldNotConfirm
                }
            case .confirm:
                reported = (try? client.open(.loginReport(.registered))) != nil
            case .unregister:
                try? loginItem.unregister()
            case .turnSettingOff:
                reported = (try? client.open(.loginStart(.systemOff))) != nil
                if reported { said = LoginStart.turnedOffBySystem }
            }
            let after = step == .nothing ? status : loginItem.status
            DispatchQueue.main.async { [self] in
                loginWorking = false
                loginStatus = after
                if step != .nothing { loginTried.insert(step) }
                if let said { notice = said }
                if reported {
                    refresh()
                } else {
                    render()
                }
            }
        }
    }
}

final class ChildMenu: RunningMenu {
    let process: Process
    init(_ process: Process) { self.process = process }
    var isRunning: Bool { process.isRunning }
    var exitStatus: Int32 { process.isRunning ? 0 : process.terminationStatus }
    func terminate() { process.terminate() }
    func kill() { if process.isRunning { Darwin.kill(process.processIdentifier, SIGKILL) } }
}

extension MenuApp: UpdateEnvironment {
    func installedState() -> InstalledBuild.State {
        guard let running = updater?.running else { return .same }
        return InstalledBuild.state(launchPath: launchPath, running: running)
    }
    func verify(_ target: BuildIdentity, runningPath: String, completion: @escaping (RelaunchFailure?) -> Void) {
        DispatchQueue.global(qos: .userInitiated).async {
            let problem = RelaunchCheck.verify(target, runningPath: runningPath, verifySignature: MenuApp.signatureProblem)
                ?? (startedFromInstall ? MenuLaunch.relaunchProblem(target, verifySignature: MenuApp.signatureProblem) : nil)
            DispatchQueue.main.async { completion(problem) }
        }
    }
    func start(_ target: BuildIdentity) throws -> RunningMenu {
        let process = Process()
        let throughLink = URL(fileURLWithPath: launchPath).resolvingSymlinksInPath().path == target.path
        process.executableURL = URL(fileURLWithPath: throughLink ? launchPath : target.path)
        process.arguments = Array(CommandLine.arguments.dropFirst())
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        try process.run()
        return ChildMenu(process)
    }
    func after(_ seconds: TimeInterval, _ work: @escaping () -> Void) { DispatchQueue.main.asyncAfter(deadline: .now() + seconds, execute: work) }
    func quit() { NSApplication.shared.terminate(nil) }
    func processAlive(_ pid: Int32) -> Bool { Darwin.kill(pid, 0) == 0 || errno == EPERM }
    var processID: Int32 { ProcessInfo.processInfo.processIdentifier }
    func postAvailable(_ text: String) { notifier.post(update: text, clickable: true) }
    func postUpdated(_ text: String) { notifier.post(update: text, clickable: false) }
    func setNotice(_ text: String) { notice = text }
    func changed() { render() }
    func exportTold() -> String { notifier.exportTold() }

    static func signatureProblem(_ bundle: String) -> String? {
        let check = Process()
        check.executableURL = URL(fileURLWithPath: "/usr/bin/codesign")
        check.arguments = ["--verify", "--deep", "--strict", bundle]
        let err = Pipe()
        check.standardError = err
        check.standardOutput = FileHandle.nullDevice
        do { try check.run() } catch { return "codesign could not run" }
        let output = err.fileHandleForReading.readDataToEndOfFile()
        check.waitUntilExit()
        if check.terminationStatus == 0 { return nil }
        return String(decoding: output, as: UTF8.self).split(separator: "\n").first.map(String.init) ?? "status \(check.terminationStatus)"
    }
}

final class Command: NSObject {
    let value: MenuCommand
    init(_ value: MenuCommand) { self.value = value }
}

final class DefaultsStore: UpdateStore {
    func string(forKey key: String) -> String? { UserDefaults.standard.string(forKey: key) }
    func set(_ value: String?, forKey key: String) { UserDefaults.standard.set(value, forKey: key) }
}

let updater = InstalledBuild.identity(of: launchPath).map { MenuUpdater(running: $0, store: DefaultsStore()) }

let app = NSApplication.shared
let delegate = MenuApp(client: LocalClient(executable: URL(fileURLWithPath: path), directory: values["--registry-directory"], panelDirectory: values["--panel-directory"]),
                       notifier: Notifier(enabled: notifications && values["--render-menu"] == nil), renderPath: values["--render-menu"], renderDark: dark, launchPath: launchPath, updater: updater)
delegate.flow = updater.map { UpdateFlow(updater: $0, launchPath: launchPath, env: delegate) }
app.setActivationPolicy(.accessory)
app.delegate = delegate
app.run()
