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
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/telegram"
	"github.com/looptender/looptender/internal/window"
)

func validate(e env, cfg *config.Config, path string, takeOver ...bool) int {
	if err := checkTransferSources(cfg, false); err != nil {
		return ownershipError(e, err)
	}
	var notOwner, ownerUnread bool
	if err := validateOwner(cfg.Loop.StateDir, len(takeOver) > 0 && takeOver[0]); err != nil {
		if errors.Is(err, os.ErrPermission) {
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
	for _, w := range grokAuthenticateWarnings(cfg) {
		e.errf("warning: %s", w)
	}
	for _, w := range sharedLoopWarnings(cfg, findOtherLoops(cfg)) {
		e.errf("warning: %s", w)
	}
	if fb := cfg.FallbackSet; fb != nil && !l.FollowsStandard() {
		fmt.Fprintf(e.stdout, "ok: %s (%d candidates, min_healthy %d across %s)\n", l.Fallbacks, len(fb.Candidates), fb.Redundancy.MinHealthy, fb.Redundancy.Span)
	}
	if w := sharedLimitWarning(cfg); w != "" {
		e.errf("warning: %s %s", w, sharedLimitFix)
	}
	if l.FollowsStandard() {
		switch fb := cfg.FallbackSet; {
		case cfg.RouteList.Unreadable:
			if cfg.RouteList.ProfileMissing() {
				e.errf("warning: %s", cfg.RouteList.UnreadableText())
			} else {
				e.errf("warning: %s (%s: %s)", config.StandardRoutesUnreadable, cfg.RouteList.Problem, routesProblemText(cfg.RouteList.Problem))
			}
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
	if advice := laneRouteFoldersAdvice(cfg); advice != "" {
		e.errf("warning: %s; to opt out, %s", advice, laneRouteFoldersFix)
	}
	if limits := l.Limits.Configured(); len(limits) > 0 {
		fmt.Fprintf(e.stdout, "bounds: %s\n", strings.Join(limits, ", "))
	} else if l.SendsNothing() {
		fmt.Fprintf(e.stdout, "bounds: %s\n", config.ObservedBoundsNote)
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
	validateMetered(e, cfg)
	if !validateRouteBilling(e, cfg) {
		return exitFailed
	}
	return exitOK
}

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

type daemonKey struct{}

func daemonPassContext(ctx context.Context, monitor *daemoninfo.Server) context.Context {
	started := monitor.StartedAt()
	if started.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, daemonKey{}, supervise.DaemonInfo{StartedAt: started, LastPassAt: monitor.LastPassAt(), LastPassStartedAt: monitor.LastPassStartedAt()})
}

func daemonOf(ctx context.Context) supervise.DaemonInfo {
	d, _ := ctx.Value(daemonKey{}).(supervise.DaemonInfo)
	return d
}

type networkSeenBackKey struct{}

func withNetworkSeenBack(ctx context.Context, at time.Time) context.Context {
	if at.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, networkSeenBackKey{}, at)
}

func networkSeenBackOf(ctx context.Context) time.Time {
	at, _ := ctx.Value(networkSeenBackKey{}).(time.Time)
	return at
}

func tickOptions(e env, cfg *config.Config, dryRun bool) supervise.Options {
	opts := tickOptionsBase(e, cfg, dryRun)
	if read := progressBesideExcept(cfg); read != nil {
		opts.ReadProgress = read
	}
	return opts
}

func tickOptionsBase(e env, cfg *config.Config, dryRun bool) supervise.Options {
	return supervise.Options{Version: version, DryRun: dryRun, Reporter: reporter(e, cfg), Routine: suppliedRoutine(e.ctx),
		RoutineIgnored: e.ctx.Value(routineIgnoredKey{}) != nil, Daemon: daemonOf(e.ctx), NetworkSeenBack: networkSeenBackOf(e.ctx), Executable: checkExecutable(), ExecutableImage: processExecutableImage,
		CommandPrefix: initCommandPrefix(), UsageRead: tickUsageRead, ClaudeLaneUsage: claudeLaneReader{dir: usageWatchAccountsDir, supported: panelQuotaProviderSupported("claude-code"), read: accountClaudeQuotaRead}, RouteUsage: tickRouteUsage, AppVersion: tickAppVersion, UsageReadsOff: tickUsageReadsOff, AccountQuota: tickAccountQuota, AccountReserve: tickAccountReserve, AccountCheck: tickAccountCheck,
		ProviderRestrictionsDir: providerRestrictionsDir(), Notes: configLocationNotes(cfg), SavedHold: overlaySavedHold(cfg), PeerSavedHold: overlayPeerSavedHold, Away: awayStands}
}

func awayStands() bool {
	dir, err := awayDir()
	if err != nil {
		return true
	}
	r, err := away.Current(dir, awayNow().UTC())
	return err != nil || r != nil && r.Active()
}

var processExecutableImage = state.CaptureExecutableImage()

func checkExecutable() string {
	if processExecutableImage == nil {
		return ""
	}
	return processExecutableImage.Path
}

func tickOnce(e env, cfg *config.Config, now time.Time, dryRun, fixedNow bool, leases ...*ownerLease) int {
	if code, stop := guardChangedConfig(e, cfg, dryRun, firstLease(leases)); stop {
		return code
	}
	if !dryRun {
		at := now
		if at.IsZero() {
			at = time.Now()
		}
		settleWait(e, cfg, at)
	}
	if _, archived := archivedNow(cfg.Loop.StateDir); archived && !stopRequested(cfg.Loop.StateDir) {
		e.errf("loop %s is archived; nothing checked", cfg.Loop.Name)
		return exitOK
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("another tick holds the lock; skipping")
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
	defer enterCheckCaller()()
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
	if code, stop := guardSuccessionBeforeTick(e, cfg, dryRun, time.Now()); stop {
		return code
	}
	if !dryRun {
		at := now
		if at.IsZero() {
			at = time.Now()
		}
		settleFixedRequests(e, cfg, at)
	}
	opts := tickOptions(e, cfg, dryRun)
	if fixedNow {
		opts.Now = now
	}
	var gate *firstSessionGate
	if !dryRun {
		gate = newFirstSessionGate(cfg)
		opts.BeforeSend, opts.AfterSend = gate.before, gate.after
	}
	res, err := supervise.Tick(e.ctx, cfg, opts)
	if gate != nil {
		gate.settle(e)
	}
	collectUsageAfterTick(e.ctx, cfg, res, dryRun)
	if !dryRun {
		awayDigestTick(e, cfg)
		awayPermissionTick(e, cfg)
	}
	if res.Recorded && !dryRun {
		clearStartRefused(cfg.Loop.StateDir)
		completeSuccession(e, cfg, time.Now())
	}
	if plain, ok := e.stdout.(*checkLines); ok {
		plain.print(cfg, res, err, time.Now())
	} else {
		out, _ := json.Marshal(res)
		fmt.Fprintln(e.stdout, string(out))
	}
	if !dryRun {
		if unsaved := refreshProgressFile(cfg, res, err, time.Now()); unsaved != nil && progressUnsavedOnce(cfg.Loop.StateDir) {
			e.errf("looptender's record of this loop's progress files could not be saved (%v); a progress file may be out of date, and status may not say why. This is said once", unsaved)
		}
	}
	if err != nil {
		e.errf("tick: %v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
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

func daemon(e env, cfg *config.Config, cfgPath string, dryRun bool, takeOver ...bool) int {
	return daemonAs(e, cfg, cfgPath, dryRun, len(takeOver) > 0 && takeOver[0], "daemon", "")
}

func daemonAs(e env, cfg *config.Config, cfgPath string, dryRun, takeOver bool, mode, expectedStateDir string) int {
	if refuseReplacedStateFolder(e, cfg, mode) {
		if !dryRun {
			guardChangedConfig(e, cfg, false, nil)
		}
		return exitFailed
	}
	if err := checkTransferSources(cfg, false); err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, mode, err)
	}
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

func daemonOwned(e env, cfg *config.Config, cfgPath string, dryRun, takeOver bool, mode, expectedStateDir string, l *lock.Lock, budgetArmed bool) int {
	refusing := mode
	if budgetArmed {
		refusing = modeArmedService
	}
	if !dryRun {
		if err := checkDaemonWritable(cfg); err != nil {
			return unwritableRefused(e, cfg.Loop.StateDir, cfg.Loop.Name, refusing, err)
		}
		if err := checkConfigLocation(e, cfg, refusing); err != nil {
			return configLocationRefused(e, cfg, refusing, err)
		}
	}
	defer enterCheckCaller()()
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

func daemonLoop(e env, cfg *config.Config, cfgPath string, dryRun bool, lease *ownerLease, monitor *daemoninfo.Server, adopter *buildAdopter) (exitCode int) {
	exitCode = exitFailed
	ctx, cancel := context.WithCancel(e.ctx)
	e.ctx = ctx
	defer cancel()
	defer recordLaunchJob(cfg.Loop.StateDir)()
	defer enableDaemonShutdown(monitor, cfg, cfgPath, lease, cancel)()
	ownerMoved := false
	recordRuntimeEvent(e, cfg.Loop.StateDir, "daemon_start", "started", "", dryRun, "succeeded")
	started := state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "started"}
	if j := readLaunchJobRecord(cfg.Loop.StateDir); j != nil {
		started.Extra = map[string]any{"launch": j.Kind}
	}
	state.Append(cfg.Loop.StateDir, started)
	if hostFixedByEnv() {
		state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "host_readings_fixed", Error: hostcheck.FixedMessage})
	}
	clearStartRefused(cfg.Loop.StateDir)
	publishLease(monitor, lease)
	noteClaudeFolder(monitor)
	monitor.SetAdoption(adopter.followMode(cfg))
	adopter.watch(monitor)
	defer func() {
		if _, replaced := replacedStateFolder(cfg, loadConfigRecord(cfg.Path())); replaced {
			return
		}
		stopped := state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "stopped"}
		if s := stopSignal(); s != "" {
			stopped.Extra = map[string]any{"signal": s}
		}
		if ownerMoved {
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
			disk = adopter.diskSeed
		}
		if adopter != nil {
			adopter.disk = disk
		}
	}
	pointers := newRouterPointerWatch()
	stopDone := ""
	var configUnavailableSince *time.Time
	var networkSeenBack time.Time
	for {
		loaded := false
		var record *configRecord
		changed := false
		fresh, err := config.Load(cfgPath)
		if err != nil {
			record, changed = configFileChanged(cfgPath)
		} else {
			record, changed = configChanged(fresh)
		}
		if changed && record.replaced {
			loop, dir, _ := record.state(cfgPath, fresh)
			if dryRun {
				e.errf("%s", record.note())
			} else {
				holdChangedConfig(e, record, cfgPath, loop, dir, nil)
			}
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		if changed {
			monitor.Update("checking", nil)
		} else if err != nil {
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
		sig := waitSignature(cfg.Loop.StateDir)
		monitor.Update("checking", nil)
		if !dryRun {
			pointers.check(e)
		}
		pass := e
		pass.ctx = withNetworkSeenBack(daemonPassContext(e.ctx, monitor), networkSeenBack)
		networkSeenBack = time.Time{}
		stop := stopRequested(cfg.Loop.StateDir)
		var code int
		if changed && dryRun {
			e.errf("%s", record.note())
			code = exitSkipped
		} else if changed {
			loop, dir, _ := record.state(cfgPath, fresh)
			held := lease
			if dir == "" {
				loop, dir = cfg.Loop.Name, cfg.Loop.StateDir
			} else if !samePath(dir, cfg.Loop.StateDir) {
				held = nil
			}
			code = holdChangedConfig(pass, record, cfgPath, loop, dir, held)
			if _, own := configChanged(cfg); stop && sig != stopDone && !own {
				code = stopFromLastConfig(pass, cfg, lease, true)
			}
		} else if stop && sig != stopDone && !dryRun && cfg.SourcesUnavailable() {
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
				stopDone = sig
			}
		}
		if a, archived := archivedNow(cfg.Loop.StateDir); archived && !(stop && sig != stopDone) {
			e.errf("loop %s is archived (since %s); this daemon checks nothing more and exits. `looptender unarchive -c %s` lists it normally again and resumes nothing.", cfg.Loop.Name, a.At.UTC().Format(time.RFC3339), shellQuote(cfgPath))
			_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "archived"})
			return exitOK
		}
		if changed {
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		var reportDeferred bool
		configUnavailableSince, reportDeferred = updateDaemonConfigurationDeferred(pass, cfg, loaded, dryRun, lease, configUnavailableSince)
		monitor.SetConfigUnavailable(configUnavailableSince)
		if reportDeferred {
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		if code == exitSkipped && stop && sig != stopDone {
			monitor.Update("waiting", nil)
			if !sleepContext(e.ctx, cfg.Loop.Daemon.ControlPoll.Duration) {
				return exitOK
			}
			continue
		}
		disk.check(e, cfg)
		adopter.atSafePoint(e.ctx, cfg, lease)
		monitor.SetAdoption(adopter.followMode(cfg))
		next, back := waitForNextCheck(e.ctx, cfg, sig, monitor, lease)
		if !next {
			return exitOK
		}
		networkSeenBack = back
	}
}

func stopRequested(stateDir string) bool {
	f, err := control.Load(stateDir)
	return err == nil && f.Stop
}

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

func waitForNext(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, leases ...*ownerLease) bool {
	next, _ := waitForNextCheck(ctx, cfg, sig, monitor, leases...)
	return next
}

func waitForNextCheck(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, leases ...*ownerLease) (bool, time.Time) {
	return waitForNextSeeingNetwork(ctx, cfg, sig, monitor, func(ctx context.Context) bool {
		return pollWake(ctx, cfg, leases...)
	}, leases...)
}

func waitForNextWithPoll(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, poll func(context.Context) bool) bool {
	next, _ := waitForNextSeeingNetwork(ctx, cfg, sig, monitor, poll)
	return next
}

func waitForNextSeeingNetwork(ctx context.Context, cfg *config.Config, sig string, monitor *daemoninfo.Server, poll func(context.Context) bool, leases ...*ownerLease) (bool, time.Time) {
	if waitSignature(cfg.Loop.StateDir) != sig {
		monitor.Update("waiting", nil)
		return ctx.Err() == nil, time.Time{}
	}
	plan := planWait(cfg, time.Now())
	monitor.Update("waiting", &plan.deadline)
	hints := newDaemonWakeHintPoller(cfg.Loop.StateDir, daemonWakeHintWarn)
	t := time.NewTicker(cfg.Loop.Daemon.ControlPoll.Duration)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, time.Time{}
		case now := <-t.C:
			if ctx.Err() != nil {
				return false, time.Time{}
			}
			if now.After(plan.deadline) || waitSignature(cfg.Loop.StateDir) != sig {
				return true, time.Time{}
			}
			if hints.check(now) {
				return ctx.Err() == nil, time.Time{}
			}
			if plan.online != nil && !now.Before(plan.nextNetwork) {
				plan.nextNetwork = now.Add(plan.networkEvery)
				if networkBack(ctx, cfg, plan.online) {
					return ctx.Err() == nil, time.Now().UTC()
				}
			}
			if plan.turn != nil && !now.Before(plan.nextTurn) {
				plan.nextTurn = now.Add(plan.turn.Every)
				if pollTurnEnd(ctx, cfg, plan.turn, leases...) {
					return ctx.Err() == nil, time.Time{}
				}
			}
			if poll(ctx) || waitSignature(cfg.Loop.StateDir) != sig {
				return ctx.Err() == nil, time.Time{}
			}
		}
	}
}

var networkRecheck = time.Minute

var connectivity = supervise.Connectivity

type waitPlan struct {
	deadline, nextNetwork, nextTurn time.Time
	networkEvery                    time.Duration
	online                          func(context.Context) bool
	turn                            *supervise.TurnPoll
}

func planWait(cfg *config.Config, now time.Time) waitPlan {
	p := waitPlan{deadline: now.Add(cfg.Loop.Daemon.Interval.Duration)}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return p
	}
	if r := st.LimitResetsAt; r.After(now) && r.Before(p.deadline) {
		p.deadline = r
	}
	if p.turn = supervise.NewTurnPoll(cfg, st); p.turn != nil {
		p.nextTurn = now.Add(p.turn.Every)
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

func pollWake(ctx context.Context, cfg *config.Config, leases ...*ownerLease) bool {
	return pollAsOwner(cfg, leases, func() bool {
		ctx, cancel := context.WithTimeout(ctx, cfg.Loop.Daemon.ControlPoll.Duration)
		defer cancel()
		return supervise.PollWake(ctx, cfg, nil)
	})
}

func pollTurnEnd(ctx context.Context, cfg *config.Config, turn *supervise.TurnPoll, leases ...*ownerLease) bool {
	return pollAsOwner(cfg, leases, func() bool { return turn.Ended(ctx, cfg, nil) })
}

func pollAsOwner(cfg *config.Config, leases []*ownerLease, poll func() bool) bool {
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	defer l.Release()
	if err := checkSupervision(cfg.Loop.StateDir, firstLease(leases)); err != nil {
		return len(leases) > 0
	}
	if checkTransferSources(cfg, false) != nil {
		return false
	}
	return poll()
}

func waitSignature(stateDir string) string {
	return controlSignature(stateDir) + reply.Signature(stateDir) + claim.Signature(claim.Dir(stateDir))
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

func archiveSignature(stateDir string) string {
	info, err := snapshot.LstatRecord(filepath.Join(stateDir, control.ArchiveFileName))
	if err != nil {
		return ""
	}
	return fmt.Sprintf(":archive:%d:%d", info.ModTime().UnixNano(), info.Size())
}

type statusOut struct {
	holdStep                 string
	ProgressBeside           *progressBesideView        `json:"progressBeside,omitempty"`
	ConfigNotLoaded          bool                       `json:"configNotLoaded,omitempty"`
	NetworkSeenDownAt        *time.Time                 `json:"networkSeenDownAt,omitempty"`
	CoordinatorStart         *coordinatorStart          `json:"coordinatorStart,omitempty"`
	Replies                  *replyStatus               `json:"replies,omitempty"`
	Claims                   []claimView                `json:"claims,omitempty"`
	Delivery                 *deliveryView              `json:"delivery,omitempty"`
	Assignments              control.AssignmentSummary  `json:"assignments"`
	MigrationReview          *control.MigrationSummary  `json:"migrationReview,omitempty"`
	MigrationReviewError     string                     `json:"migrationReviewError,omitempty"`
	NoProgress               noProgressView             `json:"noProgress"`
	UsageBurn                *usageBurnView             `json:"usageBurn,omitempty"`
	UsageWatch               *usageWatchView            `json:"usageWatch,omitempty"`
	LaunchJob                *launchJob                 `json:"launchJob,omitempty"`
	ModelStep                *modelStepView             `json:"modelStep,omitempty"`
	ModelSwitch              *modelSwitchView           `json:"modelSwitch,omitempty"`
	SharedWith               []string                   `json:"sharedWith,omitempty"`
	ConfigLocation           []string                   `json:"configLocation,omitempty"`
	AccountShare             *accountShareStatus        `json:"accountShare,omitempty"`
	SessionClaim             string                     `json:"sessionClaim,omitempty"`
	PromptSend               promptSendStatus           `json:"promptSend"`
	WakePolicy               *wakePolicyStatus          `json:"wakePolicy,omitempty"`
	LimitWait                limitWaitStatus            `json:"limitWait"`
	UsageLimit               *usageLimitStatus          `json:"usageLimit,omitempty"`
	UsageLimitRecord         string                     `json:"usageLimitRecord,omitempty"`
	OtherUsageLimits         []otherUsageLimit          `json:"otherUsageLimits,omitempty"`
	RouteAccount             *observedAccount           `json:"routeAccount,omitempty"`
	TurnRetry                turnRetryStatus            `json:"turnRetry"`
	ContextWindow            contextStatus              `json:"contextWindow"`
	ContextWindowReset       contextWindowWould         `json:"contextWindowReset"`
	ContextHandoff           *contextHandoff            `json:"contextHandoff,omitempty"`
	TurnUsage                turnUsageStatus            `json:"turnUsage"`
	UsageLedger              *usageLedgerStatus         `json:"usageLedger,omitempty"`
	ProbeHistory             *probeHistoryStatus        `json:"probeHistory,omitempty"`
	UnrecognizedShapes       *unrecognizedShapesStatus  `json:"unrecognizedShapes,omitempty"`
	UnknownErrors            *unknownErrorsStatus       `json:"unknownErrors,omitempty"`
	AppFormat                *appFormatStatus           `json:"appFormat,omitempty"`
	UsageMeasurement         usageMeasurement           `json:"usageMeasurement"`
	Savings                  savingsStatus              `json:"savings"`
	IdleSpacing              idleSpacingStatus          `json:"idleSpacing"`
	EarlyChecks              *earlyChecksStatus         `json:"earlyChecks,omitempty"`
	WakeCache                *wakeCacheStatus           `json:"wakeCache,omitempty"`
	LaneUse                  *laneUseStatus             `json:"laneUse,omitempty"`
	LaneModels               *laneModelsStatus          `json:"laneModels,omitempty"`
	UnknownNativeLaneStarts  []string                   `json:"unknownNativeLaneStarts,omitempty"`
	LaneMoves                *laneMovesStatus           `json:"laneMoves,omitempty"`
	LaneNotices              *laneNoticesStatus         `json:"laneNotifications,omitempty"`
	ModelPolicy              *modelPolicyStatus         `json:"modelPolicy,omitempty"`
	Refusals                 refusalStatus              `json:"refusals"`
	UnknownError             *unknownErrorStatus        `json:"unknownError,omitempty"`
	Lanes                    lanesStatus                `json:"laneRecovery"`
	ChildErrorReport         childReportStatus          `json:"childErrorReport"`
	NewThreads               newThreadStatus            `json:"newThreads"`
	ChildMove                *childMoveStatus           `json:"childMove,omitempty"`
	Successors               *successorStatus           `json:"childSuccessors,omitempty"`
	SuccessorPlans           []successorPlan            `json:"successorPlans,omitempty"`
	Goal                     *control.GoalSummary       `json:"goal,omitempty"`
	GoalError                string                     `json:"goalError,omitempty"`
	CompletionGoalComparison string                     `json:"completionGoalComparison,omitempty"`
	Notifications            report.DeliveryStatus      `json:"notifications"`
	TelegramNotices          *telegram.NoticeState      `json:"telegramNotices,omitempty"`
	ProgressAllowance        *progressAllowanceStatus   `json:"progressAllowance,omitempty"`
	SendAllowance            *sendAllowanceStatus       `json:"sendAllowance,omitempty"`
	SendRecord               string                     `json:"sendRecord,omitempty"`
	Loop                     string                     `json:"loop"`
	Device                   string                     `json:"device,omitempty"`
	Primary                  string                     `json:"primary"`
	Target                   string                     `json:"target"`
	Control                  control.File               `json:"control"`
	ControlState             string                     `json:"controlState"`
	Archived                 *archiveView               `json:"archived,omitempty"`
	Wait                     *waitView                  `json:"wait,omitempty"`
	Withdrawn                *withdrawnView             `json:"withdrawn,omitempty"`
	AwaitRequest             *awaitRequestView          `json:"awaitRequest,omitempty"`
	CompletionRequest        *awaitRequestView          `json:"completionRequest,omitempty"`
	RequestFolder            *requestFolderView         `json:"requestFolder,omitempty"`
	ArchiveLapsed            *archiveView               `json:"archiveLapsed,omitempty"`
	Naming                   loopNaming                 `json:"naming"`
	ContinuedFrom            *continuedFromView         `json:"continuedFrom,omitempty"`
	Lineage                  []lineageStep              `json:"lineage,omitempty"`
	SuccessorThread          *successorThreadView       `json:"successorThread,omitempty"`
	DecisionsRecord          *decisionsRecordView       `json:"decisionsRecord,omitempty"`
	SharedRulesRecord        *decisionsRecordView       `json:"sharedRulesRecord,omitempty"`
	ReviewLevel              *reviewLevelView           `json:"reviewLevel,omitempty"`
	FeedbackRecords          *decisionsRecordView       `json:"feedbackRecords,omitempty"`
	MemoryDir                *memoryDirView             `json:"memoryDir,omitempty"`
	Unreadable               []unreadableRecord         `json:"unreadable,omitempty"`
	Deadline                 string                     `json:"deadline,omitempty"`
	DeadlineReached          bool                       `json:"deadlineReached"`
	WorkBounds               workBoundsStatus           `json:"workBounds"`
	TickBudget               tickBudgetStatus           `json:"tickBudget"`
	TakeoverBriefs           takeoverBriefsStatus       `json:"takeoverBriefs"`
	Window                   string                     `json:"window"`
	InWindow                 bool                       `json:"inWindow"`
	State                    state.File                 `json:"state"`
	Redundancy               *health.Summary            `json:"redundancy,omitempty"`
	Usage                    []usageView                `json:"usage"`
	Timing                   *config.TimingSummary      `json:"timing,omitempty"`
	TimingWould              *timingWould               `json:"timingWould,omitempty"`
	TimingChanges            []timingChangeView         `json:"timingChanges,omitempty"`
	Routes                   *supervise.RouteNote       `json:"routes,omitempty"`
	SharedLimit              string                     `json:"sharedLimit,omitempty"`
	BillingLeftOut           []skippedRoute             `json:"billingLeftOut,omitempty"`
	FirstRouteBilling        *firstRouteBilling         `json:"firstRouteBilling,omitempty"`
	RouteBilling             []routeBasis               `json:"routeBilling"`
	Metered                  *meteredStatus             `json:"metered,omitempty"`
	StateDir                 string                     `json:"stateDir"`
	Version                  string                     `json:"version"`
	PrimaryAgent             agentRef                   `json:"primaryAgent"`
	TargetAgent              agentRef                   `json:"targetAgent"`
	TargetConfigured         bool                       `json:"targetConfigured"`
	TaskSource               string                     `json:"taskSource"`
	TaskFile                 string                     `json:"taskFile,omitempty"`
	Runtime                  runtimeStatus              `json:"runtime"`
	Moved                    *movedStatus               `json:"moved,omitempty"`
	Schedule                 scheduleStatus             `json:"schedule"`
	TargetSession            *sessionStatus             `json:"targetSession,omitempty"`
	SessionpipeWake          *sessionpipeWakeStatus     `json:"sessionpipeWake,omitempty"`
	CarryOn                  *carryOnStep               `json:"carryOn,omitempty"`
	Daemon                   daemonStatus               `json:"daemon"`
	BuildAdoption            *buildAdoptionStatus       `json:"buildAdoption,omitempty"`
	BuildFreshness           *buildFreshness            `json:"buildFreshness,omitempty"`
	SupervisorStartRefused   *startRefusal              `json:"supervisorStartRefused,omitempty"`
	ErrorEvidence            *evidence.Detail           `json:"errorEvidence,omitempty"`
	ProviderRestriction      *providerRestrictionStatus `json:"providerRestriction,omitempty"`
	AccountHold              *accountHoldStatus         `json:"accountHold,omitempty"`
	AgentPending             *agentPendingOut           `json:"agentPending,omitempty"`
	QuietLoop                *quietLoopOut              `json:"quietLoop,omitempty"`
	GitProgress              *state.ProgressUnavailable `json:"gitProgress,omitempty"`
	UnreadWorktrees          []unreadWorktreeOut        `json:"unreadWorktrees,omitempty"`
	AgentReach               []agentReachProblem        `json:"agentReach,omitempty"`
	DiskSpace                diskSpaceStatus            `json:"diskSpace"`
	Host                     *hostStatus                `json:"host,omitempty"`
	Admission                *state.Deferral            `json:"admission,omitempty"`
	Builds                   string                     `json:"builds"`
	FollowsInstalls          string                     `json:"followsInstalls"`
	followsText              string

	controlUnreadable, stateUnreadable bool
	journalMissing                     bool
	lastCheckCause                     string
}

var stateFields = []string{"state", "errorEvidence", "targetAgent", "targetSession", "newThreads", "redundancy", "promptSend",
	"limitWait", "turnRetry", "contextWindow", "contextWindowReset", "contextHandoff", "turnUsage", "savings", "refusals", "laneRecovery", "childErrorReport", "takeoverBriefs", "moved"}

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

type childMoveStatus struct {
	At       time.Time `json:"at"`
	Moved    int       `json:"moved"`
	Pending  int       `json:"pending"`
	Failed   int       `json:"failed"`
	Skipped  int       `json:"skipped"`
	Working  int       `json:"workingLeft,omitempty"`
	Listed   bool      `json:"listed"`
	Done     bool      `json:"done"`
	Transfer bool      `json:"transfer,omitempty"`
}

type successorStatus struct {
	Replaced      int  `json:"replaced"`
	Created       int  `json:"lifetimeCreated"`
	Max           int  `json:"lifetimeMax"`
	Pending       bool `json:"pending"`
	SkippedRun    int  `json:"skippedPerRun,omitempty"`
	SkippedLife   int  `json:"skippedLifetime,omitempty"`
	Uninspectable int  `json:"uninspectable,omitempty"`
}

type newThreadStatus struct {
	Created       int        `json:"created"`
	Max           int        `json:"max"`
	Pending       bool       `json:"pending"`
	ByPersonMove  int        `json:"byPersonMove,omitempty"`
	PersonMax     int        `json:"personMax,omitempty"`
	PersonBad     bool       `json:"personCountUnreadable,omitempty"`
	Active        *time.Time `json:"activeCreatedAt,omitempty"`
	NextAllowedAt *time.Time `json:"nextAllowedAt,omitempty"`
}

type takeoverBriefsStatus struct {
	Cap                int      `json:"cap"`
	Capped             []string `json:"capped"`
	SwitchBackRejected int      `json:"switchBackRejected"`
	SwitchBackStopped  bool     `json:"switchBackStopped"`
}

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

type progressAllowanceStatus struct {
	Held            time.Duration         `json:"heldNs,omitempty"`
	Timeout         string                `json:"timeout"`
	ChangedAt       *time.Time            `json:"changedAt,omitempty"`
	ObservedAt      *time.Time            `json:"observedAt,omitempty"`
	Due             bool                  `json:"due"`
	Error           string                `json:"error,omitempty"`
	BaselinePending bool                  `json:"baselinePending,omitempty"`
	Lanes           bool                  `json:"lanes,omitempty"`
	ChangedBy       string                `json:"changedBy,omitempty"`
	LaneExtensions  *laneExtensionsStatus `json:"laneExtensions,omitempty"`
	GitChangedAt    *time.Time            `json:"gitChangedAt,omitempty"`
	ExtendedUntil   *time.Time            `json:"extendedUntil,omitempty"`
}

type laneExtensionsStatus struct {
	Used int `json:"used"`
	Max  int `json:"max"`
}

var usageLimitRecordProblem = state.UsageLimitFileName + " cannot be read, so whether a route is at a usage limit is unknown and no lane starts; checks and sends go on. Move " + snapshot.FileWords("the file", state.UsageLimitFileName) + " out of the state directory; the next check that finds a limit records it again"

const sendRecordProblem = "sends.json cannot be read, so no check sends anything; restore it from a copy. Deleting it loses the record of sends not yet counted, which may then be repeated, and resets the count against loop.limits.max_sends"

type sendAllowanceStatus struct {
	Max       int64             `json:"max"`
	Used      *int64            `json:"used,omitempty"`
	Remaining *int64            `json:"remaining,omitempty"`
	Reached   bool              `json:"reached"`
	Reserve   int64             `json:"reserve"`
	Holding   bool              `json:"holdingIdleWakes,omitempty"`
	Window    *sendWindowStatus `json:"window,omitempty"`
	Error     string            `json:"error,omitempty"`
}

type sendWindowStatus struct {
	Number   int64      `json:"number"`
	Cause    string     `json:"cause,omitempty"`
	OpenedAt *time.Time `json:"openedAt,omitempty"`
	Lifetime *int64     `json:"lifetime,omitempty"`
	Error    string     `json:"error,omitempty"`
}

type agentRef struct {
	Group    string                 `json:"group,omitempty"`
	Adapter  string                 `json:"adapter"`
	Provider string                 `json:"provider,omitempty"`
	BBThread string                 `json:"bbThread,omitempty"`
	Workdir  string                 `json:"workdir,omitempty"`
	Model    string                 `json:"model,omitempty"`
	Session  string                 `json:"session,omitempty"`
	Observed bool                   `json:"observed,omitempty"`
	Wakes    bool                   `json:"wakes,omitempty"`
	Account  *accounts.RouteAccount `json:"account,omitempty"`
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
	case a.ACP != nil:
		r.Workdir = a.ACP.Workdir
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
	out.ConfigLocation = locateConfig(cfg).warnings()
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
	out.Device = deviceName()
	out.ConfigNotLoaded = !cfg.IsLoaded()
	out.ProgressBeside = progressBesideStatus(cfg)
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return code
	}
	w := e.stdout
	out.holdStep = statusHoldStep(cfg, st, ctl)
	printStatusSummary(w, out, st)
	fmt.Fprintf(w, "loop:      %s\n", out.Loop)
	printDevice(w, "device:    %s\n", out.Device)
	for _, s := range out.SharedWith {
		fmt.Fprintf(w, "shared:    %s\n", s)
	}
	for _, s := range out.ConfigLocation {
		fmt.Fprintf(w, "config:    warning: %s\n", s)
	}
	if out.ConfigNotLoaded {
		fmt.Fprintf(w, "control:   %s\n", out.ControlState)
		if ctl.Note != "" {
			fmt.Fprintf(w, "note:      %s\n", ctl.Note)
		}
		fmt.Fprintf(w, "state dir: %s\n", out.StateDir)
		fmt.Fprintln(w, "not shown: the routes, limits and other settings, because the configuration cannot be loaded")
		return code
	}
	if out.SessionClaim != "" {
		fmt.Fprintf(w, "session:   %s\n", out.SessionClaim)
	}
	if out.ProgressBeside != nil {
		fmt.Fprintf(w, "progress:  %s\n", out.ProgressBeside.line())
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
		if out.PromptSend.Last == nil && out.PrimaryAgent.Observed && !out.PrimaryAgent.Wakes {
			fmt.Fprintln(w, "last automatic prompt: none; an observed session is sent nothing")
		} else {
			printPromptSend(w, out.PromptSend)
		}
	}
	printReplies(w, out.Replies)
	printClaims(w, out.Claims)
	printWakePolicy(w, out.WakePolicy)
	if policy := cfg.Loop.PRBacklog; policy != nil && st.PRBacklog.Valid(policy.Policy(), now) {
		c := st.PRBacklog
		if c.CountOnly != nil {
			fmt.Fprintf(w, "PR backlog at %s: %d open, details unavailable (%s)\n", when(c.AttemptedAt), *c.CountOnly, c.Failure)
		} else if c.Failure != "" {
			fmt.Fprintf(w, "PR backlog at %s: count unknown (%s)\n", when(c.AttemptedAt), c.Failure)
		}
	}
	if n := out.NewThreads; !out.stateUnreadable && (n.Created > 0 || n.Pending || n.ByPersonMove > 0 || n.PersonBad) {
		fmt.Fprintf(w, "new threads: keepgoing has used %d of at most %d BB thread creation(s) for handoffs", n.Created, n.Max)
		if n.PersonBad {
			fmt.Fprint(w, "; the count of threads started by a person's move cannot be read, so moves that start a new BB thread are refused until a person renews it in Studio")
		} else if n.ByPersonMove > 0 {
			fmt.Fprintf(w, "; %d of at most %d started by a person's move, counted apart from that limit and renewed only by a person in Studio", n.ByPersonMove, n.PersonMax)
		}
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
	printLaneNotices(w, out.LaneNotices)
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
	if out.UsageLimitRecord != "" {
		fmt.Fprintf(w, "usage limit: %s\n", out.UsageLimitRecord)
	}
	for _, o := range out.OtherUsageLimits {
		fmt.Fprintf(w, "usage limit on another route: %s, resets %s; no lane starts on it before then\n", o.Target, o.ResetsAt.Format(time.RFC3339))
	}
	if !out.stateUnreadable {
		printLimitWait(w, out.LimitWait)
		printUsageLimit(w, out.UsageLimit, now)
		printRouteAccount(w, out.RouteAccount, now)
		printIdleSpacing(w, out.IdleSpacing, now)
		printEarlyChecks(w, out.EarlyChecks)
		printWakeCache(w, out.WakeCache)
	}
	fmt.Fprintf(w, "progress flag: %s\n", noProgressText(out.NoProgress, loopHeld(out.Control, out.controlUnreadable)))
	printUsageWatch(w, out.UsageWatch)
	printModelStep(w, out.ModelStep)
	printModelSwitch(w, out.ModelSwitch)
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
		printUsageLedger(w, out.UsageLedger)
		printProbeHistory(w, out.ProbeHistory)
		printUnrecognizedShapes(w, out.UnrecognizedShapes)
		printUnknownErrors(w, out.UnknownErrors)
		printAppFormat(w, out.AppFormat)
		printSavings(w, out.Savings)
		printUsageMeasurement(w, out.UsageMeasurement)
	}
	if out.Refusals.Text != "" && !out.stateUnreadable {
		fmt.Fprintf(w, "refusals:  %s\n", out.Refusals.Text)
	}
	if out.Refusals.Question != "" {
		fmt.Fprintf(w, "question:  %s\n", out.Refusals.Question)
	}
	if pr := out.ProviderRestriction; pr != nil {
		if pr.Unreadable {
			fmt.Fprintf(w, "provider:  restriction record unreadable (%s)\n", pr.Error)
		} else if pr.Active {
			fmt.Fprintf(w, "provider:  %s restricted since %s%s (held for a person; clear with looptender accounts clear-restriction --provider %s%s)\n", pr.Provider, pr.RecordedAt.UTC().Format(time.RFC3339), pr.onAccount(), pr.Provider, pr.narrowHint())
		}
	}
	printAccountHold(w, out.AccountHold)
	if !out.stateUnreadable {
		printLanes(w, out.Lanes)
		printLaneModels(w, out.LaneModels)
		printLaneMoves(w, out.LaneMoves)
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
	fmt.Fprintln(w, targetMoves(st))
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
		if s.Turn != "" {
			fmt.Fprintf(w, "turn now:  %s (read from the runner's turn lock, not the last check)\n", openTurnText(s.Turn))
		}
		if s.PersonOpen {
			fmt.Fprintln(w, "opened:    a person has this session open; the loop is paused until they hand it back (looptender open --hand-back)")
		}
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
	if r := out.AwaitRequest; r != nil {
		fmt.Fprintf(w, "request:   %s\n", r.Text)
	}
	if r := out.CompletionRequest; r != nil {
		fmt.Fprintf(w, "completion request: %s\n", r.Text)
	}
	if r := out.RequestFolder; r != nil && out.Archived == nil {
		fmt.Fprintf(w, "request folder: %s\n", r.Text)
	}
	if r := ctl.SelfResumed; r != nil {
		fmt.Fprintf(w, "self-resumed: %s\n", selfResumeText(*r))
	}
	if h := ctl.AwaitingOrigin; h != nil && ctl.AwaitingUser && ctl.Ownership != nil && h.Thread == ctl.Ownership.ThreadID && h.Generation == ctl.Ownership.Generation {
		fmt.Fprintf(w, "hold origin: %s by %s at owner generation %d; the owning thread may clear it with looptender resume\n", strings.ReplaceAll(h.Kind, "_", " "), h.Thread, h.Generation)
	}
	if s := out.CoordinatorStart; s != nil && out.Archived == nil {
		fmt.Fprintf(w, "start:     %s\n", s.Text)
	}
	if out.UnknownError != nil && ctl.AwaitingUser {
		for _, line := range out.UnknownError.lines(shellQuote(cfg.Path())) {
			fmt.Fprintf(w, "question:  %s\n", line)
		}
	}
	if line := awaitHoldLine(ctl, out.Wait != nil, out.Archived != nil, cfg.Path(), awaitHeldFor(cfg.Loop.StateDir, ctl, now)); line != "" {
		fmt.Fprintln(w, line)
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
		if a.ContinuedIn.DisplayName != "" {
			line = "continued in: " + a.ContinuedIn.DisplayName + " (loop " + a.ContinuedIn.Loop + ")"
		}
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
	if n := out.TelegramNotices; n != nil {
		fmt.Fprintln(w, telegramNoticesLine(*n))
	} else if why, refused := telegramLoopRefused(cfg); refused {
		fmt.Fprintf(w, "telegram:  %s %s\n", why, telegramSetupFix)
	}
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
	} else if len(out.WorkBounds.Limits) == 0 {
		fmt.Fprintf(w, "bounds:    %s\n", config.ObservedBoundsNote)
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
			if a.Holding {
				fmt.Fprintf(w, "           holding back idle wakes after no commit or tracked-file change was seen (files Git does not track yet are not counted): the last %d sends are kept for useful wakes\n", a.Reserve)
			}
			if line := sendWindowLine(a); line != "" {
				fmt.Fprintf(w, "           %s\n", line)
			}
		}
	}
	if a := out.ProgressAllowance; a != nil {
		switch {
		case a.Error != "":
			fmt.Fprintf(w, "progress:  unavailable (%s)\n", a.Error)
		case a.BaselinePending:
			fmt.Fprintf(w, "progress:  %s timeout; awaiting first verified baseline\n", a.Timeout)
		default:
			if a.Lanes {
				fmt.Fprintf(w, "progress:  %s timeout; %s; %s (due: %t; next tick rechecks Git and lanes)\n", a.Timeout, laneProgressWords(a), laneExtensionsWords(a.LaneExtensions), a.Due)
			} else {
				fmt.Fprintf(w, "progress:  %s timeout; last verified change %s (due: %t; next tick rechecks Git)\n", a.Timeout, a.ChangedAt.Format(time.RFC3339), a.Due)
			}
			if a.Held > 0 {
				fmt.Fprintf(w, "           excluded %s paused or awaiting a person, or from before a person's Resume renewed the limit\n", a.Held.Round(time.Second))
			}
			if a.Due {
				fmt.Fprintf(w, "           %s\n", progressRenewal(runtime.GOOS, dockLimitDuration(a.Timeout)).status)
			}
		}
	}
	if out.Deadline != "" {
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
		if p := out.AgentPending; p != nil {
			fmt.Fprintf(w, "pending:   %s\n", p.line())
		}
		if q := out.QuietLoop; q != nil {
			fmt.Fprintf(w, "no finished turn: %s\n", q.line())
		}
		if line := errorEvidenceLine(out.ErrorEvidence); c.ObservedState == string(decide.Error) && line != "" {
			fmt.Fprintf(w, "error evidence: %s\n", line)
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
			if out.LaneMoves != nil && out.LaneMoves.On {
				does = strings.Replace(does, "does not retry or message them", "does not otherwise retry or message them", 1)
				does = strings.Replace(does, "does not message them", "does not otherwise message them", 1)
				does += "; a lane at a usage limit may be moved and told to continue (see lanes at a limit above)"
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
		if held := loopHeld(ctl, out.controlUnreadable); held != "" {
			seen := st.NetworkDownSince
			if out.NetworkSeenDownAt != nil {
				seen = *out.NetworkSeenDownAt
			}
			fmt.Fprintf(w, "network:   down as of %s, the last check that looked (failing since %s; %s). This loop is %s, so its checks make no connectivity check: the line is cleared when the daemon sees the network back, or by the first check after the loop runs again\n",
				seen.Format(time.RFC3339), st.NetworkDownSince.Format(time.RFC3339), reported, held)
		} else {
			fmt.Fprintf(w, "network:   down at the last connectivity check, failing since %s (%s); work that needs the network waits\n", st.NetworkDownSince.Format(time.RFC3339), reported)
		}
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
	if out.LaneUse != nil {
		fmt.Fprintln(w, out.LaneUse.line())
	}
	if line := lanesStatusLine(cfg.Loop.StateDir); line != "" {
		fmt.Fprintln(w, line)
		writeNativeMoveStatus(w, cfg)
	}
	if line := messagesStatusLine(cfg.Loop.StateDir); line != "" {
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
			fmt.Fprintf(w, "git:       could not verify progress at the last check: %s. %s.\n", g.Text, g.Fix)
		}
		for _, u := range out.UnreadWorktrees {
			fmt.Fprintf(w, "git:       %s\n", u.line())
		}
		for _, p := range out.AgentReach {
			fmt.Fprintf(w, "sandbox:   %s. %s.\n", p.Text, p.Fix)
		}
		fmt.Fprintf(w, "progress:  %s\n", when(st.LastProgressAt))
		lastSent := st.LastSentAt
		if lastSent.IsZero() && st.LastHeldNudgeAt.IsZero() {
			lastSent = st.LastSendAttemptAt
		}
		fmt.Fprintf(w, "last send attempt: %s\n", when(lastSent))
	}
	if st.QueueDeferrals > 0 {
		fmt.Fprintf(w, "last nudge skipped: %s (input was queued, %d of %d nudge intervals skipped)\n", when(st.LastQueueDeferral), st.QueueDeferrals, st.Nudges)
	}
	if st.HeldNudges > 0 {
		fmt.Fprintf(w, "last nudge held back: %s (the turn looked hung; %d of %d nudges held back, not sent)\n", when(st.LastHeldNudgeAt), st.HeldNudges, st.Nudges)
	}
	if st.Reprompts > 0 {
		fmt.Fprintf(w, "reprompts: %d in this error episode (last %s); not a total: the count starts over when the session is seen idle, or active with Git progress\n", st.Reprompts, when(st.LastRepromptAt))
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
			fmt.Fprintf(w, "  %s\n", r.UnreadableText())
		}
		if r.CurrentNotInList {
			fmt.Fprintln(w, "  the current route is no longer in the list; the loop stays on it until the ordinary rules move it")
		}
	}
	for _, s := range out.BillingLeftOut {
		fmt.Fprintf(w, "left out: %s, %s\n", s.ID, s.Reason)
	}
	if b := out.FirstRouteBilling; b != nil {
		fmt.Fprintf(w, "first route billing: %s; it stays the first route", b.Reason)
		if !b.Probed {
			fmt.Fprint(w, ", it is not probed and work does not switch back to it")
		}
		fmt.Fprintln(w, "; run looptender validate")
	}
	printRouteBases(w, out.RouteBilling)
	printMeteredStatus(w, out.Metered)
	if r := out.Redundancy; r != nil {
		verdict := "handoffs allowed"
		if !r.Meets {
			verdict = "handoffs refused"
		}
		fmt.Fprintf(w, "fallbacks: %d healthy, %d distinct by %s, need %d: %s\n", len(r.Healthy), r.Distinct, r.Span, r.Min, verdict)
	}
	if out.SharedLimit != "" {
		fmt.Fprintf(w, "shared limit: %s\n", out.SharedLimit)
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

func readStatus(ctx context.Context, cfg *config.Config, now time.Time, staleAfter time.Duration, query clientDaemonQuery) (statusOut, error) {
	return readStatusWithOptions(ctx, cfg, now, staleAfter, query, statusReadOptions{})
}

type statusReadOptions struct {
	skipDelivery   bool
	deliveryReader func(*config.Config, time.Time) *deliveryView
}

func readStatusWithOptions(ctx context.Context, cfg *config.Config, now time.Time, staleAfter time.Duration, query clientDaemonQuery, options statusReadOptions) (statusOut, error) {
	l := cfg.Loop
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
	if !out.controlUnreadable {
		out.CoordinatorStart = coordinatorStartOf(l.Name, l.StateDir, ctl, now)
	}
	if out.State.LaneStop != nil {
		c := out.State.LaneStop.Counts()
		out.State.LaneStop = &c
	}
	var graph *rungraph.Graph
	if g, availability := rungraph.Load(l.StateDir); availability == rungraph.Available {
		graph = &g
	}
	var journal *incident.Journal
	if j, present, err := incident.LoadWithPresence(l.StateDir); err == nil {
		journal = &j
		out.journalMissing = !present
		out.lastCheckCause = lastCheckCause(j, st.LastCheck)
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
	if !out.controlUnreadable && !out.stateUnreadable {
		out.CarryOn = carryOnOf(cfg, ctl, st, journal, now, staleAfter)
	}
	out.UsageBurn = describeUsageBurn(l.StateDir, now)
	out.UsageWatch = describeUsageWatch(l.StateDir)
	out.LaunchJob = readLaunchJob(l.StateDir)
	out.ModelStep = describeModelStep(l.StateDir)
	switchControl := ctl
	if out.controlUnreadable {
		switchControl = control.File{Enabled: true}
	}
	if v := describeModelSwitch(l.StateDir, switchControl, st.CheckedAt, now); v.recent(now) {
		v.failing = st.LastCheck != nil && st.LastCheck.ObservedState == string(decide.Error)
		out.ModelSwitch = v
	}
	if file := unreadableFile(out); file != "" {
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
	out.Replies = describeReplies(l.StateDir, now)
	out.Claims = statusClaims(l.StateDir, now)
	out.WakePolicy = describeWakePolicy(l, cfg.Path())
	if st.GoalCopy != nil && st.GoalCopy.Valid() {
		out.PromptSend.GoalCopy = st.GoalCopy
	}
	if at := state.NetworkSeenDownAt(l.StateDir); !at.IsZero() && !st.NetworkDownSince.IsZero() {
		out.NetworkSeenDownAt = &at
	}
	out.LimitWait = describeLimitWait(st.LimitWaitReport, l, loopHeld(ctl, out.controlUnreadable), now)
	if u, others, err := state.LoadUsageLimits(l.StateDir); err == nil {
		out.UsageLimit = describeUsageLimit(u, cfg, loopHeld(ctl, out.controlUnreadable), now)
		out.OtherUsageLimits = describeOtherUsageLimits(others, now)
	} else {
		out.UsageLimitRecord = usageLimitRecordProblem
	}
	routeAgent := cfg.Loop.Agent
	if !out.stateUnreadable {
		routeAgent = activeAgentForLoop(cfg, st.Target())
	}
	out.RouteAccount = describeRouteAccount(l.StateDir, routeAgent, now)
	out.ProviderRestriction = describeProviderRestriction(routeAgent)
	out.AccountHold = describeAccountHold(routeAgent)
	out.IdleSpacing = describeIdleSpacing(st, l.Progress, loadIdleRepeatRead(l.StateDir))
	out.EarlyChecks = describeEarlyChecks(l.StateDir, l.Daemon.Interval.Duration)
	wakeCache, wakeCacheErr := state.LoadWakeCache(l.StateDir)
	out.WakeCache = describeWakeCache(wakeCache, wakeCacheErr, l.Progress)
	out.LaneUse = laneUseOf(l)
	out.LaneModels = loadLaneModelsStatus(l.StateDir)
	out.UnknownNativeLaneStarts = unknownNativeLaneStarts(l.StateDir)
	laneMoves, laneMovesErr := state.LoadLaneMoves(l.StateDir)
	out.LaneMoves = describeLaneMoves(l, cfg.FallbackSet, laneMoves, laneMovesErr, now)
	out.LaneNotices = describeLaneNotices(l.StateDir)
	policyTarget := st.Target()
	if out.stateUnreadable {
		policyTarget = ""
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
	if ledger, ok := state.LoadUsageLedger(l.StateDir); ok {
		out.UsageLedger = describeUsageLedger(ledger)
		out.UsageLedger.limits = cfg.Loop.Limits
	}
	if probeHist, ok := state.LoadProbeHistory(l.StateDir); ok {
		out.ProbeHistory = describeProbeHistory(probeHist)
	}
	if shapes, ok := state.LoadUnrecognizedShapes(l.StateDir); ok {
		out.UnrecognizedShapes = describeUnrecognizedShapes(shapes)
	}
	out.UnknownErrors = unknownErrorsOf(l.StateDir)
	out.AppFormat = appFormatOf(l.StateDir, now)
	if l.UsageCollection {
		out.UsageMeasurement = automaticUsageMeasurement(cfg, now)
	} else {
		out.UsageMeasurement = loadUsageEvidence(l.StateDir, l.Name, now)
	}
	activityRollup, _ := state.LoadActivityRollup(l.StateDir)
	countsJournal := journal
	historyLost := out.journalMissing && (out.stateUnreadable || checksRecorded(st, activityRollup))
	if historyLost {
		countsJournal = nil
	}
	out.Savings = describeSavings(countsJournal, loadSavingsSpaced(l.StateDir), activityRollup, st.Context, out.ContextWindow, now)
	if historyLost {
		out.Savings.markHistoryMissing()
	}
	out.Refusals = describeRefusals(st.Refusals, ctl.Question, now)
	out.UnknownError = describeUnknownError(ctl.Question, now)
	out.Lanes = describeLanes(st.Lanes, activeBB(cfg, st.Target()))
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
			out.SendAllowance.Reserve = decide.SendReserve(l.Limits.MaxSends)
			out.SendAllowance.Window = describeSendWindow(l.StateDir, used)
			out.SendAllowance.Holding = st.LastCheck != nil && decide.WithheldForReserve(st.LastCheck.Reason)
		}
	}
	if timeout := l.Limits.NoProgressTimeout.Duration; timeout > 0 {
		a := &progressAllowanceStatus{Timeout: timeout.String()}
		out.ProgressAllowance = a
		p, err := supervise.ProgressAt(l.StateDir, &ctl, now)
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
			a.Held = p.Held
			a.ChangedAt, a.ObservedAt, a.Due = &p.ChangedAt, &p.ObservedAt, p.Reached(now, timeout)
			if l.Progress.Lanes {
				by, used, git, known := laneProgressOf(l.StateDir, *p)
				a.Lanes, a.ChangedBy = true, by
				if known {
					a.LaneExtensions = &laneExtensionsStatus{Used: used, Max: l.Progress.LaneExtensionsAllowed()}
					a.GitChangedAt = &git
					if git.Before(p.ChangedAt) {
						until := p.TimeoutStart().Add(timeout)
						a.ExtendedUntil = &until
					}
				}
			}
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
	if l.Unbounded() {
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
		out.AwaitRequest = awaitRequestOf(cfg, out.Control)
		out.CompletionRequest = completionRequestOf(cfg, out.Control)
	}
	out.RequestFolder = requestFolderOf(l.StateDir, l.Agent, effectiveRoutes(cfg, st))
	targetProvider := ""
	if out.TargetConfigured {
		targetProvider = out.TargetAgent.Provider
	}
	out.Naming = namingOf(l, out.TargetAgent.BBThread, targetProvider)
	out.Lineage, out.ContinuedFrom = lineageOf(l.StateDir)
	out.SuccessorThread = successorThreadOf(l.StateDir, ctl, out.Archived, out.PrimaryAgent.BBThread, out.TargetAgent.BBThread)
	out.DecisionsRecord = decisionsRecordOf(cfg)
	out.SharedRulesRecord = sharedRulesRecordOf(cfg)
	out.FeedbackRecords = feedbackRecordsOf(cfg)
	rl := reviewLevelOf(l.StateDir)
	out.ReviewLevel = &rl
	out.MemoryDir = memoryDirOf(cfg)
	out.NewThreads = newThreadStatus{Created: st.NewThreadsCreated, Max: l.Limits.MaxNewThreads, Pending: st.NewThreadIntent != nil}
	out.NewThreads.PersonMax = l.Limits.PersonThreads()
	if pt, err := control.LoadPersonThreads(l.StateDir); err == nil {
		out.NewThreads.ByPersonMove = pt.Created
	} else {
		out.NewThreads.PersonBad = true
	}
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
		out.ChildMove = &childMoveStatus{At: m.At, Moved: m.Moved, Pending: len(m.Remaining), Failed: m.Failed, Skipped: m.Skipped, Working: m.WorkingLeft, Listed: m.Listed, Done: m.Done, Transfer: m.Transfer != ""}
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
	out.TelegramNotices = telegramNoticesProblem(awayTelegramNotices())
	out.Runtime = describeRuntime(ctl, st, in, out.TargetConfigured, now, staleAfter, version)
	out.Moved = movedOf(ctl, st)
	for _, u := range unreadable {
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
	if !out.stateUnreadable && st.LastCheck != nil && st.LastCheck.ObservedState == string(decide.Error) {
		out.ErrorEvidence = state.LoadErrorEvidence(l.StateDir, st.LastCheck.At)
	}
	out.AgentPending = agentPendingOf(l.StateDir, st.LastCheck)
	out.QuietLoop = quietLoopOf(l.StateDir, loopHeld(ctl, out.controlUnreadable))
	out.GitProgress = state.LoadProgressUnavailable(l.StateDir, st.CheckedAt)
	out.UnreadWorktrees, _ = loadUnreadWorktrees(l.StateDir)
	out.AgentReach = agentReachProblems(ctx, cfg)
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
		out.TargetSession = targetSessionOf(l.StateDir, openTargetOf(cfg, st), ctl.Paused && openMarked(l.StateDir))
		if !out.stateUnreadable && st.Target() == state.Primary && out.TargetAgent.Adapter == "antigravity" {
			out.TargetSession.PermissionHistory = historicalPermission(cfg, out.TargetSession.ID)
		}
	}
	out.Usage = []usageView{}
	out.Timing = cfg.TimingSummary()
	if out.Timing != nil {
		out.TimingChanges = recentTimingChanges(l.StateDir)
	}
	for _, s := range billingLeftOut(cfg) {
		out.BillingLeftOut = append(out.BillingLeftOut, skippedRoute{ID: s.ID, Reason: s.Reason})
	}
	out.SharedLimit = sharedLimitWarning(cfg)
	out.FirstRouteBilling = firstRouteBillingOf(cfg)
	fb, outsideList := supervise.EffectiveRoutes(cfg, st)
	out.RouteBilling, out.Metered = routeBasesOf(cfg, fb), meteredStatusOf(cfg, now)
	if cfg.RouteList.Source == config.RoutesStandard {
		out.Routes = supervise.NewRouteNote(cfg.RouteList)
		out.Routes.CurrentNotInList = outsideList
	}
	var timingRegistry *health.Registry
	if fb != nil {
		reg, err := health.Load(l.StateDir)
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
		out.TargetAgent, out.TargetConfigured, out.TargetSession = agentRef{}, false, nil
		out.Redundancy = nil
		out.Runtime.State, out.Runtime.Source, out.Runtime.Freshness = "unavailable", "unavailable", "unavailable"
		out.Runtime.Reason = "state.json could not be read"
		out.Schedule = scheduleStatus{NotJudged: "state_unreadable"}
		if out.Routes != nil {
			out.Routes.CurrentNotInList = false
		}
	} else if out.controlUnreadable {
		out.Schedule = scheduleStatus{NotJudged: "control_unreadable"}
	}
	return out, unreadableError(out.Unreadable)
}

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

func targetMoves(st state.File) string {
	if st.Handoffs == 0 {
		return ""
	}
	kind := "handoff or switch-back"
	switch st.TargetSetBy {
	case state.SetByHandoff, state.SetByNewThread:
		kind = "handoff"
	case state.SetBySwitchBack:
		kind = "switch-back"
	}
	return fmt.Sprintf(" (handoffs: %d; last %s: %s)", st.Handoffs, kind, when(st.LastHandoffAt))
}

func when(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}

var saveEpisodeState = state.Save

func resumeEpisode(stateDir string, episodeHold bool, at time.Time, maxBriefs int, briefs ...control.Brief) error {
	st, err := state.Load(stateDir)
	if err != nil {
		return err
	}
	before := st

	if episodeHold {
		if err := state.StartUnfamiliarTryOver(stateDir); err != nil {
			return err
		}
		if err := state.SettleIntoEpisode(stateDir, &st); err != nil {
			return err
		}
		st.NewEpisode(at)
	} else {
		st.RetryRepaired()
	}
	for _, b := range briefs {
		st.ResumedBriefs = append(st.ResumedBriefs, state.Brief(b))
		if b.Target == st.Target() {
			continue
		}
		if b.Action == "switch_back" {
			if b.Target == state.Primary {
				st.LastSwitchBackTry = at
			}
			st.SpaceReturn(b.Target, at)
			continue
		}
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

func releaseCopyHold(stateDir string, byPerson func() bool) error {
	if !byPerson() {
		return nil
	}
	st, err := state.Load(stateDir)
	if err == nil {
		err = sessionpipe.ReleaseCopyHold(filepath.Join(stateDir, "targets", st.Target()))
	}
	if err != nil {
		return fmt.Errorf("the hold on wakes after a copy answered could not be released: %w", err)
	}
	return nil
}

var errEpisodeState = errors.New("the saved re-prompt and nudge counts could not be reset")

func recordedCaller(f control.File) string {
	caller := controlCaller(f)
	if caller != "terminal" {
		return caller
	}
	for _, marker := range completionMarkers {
		if os.Getenv(marker) != "" {
			return "unavailable"
		}
	}
	return caller
}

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

var stopDaemonAnswers = func(ctx context.Context, stateDir string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return inspectDaemon(ctx, stateDir, version, false).State == "responsive"
}

const stopDaemonNote = "Its daemon keeps running and sends nothing while the loop is stopped. When you are done with the loop, archive it: that also ends the daemon at its next check (daemon-shutdown ends it now)."

func controlLockOpenDenied(dir string, err error) bool {
	return lockOpenDenied(dir, lock.Control, err)
}

func lockOpenDenied(dir, name string, err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr) && pathErr.Op == "open" &&
		pathErr.Path == filepath.Join(dir, name+".lock") && errors.Is(pathErr.Err, fs.ErrPermission)
}

func controlCmd(e env, cfg *config.Config, cmd, note string, takeOver ...bool) int {
	return controlCmdLanes(e, cfg, cmd, note, false, false, takeOver...)
}

func controlCmdLanes(e env, cfg *config.Config, cmd, note string, lanes, dropQueued bool, takeOver ...bool) int {
	saved := false
	code := controlCmdIn(e, cfg, cmd, note, lanes, dropQueued, &saved, takeOver...)
	if code == exitOK || saved || cmd != "stop" && cmd != "pause" {
		return code
	}
	if !holdOutsideControls(e, cfg.Path(), cfg, cmd, note, lanes, dropQueued) {
		return code
	}
	fmt.Fprintf(e.stdout, "%s: %s saved\n", cfg.Loop.Name, cmd)
	return exitOK
}

func controlCmdIn(e env, cfg *config.Config, cmd, note string, lanes, dropQueued bool, holdSaved *bool, takeOver ...bool) int {
	if cmd == "pause" {
		if handled, code := pauseDamagedControl(e, cfg); handled {
			return code
		}
	}
	if cmd == "enable" || cmd == "resume" || (cmd == "await-user" && cfg.Loop.AssignmentLifecycle) || (cmd == "complete" && cfg.Loop.AssignmentCompletion) {
		acquire := lock.Acquire
		takingOver := cmd == "enable" && len(takeOver) > 0 && takeOver[0]
		if takingOver {
			acquire = func(dir string) (*lock.Lock, error) { return acquireWithin(e.ctx, dir, takeoverLockWait) }
		}
		if cmd == "enable" && !takingOver {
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
		if cmd == "await-user" && lockOpenDenied(cfg.Loop.StateDir, lock.Tick, err) {
			if code, handled := requestAwaitUser(e, cfg, note); handled {
				return code
			}
		}
		if name := deniedLockName(cfg.Loop.StateDir, err); name != "" && (cmd == "await-user" || cmd == "complete") {
			return reportLockDenied(e, cmd, name)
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
		if refuseChangedConfig(e, cfg, cmd) {
			return exitFailed
		}
		var err error
		completionReview, err = prepareCompletion(e, cfg)
		if err != nil {
			e.errf("%v", err)
			return exitFailed
		}
	}
	var completionDeclaredAt time.Time
	var ends []foundHold
	if cmd == "resume" {
		var err error
		if ends, err = holdsAResumeEnds(cfg.Path(), cfg); err != nil {
			e.errf("resume refused: %v", err)
			return exitFailed
		}
	}
	fn := map[string]func(*control.File){
		"enable":  func(f *control.File) { f.Enabled = true },
		"disable": func(f *control.File) { f.Enabled = false },
		"pause":   func(f *control.File) { f.Paused = true },
		"resume": func(f *control.File) {
			keep := len(takeOver) > 1 && takeOver[1] && f.Stop
			f.Paused, f.Stop, f.AwaitingUser, f.Completed = false, keep, false, false
			f.EpisodeHold, f.OpenQuestion, f.BriefHold = false, nil, nil
			f.Question = nil
			if !f.Stop {
				f.StopLanesAt, f.StopLanesDropQueued = nil, false
			}
		},
		"stop": func(f *control.File) {
			f.Stop = true
			if lanes {
				at := time.Now().UTC()
				f.StopLanesAt, f.StopLanesDropQueued = &at, dropQueued
			}
		},
		"complete":   func(f *control.File) { completionDeclaredAt = markCompleted(f) },
		"await-user": func(f *control.File) { f.AwaitingUser = true },
	}[cmd]
	bbPushAwaitTransition := false
	selfResumed := ""
	newEpisode, openQuestion := false, false
	renewal := ""
	var settledBriefs []control.Brief
	endedQuestion := ""
	var before control.File
	var daemonBefore *daemoninfo.Snapshot
	if cmd == "enable" {
		if snap, err := daemoninfo.Query(e.ctx, cfg.Loop.StateDir); err == nil {
			daemonBefore = &snap
		}
	}
	updateControl, folder := updateControlFromAnnotated, cfg.Loop.StateDir
	if cmd == "stop" || cmd == "pause" {
		own, err := holdFolder(cfg)
		if err != nil {
			e.errf("%s", holdRefusal(err))
			return exitFailed
		}
		updateControl, folder = updateHoldFromAnnotated, own
	}
	f, err := updateControl(folder, cmd, "", func(f *control.File) error {
		newEpisode, openQuestion, settledBriefs, endedQuestion, renewal = false, false, nil, "", ""
		bbPushAwaitTransition, selfResumed = false, ""
		before = *f
		if cmd == "resume" && f.Question != nil {
			endedQuestion = f.Question.ID
		}
		if cmd == "enable" || cmd == "resume" {
			if err := archivedRefusal(cfg, cmd, *f); err != nil {
				return err
			}
		}
		caller := os.Getenv("BB_THREAD_ID")
		transfer := cmd == "enable" && caller != "" && f.Ownership != nil && f.Ownership.ThreadID != caller
		if cmd == "enable" {
			if guard, ok := e.ctx.Value(finishEnableKey{}).(func(control.File) error); ok {
				if err := guard(*f); err != nil {
					return err
				}
			}
			if err := control.ClaimOwner(f, os.Getenv("BB_THREAD_ID"), len(takeOver) > 0 && takeOver[0]); err != nil {
				return err
			}
		}
		if cmd == "resume" {
			if guard, ok := e.ctx.Value(resumeGuardKey{}).(func(control.File) error); ok {
				if err := guard(*f); err != nil {
					return err
				}
			}
			if err := control.CheckTransferReady(*f); err != nil {
				return err
			}
			if err := control.CheckOwner(*f, os.Getenv("BB_THREAD_ID"), false); err != nil {
				if errors.Is(err, control.ErrOwnerConflict) && f.Ownership != nil && f.Ownership.FollowedFrom(caller) {
					return fmt.Errorf("resume refused: %w; nothing changed. A person can review Resume in the looptender menu or panel started from an ordinary terminal outside BB", err)
				}
				if errors.Is(err, control.ErrOwnerConflict) {
					return errors.New("resume refused: BB_THREAD_ID identifies a different thread from this loop's owner; nothing changed. A person can review Resume in the looptender menu or panel started from an ordinary terminal outside BB. Resuming does not require an ownership transfer")
				}
				return err
			}
			if err := unknownErrorResume(*f, answerByPerson); err != nil {
				return fmt.Errorf("resume refused: %w; nothing changed", err)
			}
			holdErr := checkHoldClearer(cfg, os.Getenv("BB_THREAD_ID"))
			if holdErr != nil {
				hold, err := control.DecideSelfResume(control.SelfResumeRequest{Caller: caller, Control: *f, EarlierTransferHold: earlierTransferHold(cfg.Loop.StateDir, *f)})
				if err != nil {
					return fmt.Errorf("%w; %v. Nothing changed", holdErr, err)
				}
				selfResumed = hold
			}
			if err := cfg.CheckSources(); err != nil {
				return fmt.Errorf("resume refused: configuration changed or unavailable; reload it before resuming: %w", err)
			}
			if err := resumeDeadlineRefusal(cfg, time.Now().UTC()); err != nil {
				return fmt.Errorf("resume refused; nothing changed: %w", err)
			}
			if selfResumed != "" {
				control.ApplySelfResume(f, selfResumed, time.Now())
				return nil
			}
			question, _ := e.ctx.Value(asLimitKey{}).(string)
			if err := settleLimitAnswer(cfg.Loop.StateDir, *f, question, time.Now().UTC()); err != nil {
				if question != "" {
					return fmt.Errorf("resume --as-limit refused: %w; nothing changed, and the loop is still %s", err, f.Summary())
				}
				return fmt.Errorf("resume refused: an earlier answer to treat an error as a limit could not be removed: %w; the loop is still %s", err, f.Summary())
			}
			if err := resumeEpisode(cfg.Loop.StateDir, f.EpisodeHold, time.Now().UTC(), cfg.Loop.Errors.MaxReprompts, f.BriefHold...); err != nil {
				_ = state.DropLimitAnswer(cfg.Loop.StateDir)
				return fmt.Errorf("%w, so nothing was changed and the loop is still %s: %v", errEpisodeState, f.Summary(), err)
			}
			var err error
			if renewal, err = renewProgressLimit(cfg, *f, replyByPerson, time.Now().UTC()); err != nil {
				_ = state.DropLimitAnswer(cfg.Loop.StateDir)
				return fmt.Errorf("resume refused: %w; the loop is still %s", err, f.Summary())
			}
			if err := releaseCopyHold(cfg.Loop.StateDir, replyByPerson); err != nil {
				_ = state.DropLimitAnswer(cfg.Loop.StateDir)
				return fmt.Errorf("resume refused: %w; the loop is still %s", err, f.Summary())
			}
			newEpisode, settledBriefs = f.EpisodeHold, f.BriefHold
			if err := endHolds(cfg.Path(), cfg, ends); err != nil {
				_ = state.DropLimitAnswer(cfg.Loop.StateDir)
				return fmt.Errorf("resume refused: %w", err)
			}
		}
		if cmd == "await-user" {
			if err := checkAwaitAssignment(cfg, *f); err != nil {
				return err
			}
		}
		if cmd == "complete" && f.AwaitingUser {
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
			if err := bindCompletion(cfg, f, completionReview); err != nil {
				return err
			}
		}
		wasAwaiting := f.AwaitingUser
		if !transfer {
			fn(f)
		}
		if cmd == "await-user" {
			owner, generation := ownerOf(*f)
			f.AwaitingOrigin = control.AwaitOrigin(wasAwaiting, before.AwaitingOrigin, controlCaller(*f) == "owner_thread", owner, generation, time.Now())
		}
		bbPushAwaitTransition = cmd == "await-user" && !wasAwaiting
		openQuestion = cmd == "complete" && wasAwaiting
		if note != "" {
			f.Note = note
		} else if cmd == "resume" || openQuestion {
			f.Note = ""
		}
		return nil
	}, func(f control.File, c *incident.ControlChange) {
		c.Caller, c.NewEpisode = recordedCaller(f), newEpisode
		if selfResumed != "" {
			c.Operation = "self_resume"
		}
	}, suppliedRoutine(e.ctx))
	historyFailed := errors.Is(err, errControlHistory)
	if historyFailed {
		e.errf("warning: %v", err)
	}
	if err != nil && !historyFailed {
		if cmd == "await-user" && controlLockOpenDenied(cfg.Loop.StateDir, err) {
			if code, handled := requestAwaitUser(e, cfg, note); handled {
				return code
			}
			return reportLockDenied(e, cmd, "control lock")
		}
		if cmd == "complete" && controlLockOpenDenied(cfg.Loop.StateDir, err) {
			if code, handled := requestCompletion(e, cfg, note); handled {
				return code
			}
			return reportLockDenied(e, cmd, "control lock")
		}
		if (cmd == "stop" || cmd == "pause") && (errors.Is(err, snapshot.ErrNotRegular) || errors.Is(err, snapshot.ErrTooLarge)) {
			unusable := controlUnusable
			if controlLockIsNotAFile(folder) {
				unusable = controlLockUnusable
			}
			e.errf(unusable, folder, err)
			if cmd == "pause" {
				e.errf("%s", controlUnusableGoesOn)
			}
			return exitFailed
		}
		if cmd == "stop" || cmd == "pause" {
			e.errf("%s", holdRefusal(err))
		} else {
			e.errf("%v", err)
		}
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	*holdSaved = true
	if cmd == "stop" {
		if err := replaceUnreadableHolds(cfg.Path(), cfg); err != nil {
			e.errf("warning: %v", err)
		}
	}
	if (cmd == "stop" || cmd == "pause") && !folderInPlace(folder) {
		e.errf("warning: the loop's state folder was replaced just after the %s was saved in it, so it is not in the loop's history", cmd)
		return exitOK
	}
	recordQuestionEnded(cfg.Loop.StateDir, endedQuestion)
	if cmd == "await-user" {
		noteOwnQuestion(e, cfg, before, f, note)
	}
	if said, _ := resumeEndsText(cfg.Path(), ends); said != "" && selfResumed == "" {
		fmt.Fprintln(e.stdout, strings.TrimSpace(said))
	}
	action := cmd
	if selfResumed != "" {
		action = "self_resume"
		if selfResumed == control.HoldOriginOwnerRequest {
			_ = control.RemoveSelfHold(cfg.Loop.StateDir, control.OwnQuestionFileName)
		}
	}
	if err := state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: action, Reason: f.Summary()}); err != nil {
		if cmd != "stop" && cmd != "pause" {
			e.errf("%v", err)
			return exitFailed
		}
		e.errf("warning: the %s is saved, but could not be written to the loop's history: %v", cmd, err)
		historyFailed = true
	}
	reportCompletion(e, cfg, completionDeclaredAt, "", "")
	if cmd == "await-user" {
		reportAwaitUser(e, cfg, f.Note, bbPushAwaitTransition)
	}
	if ends := endedByAnswer(before); cmd == "resume" && ends != "" && e.ctx.Value(asLimitKey{}) != nil {
		fmt.Fprintf(e.stdout, "%s: this answer also ends %s\n", cfg.Loop.Name, ends)
	}
	fmt.Fprintf(e.stdout, "%s: %s\n", cfg.Loop.Name, f.Summary())
	if cmd == "await-user" {
		fmt.Fprintln(e.stdout, awaitStaysText)
	}
	if cmd == "stop" && f.Stop && stopDaemonAnswers(e.ctx, cfg.Loop.StateDir) {
		fmt.Fprintln(e.stdout, stopDaemonNote)
	}
	if r := f.SelfResumed; selfResumed != "" && r != nil {
		fmt.Fprintf(e.stdout, "self-resume: %s\n", selfResumeText(*r))
		if !f.Supervising() {
			fmt.Fprintf(e.stdout, "the loop is still %s: a self-resume clears only its own hold, and a person lifts the rest\n", f.Summary())
		}
	}
	if openQuestion && f.OpenQuestion != nil {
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
	if renewal != "" {
		fmt.Fprintln(e.stdout, renewal)
	}
	if cmd == "resume" && e.ctx.Value(asLimitKey{}) != nil {
		fmt.Fprintln(e.stdout, "the next check treats that error as a usage limit, once; it creates no new BB thread for it")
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

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

var retargetFind = func(ctx context.Context, cli string, p bb.Place, title string) ([]string, error) {
	return bb.New(config.BB{CLI: cli}).FindByTitle(ctx, p, title)
}

func retargetUpdatesBB(cfg *config.Config, id string) bool {
	agent := cfg.Loop.Agent
	if c, ok := cfg.FallbackSet.Find(id); ok {
		agent = c.Agent
	}
	if rec, err := state.LoadModelSwitch(cfg.Loop.StateDir); err == nil {
		agent = supervise.SwitchedAgent(id, agent, rec, time.Now())
	}
	return agent.Adapter == "bb" && agent.BB != nil && (agent.BB.Model != "" || agent.BB.Reasoning != "")
}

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
	if st.NewThreadIntent == nil && discardPending {
		e.errf("--discard-pending-thread: this loop has no BB thread creation with an unknown outcome")
		return exitUsage
	}
	record, changed := configChanged(cfg)
	if changed && retargetUpdatesBB(cfg, id) {
		e.errf("retarget refused: %s Applying the model or effort of route %s would update a BB thread from that file; the target is unchanged.", record.note(), id)
		return exitFailed
	}
	if in := st.NewThreadIntent; in != nil {
		cli := config.DefaultBBCLI
		if c, ok := cfg.FallbackSet.Find(in.Candidate); ok && c.BB != nil {
			cli = c.BB.CLI
		}
		notAsked := changed && cli != config.DefaultBBCLI
		var ids []string
		err := errors.New("BB was not asked")
		if !notAsked {
			ids, err = retargetFind(e.ctx, cli, bb.Place{Project: in.Project, Environment: in.Environment}, in.Title)
		}
		const first = "Find it in BB and stop or archive it first: once discarded, keepgoing no longer knows about it, and a later handoff can start another conversation on the same task."
		switch {
		case err == nil && len(ids) == 1:
		case !discardPending && err == nil && len(ids) == 0:
			e.errf("no BB thread titled %q is listed, which does not prove none was created for the handoff: it may have been renamed or archived. No retarget performed. %s Then repeat with --discard-pending-thread.", in.Title, first)
			return exitFailed
		case !discardPending && notAsked:
			e.errf("retarget refused: %s A BB thread titled %q may have been created for a handoff, and BB was not asked. If you want to go on without moving: %s Then repeat with --discard-pending-thread.", record.note(), in.Title, first)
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
			if notAsked {
				fmt.Fprintf(e.stdout, "%s: BB was not asked whether that thread exists, because the configuration changed or its record cannot be read\n", cfg.Loop.Name)
			}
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
	if rec, err := state.LoadModelSwitch(cfg.Loop.StateDir); err != nil {
		e.errf("retarget: %v; the route's own model is used", err)
	} else {
		agent = supervise.SwitchedAgent(id, agent, rec, time.Now())
	}
	if a, err := factory.New(agent, cfg.Loop.StateDir, id); err == nil {
		if act, ok := a.(adapter.Activator); ok {
			if err := act.Activate(e.ctx); err != nil {
				e.errf("retarget: could not apply %s's model, so the target is unchanged: %v", id, err)
				return exitFailed
			}
		}
	}
	if err := supervise.SaveCurrentRoute(cfg, cfg.FallbackSet, id); err != nil {
		e.errf("retarget: could not save the record of route %s, so the target is unchanged: %v", id, err)
		return exitFailed
	}
	st.ActiveTarget, st.TargetSetBy = id, state.SetByRetarget
	{
		if st.Timing == nil {
			st.Timing = &state.TimingRecord{}
		}
		now := time.Now().UTC()
		st.Timing.Pending = nil
		st.Timing.Retarget = &state.TimingRetarget{At: now, ResetsAt: timingResetAfter(cfg, now)}
		st.ReapplyRoute = false
	}
	st.Reprompts, st.LastRepromptAt, st.StopRequestedSent = 0, time.Time{}, false
	st.ClearBriefs()
	st.ClearChildErrors()

	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	runner.ForgetLoopTurnExcept(cfg.Loop.StateDir, id)
	state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "retarget", Reason: note, Target: id, Extra: map[string]any{"from": from}})
	fmt.Fprintf(e.stdout, "%s: target %s (was %s)\n", cfg.Loop.Name, id, from)
	if from == id {
		return exitOK
	}
	if err := incident.Append(cfg.Loop.StateDir, incident.Record{Kind: "retarget", CheckStartedAt: time.Now().UTC(), Build: version,
		TargetKey: incident.TargetKey(from), TargetKeyAfter: incident.TargetKey(id)}); err != nil {
		e.errf("retarget: target saved; incident history write failed; diagnostic evidence is incomplete")
		return exitFailed
	}
	return exitOK
}

type unreadableRecord struct {
	File    string `json:"file"`
	Problem string `json:"problem"`
	Offset  *int64 `json:"offset,omitempty"`
	Remedy  string `json:"remedy"`
}

func classifyRecord(dir, file string, err error) unreadableRecord {
	r := unreadableRecord{File: file}
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var pathErr *fs.PathError
	var sysErr *os.SyscallError
	switch {
	case errors.Is(err, snapshot.ErrNotRegular):
		r.Problem = "not_a_file"
	case errors.Is(err, snapshot.ErrTooLarge):
		r.Problem = "too_large"
	case errors.As(err, &pathErr) || errors.As(err, &sysErr):
		r.Problem = "cannot_open"
		if info, lerr := snapshot.Lstat(filepath.Join(dir, file)); lerr == nil && !info.Mode().IsRegular() {
			r.Problem = "not_a_file"
		}
	case errors.As(err, &syntax):
		r.Problem, r.Offset = "not_json", &syntax.Offset
	case errors.Is(err, io.ErrUnexpectedEOF):
		r.Problem = "not_json"
	default:
		r.Problem = "wrong_shape"
		if errors.As(err, &shape) {
			r.Offset = &shape.Offset
		}
	}
	return r
}

func (r unreadableRecord) damaged() bool {
	return r.Problem == "not_json" || r.Problem == "wrong_shape" || r.Problem == "too_large"
}

func (r unreadableRecord) describe() string {
	what := map[string]string{
		"local_control":       "it contains a local claim with save-only controls",
		"frozen_control":      "it contains a restrictive freeze with preserved evidence",
		"unsupported_control": "it contains an unsupported or unverifiable control envelope",
		"not_json":            "its content is not JSON",
		"wrong_shape":         "its content is JSON of the wrong shape",
		"not_a_file":          "it is not a regular file",
		"too_large":           "it is far larger than the record can be",
		"cannot_open":         "it could not be opened",
	}[r.Problem]
	if r.Offset != nil {
		what += fmt.Sprintf(", at byte %d", *r.Offset)
	}
	return what
}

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
	r.Remedy = "Checks send nothing, and pause, stop and resume cannot be saved, until it is repaired. Stop the daemon, service or scheduler, then restore control.json from a copy of the state directory. Moving " + snapshot.FileWords("it", control.FileName) + " aside instead makes the loop read as disabled and loses what the record held: a stop or pause (issue it again), a hold for a person, a completion, an open question, a pending transfer and the bbTarget binding, the note and the owner; the next enable, pause or stop writes a new one."
	return r
}

func unreadableState(dir string, err error) unreadableRecord {
	r := classifyRecord(dir, state.FileName, err)
	if !r.damaged() {
		r.Remedy = "Checks fail and send nothing until it can be read. " + cannotReadRemedy(r)
		return r
	}
	r.Remedy = "Checks fail and send nothing until it is repaired. Stop the daemon, service or scheduler, then restore state.json from a copy of the state directory. Moving " + snapshot.FileWords("it", state.FileName) + " aside instead makes the next check start a new one, without the re-prompt and nudge counts, the active target, the record of the last check and send, and the new-thread count, the spacing between created threads and the hold on a thread creation whose outcome is unknown."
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
	if m.Working > 0 {
		fmt.Fprintf(w, "; %d of those left were still working", m.Working)
	}
	fmt.Fprintln(w, ". Only their parent changed; none was messaged, retried or stopped")
}

func describeSendWindow(stateDir string, used int64) *sendWindowStatus {
	win, err := state.LoadSendWindow(stateDir)
	switch {
	case err != nil:
		return &sendWindowStatus{Error: err.Error()}
	case win == nil || win.Number == 0:
		return nil
	}
	lifetime := win.Lifetime(used)
	opened := win.OpenedAt
	return &sendWindowStatus{Number: win.Number, Cause: win.Cause, OpenedAt: &opened, Lifetime: &lifetime}
}

var sendWindowCauses = map[string]string{
	decide.SendWindowTransfer: "a transfer to a new owner",
	decide.SendWindowResume:   "a person's resume",
}

func sendWindowLine(a *sendAllowanceStatus) string {
	w := a.Window
	switch {
	case w == nil:
		return ""
	case w.Error != "":
		return "renewal unavailable (" + w.Error + ")"
	}
	cause := sendWindowCauses[w.Cause]
	if cause == "" {
		cause = w.Cause
	}
	return fmt.Sprintf("renewed %d time(s), last at %s by %s; %d attempts in all", w.Number, w.OpenedAt.UTC().Format(time.RFC3339), cause, *w.Lifetime)
}

func errorEvidenceLine(d *evidence.Detail) string {
	if d == nil {
		return ""
	}
	c := evidence.Clean(*d)
	parts := []string{"source=" + c.Source}
	if c.Source == "antigravity_acp" && c.Code == "mode_reset_required" {
		parts = append(parts, "Looptender set a mode in this conversation. Set antigravity.mode: default to reset it, or remove the saved session with looptender session reset.")
	} else if c.Source == "antigravity_acp" && c.Code == "mode_unavailable" {
		parts = append(parts, runner.AntigravityModeUnavailable)
	} else if c.Source == "antigravity_acp" && c.Code == "mode_not_confirmed" {
		parts = append(parts, runner.AntigravityModeFailure)
	}
	if c.Category != "unavailable" {
		parts = append(parts, "category="+c.Category)
	}
	if c.Code != "unavailable" {
		parts = append(parts, "code="+c.Code)
	}
	if c.HTTPStatus != nil {
		parts = append(parts, fmt.Sprintf("http=%d", *c.HTTPStatus))
	}
	if c.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("exit=%d", *c.ExitCode))
	}
	return strings.Join(parts, ", ")
}
