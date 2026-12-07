package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/window"
)

func validate(e env, cfg *config.Config, path string, takeOver ...bool) int {
	if err := checkTransferSources(cfg, false); err != nil {
		return ownershipError(e, err)
	}
	// validate only reads, so a caller that does not own the loop still gets
	// the configuration checked; what is refused for it is said, not done.
	var notOwner, ownerUnread bool
	if err := validateOwner(cfg.Loop.StateDir, len(takeOver) > 0 && takeOver[0]); err != nil {
		if errors.Is(err, os.ErrPermission) {
			// Reading the owner takes the control lock, which needs a writable
			// state directory; the configuration can still be checked.
			ownerUnread = true
		} else if !errors.Is(err, control.ErrOwnerConflict) {
			return ownershipError(e, err)
		}
		if !ownerUnread {
			notOwner = true
		}
	}
	if !validateEffortCeiling(e, cfg) {
		return exitFailed
	}
	l := cfg.Loop
	if len(takeOver) > 0 && takeOver[0] {
		fmt.Fprintln(e.stdout, "ownership: validation only; use enable --take-over to transfer the claim")
	}
	fmt.Fprintf(e.stdout, "ok: %s (loop %s, %s)\n", path, l.Name, l.Describe())
	if ownerUnread {
		fmt.Fprintln(e.stdout, "ownership: not checked: the state directory is not writable for this caller, and reading the owner takes the control lock. The configuration was checked; status, doctor and context read the owner without the lock.")
	}
	if notOwner {
		fmt.Fprintln(e.stdout, "ownership: this caller is not the owner of the loop, so enable, start, daemon and resume would be refused for it; the configuration was checked and nothing was changed. Ownership moves only by a person's enable --take-over from the new owning thread.")
	}
	for _, w := range sharedLoopWarnings(cfg, findOtherLoops(cfg)) {
		e.errf("warning: %s", w)
	}
	if fb := cfg.FallbackSet; fb != nil && !l.FollowsStandard() {
		fmt.Fprintf(e.stdout, "ok: %s (%d candidates, min_healthy %d across %s)\n", l.Fallbacks, len(fb.Candidates), fb.Redundancy.MinHealthy, fb.Redundancy.Span)
	}
	if l.FollowsStandard() {
		// Never a failure: a following loop is supervised whatever state the
		// standard list is in.
		switch fb := cfg.FallbackSet; {
		case cfg.RouteList.Unreadable:
			e.errf("warning: %s (%s: %s)", config.StandardRoutesUnreadable, cfg.RouteList.Problem, routesProblemText(cfg.RouteList.Problem))
			if cfg.RouteList.Invalid != "" {
				e.errf("  %s", strings.ReplaceAll(cfg.RouteList.Invalid, "\n", "\n  "))
			}
		case fb == nil:
			e.errf("warning: follows the standard route list, but none of its routes applies to this loop; see looptender routes list")
		default:
			fmt.Fprintf(e.stdout, "ok: follows the standard route list (%d of its routes apply, min_healthy %d across %s)\n", len(fb.Candidates), fb.Redundancy.MinHealthy, fb.Redundancy.Span)
		}
		for _, w := range cfg.RouteList.Warnings {
			e.errf("warning: %s", w)
		}
	}
	if limits := l.Limits.Configured(); len(limits) > 0 {
		fmt.Fprintf(e.stdout, "bounds: %s\n", strings.Join(limits, ", "))
	} else {
		e.errf("warning: %s", config.UnboundedWarning)
	}
	if w := l.TickTimeoutWarning(); w != "" {
		e.errf("warning: %s", w)
	}
	if ts := cfg.TimingSummary(); ts != nil {
		fmt.Fprintln(e.stdout, ts.Collecting)
		fmt.Fprintln(e.stdout, ts.Cost)
		for _, w := range ts.Warnings {
			e.errf("warning: %s", w)
		}
	}
	if w := l.NetworkCheckWarning(); w != "" {
		e.errf("warning: %s", w)
	}
	// A defined agent's own mapping decides what moves work to a fallback,
	// so every such mapping is said in words.
	defined := []struct {
		where string
		agent config.Agent
	}{{"primary", l.Agent}}
	if fb := cfg.FallbackSet; fb != nil {
		for _, c := range fb.Candidates {
			defined = append(defined, struct {
				where string
				agent config.Agent
			}{c.ID, c.Agent})
		}
	}
	for _, d := range defined {
		if d.agent.Custom == nil {
			continue
		}
		for _, move := range d.agent.Custom.FailoverMappings(l.Errors.FailoverOn) {
			fmt.Fprintf(e.stdout, "failover (%s, defined agent %s): %s\n", d.where, d.agent.Custom.Name, move)
		}
	}
	if l.Report != nil {
		fmt.Fprintf(e.stdout, "report: %s format, %s, events %s\n", l.Report.Format, l.Report.Scheme, strings.Join(l.Report.Events, ","))
	}
	if !validateRouteAccounts(e, cfg, "") {
		return exitFailed
	}
	return exitOK
}

// validateRouteAccounts says what each route that names an account was found
// to be. It is false when a route other than a BB thread names an entry that
// does not match; an unreadable catalog is only a warning.
func validateRouteAccounts(e env, cfg *config.Config, catalogDir string) bool {
	results, readable := routeAccountChecks(cfg, catalogDir)
	if !readable {
		e.errf("warning: %s; nothing stops supervision", accounts.RouteCheckText(accounts.RouteCatalogUnavailable))
	}
	ok := true
	for _, r := range results {
		switch {
		case r.Refused:
			ok = false
			e.errf("error: route %s: account %s: %s; fix the account in the configuration or the catalog (looptender accounts list)", r.ID, r.Account, accounts.RouteCheckText(r.Check))
		case r.Check == accounts.RouteCatalogUnavailable:
		case r.Check == accounts.RouteNotInCatalog:
			e.errf("warning: route %s: account %s: %s; assigned by you; not verified", r.ID, r.Account, accounts.RouteCheckText(r.Check))
		default:
			fmt.Fprintf(e.stdout, "account (%s): %s, %s\n", r.ID, r.Label, accounts.RouteCheckText(r.Check))
		}
	}
	return ok
}

// daemonKey carries what is known of the daemon running a pass.
type daemonKey struct{}

// daemonPassContext hands a pass what its daemon knows of itself: when it
// started and when its last completed pass began and ended.
func daemonPassContext(ctx context.Context, monitor *daemoninfo.Server) context.Context {
	started := monitor.StartedAt()
	if started.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, daemonKey{}, supervise.DaemonInfo{StartedAt: started, LastPassAt: monitor.LastPassAt(), LastPassStartedAt: monitor.LastPassStartedAt()})
}

// daemonOf is what a pass's context says of its daemon; zero outside one.
func daemonOf(ctx context.Context) supervise.DaemonInfo {
	d, _ := ctx.Value(daemonKey{}).(supervise.DaemonInfo)
	return d
}

// tickOptions are a check's options from the command's context: the
// scheduler identity, and the daemon running it, when one is.
func tickOptions(e env, cfg *config.Config, dryRun bool) supervise.Options {
	return supervise.Options{Version: version, DryRun: dryRun, Reporter: reporter(e, cfg), Routine: suppliedRoutine(e.ctx),
		RoutineIgnored: e.ctx.Value(routineIgnoredKey{}) != nil, Daemon: daemonOf(e.ctx), Executable: checkExecutable(), ExecutableImage: processExecutableImage,
		CommandPrefix: initCommandPrefix(), UsageRead: tickUsageRead, AccountQuota: tickAccountQuota, AccountCheck: tickAccountCheck}
}

// Capture once during process initialization, before a command or check starts.
var processExecutableImage = state.CaptureExecutableImage()

func checkExecutable() string {
	if processExecutableImage == nil {
		return ""
	}
	return processExecutableImage.Path
}

// tickOnce runs one pass under the tick lock.
func tickOnce(e env, cfg *config.Config, now time.Time, dryRun, fixedNow bool, leases ...*ownerLease) int {
	if !dryRun {
		at := now
		if at.IsZero() {
			at = time.Now()
		}
		settleWait(e, cfg, at)
	}
	if _, archived := archivedNow(cfg.Loop.StateDir); archived && !stopRequested(cfg.Loop.StateDir) {
		// Nothing to check, and nothing recorded: a scheduler that still
		// ticks an archived loop changes nothing. A saved stop is still
		// carried out.
		e.errf("loop %s is archived; nothing checked", cfg.Loop.Name)
		return exitOK
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("another tick holds the lock; skipping")
		// Best effort, so the overdue rule can tell a hung check from a
		// stopped scheduler: this check was started and turned away.
		_ = state.NoteTurnedAway(cfg.Loop.StateDir, time.Now())
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "lock_held", "", dryRun, "failed")
		return exitSkipped
	}
	if err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "lock_unavailable", "", dryRun, "failed")
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	// Everything this check starts is the supervised session's, not a
	// person's: it inherits the marker that keeps it from clearing a hold.
	defer markSupervised(cfg.Loop.StateDir)()
	if err := checkSupervision(cfg.Loop.StateDir, firstLease(leases)); err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "ownership_unverified", "", dryRun, "failed")
		return ownershipError(e, err)
	}
	if err := checkTransferSources(cfg, true); err != nil {
		recordRuntimeEvent(e, cfg.Loop.StateDir, "check_refused", "sources_unverified", "", dryRun, "failed")
		e.errf("%v; no tick performed; reload and retry", err)
		return exitSkipped
	}
	// A loop that continues another is judged against the earlier loop's
	// succession hold before anything is sent, not only at the archive step.
	if code, stop := guardSuccessionBeforeTick(e, cfg, dryRun, time.Now()); stop {
		return code
	}
	opts := tickOptions(e, cfg, dryRun)
	if fixedNow {
		opts.Now = now
	}
	res, err := supervise.Tick(e.ctx, cfg, opts)
	collectUsageAfterTick(e.ctx, cfg, res, dryRun)
	if res.Recorded && !dryRun {
		clearStartRefused(cfg.Loop.StateDir) // a check ran: something supervises the loop
		completeSuccession(e, cfg, time.Now())
	}
	out, _ := json.Marshal(res)
	fmt.Fprintln(e.stdout, string(out))
	if err != nil {
		e.errf("tick: %v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		// The exit code says whether keepgoing ran and recorded the check, not
		// whether the session, provider or repository was healthy. A recorded
		// check that could not observe or act has outcome "failed" in its
		// output and in status, and exits 0, so an external scheduler that
		// counts non-zero exits does not disable supervision over an outage.
		if res.Recorded {
			return exitOK
		}
		return exitFailed
	}
	if res.Yielded {
		return exitSkipped
	}
	return exitOK
}

// daemon ticks on an interval. Between ticks it watches control.json, so a
// stop or pause requests a check within one control_poll rather than waiting
// for the next interval. Provider work requires a verified config snapshot.
// SIGINT or SIGTERM ends the daemon at once; a tick in flight is cancelled
// and its child commands are killed.
func daemon(e env, cfg *config.Config, cfgPath string, dryRun bool, takeOver ...bool) int {
	return daemonAs(e, cfg, cfgPath, dryRun, len(takeOver) > 0 && takeOver[0], "daemon", "")
}

// daemonAs is daemon for an entry named by mode; expectedStateDir is a
// service's bound state directory.
func daemonAs(e env, cfg *config.Config, cfgPath string, dryRun, takeOver bool, mode, expectedStateDir string) int {
	if err := checkTransferSources(cfg, false); err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, mode, err)
	}
	// Also before the daemon lock, whose file is in the state directory, so
	// an unwritable one is named as such (daemonOwned checks again for a
	// service that took the lock itself).
	if !dryRun {
		if err := checkDaemonWritable(cfg); err != nil {
			return unwritableRefused(e, cfg.Loop.StateDir, cfg.Loop.Name, mode, err)
		}
	}
	l, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Daemon)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("another daemon is running for %s", cfg.Loop.Name)
		return exitSkipped
	}
	if err != nil {
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	return daemonOwned(e, cfg, cfgPath, dryRun, takeOver, mode, expectedStateDir, l, false)
}

// daemonOwned retains the caller's daemon handle through all supervision.
func daemonOwned(e env, cfg *config.Config, cfgPath string, dryRun, takeOver bool, mode, expectedStateDir string, l *lock.Lock, budgetArmed bool) int {
	refusing := mode
	if budgetArmed {
		refusing = modeArmedService // its budget bounds restarts itself
	}
	// As at start: a daemon that cannot write where it must would fail every
	// later check without waking anyone (see start_writable.go).
	if !dryRun {
		if err := checkDaemonWritable(cfg); err != nil {
			return unwritableRefused(e, cfg.Loop.StateDir, cfg.Loop.Name, refusing, err)
		}
	}
	defer markSupervised(cfg.Loop.StateDir)()
	lease, err := bindDaemonOwner(cfg.Loop.StateDir, takeOver)
	if err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, refusing, err)
	}
	monitor, monitorErr := daemoninfo.StartWithLease(cfg.Loop.StateDir, version, dryRun, l.DiagnosticLease())
	if monitorErr != nil {
		e.errf("warning: live daemon diagnostics unavailable; supervision will continue")
	} else {
		defer monitor.Close()
		defer l.RevokeDiagnostic()
	}
	adopter := daemonBuildAdopter(cfg, cfgPath, mode, expectedStateDir, l, dryRun, budgetArmed)
	return daemonLoop(e, cfg, cfgPath, dryRun, lease, monitor, adopter)
}

