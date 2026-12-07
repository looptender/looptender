import AppKit
import KeepgoingMenuCore

// Development entry point: no installation, persistence, startup registration or
// automatic executable discovery. The user explicitly chooses a trusted CLI.
let args = Array(CommandLine.arguments.dropFirst())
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
    fputs("Usage: KeepgoingMenu --executable /absolute/path/to/keepgoing [--registry-directory /absolute/path] [--panel-directory /absolute/path] [--no-notifications]\n       KeepgoingMenu ... --render-menu /absolute/path.png [--dark]   draw the menu's rows to a picture and quit\n", stderr)
    exit(2)
}

/// A row's text: its title, then its detail in the secondary colour. For
/// loops the details start at one tab stop, so the states read as a column.
/// The title takes the menu's own colour unless `drawn`, so a real menu can
/// invert it on the highlighted row; the drawing has no highlight and sets it.
/// The line is laid out left to right whatever script the name is in, and the
/// name is isolated so it cannot reorder the state beside it.
func rowText(_ row: MenuRow, column: CGFloat?, drawn: Bool) -> NSAttributedString {
    let style = NSMutableParagraphStyle()
    style.baseWritingDirection = .leftToRight
    style.lineBreakMode = .byTruncatingTail
    if let column { style.tabStops = [NSTextTab(textAlignment: .left, location: column)] }
    var title: [NSAttributedString.Key: Any] = [.font: NSFont.menuFont(ofSize: 0), .paragraphStyle: style]
    if drawn { title[.foregroundColor] = NSColor.labelColor }
    let text = NSMutableAttributedString(string: "\u{2068}" + row.title + "\u{2069}", attributes: title)
    if !row.detail.isEmpty {
        // Metadata a size below the name, with tabular digits so counts,
        // percentages and countdowns line up (brand guide, Direction B: 13 pt
        // names, 12 pt tabular metadata). System font, as the menu draws its
        // own marks and arrows in it.
        text.append(NSAttributedString(string: (column == nil ? "   " : "\t") + row.detail,
                                       attributes: [.font: NSFont.monospacedDigitSystemFont(ofSize: NSFont.menuFont(ofSize: 0).pointSize - 1, weight: .regular), .foregroundColor: NSColor.secondaryLabelColor, .paragraphStyle: style]))
    }
    return text
}

/// Where the state column starts: just past the longest loop name.
func stateColumn(_ rows: [MenuRow]) -> CGFloat {
    let widest = rows.filter { $0.kind == .loop }.map { ($0.title as NSString).size(withAttributes: [.font: NSFont.menuFont(ofSize: 0)]).width }.max() ?? 0
    return ceil(widest) + 18
}

/// Builds an sRGB colour from a 24-bit hex literal.
func srgb(_ hex: UInt32) -> NSColor {
    NSColor(
        srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
        green: CGFloat((hex >> 8) & 0xFF) / 255,
        blue: CGFloat(hex & 0xFF) / 255,
        alpha: 1
    )
}

/// Direction B semantic tint for a row's symbol, adapting to light and dark
/// appearances. Quiet rows return nil and remain system-tinted template images.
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

/// The needs-you symbol is a filled circle with the mark knocked out of it, so
/// it takes two layers: the mark in the ground colour of the tone, the circle in
/// the tone. A single colour would paint the mark away and leave a plain disc.
func palette(for tone: Tone, _ color: NSColor) -> [NSColor] {
    guard tone == .needsYou else { return [color] }
    let ground = NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? srgb(0x0D1014) : srgb(0xFFFFFF)
    }
    return [ground, color]
}

/// Builds the SF Symbol image for a row, applying Direction B's palette tint
/// for active semantic states while keeping quiet rows as template images.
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
    base.isTemplate = true // decorative: the words carry the meaning
    return base
}

/// The background of the drawn picture: the window colour of its appearance.
final class Backdrop: NSView {
    override func draw(_ dirtyRect: NSRect) {
        NSColor.windowBackgroundColor.setFill()
        dirtyRect.fill()
    }
}

