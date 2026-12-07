import Foundation

public protocol RunningMenu: AnyObject {
    var isRunning: Bool { get }
    var exitStatus: Int32 { get }
    func terminate()
    func kill()
}

public protocol UpdateEnvironment: AnyObject {
    var menuOpen: Bool { get }
    func installedState() -> InstalledBuild.State
    func verify(_ target: BuildIdentity, runningPath: String, completion: @escaping (RelaunchFailure?) -> Void)
    func start(_ target: BuildIdentity) throws -> RunningMenu
    func after(_ seconds: TimeInterval, _ work: @escaping () -> Void)
    func quit()
    func processAlive(_ pid: Int32) -> Bool
    var processID: Int32 { get }
    func postAvailable(_ text: String)
    func postUpdated(_ text: String)
    func tell(_ title: String, _ text: String)
    func setNotice(_ text: String)
    func exportTold() -> String
    func changed()
}

public final class UpdateFlow {
    public static let settle: TimeInterval = 1.5
    public static let stopGrace: TimeInterval = 2
    public static let handOverWait: TimeInterval = 15
    static let poll: TimeInterval = 0.25

    public let updater: MenuUpdater
    public let busy = BusyCounter()
    public let launchPath: String
    public private(set) var installed: BuildIdentity?
    public private(set) var noMenuLabel: String?
    public private(set) var relaunching = false
    private unowned let env: UpdateEnvironment

    public init(updater: MenuUpdater, launchPath: String, env: UpdateEnvironment) {
        self.updater = updater
        self.launchPath = launchPath
        self.env = env
    }

    private func idle(byRequest: Bool) -> Bool { !busy.isBusy(menuOpen: byRequest ? false : env.menuOpen) }

    public func check() {
        guard !relaunching else { return }
        switch env.installedState() {
        case .same: installed = nil; noMenuLabel = nil
        case .noMenu(let label): installed = nil; noMenuLabel = label
        case .newer(let found): installed = found; noMenuLabel = nil
        }
        switch updater.step(installed: installed, menuOpen: env.menuOpen, controlInFlight: busy.count > 0) {
        case .nothing: break
        case .offer(let label, let notify):
            if notify { env.postAvailable(MenuUpdater.availableNotice(label)) }
        case .relaunch:
            relaunch(byRequest: false)
        }
        env.changed()
    }

    public func confirmUpdateAfterStart() {
        guard let pending = updater.pendingUpdate() else { return }
        guard let old = pending.oldPID, old != env.processID else {
            env.postUpdated(pending.text)
            updater.finishUpdate()
            return
        }
        var waited: TimeInterval = 0
        func poll() {
            if !env.processAlive(old) {
                env.postUpdated(pending.text)
                updater.finishUpdate()
            } else if waited >= Self.handOverWait {
                updater.finishUpdate()
            } else {
                waited += Self.poll
                env.after(Self.poll, poll)
            }
        }
        poll()
    }

    public func relaunch(byRequest: Bool) {
        guard !relaunching, let target = installed else { return }
        if !idle(byRequest: byRequest) {
            if byRequest, busy.count > 0 { env.tell("The menu was not updated", RelaunchGate.busyMessage) }
            return
        }
        if byRequest {
            updater.relaunchByRequest(installed: target)
        } else if !updater.beginAttempt(target) {
            return
        }
        relaunching = true
        func fail(_ reason: String) {
            relaunching = false
            if !byRequest { updater.attemptFailed(RelaunchFailure(reason)) }
            updater.handOverPID(nil)
            env.setNotice("Update not started: " + reason + ".")
            env.changed()
            if byRequest { env.tell("The menu could not be updated", "Nothing was changed and this menu keeps running: " + reason + ".") }
        }
        func postpone(_ why: String? = nil) {
            relaunching = false
            if !byRequest { updater.postponeAttempt(target) }
            updater.handOverPID(nil)
            env.changed()
            if byRequest, let why { env.tell("The menu was not updated", why) }
        }
        env.verify(target, runningPath: updater.running.path) { [self] problem in
            if let problem { fail(problem.reason); return }
            var now: BuildIdentity?
            if case .newer(let found) = env.installedState() { now = found }
            switch RelaunchGate.beforeStart(busy: !idle(byRequest: byRequest), checked: target, now: now) {
            case .busy: postpone(byRequest ? RelaunchGate.busyMessage : nil); return
            case .changed:
                installed = now
                postpone("The installed build changed while it was being checked. Nothing was changed; choose the update again.")
                return
            case .go: break
            }
            updater.handOverTold(env.exportTold())
            updater.handOverPID(env.processID)
            let child: RunningMenu
            do { child = try env.start(target) } catch {
                updater.handOverTold(nil)
                fail("the new menu could not be started (\(error.localizedDescription))")
                return
            }
            env.after(Self.settle) { [self] in
                switch RelaunchGate.beforeQuit(busy: !idle(byRequest: byRequest), newMenuRunning: child.isRunning, exitStatus: child.exitStatus) {
                case .quit:
                    env.quit()
                case .abort:
                    updater.handOverTold(nil)
                    stop(child) { [self] gone in
                        if gone {
                            postpone()
                        } else {
                            relaunching = false
                            updater.handOverPID(nil)
                            env.setNotice("The new menu could not be stopped; quit it from Activity Monitor.")
                            env.changed()
                            env.tell("Two menus are running", "The update was postponed because the menu was busy, but the new menu did not stop. Quit one of the two looptender menus from Activity Monitor.")
                        }
                    }
                case .failed(let reason):
                    updater.handOverTold(nil)
                    fail(reason)
                }
            }
        }
    }

    func stop(_ child: RunningMenu, _ done: @escaping (Bool) -> Void) {
        child.terminate()
        var waited: TimeInterval = 0
        var killed = false
        func poll() {
            if !child.isRunning { done(true); return }
            if waited >= Self.stopGrace * 2 { done(false); return }
            if waited >= Self.stopGrace, !killed { killed = true; child.kill() }
            waited += Self.poll
            env.after(Self.poll, poll)
        }
        poll()
    }
}