// The caller owns daemon.lock and the diagnostic endpoint for this entire loop.
// adopter, nil for none, may replace the process with the installed build
// after a check (adopt_build.go).
func daemonLoop(e env, cfg *config.Config, cfgPath string, dryRun bool, lease *ownerLease, monitor *daemoninfo.Server, adopter *buildAdopter) (exitCode int) {
	// A panic that unwinds the deferred diagnostics is not a clean return.
	exitCode = exitFailed
	ctx, cancel := context.WithCancel(e.ctx)
	e.ctx = ctx
	defer cancel()
	defer recordLaunchJob(cfg.Loop.StateDir)() // removed after the stopped record below
	defer enableDaemonShutdown(monitor, cfg, cfgPath, lease, cancel)()
	ownerMoved := false // the daemon ends because the loop's owner changed
	recordRuntimeEvent(e, cfg.Loop.StateDir, "daemon_start", "started", "", dryRun, "succeeded")
	started := state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "started"}
	if j := readLaunchJobRecord(cfg.Loop.StateDir); j != nil {
		started.Extra = map[string]any{"launch": j.Kind}
	}
	state.Append(cfg.Loop.StateDir, started)
	if hostFixedByEnv() {
		state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "host_readings_fixed", Error: hostcheck.FixedMessage})
	}
	clearStartRefused(cfg.Loop.StateDir) // a supervisor is running now
	// Published before the first pass as well, so a command that changes
	// ownership right after the daemon starts can say what it will do.
	publishLease(monitor, lease)
	monitor.SetAdoption(adopter.followMode(cfg))
	adopter.watch(monitor)
	defer func() {
		// Which signal ended it, when one did: a person, a service
		// manager, or BB quitting (SIGTERM or SIGHUP from the app).
		stopped := state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "stopped"}
		if s := stopSignal(); s != "" {
			stopped.Extra = map[string]any{"signal": s}
		}
		if ownerMoved {
			// Said where a person looks, until a supervisor starts again:
			// stopping supervision is never silent.
			stopped.Extra = map[string]any{"cause": "ownership_changed"}
			noteOwnershipStop(cfg.Loop.StateDir, time.Now())
		}
		reason, outcome := "clean_exit", "succeeded"
		if exitCode != exitOK {
			reason, outcome = "error_exit", "failed"
		} else if stopSignal() != "" {
			reason = "signal"
		} else if e.ctx.Err() != nil {
			reason = "cancelled"
		}
		recordRuntimeEvent(e, cfg.Loop.StateDir, "daemon_stop", reason, stopSignal(), dryRun, outcome)
		state.Append(cfg.Loop.StateDir, stopped)
	}()
	var disk *diskWatch
	if !dryRun {
		disk = &diskWatch{}
		if adopter != nil && adopter.diskSeed != nil {
			disk = adopter.diskSeed // the episode the build before this one was in
		}
		if adopter != nil {
			adopter.disk = disk
		}
	}
	// stopDone is the control signature of the last saved stop this daemon
	// saw carried out, so the fast retry below is for a stop still to do.
	stopDone := ""
	var configUnavailableSince *time.Time
	for {
		// Reload so edits to the configuration or fallbacks file apply without
		// a restart. A broken edit retains the timing/diagnostic context,
		// but the source guard suppresses provider work until it is repaired.
		loaded := false
		if fresh, err := config.Load(cfgPath); err != nil {
			e.errf("config reload failed; retaining timing and diagnostics, provider work requires verified sources: %v", err)
		} else if fresh.Loop.StateDir != cfg.Loop.StateDir {
			e.errf("config reload changes state_dir; restart the daemon to apply it; retaining timing and diagnostics, skipping provider work")
		} else {
			cfg = fresh
			loaded = true
		}
		if e.ctx.Err() != nil {
			return exitOK
		}
		if err := checkOwnership(cfg.Loop.StateDir, lease); err != nil {
			ownerMoved = errors.Is(err, errOwnershipMoved)
			return ownershipError(e, err)
		}
		publishLease(monitor, lease)
		// Take the control signature before the pass, so a stop or pause
		// written while the pass runs starts the next pass immediately.
		sig := controlSignature(cfg.Loop.StateDir)
		monitor.Update("checking", nil)
		pass := e
		pass.ctx = daemonPassContext(e.ctx, monitor)
		stop := stopRequested(cfg.Loop.StateDir)
		var code int
		if stop && sig != stopDone && !dryRun && cfg.SourcesUnavailable() {
			// Stop wins even when the configuration can no longer be read:
			// the stop, and nothing else, is carried out from the last
			// configuration this daemon read.
			code = stopFromLastConfig(pass, cfg, lease)
		} else {
			code = tickOnce(pass, cfg, time.Time{}, dryRun, false, lease)
		}
		if err := checkOwnership(cfg.Loop.StateDir, lease); err != nil {
			ownerMoved = errors.Is(err, errOwnershipMoved)
			return ownershipError(e, err)
		}
		if stop && code == exitOK {
			if saved, err := state.Load(cfg.Loop.StateDir); err == nil && saved.LastCheck != nil && saved.LastCheck.Outcome == "succeeded" {
				stopDone = sig // the stop check succeeded and was saved
			}
		}
		// An archived loop is checked by nobody: once no saved stop is left
		// to carry out, the daemon exits cleanly, so a service manager that
		// restarts only a failed daemon leaves it stopped. The same after a
		// build switch: the new build's first pass ends here too.
		if a, archived := archivedNow(cfg.Loop.StateDir); archived && !(stop && sig != stopDone) {
			e.errf("loop %s is archived (since %s); this daemon checks nothing more and exits. `looptender unarchive -c %s` lists it normally again and resumes nothing.", cfg.Loop.Name, a.At.UTC().Format(time.RFC3339), shellQuote(cfgPath))
			_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "archived"})
			return exitOK
		}
		var reportDeferred bool
		configUnavailableSince, reportDeferred = updateDaemonConfigurationDeferred(pass, cfg, loaded, dryRun, lease, configUnavailableSince)
		monitor.SetConfigUnavailable(configUnavailableSince)
		if reportDeferred {
			// The diagnostic is visible but its one report waited on a busy
			// tick lock: retry at the next control poll, not a whole interval.
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		// Stop wins: a stop that was skipped (another loop's check held the
		// session, or another tick held the lock) is tried again at the next
		// control poll, not after a whole interval. A stop already carried
		// out is not: the loop waits as any other.
		if code == exitSkipped && stop && sig != stopDone {
			// The pass has ended: a daemon retrying is not one asleep.
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		disk.check(e, cfg)
		// A safe point: the check has finished and been saved.
		adopter.atSafePoint(e.ctx, cfg, lease)
		monitor.SetAdoption(adopter.followMode(cfg))
		if !waitForNext(e.ctx, cfg, sig, monitor, lease) {
			return exitOK
		}
	}
}

// stopRequested reports whether the loop's control record asks for a stop.
func stopRequested(stateDir string) bool {
	f, err := control.Load(stateDir)
	return err == nil && f.Stop
}

// sleepContext waits d, and reports false when ctx ended first.
func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// waitForNext returns false when the daemon should exit.
func waitForNext(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, leases ...*ownerLease) bool {
	return waitForNextWithPoll(ctx, cfg, sig, monitor, func(ctx context.Context) bool {
		return pollWake(ctx, cfg, leases...)
	})
}

// Keep timer/control behavior testable independently of subprocess latency.
func waitForNextWithPoll(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, poll func(context.Context) bool) bool {
	if controlSignature(cfg.Loop.StateDir) != sig {
		// A control change during the pass starts the next one now, but
		// this pass has ended: a daemon that ends no pass reads as asleep.
		monitor.Update("waiting", nil)
		return ctx.Err() == nil
	}
	plan := planWait(cfg, time.Now())
	monitor.Update("waiting", &plan.deadline)
	t := time.NewTicker(cfg.Loop.Daemon.ControlPoll.Duration)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case now := <-t.C:
			// Both cases can be ready at once and select picks at random. Never
			// poll, and so never consume a wake notice, after cancellation.
			if ctx.Err() != nil {
				return false
			}
			if now.After(plan.deadline) || controlSignature(cfg.Loop.StateDir) != sig {
				return true
			}
			if plan.online != nil && !now.Before(plan.nextNetwork) {
				plan.nextNetwork = now.Add(plan.networkEvery)
				if networkBack(ctx, cfg, plan.online) {
					return ctx.Err() == nil // the network is back: check now
				}
			}
			if poll(ctx) || controlSignature(cfg.Loop.StateDir) != sig {
				return ctx.Err() == nil
			}
		}
	}
}

// networkRecheck is how often a waiting daemon checks whether the network is
// back, while its last check found it down.
var networkRecheck = time.Minute

// connectivity is the loop's connectivity check; replaced in tests.
var connectivity = supervise.Connectivity

// waitPlan is when a daemon's next pass starts: at the end of its interval,
// or at the structured reset of a provider limit the last check waited on if
// that comes first; and, while the last check found the network down, as
// soon as a connectivity check passes, tried every networkEvery.
type waitPlan struct {
	deadline, nextNetwork time.Time
	networkEvery          time.Duration
	online                func(context.Context) bool
}

func planWait(cfg *config.Config, now time.Time) waitPlan {
	p := waitPlan{deadline: now.Add(cfg.Loop.Daemon.Interval.Duration)}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return p // the next pass reads the records and says what is wrong
	}
	if r := st.LimitResetsAt; r.After(now) && r.Before(p.deadline) {
		p.deadline = r
	}
	if !st.NetworkDownSince.IsZero() {
		if online := connectivity(cfg); online != nil {
			p.online = online
			p.networkEvery = max(networkRecheck, cfg.Loop.Daemon.ControlPoll.Duration)
			p.nextNetwork = now.Add(p.networkEvery)
		}
	}
	return p
}

// networkBack makes the loop's connectivity check under the tick lock, so it
// never runs beside a check, and says whether it passed. A held lock is not
// a pass: a check is under way.
func networkBack(ctx context.Context, cfg *config.Config, online func(context.Context) bool) bool {
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	defer l.Release()
	ctx, cancel := context.WithTimeout(ctx, max(cfg.Loop.NetworkCheckTimeout(), time.Second))
	defer cancel()
	return online(ctx)
}

// Share the tick lock with manual ticks and retargets, and bound the whole
// notification poll to one control cycle so a slow CLI cannot delay controls
// by the ordinary adapter timeout. Lock contention waits for a later cycle.
func pollWake(ctx context.Context, cfg *config.Config, leases ...*ownerLease) bool {
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	defer l.Release()
	if err := checkSupervision(cfg.Loop.StateDir, firstLease(leases)); err != nil {
		return len(leases) > 0
	} // Return to the daemon's exit check.
	if checkTransferSources(cfg, false) != nil {
		return false // Wait for the next ordinary reload; never poll the stale target.
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Loop.Daemon.ControlPoll.Duration)
	defer cancel()
	return supervise.PollWake(ctx, cfg, nil)
}

func controlSignature(stateDir string) string {
	return controlSignatureWithOpen(stateDir, control.OpenSnapshot)
}

func controlSignatureWithOpen(stateDir string, open func(string) (*os.File, error)) string {
	path := filepath.Join(stateDir, control.FileName)
	info, err := snapshot.LstatRecord(path)
	if err != nil {
		return "missing"
	}
	metadata := fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
	if !info.Mode().IsRegular() {
		return metadata + ":unavailable"
	}
	f, err := open(stateDir)
	if err != nil {
		return metadata + ":unavailable"
	}
	defer f.Close()
	// A cooperating control writer replaces the whole regular file atomically.
	// Read metadata from the opened file, then hash only that observed size with
	// bounded memory. The digest stays local; it is never a diagnostic payload.
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return metadata + ":unavailable"
	}
	metadata = fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
	h := sha256.New()
	if _, err := io.CopyN(h, f, info.Size()); err != nil {
		return metadata + ":unavailable"
	}
	return fmt.Sprintf("%s:%x", metadata, h.Sum(nil)) + archiveSignature(stateDir)
}

// archiveSignature adds the archive record to the control signature, so a
// waiting daemon sees an archive at its next control poll and exits.
func archiveSignature(stateDir string) string {
	info, err := snapshot.LstatRecord(filepath.Join(stateDir, control.ArchiveFileName))
	if err != nil {
		return ""
	}
	return fmt.Sprintf(":archive:%d:%d", info.ModTime().UnixNano(), info.Size())
}