final class MenuApp: NSObject, NSApplicationDelegate, NSMenuDelegate {
    let client: LocalClient
    let buildStamp = MenuBuildStamp.capture(Bundle.main.infoDictionary ?? [:])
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
    /// Nil when the menu cannot tell which build it runs: it then never offers an update.
    var flow: UpdateFlow?
    let launchPath: String
    let updater: MenuUpdater?
    var tracker = NoticeTracker()
    var heartbeatSaid = SaidOnce()
    /// The shared settings as the last read gave them (the CLI keeps them in one place).
    var notify: PanelNotify? { if case .read(let list, _) = reading { return list.notify }; return nil }
    /// Work the menu must not quit under: a change being read, confirmed (its
    /// window open) or applied, and the panel being restarted. Shared with the
    /// update flow, which asks it at each step.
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
        // The answer to the permission question, or a change in System Settings, is told at once.
        notifier.onPermissionChange = { [weak self] in self?.sendHeartbeat(true) }
        notifier.onNoticeClick = { [weak self] loop in self?.run(loop.isEmpty ? .openStudio : .openLoop(key: loop)) }
    }

    // Verification aid: once the first read has finished, draw the menu bar
    // item and the menu's rows into a picture, with the fonts, symbols and
    // colours the real menu uses, and quit. It never opens the menu or looks
    // at the screen, so it is a drawing of the rows and not a screen capture.
    func renderMenu(to path: String) {
        let model = MenuBuilder.build(reading, now: Date(), panel: panel, buildStamp: buildStamp)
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
        func line(image: NSImage?, text: NSAttributedString, height: CGFloat = 24) -> NSView {
            let icon = NSImageView()
            icon.image = image
            icon.contentTintColor = image?.isTemplate == true ? .labelColor : nil
            icon.widthAnchor.constraint(equalToConstant: 18).isActive = true
            let row = NSStackView(views: [icon, label(text)])
            row.spacing = 7
            row.edgeInsets = NSEdgeInsets(top: 0, left: 14, bottom: 0, right: 18)
            row.heightAnchor.constraint(equalToConstant: height).isActive = true
            return row
        }
        // The menu bar item: the icon and, when something needs a person, the count.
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
                stack.addArrangedSubview(line(image: rowImage(row), text: rowText(row, column: nil, drawn: true)))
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
        item.button?.image = BrandMark.image(size: 18) // template: follows the menu bar in light and dark
        item.button?.imagePosition = .imageLeading
        item.menu = menu
        menu.autoenablesItems = false
        menu.delegate = self
        render()
        // One read when the app is started, so the count is there before the
        // menu is first opened. After that it reads when the menu opens, when
        // Refresh is chosen, and on the slow schedule in ReadSchedule.
        let workspace = NSWorkspace.shared.notificationCenter
        workspace.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in self?.timer?.invalidate(); self?.usageWorker.stop() }
        workspace.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in self?.refresh() }
        NotificationCenter.default.addObserver(forName: .NSProcessInfoPowerStateDidChange, object: nil, queue: .main) { [weak self] _ in
            self?.scheduleNextRead()
            if ProcessInfo.processInfo.isLowPowerModeEnabled { self?.usageWorker.stop() }
            else { self?.refresh() }
        }
        if let told = updater?.takeTold() { notifier.restoreTold(told) }
        // "Updated" is said once the menu this one replaced has really exited.
        flow?.confirmUpdateAfterStart()
        checkForUpdate()
        refresh()
    }
    func menuWillOpen(_ menu: NSMenu) {
        menuOpen = true
        render() // Recompute saved ages even if the next CLI read fails.
        refresh()
    }
    func menuDidClose(_ menu: NSMenu) {
        menuOpen = false
        // A notice is shown for one opening of the menu.
        notice = nil
        render()
        checkForUpdate()
    }

    /// Arms the one timer for the next unasked read, or none in Low Power Mode.
    func scheduleNextRead() {
        timer?.invalidate()
        timer = nil
        guard renderPath == nil, let interval = ReadSchedule.interval(consecutiveFailures: failures, lowPower: ProcessInfo.processInfo.isLowPowerModeEnabled) else { return }
        let next = Timer(timeInterval: interval, repeats: false) { [weak self] _ in self?.refresh() }
        next.tolerance = interval / 10
        // Common modes: the count keeps up while a menu is open too.
        RunLoop.main.add(next, forMode: .common)
        timer = next
    }

    /// Shows the current model. The count beside the icon is always brought
    /// up to date. An open menu is never torn down under the pointer: its rows
    /// are updated in place when they are the same rows, and otherwise the
    /// rebuild waits until nothing is highlighted or the menu has closed.
    func render() {
        let offer = updater.map { UpdateOffer(availableLabel: flow?.installed?.label, automatic: $0.automatic, failure: $0.lastFailure, noMenuLabel: flow?.noMenuLabel) }
        let model = MenuBuilder.build(reading, now: Date(), notice: notice, refreshing: loading, panel: panel, update: renderPath == nil ? offer : nil,
                                       notices: renderPath == nil ? NoticeView(recent: tracker.recent, on: NoticeSettings.map(notify)) : nil, buildStamp: buildStamp)
        if let button = item.button {
            // A dot after the count marks an update that is waiting; the label says so in words.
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
            return // menuDidClose renders again; preserve the highlighted target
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
        // The plain title is what type-to-select matches.
        entry.title = row.title
        entry.representedObject = row.command.map(Command.init)
        entry.action = row.command == nil ? nil : #selector(choose(_:))
        entry.target = self
        entry.isEnabled = row.isEnabled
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
            // Same shape (render checked): updated in place, never rebuilt
            // under the pointer.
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
            NSApplication.shared.terminate(nil)
            return
        case .relaunchMenu:
            flow?.relaunch(byRequest: true)
            return
        case .toggleNoticeKind(let kind):
            // The shared setting is the CLI's: write it there, then read again.
            let turnOn = !NoticeSettings.isOn(kind, notify)
            DispatchQueue.global(qos: .userInitiated).async { [self] in
                try? client.open(.notifySet(kind: kind, on: turnOn))
                DispatchQueue.main.async { [self] in refresh() }
            }
            return
        case .toggleAutoUpdate:
            // Turning it on does not relaunch under the open menu: the check
            // runs when the menu closes.
            if let updater { updater.automatic.toggle() }
            render()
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
        case .openPanelWithChanges:
            openWithControls()
            return
        default:
            break
        }
        run(command)
    }

    /// Asks a native question and returns the command of the button chosen,
    /// or nil for Cancel. Cancel is first, so it is the default and Return
    /// chooses it; Escape chooses it too. A stop is styled as destructive.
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
        // Escape cancels, as in every native sheet.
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

    /// Reads the review, shows it, and applies the change only if it is
    /// confirmed while the review is current. The result is said in the
    /// page's words; nothing is retried by itself.
    func review(_ action: LoopAction, key: String) {
        // One token from the start to the last step, windows included.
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
                                // Seen on the next look at the menu.
                                notice = Contract.text(result.text)
                            } else {
                                tell(result.outcome == "uncertain" ? "looptender could not confirm the change" : "Nothing was changed", Contract.text(result.text))
                            }
                            refresh()
                        }
                    }
                }
            }
        }
    }

    /// Reads the review of a change to every loop, shows it, and applies it
    /// only if confirmed while the review is current. The result always
    /// names each loop's outcome, so a partial result is never taken for
    /// success; nothing is retried by itself.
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

    /// Opens the panel so its page can make changes. Starting one, or
    /// restarting a weaker or unknown one, is asked first, with the footer's own
    /// statement of who can then make changes. Whether the panel runs, and in
    /// which mode, is read again first, off the main thread: the menu's last
    /// read can be minutes old, and a panel may have stopped by itself since.
    func openWithControls(accountID: String? = nil) {
        // Held through the status read, the confirmation window and the stop and
        // start of the panel, so the menu never quits between the stop and the start.
        let work = busy.begin()
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let fresh = try? client.panelStatus()
            DispatchQueue.main.async { [self] in
                panel = fresh
                render()
                // Offered only with the footer's statement, which is always shown.
                guard let status = fresh, status.exposure != nil else {
                    tell("The looptender panel could not be read", "Nothing was started. Run keepgoing panel status in a terminal to see why. Your loops are not affected.")
                    busy.end(work)
                    return
                }
                if let confirmation = ConfirmationBuilder.openWithControls(status) {
                    guard ask(confirmation) != nil else { busy.end(work); return }
                }
                let restart = status.requiresManagementRestart
                DispatchQueue.global(qos: .userInitiated).async { [self] in
                    if restart, (try? client.open(.stopPanel)) == nil {
                        DispatchQueue.main.async { [self] in
                            tell("The looptender panel could not be stopped", "Run keepgoing panel stop in a terminal to see why, then keepgoing panel --allow-changes. Your loops are not affected.")
                            busy.end(work)
                            refresh()
                        }
                        return
                    }
                    DispatchQueue.main.async { [self] in
                        // run() holds its own token before this one is let go.
                        run(accountID.map { .openAccountWithChanges(id: $0) } ?? .openPanelWithChanges)
                        busy.end(work)
                    }
                }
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
                    // The menu has closed by now, so say it where it will be
                    // seen and heard, and leave it in the menu for the next look.
                    let stopping = command == .stopPanel
                    let opener = command == .openPanelWithChanges ? "keepgoing panel --allow-changes" : command == .openStudio ? "keepgoing panel --studio" : "keepgoing panel"
                    notice = stopping ? "The panel could not be stopped. Run keepgoing panel stop in a terminal." : "The panel could not be opened. Run \(opener) in a terminal."
                    let alert = NSAlert()
                    alert.messageText = stopping ? "The looptender panel could not be stopped" : "The looptender panel could not be opened"
                    alert.informativeText = stopping ? "Run keepgoing panel stop in a terminal to see why. Your loops are not affected." : "Run \(opener) in a terminal to see why. Your loops are not affected."
                    NSApp.activate(ignoringOtherApps: true)
                    alert.runModal()
                }
                // The panel has just started or stopped: read its status again.
                refresh()
            }
        }
    }

    /// The update flow's check (UpdateFlow.check); not in a drawing run.
    func checkForUpdate() {
        guard renderPath == nil else { return }
        flow?.check()
    }

    /// Tells the CLI this menu runs and whether it can post notifications.
    func sendHeartbeat(_ running: Bool) {
        // Read the permission now: the person may have changed it in System Settings.
        notifier.refreshPermission()
        let notifying = HeartbeatPolicy.notifying(running: running, canPost: notifier.canPost, permission: notifier.permission)
        let pid = ProcessInfo.processInfo.processIdentifier
        DispatchQueue.global(qos: .utility).async { [client] in
            let failed = (try? client.open(.notifyHeartbeat(notifying: notifying, pid: pid))) == nil
            DispatchQueue.main.async { [self] in
                // Said once, not every minute: the panel may then notify too, and this is why.
                if heartbeatSaid.shouldLog(failed: failed) {
                    fputs("KeepgoingMenu: the heartbeat could not be saved, so the panel may not know this menu is notifying (run: looptender panel notify heartbeat)\n", stderr)
                }
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        usageWorker.stop()
        // Said once, in this process, before it exits (the app is ending, so this
        // one call is made here and waited for). It carries this menu's pid, so
        // it takes effect only if the heartbeat file is still this menu's: a menu
        // that replaced this one has written since, and is not retracted.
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
            // Asked second, and never an error for the menu: without it the
            // stop row is simply absent.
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
                    // Say that the menu runs, and whether it notifies, so the panel does not
                    // send a second banner for the same event on this computer.
                    if !failed { sendHeartbeat(true) }
                }
                checkForUpdate()
                if let path = renderPath { renderMenu(to: path) }
            }
        }
    }
}