type statusOut struct {
	Delivery             *deliveryView             `json:"delivery,omitempty"`
	Assignments          control.AssignmentSummary `json:"assignments"`
	MigrationReview      *control.MigrationSummary `json:"migrationReview,omitempty"`
	MigrationReviewError string                    `json:"migrationReviewError,omitempty"`
	// NoProgress is the no-progress flag, the same value the panel shows.
	NoProgress noProgressView `json:"noProgress"`
	// UsageBurn is the usage watch's projection while the weekly window
	// runs out before it resets at its rate so far; nil otherwise.
	UsageBurn *usageBurnView `json:"usageBurn,omitempty"`
	// UsageWatch is the usage watch's setting (looptender usage-watch);
	// nil while it is off.
	UsageWatch *usageWatchView `json:"usageWatch,omitempty"`
	// LaunchJob is the service-manager job the daemon runs in when it was
	// started from a BB thread (start_launch.go); nil otherwise.
	LaunchJob *launchJob `json:"launchJob,omitempty"`
	// ModelStep is the model step-down setting and any step in force
	// (looptender model-step); nil while it is off and nothing is in force.
	ModelStep *modelStepView `json:"modelStep,omitempty"`
	// SharedWith lists, in words, other enabled loops that share this loop's
	// session, a fallback's session, its working directory or a repository.
	SharedWith []string `json:"sharedWith,omitempty"`
	// AccountShare summarizes other non-archived loops drawing on the same
	// catalog account (or login-fingerprint group) as the loop's active route,
	// and any active shared_near_limit warning for that account.
	AccountShare *accountShareStatus `json:"accountShare,omitempty"`
	// SessionClaim describes a check of another loop acting on this loop's
	// primary session right now, or one that is stuck holding it.
	SessionClaim string           `json:"sessionClaim,omitempty"`
	PromptSend   promptSendStatus `json:"promptSend"`
	// WakePolicy says whether the standing wake policy comes from this
	// build or from the loop's own prompt text; absent when the prompt
	// cannot be read.
	WakePolicy *wakePolicyStatus `json:"wakePolicy,omitempty"`
	LimitWait  limitWaitStatus   `json:"limitWait"`
	// UsageLimit is the provider usage limit on the active target: which
	// window, until when, which account, what else is configured, and what
	// a person can do (usage_limit_status.go).
	UsageLimit *usageLimitStatus `json:"usageLimit,omitempty"`
	// RouteAccount is which saved account's directory the first route, a BB
	// thread, was observed to run under (route_observed.go). Display only.
	RouteAccount *observedAccount `json:"routeAccount,omitempty"`
	TurnRetry    turnRetryStatus  `json:"turnRetry"`
	// ContextWindow is the active target's latest context window reading.
	ContextWindow contextStatus `json:"contextWindow"`
	// ContextWindowReset previews the context-threshold reset.
	ContextWindowReset contextWindowWould `json:"contextWindowReset"`
	// ContextHandoff says whether the latest reading proposes a handoff.
	// Nil, and left out, when the loop does not set the key.
	ContextHandoff *contextHandoff `json:"contextHandoff,omitempty"`
	// TurnUsage is the token counts the active target's agent reported for
	// its finished turns.
	TurnUsage        turnUsageStatus  `json:"turnUsage"`
	UsageMeasurement usageMeasurement `json:"usageMeasurement"`
	// Savings is the loop's measured savings figures over the last seven UTC
	// days, and one labelled estimate.
	Savings savingsStatus `json:"savings"`
	// IdleSpacing is loop.progress.idle_spacing and its history.
	IdleSpacing idleSpacingStatus `json:"idleSpacing"`
	// WakeCache is how the loop's idle wakes stood to the provider's prompt
	// cache (warm, cold, unknown); absent when none was counted.
	WakeCache *wakeCacheStatus `json:"wakeCache,omitempty"`
	// LaneModels is what the loop's direct lanes were started with, by
	// provider, model and effort; absent when there is no record.
	LaneModels *laneModelsStatus `json:"laneModels,omitempty"`
	// ModelPolicy is the configured model and effort policy and how the
	// configured routes and the lanes on record stand against it; absent
	// when the loop has none.
	ModelPolicy *modelPolicyStatus `json:"modelPolicy,omitempty"`
	// Refusals is the refusal gauge in words and counts.
	Refusals                 refusalStatus            `json:"refusals"`
	Lanes                    lanesStatus              `json:"laneRecovery"`
	ChildErrorReport         childReportStatus        `json:"childErrorReport"`
	NewThreads               newThreadStatus          `json:"newThreads"`
	ChildMove                *childMoveStatus         `json:"childMove,omitempty"`
	Successors               *successorStatus         `json:"childSuccessors,omitempty"`
	SuccessorPlans           []successorPlan          `json:"successorPlans,omitempty"`
	Goal                     *control.GoalSummary     `json:"goal,omitempty"`
	GoalError                string                   `json:"goalError,omitempty"`
	CompletionGoalComparison string                   `json:"completionGoalComparison,omitempty"`
	Notifications            report.DeliveryStatus    `json:"notifications"`
	ProgressAllowance        *progressAllowanceStatus `json:"progressAllowance,omitempty"`
	SendAllowance            *sendAllowanceStatus     `json:"sendAllowance,omitempty"`
	// SendRecord is set when sends.json, the record every send is made
	// through, cannot be read: nothing is sent until it is restored.
	SendRecord   string       `json:"sendRecord,omitempty"`
	Loop         string       `json:"loop"`
	Primary      string       `json:"primary"`
	Target       string       `json:"target"`
	Control      control.File `json:"control"`
	ControlState string       `json:"controlState"`
	// Archived is set while the loop is archived: an archive record and a
	// control record that does not let it supervise. ArchiveLapsed is a
	// record left on a loop that supervises again (resumed by a build from
	// before archiving): shown, not acted on.
	Archived *archiveView `json:"archived,omitempty"`
	// Wait is a wait in force (selfhold.go): the loop sends nothing until its
	// condition holds and then carries on by itself. Withdrawn is the owner
	// thread having taken back its own await-user.
	Wait          *waitView      `json:"wait,omitempty"`
	Withdrawn     *withdrawnView `json:"withdrawn,omitempty"`
	ArchiveLapsed *archiveView   `json:"archiveLapsed,omitempty"`
	// Naming is what a list needs to show a readable name (loop_naming.go).
	Naming loopNaming `json:"naming"`
	// ContinuedFrom is the loop this one continues (succession.go), and
	// Lineage the whole chain of earlier loops, oldest first.
	ContinuedFrom *continuedFromView `json:"continuedFrom,omitempty"`
	Lineage       []lineageStep      `json:"lineage,omitempty"`
	// SuccessorThread is the BB thread this loop's work was declared handed
	// to (successor_thread.go): a declaration only, never inferred.
	SuccessorThread *successorThreadView `json:"successorThread,omitempty"`
	// DecisionsRecord is what lstat says about the loop's decisions record
	// (decisions_record.go): never its path or content.
	DecisionsRecord *decisionsRecordView `json:"decisionsRecord,omitempty"`
	// SharedRulesRecord is what lstat says about the loop's shared rules
	// record (shared_rules_record.go): never its path or content.
	SharedRulesRecord *decisionsRecordView `json:"sharedRulesRecord,omitempty"`
	// ReviewLevel is how the loop's review lanes treat Low and nit findings
	// (review_level.go); standard when no record exists.
	ReviewLevel *reviewLevelView `json:"reviewLevel,omitempty"`
	// FeedbackRecords is what lstat says about the loop's feedback records
	// file (feedback_records.go): never its path or content.
	FeedbackRecords *decisionsRecordView `json:"feedbackRecords,omitempty"`
	// MemoryDir is what lstat says about the loop's project memory directory
	// (memory_dir.go): never its path or content.
	MemoryDir *memoryDirView `json:"memoryDir,omitempty"`
	// Unreadable lists the records status could not read. The rest of the
	// output is what it could; the command still exits 1.
	Unreadable      []unreadableRecord `json:"unreadable,omitempty"`
	Deadline        string             `json:"deadline,omitempty"`
	DeadlineReached bool               `json:"deadlineReached"`
	WorkBounds      workBoundsStatus   `json:"workBounds"`
	TickBudget      tickBudgetStatus   `json:"tickBudget"`
	// TakeoverBriefs summarizes rejected handoff and switch-back briefs.
	TakeoverBriefs takeoverBriefsStatus `json:"takeoverBriefs"`
	Window         string               `json:"window"`
	InWindow       bool                 `json:"inWindow"`
	State          state.File           `json:"state"`
	Redundancy     *health.Summary      `json:"redundancy,omitempty"`
	Usage          []usageView          `json:"usage"`
	// Timing and TimingWould describe collection and the next-boundary preview; absent when off.
	Timing      *config.TimingSummary `json:"timing,omitempty"`
	TimingWould *timingWould          `json:"timingWould,omitempty"`
	// TimingChanges are the recent recorded changes of the owner's switch
	// and this loop's reserve, newest first; only with Timing, and absent
	// when none is recorded.
	TimingChanges []timingChangeView `json:"timingChanges,omitempty"`
	// Routes is set for a loop that follows the standard route list.
	Routes   *supervise.RouteNote `json:"routes,omitempty"`
	StateDir string               `json:"stateDir"`
	Version  string               `json:"version"`
	// Structured identities for tools that match a loop to a session, such
	// as an agent workspace showing keepgoing's state beside a thread.
	PrimaryAgent     agentRef      `json:"primaryAgent"`
	TargetAgent      agentRef      `json:"targetAgent"`
	TargetConfigured bool          `json:"targetConfigured"`
	TaskSource       string        `json:"taskSource"`
	TaskFile         string        `json:"taskFile,omitempty"`
	Runtime          runtimeStatus `json:"runtime"`
	// Moved is set while the loop has been moved to a new thread and its
	// first check there has not run; see loop_move.go.
	Moved         *movedStatus   `json:"moved,omitempty"`
	Schedule      scheduleStatus `json:"schedule"`
	TargetSession *sessionStatus `json:"targetSession,omitempty"`
	// SessionpipeWake is set while a wake of an observed sessionpipe session
	// is still running: since when, and how long that has been. The next wake
	// waits for it; sessionpipe has no cancel.
	SessionpipeWake *sessionpipeWakeStatus `json:"sessionpipeWake,omitempty"`
	Daemon          daemonStatus           `json:"daemon"`
	// BuildAdoption is the daemon's last switch to an installed build, or
	// refusal of one; absent when none is recorded.
	BuildAdoption *buildAdoptionStatus `json:"buildAdoption,omitempty"`
	// Freshness is the daemon's build against the installed one, in the
	// words the dock and the menu use (build_freshness.go); absent when the
	// daemon does not answer or reports no build. Not runtime.freshness,
	// which is about the last check's age.
	BuildFreshness *buildFreshness `json:"buildFreshness,omitempty"`
	// SupervisorStartRefused is the last supervisor start refused for
	// ownership or a pending transfer, until a supervisor starts.
	SupervisorStartRefused *startRefusal `json:"supervisorStartRefused,omitempty"`
	// GitProgress is why the last check could not verify Git progress, and
	// what to do, when that stopped it: fixed words and positions, no path.
	GitProgress *state.ProgressUnavailable `json:"gitProgress,omitempty"`
	// DiskSpace is the room left on the volume that holds the state
	// directory.
	DiskSpace diskSpaceStatus `json:"diskSpace"`
	// Host is the computer's login session and load, read now.
	Host *hostStatus `json:"host,omitempty"`
	// Admission is the deferral of new provider work by this computer's
	// load, as the loop's last check recorded it, while it lasts and the
	// loop is not held otherwise.
	Admission *state.Deferral `json:"admission,omitempty"`
	// Builds names the build of the last check, this command's and the
	// daemon's, from what is recorded; FollowsInstalls is yes, no, unknown,
	// or ticks (checked by ticks, no daemon): whether the daemon will move to
	// a new installed build by itself.
	Builds          string `json:"builds"`
	FollowsInstalls string `json:"followsInstalls"`
	followsText     string

	// controlUnreadable and stateUnreadable: the record could not be read, so
	// nothing taken from it is shown. Its fields hold an empty record, which
	// must not be read as the loop's (a stopped loop would read as not
	// stopped); MarshalJSON leaves them out.
	controlUnreadable, stateUnreadable bool
}

// stateFields are the keys of status --json taken from state.json. They are
// left out when it cannot be read.
var stateFields = []string{"state", "targetAgent", "targetSession", "newThreads", "redundancy", "promptSend",
	"limitWait", "turnRetry", "contextWindow", "contextWindowReset", "contextHandoff", "turnUsage", "savings", "refusals", "laneRecovery", "childErrorReport", "takeoverBriefs", "moved"}

// MarshalJSON is the ordinary encoding, without what an unreadable record
// would have filled in: "control" when control.json cannot be read, and the
// stateFields when state.json cannot be. "unreadable" says which.
func (s statusOut) MarshalJSON() ([]byte, error) {
	type plain statusOut
	b, err := json.Marshal(plain(s))
	if err != nil || (!s.controlUnreadable && !s.stateUnreadable) {
		return b, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if s.controlUnreadable {
		delete(m, "control")
	}
	if s.stateUnreadable {
		for _, k := range stateFields {
			delete(m, k)
		}
	}
	return json.Marshal(m)
}

// newThreadStatus reports the BB threads this loop has created for handoffs to
// fallbacks with bb.new_thread. Active is when the active target's thread was
// created, if keepgoing created it. Pending means a creation's outcome is not
// yet known.
// childMoveStatus is the move of the left conversation's direct children to
// the thread that took over, in counts: no thread IDs.
type childMoveStatus struct {
	At      time.Time `json:"at"`
	Moved   int       `json:"moved"`
	Pending int       `json:"pending"`
	Failed  int       `json:"failed"`
	Skipped int       `json:"skipped"`
	Listed  bool      `json:"listed"`
	Done    bool      `json:"done"`
	// Transfer says transfer apply made the move, not a handoff.
	Transfer bool `json:"transfer,omitempty"`
}

// successorStatus is the replacement of blocked child lanes, in counts.
type successorStatus struct {
	Replaced int  `json:"replaced"`
	Created  int  `json:"lifetimeCreated"`
	Max      int  `json:"lifetimeMax"`
	Pending  bool `json:"pending"` // a creation could not be confirmed
	// SkippedRun and SkippedLife: blocked lanes left without a successor at
	// the per-handoff and lifetime caps, at the last run.
	SkippedRun  int `json:"skippedPerRun,omitempty"`
	SkippedLife int `json:"skippedLifetime,omitempty"`
	// Uninspectable: moved lanes skipped after passes that could not
	// inspect them.
	Uninspectable int `json:"uninspectable,omitempty"`
}

type newThreadStatus struct {
	Created int        `json:"created"`
	Max     int        `json:"max"`
	Pending bool       `json:"pending"`
	Active  *time.Time `json:"activeCreatedAt,omitempty"`
	// NextAllowedAt is the earliest another thread may be created: one hour
	// after the last.
	NextAllowedAt *time.Time `json:"nextAllowedAt,omitempty"`
}

// takeoverBriefsStatus reports recorded rejections against errors.max_reprompts.
// Capped lists fallbacks that will not be offered a handoff brief again this
// error episode. SwitchBackStopped means automatic switch-back has ended until
// resume, retarget or the next handoff.
type takeoverBriefsStatus struct {
	Cap                int      `json:"cap"`
	Capped             []string `json:"capped"`
	SwitchBackRejected int      `json:"switchBackRejected"`
	SwitchBackStopped  bool     `json:"switchBackStopped"`
}

// workBoundsStatus reports which loop-wide limits the loaded configuration
// sets. It does not say whether one has been reached; see the allowance fields.
// tickBudgetStatus is the configured time budget of one check. Grown means
// tick_timeout was omitted and raised above its default to fit the fallback
// probe timeout. Warning is set when a slow check may outlast a five-minute
// scheduler timeout.
type tickBudgetStatus struct {
	Timeout string `json:"timeout"`
	Grown   bool   `json:"grown"`
	Warning string `json:"warning,omitempty"`
}

type workBoundsStatus struct {
	Limits    []string `json:"limits"`
	Unbounded bool     `json:"unbounded"`
	Warning   string   `json:"warning,omitempty"`
}

// progressAllowanceStatus reports historical evidence without querying Git.
type progressAllowanceStatus struct {
	Timeout         string     `json:"timeout"`
	ChangedAt       *time.Time `json:"changedAt,omitempty"`
	ObservedAt      *time.Time `json:"observedAt,omitempty"`
	Due             bool       `json:"due"`
	Error           string     `json:"error,omitempty"`
	BaselinePending bool       `json:"baselinePending,omitempty"`
}

// sendRecordProblem is what status and doctor say when sends.json cannot be
// read. Deleting it would lose the record of sends not yet counted and reset
// the count against max_sends.
const sendRecordProblem = "sends.json cannot be read, so no check sends anything; restore it from a copy. Deleting it loses the record of sends not yet counted, which may then be repeated, and resets the count against loop.limits.max_sends"

// sendAllowanceStatus omits unknown counts when accounting cannot be read.
type sendAllowanceStatus struct {
	Max       int64  `json:"max"`
	Used      *int64 `json:"used,omitempty"`
	Remaining *int64 `json:"remaining,omitempty"`
	Reached   bool   `json:"reached"`
	Error     string `json:"error,omitempty"`
}

// agentRef identifies the session an agent definition points at.
type agentRef struct {
	Group    string `json:"group,omitempty"`
	Adapter  string `json:"adapter"`
	Provider string `json:"provider,omitempty"`
	BBThread string `json:"bbThread,omitempty"`
	Workdir  string `json:"workdir,omitempty"`
	Model    string `json:"model,omitempty"`
	// Session is a sessionpipe target's <harness>:<id>; Observed says the
	// target is observed, never woken: looptender never sends to, wakes or
	// stops it.
	Session  string `json:"session,omitempty"`
	Observed bool   `json:"observed,omitempty"`
	// Wakes: an observed target the loop may wake (sessionpipe.send:
	// wake_only), only when it is idle.
	Wakes bool `json:"wakes,omitempty"`
	// Account is the accounts-catalog entry the route names, as stated by
	// a person, or the derived account context of one that names none. Only
	// status sets it.
	Account *accounts.RouteAccount `json:"account,omitempty"`
}

func refOf(a config.Agent) agentRef {
	r := agentRef{Adapter: a.Adapter, Provider: a.Provider, Group: a.Group, Model: a.Model()}
	switch {
	case a.BB != nil:
		r.BBThread = a.BB.Thread
	case a.Cursor != nil:
		r.Workdir = a.Cursor.Workdir
	case a.Claude != nil:
		r.Workdir = a.Claude.Workdir
	case a.Codex != nil:
		r.Workdir = a.Codex.Workdir
	case a.Sessionpipe != nil:
		r.Session = a.Sessionpipe.Session
	}
	r.Observed = config.ObservedOnly(a.Adapter)
	r.Wakes = r.Observed && a.WakesObserved()
	return r
}

func status(e env, cfg *config.Config, now time.Time, asJSON bool, staleAfter time.Duration) int {
	out, err := readStatus(e.ctx, cfg, now, staleAfter, inspectDaemon)
	if err != nil && len(out.Unreadable) == 0 {
		e.errf("%v", err)
		return exitFailed
	}
	code := exitOK
	if err != nil {
		code = exitFailed
		for _, u := range out.Unreadable {
			e.errf("%s could not be read (%s). %s", u.File, u.describe(), u.Remedy)
		}
	}
	defer func() {
		if code != exitOK && !asJSON {
			// sends.json is reported as the send record, not in Unreadable,
			// and alone does not fail status; it is named here when present.
			names := make([]string, 0, len(out.Unreadable)+1)
			for _, u := range out.Unreadable {
				names = append(names, u.File)
			}
			if out.SendRecord != "" {
				names = append(names, "sends.json")
			}
			fmt.Fprintf(e.stdout, "unreadable records: %s; the lines above show what could still be read\n", strings.Join(names, ", "))
		}
	}()
	ctl, st := out.Control, out.State
	out.SharedWith = sharedLoopWarnings(cfg, findOtherLoops(cfg))
	out.SessionClaim = sessionClaimText(cfg, now)
	if out.Host != nil {
		if lim := cachedBBConcurrency(cfg, st.Target(), now); lim != nil {
			h := *out.Host
			h.BBConcurrency = lim
			out.Host = &h
		}
	}
	if !out.stateUnreadable && !out.controlUnreadable && out.Archived == nil && out.TargetConfigured {
		out.AccountShare = statusAccountShare(cfg, st, now)
	}
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return code
	}
	w := e.stdout
	fmt.Fprintf(w, "loop:      %s\n", out.Loop)
	for _, s := range out.SharedWith {
		fmt.Fprintf(w, "shared:    %s\n", s)
	}
	if out.SessionClaim != "" {
		fmt.Fprintf(w, "session:   %s\n", out.SessionClaim)
	}
	if ctl.PendingTransfer != nil {
		fmt.Fprintf(w, "transfer: pending %s (%s -> %s); use transfer recover\n", ctl.PendingTransfer.ID, ctl.PendingTransfer.From, ctl.PendingTransfer.To)
	}
	if ctl.BBTarget != "" {
		fmt.Fprintf(w, "bound BB target: %s\n", ctl.BBTarget)
	}
	if cfg.Loop.AssignmentLifecycle || out.Assignments.Availability != "not_recorded" {
		printAssignmentSummary(e, out.Assignments)
	}
	_ = printDelivery(e.stdout, out.Delivery)
	if out.MigrationReview != nil {
		printReconcile(e, *out.MigrationReview, false)
	}
	if out.MigrationReviewError != "" {
		fmt.Fprintln(w, "Migration review: unavailable; inspect transfer reconcile show privately")
	}
	if out.Goal != nil {
		printGoal(e, *out.Goal, false)
	}
	if c := out.Control.Completion; c != nil {
		if c.GoalID != "" {
			fmt.Fprintf(w, "completion declaration: %s revision %d (%s; not independent verification)\n", c.GoalID, c.GoalRevision, c.CompareGoal(out.Goal))
		} else {
			fmt.Fprintln(w, "completion declaration: no goal bound (not independent verification)")
		}
	}
	if out.GoalError != "" {
		fmt.Fprintf(w, "goal: unavailable (%s)\n", out.GoalError)
	}
	if !out.stateUnreadable {
		printPromptSend(w, out.PromptSend)
	}
	printWakePolicy(w, out.WakePolicy)
	if n := out.NewThreads; !out.stateUnreadable && (n.Created > 0 || n.Pending) {
		fmt.Fprintf(w, "new threads: keepgoing has used %d of at most %d BB thread creation(s) for handoffs", n.Created, n.Max)
		if n.Active != nil {
			fmt.Fprintf(w, "; the active target is one of them, created %s", when(*n.Active))
		}
		if n.Pending {
			fmt.Fprint(w, "; one creation could not be confirmed: nothing is created or handed off until a person settles it with retarget")
		}
		fmt.Fprintln(w)
	}
	if m := out.ChildMove; m != nil && !out.stateUnreadable {
		printChildMove(w, *m)
	}
	for _, p := range out.SuccessorPlans {
		fmt.Fprintf(w, "successor lanes (on by default): %s\n", p.Text())
	}
	if s := out.Successors; s != nil && !out.stateUnreadable {
		fmt.Fprintf(w, "successor threads: %d blocked child lane(s) have a successor on the new provider; %d of at most %d created over the loop's life", s.Replaced, s.Created, s.Max)
		if s.SkippedRun > 0 {
			fmt.Fprintf(w, "; %d blocked lane(s) skipped at the %d per handoff", s.SkippedRun, config.ChildSuccessorsPerRun)
		}
		if s.SkippedLife > 0 {
			fmt.Fprintf(w, "; %d blocked lane(s) skipped at the loop's limit", s.SkippedLife)
		}
		if s.Uninspectable > 0 {
			fmt.Fprintf(w, "; %d moved lane(s) skipped after %d checks could not inspect them", s.Uninspectable, state.MaxSuccessorInspectFailures)
		}
		if s.Pending {
			fmt.Fprint(w, "; one creation could not be confirmed: nothing more is created until it is found or settled by a person")
		}
		fmt.Fprintln(w, ". The blocked lanes were left as they were")
	}
	if !out.stateUnreadable {
		printLimitWait(w, out.LimitWait)
		printUsageLimit(w, out.UsageLimit, now)
		printRouteAccount(w, out.RouteAccount, now)
		printIdleSpacing(w, out.IdleSpacing, now)
		printWakeCache(w, out.WakeCache)
	}
	fmt.Fprintf(w, "progress flag: %s\n", noProgressText(out.NoProgress, loopHeld(out.Control, out.controlUnreadable)))
	printUsageWatch(w, out.UsageWatch)
	printModelStep(w, out.ModelStep)
	printUsageBurn(w, out.UsageBurn)
	if j := out.LaunchJob; j != nil {
		fmt.Fprintf(w, "daemon job: %s %s, since %s (end it with %s)\n", j.Kind, j.Label, j.Since.Format(time.RFC3339), launchStopCommand(j.Kind, j.Label, j.Target))
	}
	if !out.stateUnreadable {
		printTurnRetry(w, out.TurnRetry)
		printContext(w, out.ContextWindow)
		printContextWindowWould(w, out.ContextWindowReset)
		if out.ContextHandoff != nil {
			printContextHandoff(w, *out.ContextHandoff)
		}
		printTurnUsage(w, out.TurnUsage)
		printSavings(w, out.Savings)
	}
	if out.Refusals.Text != "" && !out.stateUnreadable {
		fmt.Fprintf(w, "refusals:  %s\n", out.Refusals.Text)
	}
	if out.Refusals.Question != "" {
		fmt.Fprintf(w, "question:  %s\n", out.Refusals.Question)
	}
	if !out.stateUnreadable {
		// Lane recovery is the active target's setting, and the active
		// target is in state.json: with it unreadable the "state:
		// unavailable" line below covers this too.
		printLanes(w, out.Lanes)
		printLaneModels(w, out.LaneModels)
		printChildReport(w, out.ChildErrorReport, loopHeld(out.Control, out.controlUnreadable))
	}
	printModelPolicy(w, out.ModelPolicy)
	fmt.Fprintf(w, "task:      %s", out.TaskSource)
	if out.TaskFile != "" {
		fmt.Fprintf(w, " (%s)", out.TaskFile)
	}
	if out.TaskSource == "none" {
		fmt.Fprintln(w, "; an observed target is sent nothing")
	} else {
		fmt.Fprintln(w, "; task text withheld")
	}
	fmt.Fprintf(w, "primary:   %s\n", out.Primary)
	fmt.Fprintf(w, "target:    %s", out.Target)
	if st.Handoffs > 0 {
		fmt.Fprintf(w, " (%d handoffs, last %s)", st.Handoffs, when(st.LastHandoffAt))
	}
	fmt.Fprintln(w)
	if out.TargetAgent.Observed {
		fmt.Fprintln(w, "observed:  "+observedNotice(out.TargetAgent.Wakes))
	}
	if pw := out.SessionpipeWake; pw != nil {
		fmt.Fprintf(w, "wake:      %s\n", pw.Text)
	}
	if s := out.TargetSession; s != nil {
		fmt.Fprintf(w, "session:   %s", s.State)
		if s.ID != "" {
			fmt.Fprintf(w, " (%s)", s.ID)
		}
		fmt.Fprintf(w, "; %s\n", s.Message)
		if message := permissionHistoryText(s.PermissionHistory); message != "" {
			fmt.Fprintln(w, message)
		}
	}
	if out.stateUnreadable {
		fmt.Fprintln(w, "state:     unavailable; state.json could not be read, so the active target, the last check and send, the counts and the network it records are not shown")
	} else if out.TargetConfigured {
		fmt.Fprintf(w, "account:   quota group %s (identity not verified)", out.TargetAgent.Group)
		if s := out.AccountShare; s != nil && s.SharedWithCount > 0 {
			noun := "loop"
			if s.SharedWithCount != 1 {
				noun = "loops"
			}
			fmt.Fprintf(w, "; shared with %d other %s on %s (%s)", s.SharedWithCount, noun, s.Label, strings.Join(s.OtherLoops, ", "))
		}
		fmt.Fprintln(w)
		if s := out.AccountShare; s != nil && s.Warning != nil {
			fmt.Fprintf(w, "account warning: %s\n", s.Warning.Text)
			if s.Warning.Note != "" {
				fmt.Fprintf(w, "  note: %s\n", s.Warning.Note)
			}
		}
		if out.TargetAgent.BBThread != "" {
			fmt.Fprintf(w, "thread:    %s\n", out.TargetAgent.BBThread)
		}
	} else {
		fmt.Fprintln(w, "target configuration: missing or disabled; run doctor before resuming")
	}
	if ctl.Ownership != nil {
		fmt.Fprintf(w, "owner:     %s (generation %d)\n", ctl.Ownership.ThreadID, ctl.Ownership.Generation)
		if p := ctl.Ownership.Previous; p != nil {
			fmt.Fprintf(w, "previous owner: %s (%s)\n", p.ThreadID, p.Status)
		}
	}
	fmt.Fprintf(w, "control:   %s", out.ControlState)
	switch {
	case out.Moved != nil && out.Moved.HoldFromTransfer && ctl.Note != "":
		// The note was written before the move; the hold is now the move's.
		fmt.Fprintf(w, " (held by the transfer %s; earlier note: %s)", when(out.Moved.At), ctl.Note)
	case out.Moved != nil && out.Moved.HoldFromTransfer:
		fmt.Fprintf(w, " (held by the transfer %s)", when(out.Moved.At))
	case ctl.Note != "":
		fmt.Fprintf(w, " (%s)", ctl.Note)
	}
	fmt.Fprintln(w)
	if ctl.SupersededBy != "" {
		fmt.Fprintln(w, "superseded: successor reference is recorded in control.json; resume and takeover are refused")
	}
	if wt := out.Wait; wt != nil {
		fmt.Fprintf(w, "waiting:   %s\n", wt.Text)
	}
	if wd := out.Withdrawn; wd != nil {
		fmt.Fprintf(w, "question:  %s (%s)\n", wd.Text, when(wd.At))
	}
	if a := out.Archived; a != nil {
		fmt.Fprintf(w, "archived:  %s; listed apart, needs nobody, and checked by no daemon. Resume and enable are refused until `looptender unarchive -c %s`, which resumes nothing\n", archiveSince(a), shellQuote(cfg.Path()))
	}
	if s := out.SuccessorThread; s != nil {
		switch {
		case s.Unavailable != "":
			fmt.Fprintf(w, "successor thread: unavailable: %s\n", s.Unavailable)
		case s.Superseded != "":
			fmt.Fprintf(w, "successor thread: BB thread %s, declared %s, superseded: %s\n", s.Thread, when(s.DeclaredAt), s.Superseded)
		default:
			fmt.Fprintf(w, "successor thread: BB thread %s (declared %s; nothing was moved or resumed)\n", s.Thread, when(s.DeclaredAt))
		}
	}
	if d := out.DecisionsRecord; d != nil {
		fmt.Fprintln(w, decisionsRecordLine(d))
	}
	if r := out.SharedRulesRecord; r != nil {
		fmt.Fprintln(w, sharedRulesRecordLine(r))
	}
	if r := out.FeedbackRecords; r != nil {
		fmt.Fprintln(w, feedbackRecordsLine(r))
	}
	if r := out.ReviewLevel; r != nil && (r.Set || r.Unreadable) {
		fmt.Fprintln(w, reviewLevelLine(*r))
	}
	if m := out.MemoryDir; m != nil {
		fmt.Fprintln(w, memoryDirLine(m))
	}
	if c := out.ContinuedFrom; c != nil {
		line := "continues: loop " + c.Loop
		if c.Thread != "" {
			line += " (" + c.Thread + ")"
		}
		switch {
		case c.CancelledAt != nil:
			line += ", cancelled " + when(*c.CancelledAt) + ": " + c.Cancelled
		case c.ArchivedAt != nil:
			line += ", archived " + when(*c.ArchivedAt) + " after this loop's first completed check"
		case c.Waiting != "":
			line += ", not archived yet: " + c.Waiting
		default:
			line += ", archived after this loop's first check that completes"
		}
		if via := viaText(c.Via); via != "" {
			line += "; declared " + via
		}
		if n := len(out.Lineage); n > 1 {
			line += fmt.Sprintf("; %d earlier loops in this line of work", n)
		}
		fmt.Fprintln(w, line)
		if o := c.Override; o != nil {
			fmt.Fprintf(w, "continued despite: %s (%s); accepted by a person; this loop's limits and counters started fresh\n", o.Hold, control.SuccessionHoldText(o.Hold))
		}
	}
	if a := out.Archived; a != nil && a.ContinuedIn != nil {
		line := "continued in: loop " + a.ContinuedIn.Loop
		if a.ContinuedIn.Thread != "" {
			line += " (" + a.ContinuedIn.Thread + ")"
		}
		fmt.Fprintln(w, line)
	}
	if a := out.ArchiveLapsed; a != nil {
		fmt.Fprintf(w, "archive:   the record %s is ignored: the loop supervises again (resumed by a build from before archiving). `looptender unarchive -c %s` removes it\n", archiveSince(a), shellQuote(cfg.Path()))
	}
	if n := out.Naming; n.NameSource != "slug" || n.Project != "" {
		line := n.DisplayName
		switch n.NameSource {
		case state.DisplayNameSet:
			line += " (set by a person)"
		case state.DisplayNameThreadTitle:
			line += " (the last recorded BB thread title)"
		case state.DisplayNameInherited, state.DisplayNameInheritedTitle:
			line += " (from the loop this one continues)"
		}
		if n.Project != "" {
			line += "; project " + n.Project
		}
		if n.TitleDiffers {
			line += fmt.Sprintf("; the BB thread is now titled %q", n.ThreadTitle)
		}
		fmt.Fprintf(w, "name:      %s\n", line)
	}
	if q := ctl.OpenQuestion; q != nil {
		fmt.Fprintf(w, "question history: the wait ended when completion was declared at %s%s\n", when(q.At), noteSuffix(q.Note))
	}
	switch {
	case out.controlUnreadable:
		// Whether stop --lanes was asked for is in control.json.
		fmt.Fprintln(w, "lane stop: unavailable (control.json could not be read)")
	case ctl.Stop && ctl.StopLanesAt != nil && out.stateUnreadable:
		fmt.Fprintf(w, "lane stop: requested at %s; whether it was carried out is unavailable (state.json could not be read)\n", when(*ctl.StopLanesAt))
	case ctl.Stop && ctl.StopLanesAt != nil:
		if l := out.State.LaneStop; l != nil && l.For.Equal(*ctl.StopLanesAt) {
			fmt.Fprintf(w, "lane stop: at the check of %s, %s\n", when(l.At), describeLaneStop(*l))
		} else {
			fmt.Fprintf(w, "lane stop: requested at %s; the check that carries out the stop also stops the lanes\n", when(*ctl.StopLanesAt))
		}
	}
	printDeliveryStatus(w, out.Notifications)
	fmt.Fprintf(w, "window:    %s\n", out.Window)
	tickBudget := out.TickBudget.Timeout
	if out.TickBudget.Grown {
		tickBudget += fmt.Sprintf(" (tick_timeout is not set; raised from the %s default to fit fallbacks probe.timeout)", config.DefaultTickTimeout)
	}
	fmt.Fprintf(w, "check budget: %s\n", tickBudget)
	if out.TickBudget.Warning != "" {
		fmt.Fprintf(w, "check budget: warning: %s\n", out.TickBudget.Warning)
	}
	if out.WorkBounds.Unbounded {
		fmt.Fprintf(w, "bounds:    warning: %s\n", out.WorkBounds.Warning)
	} else {
		fmt.Fprintf(w, "bounds:    %s\n", strings.Join(out.WorkBounds.Limits, ", "))
	}
	if out.SendRecord != "" {
		fmt.Fprintf(w, "send record: %s\n", out.SendRecord)
	}
	if a := out.SendAllowance; a != nil {
		if a.Error != "" {
			fmt.Fprintf(w, "sends:     unavailable (%s)\n", a.Error)
		} else {
			fmt.Fprintf(w, "sends:     %d/%d attempts reserved; %d remaining (reached: %t)\n", *a.Used, a.Max, *a.Remaining, a.Reached)
		}
	}
	if a := out.ProgressAllowance; a != nil {
		switch {
		case a.Error != "":
			fmt.Fprintf(w, "progress:  unavailable (%s)\n", a.Error)
		case a.BaselinePending:
			fmt.Fprintf(w, "progress:  %s timeout; awaiting first verified baseline\n", a.Timeout)
		default:
			fmt.Fprintf(w, "progress:  %s timeout; last verified change %s (due: %t; next tick rechecks Git)\n", a.Timeout, a.ChangedAt.Format(time.RFC3339), a.Due)
		}
	}
	if out.Deadline != "" {
		// In UTC, like every other time here, when it parses.
		deadline := out.Deadline
		if t, err := time.Parse(time.RFC3339, deadline); err == nil {
			deadline = t.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "deadline:  %s (reached: %t; evaluated on next check)\n", deadline, out.DeadlineReached)
	}
	fmt.Fprintf(w, "activity:  %s (source: %s)\nreason:    %s\n", out.Runtime.State, out.Runtime.Source, out.Runtime.Reason)
	fmt.Fprintf(w, "history:   %s (stale after %s)\n", out.Runtime.Freshness, out.Runtime.StaleAfter)
	if out.stateUnreadable {
		fmt.Fprintln(w, "decision:  unavailable (state.json could not be read)")
	} else if c := st.LastCheck; c != nil {
		fmt.Fprintf(w, "decision:  %s; outcome %s; target %s\n", c.Action, c.Outcome, c.Target)
		fmt.Fprintf(w, "decision reason: %s\n", c.Reason)
		if c.ObservedTarget == "" {
			fmt.Fprintf(w, "observed:  %s (historical)\n", c.ObservedState)
		} else {
			fmt.Fprintf(w, "observed:  %s; target %s (historical)\n", c.ObservedState, c.ObservedTarget)
		}
		if c.RetrySignal == "declined" {
			fmt.Fprintln(w, "retry signal: declined; BB's retry plugin recorded that it will not retry the failed turn and had nothing pending, so the provider retry notice was not waited out and ordinary error handling applied")
		}
		if c.RetrySignal == "expired" {
			fmt.Fprintln(w, "retry signal: expired; a stale provider retry notice was not honored, so ordinary error or stall handling applied")
		}
		if c.ErroredChildren > 0 {
			count := fmt.Sprintf("%d", c.ErroredChildren)
			if c.ErroredChildrenPartial {
				count = "at least " + count + " (child discovery was incomplete)"
			}
			does := "keepgoing does not retry or message them, and stops them only for stop --lanes"
			if out.Lanes.Enabled {
				does = "keepgoing does not message them, and stops them only for stop --lanes; lane recovery is on and may ask BB to retry a failed turn (see lane recovery above)"
			}
			fmt.Fprintf(w, "children:  %s direct child thread(s) in error at that check (historical); %s\n", count, does)
		}
		if c.ChildErrorNoticeStopped {
			fmt.Fprintf(w, "child notice: not accepted after %d attempts; keepgoing has stopped sending it until another child fails or resume\n", st.ChildErrorNoticeAttempts)
		}
		if c.DryRun {
			fmt.Fprintln(w, "dry run:   true; the decision was not executed")
		}
	} else {
		fmt.Fprintln(w, "decision:  unavailable; no detailed check record")
	}
	if st.StartRefused != nil {
		fmt.Fprintf(w, "turns:     none can be started, since %s: %s. Nothing is sent or counted while this stands\n", st.StartRefused.Since.Format(time.RFC3339), st.StartRefused.Reason)
	}
	switch {
	case st.NetworkDownSince.IsZero():
	case st.NetworkDistrusted:
		fmt.Fprintf(w, "network:   the connectivity check has failed since %s, but the provider answered a probe, so it is not believed and the ordinary rules apply. Run doctor to test loop.network\n", st.NetworkDownSince.Format(time.RFC3339))
	default:
		reported := "not reported yet"
		if !st.NetworkReportedAt.IsZero() {
			reported = "reported " + st.NetworkReportedAt.Format(time.RFC3339)
		} else if !st.NetworkVerifiedAt.IsZero() {
			reported = "provider last tested " + st.NetworkVerifiedAt.Format(time.RFC3339) + ", report not delivered yet"
		}
		fmt.Fprintf(w, "network:   down at the last connectivity check, failing since %s (%s); work that needs the network waits\n", st.NetworkDownSince.Format(time.RFC3339), reported)
	}
	if warning := cfg.Loop.NetworkCheckWarning(); warning != "" {
		fmt.Fprintf(w, "network:   warning: %s\n", warning)
	}
	if st.FailedChecks > 0 {
		fmt.Fprintf(w, "failed checks: %d in a row since %s; checks are running but could not observe or act (see the decision reason and the run log)\n", st.FailedChecks, st.FailedSince.Format(time.RFC3339))
	}
	builds := out.Builds
	if builds == "" {
		builds = "unknown"
	}
	fmt.Fprintf(w, "build:     %s (last check's build versus this command's: %s)\n", builds, out.Runtime.BinaryComparison)
	fmt.Fprintf(w, "daemon:    %s; %s\n", out.Daemon.State, out.Daemon.Message)
	if out.Daemon.State == "responsive" {
		fmt.Fprintf(w, "daemon phase: %s; build %s (the daemon's versus this command's); dry run %t\n", out.Daemon.Phase, out.Daemon.BinaryComparison, out.Daemon.DryRun)
	}
	if out.followsText != "" {
		fmt.Fprintf(w, "daemon follows new installs: %s\n", out.followsText)
	}
	if b := out.BuildAdoption; b != nil {
		fmt.Fprintf(w, "daemon build change: %s\n", b.Message)
	}
	printHost(w, out.Host)
	if line := admissionLine(out.Admission); line != "" {
		fmt.Fprintf(w, "admission: %s\n", line)
	}
	if line := lanesStatusLine(cfg.Loop.StateDir); line != "" {
		fmt.Fprintln(w, line)
	}
	if d := out.DiskSpace; d.Level == "low" || d.Level == "critical" {
		fmt.Fprintf(w, "disk:      %s\n", d.Message)
	}
	if r := out.SupervisorStartRefused; r.ownershipStop() || r != nil && r.ServiceStopped {
		fmt.Fprintf(w, "supervisor: %s\n", r.sentence())
	} else if r != nil {
		fmt.Fprintf(w, "supervisor start: %s\n", r.sentence())
	}
	fmt.Fprintf(w, "next check: %s\n", out.Runtime.NextCheck)
	if out.stateUnreadable {
		fmt.Fprintln(w, "last check: unavailable (state.json could not be read)")
		fmt.Fprintln(w, "progress:  unavailable")
		fmt.Fprintln(w, "last send attempt: unavailable")
	} else {
		if out.Moved != nil {
			fmt.Fprintf(w, "last check: %s\n", movedNoCheckText)
			fmt.Fprintf(w, "moved:     %s\n", out.Moved.Text)
		} else {
			fmt.Fprintf(w, "last check: %s\n", when(st.CheckedAt))
		}
		if out.Schedule.Overdue {
			fmt.Fprintf(w, "schedule:  %s\n", out.Schedule.Message)
		}
		if g := out.GitProgress; g != nil {
			// Why the last check could not verify Git progress, and so did no
			// automatic provider work: fixed words and positions, no path.
			fmt.Fprintf(w, "git:       could not verify progress at the last check: %s. %s.\n", g.Text, g.Fix)
		}
		fmt.Fprintf(w, "progress:  %s\n", when(st.LastProgressAt))
		// A held-back nudge moves LastSendAttemptAt without sending anything.
		lastSent := st.LastSentAt
		if lastSent.IsZero() && st.LastHeldNudgeAt.IsZero() {
			lastSent = st.LastSendAttemptAt // recorded before lastSentAt existed
		}
		fmt.Fprintf(w, "last send attempt: %s\n", when(lastSent))
	}
	if st.HeldNudges > 0 {
		fmt.Fprintf(w, "last nudge held back: %s (the turn looked hung; %d of %d nudges held back, not sent)\n", when(st.LastHeldNudgeAt), st.HeldNudges, st.Nudges)
	}
	if st.Reprompts > 0 {
		fmt.Fprintf(w, "reprompts: %d (last %s)\n", st.Reprompts, when(st.LastRepromptAt))
	}
	if st.ResumeEpisodes > 0 {
		fmt.Fprintf(w, "resumed episodes: %d (last %s); each resume of a held loop starts the re-prompt and nudge counts over\n", st.ResumeEpisodes, when(st.LastResumeEpisodeAt))
	}
	if te, err := state.LoadTurnEpisode(cfg.Loop.StateDir); err == nil && te.Episodes > 0 {
		fmt.Fprintf(w, "worked-again episodes: %d (last %s); the session worked and failed again between two checks, so the re-prompt and handoff-deferral counts started over, backoff kept\n", te.Episodes, when(te.LastAt))
	}
	if r := out.Routes; r != nil {
		fmt.Fprintln(w, "routes:    follows the standard route list (looptender routes list)")
		if r.Unreadable {
			fmt.Fprintf(w, "  %s\n", config.StandardRoutesUnreadable)
		}
		if r.CurrentNotInList {
			fmt.Fprintln(w, "  the current route is no longer in the list; the loop stays on it until the ordinary rules move it")
		}
	}
	if r := out.Redundancy; r != nil {
		verdict := "handoffs allowed"
		if !r.Meets {
			verdict = "handoffs refused"
		}
		fmt.Fprintf(w, "fallbacks: %d healthy, %d distinct by %s, need %d: %s\n", len(r.Healthy), r.Distinct, r.Span, r.Min, verdict)
	}
	if b := out.TakeoverBriefs; len(b.Capped) > 0 {
		fmt.Fprintf(w, "handoff briefs: %s rejected %d and will not be tried again this error episode; resume or retarget clears this\n", strings.Join(b.Capped, ", "), b.Cap)
	}
	if b := out.TakeoverBriefs; b.SwitchBackStopped {
		fmt.Fprintf(w, "switch-back: stopped after the primary rejected %d briefs; resume, retarget or the next handoff restarts it\n", b.SwitchBackRejected)
	}
	printUsage(w, "usage:     ", "projected: ", out.Usage)
	if ts := out.Timing; ts != nil {
		fmt.Fprintln(w, ts.Collecting)
		fmt.Fprintln(w, ts.Cost)
		for _, x := range ts.Warnings {
			fmt.Fprintln(w, "warning: "+x)
		}
	}
	for _, line := range timingRecordLines(out.State, now) {
		fmt.Fprintln(w, line)
	}
	if tw := out.TimingWould; tw != nil {
		fmt.Fprintln(w, tw.Text)
	}
	fmt.Fprintf(w, "state dir: %s\n", out.StateDir)
	return code
}