/// The menu a relaunch started, as a running process.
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
        // The signature check can take a while: off the main thread.
        DispatchQueue.global(qos: .userInitiated).async {
            let problem = RelaunchCheck.verify(target, runningPath: runningPath, verifySignature: MenuApp.signatureProblem)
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

    /// nil when the bundle's signature verifies, else why not. Reads the
    /// pipe before waiting, so a long answer cannot fill it and stall the check.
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

/// Boxes a command so a menu item can carry it.
final class Command: NSObject {
    let value: MenuCommand
    init(_ value: MenuCommand) { self.value = value }
}

/// Keeps what must survive a relaunch in the app's own preferences.
final class DefaultsStore: UpdateStore {
    func string(forKey key: String) -> String? { UserDefaults.standard.string(forKey: key) }
    func set(_ value: String?, forKey key: String) { UserDefaults.standard.set(value, forKey: key) }
}

// The path this menu was started through, links not resolved: where an
// install that moves a link is seen. Without a build it can identify, the
// menu offers no update.
let argv0 = CommandLine.arguments[0]
let launchPath = argv0.contains("/") ? URL(fileURLWithPath: argv0).standardizedFileURL.path : (Bundle.main.executablePath ?? argv0)
let updater = InstalledBuild.identity(of: launchPath).map { MenuUpdater(running: $0, store: DefaultsStore()) }

let app = NSApplication.shared
let delegate = MenuApp(client: LocalClient(executable: URL(fileURLWithPath: path), directory: values["--registry-directory"], panelDirectory: values["--panel-directory"]),
                       notifier: Notifier(enabled: notifications && values["--render-menu"] == nil), renderPath: values["--render-menu"], renderDark: dark, launchPath: launchPath, updater: updater)
delegate.flow = updater.map { UpdateFlow(updater: $0, launchPath: launchPath, env: delegate) }
app.setActivationPolicy(.accessory)
app.delegate = delegate
app.run()