// readStatus builds the status report. It reads local records and the existing
// daemon endpoint through query; it never queries a provider or writes.
func readStatus(ctx context.Context, cfg *config.Config, now time.Time, staleAfter time.Duration, query clientDaemonQuery) (statusOut, error) {
	return readStatusWithOptions(ctx, cfg, now, staleAfter, query, statusReadOptions{})
}

// Optional diagnostics stay enabled for ordinary status callers. The dock
// aggregate excludes delivery because its projection does not consume it.
type statusReadOptions struct {
	skipDelivery   bool
	deliveryReader func(*config.Config, time.Time) *deliveryView
}

func readStatusWithOptions(ctx context.Context, cfg *config.Config, now time.Time, staleAfter time.Duration, query clientDaemonQuery, options statusReadOptions) (statusOut, error) {
	l := cfg.Loop
	// An unreadable control or state record does not stop status: it says
	// which, and what to do, and shows what it can. The error is still
	// returned, so callers that need both records (the dock) skip the loop.
	var unreadable []unreadableRecord
	ctl, err := control.Load(l.StateDir)
	if err != nil {
		unreadable = append(unreadable, unreadableControl(cfg, err))
		ctl = control.File{}
	}
	st, stateErr := state.Load(l.StateDir)
	if stateErr != nil {
		unreadable = append(unreadable, unreadableState(l.StateDir, stateErr))
		st = state.File{}
	}
	in, why, err := window.Inside(l.Window, now)
	if err != nil {
		return statusOut{}, err
	}
	if ctl.BBTarget != "" && !transferThreadID.MatchString(ctl.BBTarget) {
		ctl.BBTarget = "unavailable"
	}
	if ctl.PendingTransfer != nil {
		p := control.PendingBBTransfer{}
		if ctl.PendingTransfer.Valid() {
			p = *ctl.PendingTransfer
		}
		p.Before, p.After = "", ""
		ctl.PendingTransfer = &p
	}
	out := statusOut{Loop: l.Name, Primary: l.Describe(), Target: st.Target(), Control: ctl, ControlState: ctl.Summary(), Window: why, InWindow: in, State: st, StateDir: l.StateDir, Version: version, Unreadable: unreadable}
	for _, u := range unreadable {
		switch u.File {
		case control.FileName:
			out.ControlState, out.controlUnreadable = "unavailable", true
		case state.FileName:
			out.Target, out.stateUnreadable = "unavailable", true
		}
	}
	if out.State.LaneStop != nil {
		// Counts only: the lane hashes and listing tries are bookkeeping.
		c := out.State.LaneStop.Counts()
		out.State.LaneStop = &c
	}
	// The flag's three reads are not one snapshot. The send attempts and the
	// history are read before the state that sets the window, so a check
	// that runs during the read can only leave its own records out, for one
	// refresh; it cannot make a change look like no change.
	var graph *rungraph.Graph
	if g, availability := rungraph.Load(l.StateDir); availability == rungraph.Available {
		graph = &g
	}
	var journal *incident.Journal
	if j, err := incident.Load(l.StateDir); err == nil {
		journal = &j
	}
	flagState := st
	if latest, err := state.Load(l.StateDir); err == nil {
		flagState = latest
	}
	if !options.skipDelivery {
		reader := options.deliveryReader
		if reader == nil {
			reader = readDeliveryStatus
		}
		out.Delivery = reader(cfg, now)
	}
	out.NoProgress = noProgressOf(cfg, flagState, ctl, journal, graph, now)
	out.UsageBurn = describeUsageBurn(l.StateDir, now)
	out.UsageWatch = describeUsageWatch(l.StateDir)
	out.LaunchJob = readLaunchJob(l.StateDir)
	out.ModelStep = describeModelStep(l.StateDir)
	if file := unreadableFile(out); file != "" {
		// The flag needs both records; computed from an empty one it would
		// say the loop is off, or that no check has run.
		out.NoProgress = noProgressView{Availability: "not_available", Reason: "record_unreadable", Text: "unavailable: " + file + " could not be read", Lines: []string{}}
	}
	if g, err := control.LoadGoal(l.StateDir); err != nil {
		out.GoalError = err.Error()
	} else if g != nil {
		summary := g.Summary()
		out.Goal = &summary
	}
	if out.Control.Completion != nil {
		out.CompletionGoalComparison = out.Control.Completion.CompareGoal(out.Goal)
	}
	if review, err := control.LoadMigrationReview(l.StateDir); err != nil {
		out.MigrationReviewError = "unavailable"
		if errors.Is(err, control.ErrMigrationBinding) {
			out.MigrationReviewError = "binding_changed"
		}
	} else if review != nil {
		if !migrationReviewMatchesConfig(review, cfg) {
			out.MigrationReviewError = "binding_changed"
		} else {
			summary := control.MigrationSummaryOf(review.ID, review.Revisions[len(review.Revisions)-1])
			summary.Digest = ""
			out.MigrationReview = &summary
		}
	}
	out.Assignments = assignmentStatus(cfg, ctl)
	out.PromptSend = describePromptSend(st.LastPromptSend, out.Goal)
	out.WakePolicy = describeWakePolicy(l, cfg.Path())
	if st.GoalCopy != nil && st.GoalCopy.Valid() {
		out.PromptSend.GoalCopy = st.GoalCopy
	}
	out.LimitWait = describeLimitWait(st.LimitWaitReport, l, loopHeld(ctl, out.controlUnreadable), now)
	if u, err := state.LoadUsageLimit(l.StateDir); err == nil {
		out.UsageLimit = describeUsageLimit(u, cfg, loopHeld(ctl, out.controlUnreadable), now)
	}
	out.RouteAccount = describeRouteAccount(l.StateDir, cfg.Loop.Agent, now)
	out.IdleSpacing = describeIdleSpacing(st, l.Progress, loadIdleRepeatRead(l.StateDir))
	wakeCache, wakeCacheErr := state.LoadWakeCache(l.StateDir)
	out.WakeCache = describeWakeCache(wakeCache, wakeCacheErr, l.Progress)
	out.LaneModels = loadLaneModelsStatus(l.StateDir)
	policyTarget := st.Target()
	if out.stateUnreadable {
		policyTarget = "" // the route the loop is on is not known
	}
	out.ModelPolicy = describeModelPolicy(cfg, policyTarget, out.LaneModels)
	out.TurnRetry = describeTurnRetry(st.LastTurnRetry)
	out.ContextWindow = describeContext(st.Context, st.Target(), activeBB(cfg, st.Target()) != nil, now)
	out.ContextWindowReset = contextWindowWouldOf(cfg, st, ctl, out.controlUnreadable, graph, now)
	if cfg.Loop.ContextWindowProposeAt() != nil {
		h := contextHandoffOf(cfg, st, now)
		out.ContextHandoff = &h
	}
	out.TurnUsage = describeTurnUsage(st.TurnUsage, st.Target(), targetReportsTurnUsage(cfg, st), now)
	if l.UsageCollection {
		out.UsageMeasurement = automaticUsageMeasurement(cfg, now)
	} else {
		out.UsageMeasurement = loadUsageEvidence(l.StateDir, l.Name, now)
	}
	out.Savings = describeSavings(journal, loadSavingsSpaced(l.StateDir), st.Context, out.ContextWindow, now)
	out.Refusals = describeRefusals(st.Refusals, ctl.Question, now)
	out.Lanes = describeLanes(st.Lanes, activeBB(cfg, st.Target()))
	// The lane record is per-lane hashes and their key. Status shows its
	// counts above and never the record itself.
	out.State.Lanes = nil
	out.ChildErrorReport = describeChildReport(st.ChildErrorReport, l)
	if _, err := state.LoadLedger(l.StateDir); err != nil {
		out.SendRecord = sendRecordProblem
	}
	if l.Limits.MaxSends > 0 {
		out.SendAllowance = &sendAllowanceStatus{Max: l.Limits.MaxSends}
		used, err := state.LoadSends(l.StateDir)
		if err != nil {
			out.SendAllowance.Error = err.Error()
		} else {
			remaining := max(int64(0), l.Limits.MaxSends-used)
			out.SendAllowance.Used, out.SendAllowance.Remaining = &used, &remaining
			out.SendAllowance.Reached = used >= l.Limits.MaxSends
		}
	}
	if timeout := l.Limits.NoProgressTimeout.Duration; timeout > 0 {
		a := &progressAllowanceStatus{Timeout: timeout.String()}
		out.ProgressAllowance = a
		p, err := state.LoadProgress(l.StateDir)
		switch {
		case err != nil:
			a.Error = err.Error()
		case p == nil:
			a.BaselinePending = true
		case now.Before(p.ObservedAt):
			a.Error = "host clock precedes the last verified progress observation"
		case p.Sources != state.ProgressSources(l.Progress.Repositories):
			a.Error = "repository list changed; next tick must rebase without replenishing time"
		default:
			a.ChangedAt, a.ObservedAt, a.Due = &p.ChangedAt, &p.ObservedAt, p.Reached(now, timeout)
		}
	}
	out.NoProgress.explainNoCheck(ctl, out.ProgressAllowance)
	out.Deadline, out.DeadlineReached = l.Limits.Deadline, l.Limits.DeadlineReached(now)
	out.TakeoverBriefs = takeoverBriefsStatus{Cap: l.Errors.MaxReprompts, Capped: []string{}, SwitchBackRejected: st.SwitchBackRejected,
		SwitchBackStopped: l.SwitchBack.Enabled && st.Target() != state.Primary && st.SwitchBackRejected >= l.Errors.MaxReprompts}
	for id, r := range st.HandoffBriefs {
		if r.Failed >= l.Errors.MaxReprompts {
			out.TakeoverBriefs.Capped = append(out.TakeoverBriefs.Capped, id)
		}
	}
	sort.Strings(out.TakeoverBriefs.Capped)
	out.WorkBounds = workBoundsStatus{Limits: l.Limits.Configured()}
	out.TickBudget = tickBudgetStatus{Timeout: l.TickTimeout.Duration.String(), Grown: l.TickTimeoutGrown(), Warning: l.TickTimeoutWarning()}
	if len(out.WorkBounds.Limits) == 0 {
		out.WorkBounds.Unbounded, out.WorkBounds.Warning = true, config.UnboundedWarning
	}
	out.PrimaryAgent = refOf(l.Agent)
	out.PrimaryAgent.Account = routeAccountOf(l.Agent, "")
	if st.Target() == state.Primary {
		out.TargetAgent, out.TargetConfigured = out.PrimaryAgent, true
		if l.Agent.WakesObserved() {
			out.SessionpipeWake = pendingSessionpipeWake(l.StateDir, state.Primary, *l.Agent.Sessionpipe, now, l.Progress.MinWakeInterval.Duration)
		}
	} else if c, ok := effectiveRoutes(cfg, st).Find(st.Target()); ok && !c.Disabled {
		// A fallback that starts a new thread at handoff is a target only
		// once its thread exists.
		if a, known := st.CandidateAgent(c); known {
			out.TargetAgent = refOf(a)
			out.TargetAgent.Account = routeAccountOf(a, "")
			out.TargetConfigured = true
		}
	}
	if !out.controlUnreadable {
		out.Archived, out.ArchiveLapsed = loopArchive(l.StateDir, out.Control)
		out.Wait = waitOf(l.StateDir, out.Control)
		out.Withdrawn = withdrawnOf(l.StateDir)
	}
	out.Naming = namingOf(l, out.TargetAgent.BBThread)
	out.Lineage, out.ContinuedFrom = lineageOf(l.StateDir)
	out.SuccessorThread = successorThreadOf(l.StateDir, ctl, out.Archived, out.PrimaryAgent.BBThread, out.TargetAgent.BBThread)
	out.DecisionsRecord = decisionsRecordOf(cfg)
	out.SharedRulesRecord = sharedRulesRecordOf(cfg)
	out.FeedbackRecords = feedbackRecordsOf(cfg)
	rl := reviewLevelOf(l.StateDir)
	out.ReviewLevel = &rl
	out.MemoryDir = memoryDirOf(cfg)
	out.NewThreads = newThreadStatus{Created: st.NewThreadsCreated, Max: l.Limits.MaxNewThreads, Pending: st.NewThreadIntent != nil}
	out.SuccessorPlans = successorPlans(cfg)
	if s := st.ChildSuccessors; s != nil || st.ChildSuccessorsCreated > 0 {
		out.Successors = &successorStatus{Created: st.ChildSuccessorsCreated, Max: l.Limits.MaxChildSuccessors}
		if s != nil {
			out.Successors.Replaced, out.Successors.Pending = len(s.Replaced), s.Intent != nil
			out.Successors.SkippedRun, out.Successors.SkippedLife = s.SkippedRun, s.SkippedLife
			out.Successors.Uninspectable = s.Uninspectable()
		}
	}
	if m := st.ChildMove; m != nil && !m.Left {
		out.ChildMove = &childMoveStatus{At: m.At, Moved: m.Moved, Pending: len(m.Remaining), Failed: m.Failed, Skipped: m.Skipped, Listed: m.Listed, Done: m.Done, Transfer: m.Transfer != ""}
	}
	if !st.LastNewThreadAt.IsZero() {
		next := st.LastNewThreadAt.Add(config.MinNewThreadInterval)
		out.NewThreads.NextAllowedAt = &next
	}
	if t, ok := st.NewThreads[st.Target()]; ok && out.TargetConfigured {
		created := t.CreatedAt
		out.NewThreads.Active = &created
	}
	out.TaskSource = "inline"
	if config.ObservedOnly(l.Adapter) && !l.Agent.WakesObserved() {
		out.TaskSource = "none"
	}
	if l.PromptFile != "" {
		out.TaskSource, out.TaskFile = "file", l.PromptFile
	}
	out.Notifications = report.InspectDeliveries(l.StateDir)
	out.Runtime = describeRuntime(ctl, st, in, out.TargetConfigured, now, staleAfter, version)
	out.Moved = movedOf(ctl, st)
	for _, u := range unreadable {
		// What the loop is doing cannot be known without its controls, and
		// an empty record would read as "disabled".
		if u.File == control.FileName {
			out.Runtime.State, out.Runtime.Source = "unavailable", "unavailable"
			out.Runtime.Reason = "control.json could not be read"
		}
	}
	queryCtx, cancel := context.WithTimeout(ctx, time.Second)
	out.Daemon = query(queryCtx, l.StateDir, version, false)
	cancel()
	out.Schedule = describeSchedule(&l, st, ctl, &out.Daemon, now)
	noteTickCadence(&out.Daemon, &out.Runtime, out.Schedule, now)
	out.BuildAdoption = describeBuildAdoption(l.StateDir, out.Daemon, now)
	{
		rec, _ := loadAdoptRecord(l.StateDir)
		out.BuildFreshness = deriveBuildFreshness(out.Daemon, rec, version, now,
			freshContextOf(ctl.Enabled, ctl.Paused, ctl.Stop, ctl.AwaitingUser, ctl.Completed, ctl.SupersededBy != "", freshServiceOf(l.StateDir)))
	}
	out.SupervisorStartRefused = currentStartRefusal(l.StateDir, st.CheckedAt, out.Daemon)
	out.GitProgress = state.LoadProgressUnavailable(l.StateDir, st.CheckedAt)
	out.DiskSpace = describeDiskSpace(l.StateDir)
	h := readHost(context.Background())
	out.Host = &h
	out.Admission = loopDeferral(l.StateDir, ctl)
	out.Builds = buildNames(st, out.Daemon)
	out.FollowsInstalls, out.followsText = followsInstalls(out.Daemon, out.Schedule)
	if out.Daemon.State == "responsive" {
		out.Runtime.NextCheck = out.Daemon.NextCheck
	}
	if out.TargetConfigured {
		out.TargetSession = savedSession(l.StateDir, st.Target(), out.TargetAgent.Adapter)
		if !out.stateUnreadable && st.Target() == state.Primary && out.TargetAgent.Adapter == "antigravity" {
			out.TargetSession.PermissionHistory = historicalPermission(cfg, out.TargetSession.ID)
		}
	}
	out.Usage = []usageView{}
	out.Timing = cfg.TimingSummary()
	if out.Timing != nil {
		out.TimingChanges = recentTimingChanges(l.StateDir)
	}
	fb, outsideList := supervise.EffectiveRoutes(cfg, st)
	if cfg.RouteList.Source == config.RoutesStandard {
		out.Routes = &supervise.RouteNote{Source: cfg.RouteList.Source, Unreadable: cfg.RouteList.Unreadable, CurrentNotInList: outsideList}
	}
	var timingRegistry *health.Registry
	if fb != nil {
		reg, err := health.Load(l.StateDir)
		// Readings exist only for probed targets, so they are listed only when
		// fallbacks are configured. Unreadable history shows as unavailable.
		for _, c := range append([]config.Candidate{l.PrimaryCandidate()}, fb.Candidates...) {
			out.Usage = append(out.Usage, usageOf(reg, c, now, projectionRules(fb)))
		}
		if err == nil {
			group := l.Group
			if c, ok := fb.Find(st.Target()); ok {
				group = c.Group
			}
			s := health.Evaluate(fb, reg, now, st.Target(), group)
			out.Redundancy = &s
		}
		if err != nil {
			reg = nil
		}
		timingRegistry = reg
	}
	if !out.stateUnreadable && !out.controlUnreadable {
		if fb == nil && l.TimingActive() {
			timingRegistry, _ = health.Load(l.StateDir)
		}
		out.TimingWould = timingWouldOf(cfg, st, ctl, timingRegistry, now)
	}
	if out.stateUnreadable {
		// Nothing read from state.json is shown: computed from an empty
		// record it would describe a new loop on its primary.
		out.TargetAgent, out.TargetConfigured, out.TargetSession = agentRef{}, false, nil
		out.Redundancy = nil
		out.Runtime.State, out.Runtime.Source, out.Runtime.Freshness = "unavailable", "unavailable", "unavailable"
		out.Runtime.Reason = "state.json could not be read"
		out.Schedule = scheduleStatus{NotJudged: "state_unreadable"}
		if out.Routes != nil {
			out.Routes.CurrentNotInList = false
		}
	} else if out.controlUnreadable {
		// Without its controls the loop's schedule cannot be judged; an empty
		// record would read as disabled.
		out.Schedule = scheduleStatus{NotJudged: "control_unreadable"}
	}
	return out, unreadableError(out.Unreadable)
}

// unreadableFile names the unreadable control or state record, or "".
func unreadableFile(out statusOut) string {
	var names []string
	if out.controlUnreadable {
		names = append(names, control.FileName)
	}
	if out.stateUnreadable {
		names = append(names, state.FileName)
	}
	return strings.Join(names, " and ")
}

func when(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}

// saveEpisodeState is swapped in tests to make the save fail.
var saveEpisodeState = state.Save

// resumeEpisode is the state half of an explicit resume. A person resuming a
// loop that keepgoing held because a per-episode allowance was spent is
// saying "try again", so those counts start over: otherwise the next check
// finds the same spent count and raises the same hold, and resume does
// nothing.
//
// Only that hold starts a new episode. A resume with nothing held, or of a
// hold a command created (pause, stop, await-user, complete), would
// otherwise refund the running episode: hold and resume before every check,
// by anyone who can run the commands, and a session in error is re-prompted
// at every check with no backoff, cap or hold. Such a resume still gives a
// repaired fallback or primary fresh takeover briefs, as it always has.
//
// Loop-wide limits are never refunded. It runs inside the control update,
// before the holds are cleared, with the tick lock held: if the counts
// cannot be saved the resume fails and changes nothing.
func resumeEpisode(stateDir string, episodeHold bool, at time.Time, maxBriefs int, briefs ...control.Brief) error {
	st, err := state.Load(stateDir)
	if err != nil {
		return err
	}
	before := st

	if episodeHold {
		// Sends recorded by a check that could not save what happened belong
		// to the episode that is ending: settle them first, so the next
		// check does not count them into the new one.
		if err := state.SettleIntoEpisode(stateDir, &st); err != nil {
			return err
		}
		st.NewEpisode(at)
	} else {
		st.RetryRepaired()
	}
	// After the counts are cleared, which clears rejected briefs too.
	// A brief to another conversation, recorded and not confirmed, which
	// a person has now looked at. The loop stays on its current target. A
	// brief to another target is counted as one delivered and not taken, so
	// that route is spaced like any rejected brief, and no route is briefed
	// on the next check: the person resumed to keep the loop where it is.
	for _, b := range briefs {
		// The record of the brief is settled by the next check, from this.
		st.ResumedBriefs = append(st.ResumedBriefs, state.Brief(b))
		if b.Target == st.Target() {
			continue
		}
		if b.Action == "switch_back" {
			// Spaced like a failed return probe of that route; not counted
			// toward the rejection cap or the daily probe cap, so the
			// person's resume cannot by itself end switch-back.
			if b.Target == state.Primary {
				st.LastSwitchBackTry = at
			}
			st.SpaceReturn(b.Target, at)
			continue
		}
		// Spaced like a rejected brief, but never capped by the resume: with
		// a cap of one, that would leave the loop with no fallback. With a
		// cap of one it is not spaced either; the next check still briefs
		// no route.
		if st.HandoffBriefs == nil {
			st.HandoffBriefs = map[string]state.BriefRecord{}
		}
		r := st.HandoffBriefs[b.Target]
		st.HandoffBriefs[b.Target] = state.BriefRecord{Failed: max(0, min(r.Failed+1, maxBriefs-1)), LastAt: at}
	}
	if len(briefs) > 0 {
		st.SkipHandoffOnce = true
	}
	if reflect.DeepEqual(before, st) {
		return nil
	}
	return saveEpisodeState(stateDir, st)
}

// errEpisodeState marks a resume refused because the saved counts could not
// be reset.
var errEpisodeState = errors.New("the saved re-prompt and nudge counts could not be reset")

// controlCaller is who is running a control command, as a role.
func controlCaller(f control.File) string {
	caller := os.Getenv("BB_THREAD_ID")
	switch {
	case caller == "":
		return "terminal"
	case f.Ownership != nil && f.Ownership.ThreadID == caller:
		return "owner_thread"
	}
	return "other_thread"
}

func controlCmd(e env, cfg *config.Config, cmd, note string, takeOver ...bool) int {
	return controlCmdLanes(e, cfg, cmd, note, false, false, takeOver...)
}

// controlCmdLanes is controlCmd, where for stop lanes asks for the stop to
// cover the lanes as well, and dropQueued (with lanes) for the messages
// queued in lanes that have not started to be deleted.
func controlCmdLanes(e env, cfg *config.Config, cmd, note string, lanes, dropQueued bool, takeOver ...bool) int {
	if cmd == "pause" {
		if handled, code := pauseDamagedControl(e, cfg); handled {
			return code
		}
	}
	if cmd == "enable" || cmd == "resume" || (cmd == "await-user" && cfg.Loop.AssignmentLifecycle) || (cmd == "complete" && cfg.Loop.AssignmentCompletion) {
		acquire := lock.Acquire
		takingOver := cmd == "enable" && len(takeOver) > 0 && takeOver[0]
		if takingOver {
			// The old owner's supervisor takes the check lock for each check
			// and control poll; a takeover waits that out instead of being
			// skipped, so the person asking for it does not have to guess.
			acquire = func(dir string) (*lock.Lock, error) { return acquireWithin(e.ctx, dir, takeoverLockWait) }
		}
		if cmd == "enable" && !takingOver {
			// A caller that is not the owner is told so by name, whether or not
			// the supervisor holds the check lock at this moment. The read takes
			// no lock; the owner is rechecked under the lock before any write.
			if f, err := control.Load(cfg.Loop.StateDir); err == nil {
				if err := control.CheckOwner(f, os.Getenv("BB_THREAD_ID"), false); errors.Is(err, control.ErrOwnerConflict) {
					return ownershipError(e, err)
				}
			}
		}
		l, err := acquire(cfg.Loop.StateDir)
		if takingOver && errors.Is(err, lock.ErrHeld) {
			e.errf("enable --take-over: the old owner's supervisor held this loop's check lock for all of %s, so nothing was taken over. It is busy with a check; run enable --take-over again.", takeoverLockWait)
			return exitSkipped
		}
		if err != nil {
			return ownershipError(e, err)
		}
		defer l.Release()
		if err := checkTransferSources(cfg, false); err != nil {
			return ownershipError(e, err)
		}
	}
	var completionReview *completionSnapshot
	if cmd == "complete" && cfg.Loop.AssignmentCompletion {
		var err error
		completionReview, err = prepareCompletion(e, cfg)
		if err != nil {
			e.errf("%v", err)
			return exitFailed
		}
	}
	var completionDeclaredAt time.Time
	fn := map[string]func(*control.File){
		"enable":  func(f *control.File) { f.Enabled = true },
		"disable": func(f *control.File) { f.Enabled = false },
		"pause":   func(f *control.File) { f.Paused = true },
		"resume": func(f *control.File) {
			keep := len(takeOver) > 1 && takeOver[1] && f.Stop
			f.Paused, f.Stop, f.AwaitingUser, f.Completed = false, keep, false, false
			f.EpisodeHold, f.OpenQuestion, f.BriefHold = false, nil, nil
			f.Question = nil // a resume ends the open question; the check that follows honours it
			if !f.Stop {
				f.StopLanesAt, f.StopLanesDropQueued = nil, false // the stop it belonged to has ended
			}
		},
		"stop": func(f *control.File) {
			f.Stop = true
			if lanes {
				// A new request each time, so asking again walks the lanes
				// again.
				at := time.Now().UTC()
				f.StopLanesAt, f.StopLanesDropQueued = &at, dropQueued
			}
		},
		"complete": func(f *control.File) {
			if !f.Completed {
				completionDeclaredAt = f.Completion.DeclaredAt
			}
			f.Completed = true
			// The task is done, so the loop is shown as completed and not as
			// waiting on a person. What the person was being asked is kept:
			// the hold may have been raised by a check, for a child waiting
			// on a person, and its note is stored nowhere else. A stop or
			// pause is the operator's and stays.
			if f.AwaitingUser {
				f.OpenQuestion = &control.OpenQuestion{Note: f.Note, At: time.Now().UTC()}
			}
			f.AwaitingUser = false
		},
		"await-user": func(f *control.File) { f.AwaitingUser = true },
	}[cmd]
	bbPushAwaitTransition := false
	newEpisode, openQuestion := false, false
	var settledBriefs []control.Brief
	endedQuestion := ""
	var before control.File // the record before an await-user, for noteOwnQuestion
	// The running daemon, asked before enable can move ownership away from
	// it: once moved, it may stop before a later query reaches it.
	var daemonBefore *daemoninfo.Snapshot
	if cmd == "enable" {
		if snap, err := daemoninfo.Query(e.ctx, cfg.Loop.StateDir); err == nil {
			daemonBefore = &snap
		}
	}
	f, err := updateControlAnnotated(cfg.Loop.StateDir, cmd, func(f *control.File) error {
		newEpisode, openQuestion, settledBriefs, endedQuestion = false, false, nil, ""
		bbPushAwaitTransition = false
		before = *f
		if cmd == "resume" && f.Question != nil {
			endedQuestion = f.Question.ID
		}
		if cmd == "enable" || cmd == "resume" {
			// Before anything else the command would do: an archived loop is
			// unarchived first, by itself.
			if err := archivedRefusal(cfg, cmd, *f); err != nil {
				return err
			}
		}
		caller := os.Getenv("BB_THREAD_ID")
		transfer := cmd == "enable" && caller != "" && f.Ownership != nil && f.Ownership.ThreadID != caller
		if cmd == "enable" {
			if err := control.ClaimOwner(f, os.Getenv("BB_THREAD_ID"), len(takeOver) > 0 && takeOver[0]); err != nil {
				return err
			}
		}
		if cmd == "resume" {
			if err := control.CheckTransferReady(*f); err != nil {
				return err
			}
			if err := control.CheckOwner(*f, os.Getenv("BB_THREAD_ID"), false); err != nil {
				if errors.Is(err, control.ErrOwnerConflict) && f.Ownership != nil && f.Ownership.FollowedFrom(caller) {
					// Say why this thread no longer owns the loop, as every
					// other control command does for a thread ownership left.
					return fmt.Errorf("resume refused: %w; nothing changed. A person can review Resume in the looptender menu or panel started from an ordinary terminal outside BB", err)
				}
				if errors.Is(err, control.ErrOwnerConflict) {
					return errors.New("resume refused: BB_THREAD_ID identifies a different thread from this loop's owner; nothing changed. A person can review Resume in the looptender menu or panel started from an ordinary terminal outside BB. Resuming does not require an ownership transfer")
				}
				return err
			}
			if err := checkHoldClearer(cfg, os.Getenv("BB_THREAD_ID")); err != nil {
				return err
			}
			if err := cfg.CheckSources(); err != nil {
				return fmt.Errorf("resume refused: configuration changed or unavailable; reload it before resuming: %w", err)
			}
			if err := resumeDeadlineRefusal(cfg, time.Now().UTC()); err != nil {
				return fmt.Errorf("resume refused; nothing changed: %w", err)
			}
			if err := resumeEpisode(cfg.Loop.StateDir, f.EpisodeHold, time.Now().UTC(), cfg.Loop.Errors.MaxReprompts, f.BriefHold...); err != nil {
				return fmt.Errorf("%w, so nothing was changed and the loop is still %s: %v", errEpisodeState, f.Summary(), err)
			}
			newEpisode, settledBriefs = f.EpisodeHold, f.BriefHold
		}
		if cmd == "await-user" && cfg.Loop.AssignmentLifecycle {
			if err := control.CheckOwner(*f, os.Getenv("BB_THREAD_ID"), false); err != nil {
				return err
			}
			b, err := assignmentBinding(cfg, *f)
			if err != nil {
				return control.ErrAssignment
			}
			if err := control.CheckAssignmentAwaitUser(cfg.Loop.StateDir, b); err != nil {
				return err
			}
		}
		if cmd == "complete" && f.AwaitingUser {
			// Completion ends an awaiting-user hold, so a supervised session
			// cannot use it to clear its own hold even without assignment_completion.
			if err := checkHoldClearer(cfg, caller); err != nil {
				return err
			}
		}
		if cmd == "complete" && cfg.Loop.AssignmentCompletion {
			if err := completionReview.check(cfg, *f); err != nil {
				return err
			}
		}
		if cmd == "complete" && !f.Completed {
			completion, err := control.RecordCompletion(cfg.Loop.StateDir, cfg.Loop.Name, time.Now().UTC())
			if err != nil {
				return err
			}
			if completionReview != nil {
				completion.Assignments = completionReview.declaration.Assignments
				completion.AssignmentRevision = completionReview.declaration.AssignmentRevision
			}
			f.Completion = completion
		}
		wasAwaiting := f.AwaitingUser
		if !transfer {
			fn(f)
		} // Transferring ownership preserves disabled too.
		bbPushAwaitTransition = cmd == "await-user" && !wasAwaiting
		openQuestion = cmd == "complete" && wasAwaiting
		if note != "" {
			f.Note = note
		} else if cmd == "resume" || openQuestion {
			f.Note = "" // the note described the hold that has just ended
		}
		return nil
	}, func(f control.File, c *incident.ControlChange) {
		c.Caller, c.NewEpisode = controlCaller(f), newEpisode
	}, suppliedRoutine(e.ctx))
	historyFailed := errors.Is(err, errControlHistory)
	if historyFailed {
		e.errf("warning: %v", err)
	}
	if err != nil && !historyFailed {
		e.errf("%v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	recordQuestionEnded(cfg.Loop.StateDir, endedQuestion)
	if cmd == "await-user" {
		// Any other control change ends the right to take the question
		// back by itself: the record no longer matches the control record.
		noteOwnQuestion(cfg, before, f, note)
	}
	if err := state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: cmd, Reason: f.Summary()}); err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	if !completionDeclaredAt.IsZero() && cfg.Loop.Report != nil && cfg.Loop.Report.ReportsEvent("complete") {
		// Completed was persisted under the control lock before any delivery.
		// Repeated commands (including after an uncertain delivery) cannot replay it.
		event := report.Event{Type: "complete", Loop: cfg.Loop.Name, At: completionDeclaredAt,
			Text: cfg.Loop.Name + ": completion declared; keepgoing has not independently verified success.",
			Data: map[string]any{"basis": "explicit_declaration", "verification": "not_recorded"}}
		if err := reporter(e, cfg).Report(e.ctx, event); err != nil {
			e.errf("warning: completion hold saved; report delivery unconfirmed (no automatic retry): %v", err)
		}
	}
	if cmd == "await-user" && (cfg.Loop.Report == nil || cfg.Loop.Report.Format != "bb-push" || bbPushAwaitTransition) {
		text := cfg.Loop.Name + ": needs a person"
		if f.Note != "" {
			text += ": " + f.Note
		}
		if err := reporter(e, cfg).Report(e.ctx, report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: text, At: time.Now(), Data: map[string]any{"note": f.Note}}); err != nil {
			e.errf("warning: report not delivered: %v", err)
		}
	}
	fmt.Fprintf(e.stdout, "%s: %s\n", cfg.Loop.Name, f.Summary())
	if openQuestion && f.OpenQuestion != nil {
		// The note is not repeated here; status shows it, as it shows any note.
		fmt.Fprintln(e.stdout, "completion ended the wait for a person; `status` retains the prior question as history, which does not require a resume")
	}
	if cmd == "resume" && len(settledBriefs) > 0 {
		current := state.Primary
		if st, err := state.Load(cfg.Loop.StateDir); err == nil {
			current = st.Target()
		}
		for _, b := range settledBriefs {
			if b.Target == current {
				fmt.Fprintf(e.stdout, "the %s brief to %s is settled as delivered: the loop is on %s\n", strings.ReplaceAll(b.Action, "_", "-"), b.Target, current)
			} else {
				fmt.Fprintf(e.stdout, "the %s brief to %s is settled as delivered and not taken; %s is spaced like a rejected brief\n", strings.ReplaceAll(b.Action, "_", "-"), b.Target, b.Target)
			}
		}
		fmt.Fprintf(e.stdout, "the loop continues on %s; no route is briefed on the next check\n", current)
	}
	if cmd == "resume" && newEpisode {
		fmt.Fprintln(e.stdout, "a new error episode starts: the re-prompt and nudge counts start over; loop-wide limits are unchanged")
	}
	if cmd == "enable" && f.Ownership != nil {
		fmt.Fprintf(e.stdout, "owner: %s (generation %d)\n", f.Ownership.ThreadID, f.Ownership.Generation)
		reportRunningDaemon(e, cfg.Loop.StateDir, cfg.Loop.Name, before.Ownership, f, daemonBefore)
	}
	if historyFailed {
		return exitFailed
	}
	return exitOK
}

// noteSuffix renders an optional note.
func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

// retargetFind looks a created thread up by its generated title. Swapped in tests.
var retargetFind = func(ctx context.Context, cli string, p bb.Place, title string) ([]string, error) {
	return bb.New(config.BB{CLI: cli}).FindByTitle(ctx, p, title)
}

// retarget points the loop at a candidate, or back at the primary, without
// sending anything. The next tick supervises the new target.
func retarget(e env, cfg *config.Config, id, note string, discardPending bool) int {
	if id != state.Primary {
		c, ok := cfg.FallbackSet.Find(id)
		if !ok {
			e.errf("no fallback candidate %q", id)
			return exitUsage
		}
		if c.Disabled {
			e.errf("fallback candidate %q is disabled", id)
			return exitUsage
		}
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("a tick is running; try again in a moment")
		return exitSkipped
	}
	if err != nil {
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		return ownershipError(e, err)
	}
	if err := checkHoldClearer(cfg, os.Getenv("BB_THREAD_ID")); err != nil {
		e.errf("%v; no retarget performed", err)
		return exitFailed
	}
	if err := checkTransferSources(cfg, false); err != nil {
		e.errf("%v; no retarget performed; reload and retry", err)
		return exitSkipped
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	// A thread creation whose outcome is unknown is looked for before the
	// loop is pointed anywhere, so an existing thread is never orphaned
	// unrecorded. Not finding it proves nothing, so giving up on it takes an
	// explicit flag. It stays counted against the cap either way.
	if st.NewThreadIntent == nil && discardPending {
		e.errf("--discard-pending-thread: this loop has no BB thread creation with an unknown outcome")
		return exitUsage
	}
	if in := st.NewThreadIntent; in != nil {
		cli := config.DefaultBBCLI
		if c, ok := cfg.FallbackSet.Find(in.Candidate); ok && c.BB != nil {
			cli = c.BB.CLI
		}
		ids, err := retargetFind(e.ctx, cli, bb.Place{Project: in.Project, Environment: in.Environment}, in.Title)
		const first = "Find it in BB and stop or archive it first: once discarded, keepgoing no longer knows about it, and a later handoff can start another conversation on the same task."
		switch {
		case err == nil && len(ids) == 1:
		case !discardPending && err == nil && len(ids) == 0:
			e.errf("no BB thread titled %q is listed, which does not prove none was created for the handoff: it may have been renamed or archived. No retarget performed. %s Then repeat with --discard-pending-thread.", in.Title, first)
			return exitFailed
		case !discardPending:
			e.errf("a BB thread titled %q may have been created for a handoff, and BB could not say whether exactly one exists; no retarget performed. Check BB and try again. If it cannot be settled that way: %s Then repeat with --discard-pending-thread.", in.Title, first)
			return exitFailed
		}
		switch {
		case err == nil && len(ids) == 1:
			if st.NewThreads == nil {
				st.NewThreads = map[string]state.CreatedThread{}
			}
			st.NewThreads[in.Candidate] = state.CreatedThread{Thread: ids[0], Title: in.Title, CreatedAt: time.Now().UTC(), From: in.From, Continues: in.Continues}
			fmt.Fprintf(e.stdout, "%s: found the BB thread created earlier for %s; it is now on record\n", cfg.Loop.Name, in.Candidate)
		default:
			fmt.Fprintf(e.stdout, "%s: the pending creation of a BB thread titled %q is discarded and stays counted. keepgoing no longer knows about that thread: if it exists and was not stopped or archived, a later handoff can start another conversation on the same task\n", cfg.Loop.Name, in.Title)
		}
		st.NewThreadIntent = nil
	}
	from := st.Target()
	agent := cfg.Loop.Agent
	if c, ok := cfg.FallbackSet.Find(id); ok {
		var known bool
		if agent, known = st.CandidateAgent(c); !known {
			e.errf("fallback candidate %q starts a new BB thread at a handoff and has none yet; retarget never creates a thread", id)
			return exitUsage
		}
	}
	if a, err := factory.New(agent, cfg.Loop.StateDir, id); err == nil {
		if act, ok := a.(adapter.Activator); ok {
			if err := act.Activate(e.ctx); err != nil {
				e.errf("retarget: could not apply %s's model, so the target is unchanged: %v", id, err)
				return exitFailed
			}
		}
	}
	// The record of a route a following loop is on is saved before the target
	// is, so a later change to the standard list cannot strand it.
	if err := supervise.SaveCurrentRoute(cfg, cfg.FallbackSet, id); err != nil {
		e.errf("retarget: could not save the record of route %s, so the target is unchanged: %v", id, err)
		return exitFailed
	}
	st.ActiveTarget, st.TargetSetBy = id, state.SetByRetarget
	{
		// A person chose the route: timing, now or once turned on, waits
		// until the window current now resets, and a step recorded but not
		// settled is overridden by the route just applied.
		if st.Timing == nil {
			st.Timing = &state.TimingRecord{}
		}
		now := time.Now().UTC()
		st.Timing.Pending = nil
		st.Timing.Retarget = &state.TimingRetarget{At: now, ResetsAt: timingResetAfter(cfg, now)}
		st.ReapplyRoute = false
	}
	st.Reprompts, st.LastRepromptAt, st.StopRequestedSent = 0, time.Time{}, false
	st.ClearBriefs()      // an operator's retarget starts a new episode
	st.ClearChildErrors() // children belong to the previous target

	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "retarget", Reason: note, Target: id, Extra: map[string]any{"from": from}})
	fmt.Fprintf(e.stdout, "%s: target %s (was %s)\n", cfg.Loop.Name, id, from)
	// The bounded history keeps hashed aliases only; the note stays in runs.jsonl.
	// Retargeting to the active target moves nothing and is not recorded as a move.
	if from == id {
		return exitOK
	}
	// The target is already saved, so a history failure is reported, not undone.
	if err := incident.Append(cfg.Loop.StateDir, incident.Record{Kind: "retarget", CheckStartedAt: time.Now().UTC(), Build: version,
		TargetKey: incident.TargetKey(from), TargetKeyAfter: incident.TargetKey(id)}); err != nil {
		e.errf("retarget: target saved; incident history write failed; diagnostic evidence is incomplete")
		return exitFailed
	}
	return exitOK
}

// unreadableRecord is a record status could not read, and what to do.
// Problem is a fixed reason, never the error text or the file's content:
// not_json or wrong_shape when the content does not parse (Offset is then
// the byte it stopped at), not_a_file when something other than a regular
// file is in its place, and cannot_open otherwise (permissions, or Windows
// refusing it for longer than the read retries).
type unreadableRecord struct {
	File    string `json:"file"`
	Problem string `json:"problem"`
	Offset  *int64 `json:"offset,omitempty"`
	Remedy  string `json:"remedy"`
}

// classifyRecord says what is wrong with a record that could not be read,
// from the error and what is at the path, never from the error's text.
func classifyRecord(dir, file string, err error) unreadableRecord {
	r := unreadableRecord{File: file}
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var pathErr *fs.PathError
	var sysErr *os.SyscallError
	switch {
	case errors.As(err, &pathErr) || errors.As(err, &sysErr):
		// Only an error from the filesystem means the file was not read;
		// what is at the path says which.
		r.Problem = "cannot_open"
		if info, lerr := snapshot.Lstat(filepath.Join(dir, file)); lerr == nil && !info.Mode().IsRegular() {
			r.Problem = "not_a_file"
		}
	case errors.As(err, &syntax):
		r.Problem, r.Offset = "not_json", &syntax.Offset
	case errors.Is(err, io.ErrUnexpectedEOF):
		r.Problem = "not_json"
	default:
		// The bytes were read and did not decode: a field of the wrong type,
		// such as a time that is not in the RFC 3339 form, or a number or
		// object where a time belongs.
		r.Problem = "wrong_shape"
		if errors.As(err, &shape) {
			r.Offset = &shape.Offset
		}
	}
	return r
}

// damaged reports whether the record's content is the problem, so that
// restoring it from a copy is the remedy. Otherwise the file may be intact.
func (r unreadableRecord) damaged() bool {
	return r.Problem == "not_json" || r.Problem == "wrong_shape"
}

// describe is the reason in words, for the text output.
func (r unreadableRecord) describe() string {
	what := map[string]string{
		"local_control":       "it contains a local claim with save-only controls",
		"frozen_control":      "it contains a restrictive freeze with preserved evidence",
		"unsupported_control": "it contains an unsupported or unverifiable control envelope",
		"not_json":            "its content is not JSON",
		"wrong_shape":         "its content is JSON of the wrong shape",
		"not_a_file":          "it is not a regular file",
		"cannot_open":         "it could not be opened",
	}[r.Problem]
	if r.Offset != nil {
		what += fmt.Sprintf(", at byte %d", *r.Offset)
	}
	return what
}

// cannotReadRemedy is the remedy for a record that was not read at all.
func cannotReadRemedy(r unreadableRecord) string {
	if r.Problem == "not_a_file" {
		return "Something other than a regular file, such as a directory, is in its place, and keepgoing reads the record only as a regular file. Find out what put it there before moving or deleting anything: the record itself may be elsewhere, or inside it."
	}
	return "The file may be intact: keepgoing could not open it. Fix its permissions so keepgoing can read it; do not move it aside or delete it."
}

func unreadableControl(cfg *config.Config, err error) unreadableRecord {
	if problem, remedy := controlFreezeDiagnostic(cfg); problem != "" {
		return unreadableRecord{File: control.FileName, Problem: problem, Remedy: remedy}
	}
	dir := cfg.Loop.StateDir
	r := classifyRecord(dir, control.FileName, err)
	if !r.damaged() {
		r.Remedy = "Checks send nothing, and pause, stop and resume cannot be saved, until it can be read. " + cannotReadRemedy(r)
		return r
	}
	r.Remedy = "Checks send nothing, and pause, stop and resume cannot be saved, until it is repaired. Stop the daemon, service or scheduler, then restore control.json from a copy of the state directory. Moving it aside instead makes the loop read as disabled and loses what the record held: a stop or pause (issue it again), a hold for a person, a completion, an open question, a pending transfer and the bbTarget binding, the note and the owner; the next enable, pause or stop writes a new one."
	return r
}

func unreadableState(dir string, err error) unreadableRecord {
	r := classifyRecord(dir, state.FileName, err)
	if !r.damaged() {
		r.Remedy = "Checks fail and send nothing until it can be read. " + cannotReadRemedy(r)
		return r
	}
	r.Remedy = "Checks fail and send nothing until it is repaired. Stop the daemon, service or scheduler, then restore state.json from a copy of the state directory. Moving it aside instead makes the next check start a new one, without the re-prompt and nudge counts, the active target, the record of the last check and send, and the new-thread count, the spacing between created threads and the hold on a thread creation whose outcome is unknown."
	return r
}

func unreadableError(u []unreadableRecord) error {
	if len(u) == 0 {
		return nil
	}
	names := make([]string, len(u))
	for i, r := range u {
		names[i] = r.File
	}
	return fmt.Errorf("unreadable records: %s", strings.Join(names, ", "))
}

// activeBB is the BB settings of the loop's active target, or nil.
func activeBB(cfg *config.Config, target string) *config.BB {
	if target == state.Primary {
		return cfg.Loop.Agent.BB
	}
	if c, ok := currentRoutes(cfg).Find(target); ok {
		return c.Agent.BB
	}
	return nil
}

func printChildMove(w io.Writer, m childMoveStatus) {
	what, later := "handoff", "later checks continue unless the loop is held"
	if m.Transfer {
		what, later = "transfer", "transfer recover continues, as do the loop's checks once it is resumed"
	}
	if !m.Listed {
		fmt.Fprintf(w, "child threads: the %s of %s is to move the left conversation's direct children to the thread that took over; they could not be listed yet (%s)\n", what, when(m.At), later)
		return
	}
	fmt.Fprintf(w, "child threads: %d of the left conversation's direct children moved to the thread that took over at the %s of %s", m.Moved, what, when(m.At))
	if m.Pending > 0 {
		fmt.Fprintf(w, "; %d still to move (%s)", m.Pending, later)
	}
	if m.Failed > 0 {
		fmt.Fprintf(w, "; %d could not be moved after %d attempts each: move them by hand with bb thread update <child> --parent-thread <new thread>", m.Failed, state.MaxChildMoveAttempts)
	}
	if m.Skipped > 0 {
		fmt.Fprintf(w, "; %d left where they were (archived, gone, or beyond the %d moved per %s)", m.Skipped, state.MaxMovedChildren, what)
	}
	fmt.Fprintln(w, ". Only their parent changed; none was messaged, retried or stopped")
}
