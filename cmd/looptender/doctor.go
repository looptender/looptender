package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/netretry"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
	"github.com/looptender/looptender/internal/winbatch"
)

type doctorCheck struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

type doctorReport struct {
	Notifications *report.DeliveryStatus `json:"notifications,omitempty"`
	SchemaVersion int                    `json:"schemaVersion"`
	Version       string                 `json:"version"`
	Loop          string                 `json:"loop,omitempty"`
	Device        string                 `json:"device,omitempty"`
	Target        string                 `json:"target,omitempty"`
	TargetAgent   *agentRef              `json:"targetAgent,omitempty"`
	QuotaGroup    string                 `json:"quotaGroup,omitempty"`
	ControlState  string                 `json:"controlState,omitempty"`
	Archived      *archiveView           `json:"archived,omitempty"`
	ArchiveLapsed *archiveView           `json:"archiveLapsed,omitempty"`
	CheckedAt     time.Time              `json:"checkedAt"`
	LastCheckAt   *time.Time             `json:"lastCheckAt,omitempty"`
	StaleAfter    string                 `json:"staleAfter"`
	NextCheck     string                 `json:"nextCheck"`
	Checks        []doctorCheck          `json:"checks"`
	holds         []string
	offline       bool
	Sessions      map[string]*sessionStatus `json:"sessions,omitempty"`
	Daemon        *daemonStatus             `json:"daemon,omitempty"`
	BBAutomation  *bbAutomationStatus       `json:"bbAutomation,omitempty"`
	BBConcurrency *bb.ConcurrencyLimit      `json:"bbConcurrency,omitempty"`
	Router        *routerSummary            `json:"router,omitempty"`
}

func (r *doctorReport) add(id, status, message, fix string) {
	r.Checks = append(r.Checks, doctorCheck{id, status, message, fix})
}

func (r *doctorReport) insertAfter(afterID string, c doctorCheck) {
	for i, existing := range r.Checks {
		if existing.ID == afterID {
			r.Checks = append(r.Checks, doctorCheck{})
			copy(r.Checks[i+2:], r.Checks[i+1:])
			r.Checks[i+1] = c
			return
		}
	}
	r.Checks = append(r.Checks, c)
}

type doctorRun func(context.Context, string, []string, map[string]string, string) ([]byte, error)

func doctor(e env, args []string, run doctorRun) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	asJSON := fs.Bool("json", false, "print the versioned diagnostic report")
	offline := fs.Bool("offline", false, "inspect local files only; do not execute CLIs")
	timeout := fs.Duration("timeout", 5*time.Second, "timeout per read-only CLI command")
	stale := fs.Duration("stale-after", defaultStaleAfter, "warn when the last check is older; set above your scheduler interval")
	bbAutomation := fs.String("bb-automation", "", "inspect an existing BB script automation ID (requires --bb-project)")
	bbProject := fs.String("bb-project", "", "project owning the selected BB automation")
	bbCLI := fs.String("bb-cli", "bb", "BB executable for the selected automation query")
	acpChecks := fs.Bool("acp-checks", false, "also send each generic ACP agent a few requests that open no session and send no prompt, and report its answers")
	telegramCheck := fs.Bool("telegram", false, "inspect saved local Telegram pairing without contacting Telegram")
	telegramDir := fs.String("telegram-dir", "", "Telegram pairing directory (requires --telegram)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *timeout <= 0 || *stale <= 0 {
		e.errf("doctor: no positional arguments; timeout and stale-after must be positive")
		return exitUsage
	}
	if !validAutomationSelection(*bbAutomation, *bbProject) || (*bbAutomation == "" && *bbCLI != "bb") {
		e.errf("doctor: --bb-automation and --bb-project require valid BB IDs together; --bb-cli requires that selection")
		return exitUsage
	}
	if *acpChecks && *offline {
		e.errf("doctor: --acp-checks starts the agent, so it cannot be combined with --offline")
		return exitUsage
	}
	if *acpChecks && fromAgentSession() {
		e.errf(doctorACPChecksRefused)
		return exitUsage
	}
	if *telegramDir != "" && !*telegramCheck {
		e.errf("doctor: --telegram-dir requires --telegram")
		return exitUsage
	}
	r := doctorReport{SchemaVersion: 1, Device: deviceName(), Version: version, CheckedAt: time.Now().UTC(), StaleAfter: stale.String(), NextCheck: unknownNextCheck, Checks: []doctorCheck{}, offline: *offline}
	if *telegramCheck {
		doctorTelegram(&r, *telegramDir)
	}
	var cfg *config.Config
	var err error
	*path, err = configPath(fs, *path)
	if errors.Is(err, errEmptyConfig) {
		r.add("config", "error", "-c was given an empty path, so no configuration was read.", "Name the configuration file, or leave -c out to use the one in this directory.")
		doctorVariables(&r)
		doctorUserDirectory(&r, userdir.Look())
		doctorCortexRoot(&r, lookCortexRoot())
		return printDoctor(e, r, *asJSON)
	}
	if err == nil {
		cfg, err = config.Load(*path)
	}
	if errors.Is(err, config.ErrDefaultAmbiguous) {
		r.add("config", "error", "No -c was given, and both "+config.FileName+" and "+config.LegacyFileName+" are in this directory, so which loop is meant cannot be told.", "Pass -c with the one you mean.")
		doctorVariables(&r)
		doctorUserDirectory(&r, userdir.Look())
		doctorCortexRoot(&r, lookCortexRoot())
		return printDoctor(e, r, *asJSON)
	}
	if err != nil {
		r.add("config", "error", "Configuration or fallbacks could not be read or validated.", "Check the selected config path and YAML against the configuration guide. Raw parser errors are withheld to protect values.")
		doctorVariables(&r)
		doctorUserDirectory(&r, userdir.Look())
		doctorCortexRoot(&r, lookCortexRoot())
		return printDoctor(e, r, *asJSON)
	}
	r.Loop = cfg.Loop.Name
	r.add("config", "ok", "Configuration and configured fallbacks validate.", "")
	if _, changed := configChanged(cfg); changed {
		doctorConfigLocation(&r, cfg)
		return printDoctor(e, r, *asJSON)
	}
	if advice := laneRouteFoldersAdvice(cfg); advice != "" {
		r.add("lanes.route_folders", "warning", strings.ToUpper(advice[:1])+advice[1:]+".", strings.ToUpper(laneRouteFoldersFix[:1])+laneRouteFoldersFix[1:]+".")
	}
	if ts := cfg.TimingSummary(); ts != nil {
		fix := "Set loop.timing.enabled to false to stop these probes."
		if ts.OwnerOff {
			fix = "Run looptender timing on to let this loop's own timing setting act again."
		}
		r.add("timing", "ok", ts.Collecting+". "+ts.Cost+".", fix)
		for i, w := range ts.Warnings {
			fix := "Check that this computer's CLI is signed in to the account BB uses for this thread; the readings describe whichever account the CLI uses."
			if strings.Contains(w, "scheduled_disabled") {
				fix = "Remove probe.scheduled_disabled from the fallbacks file, or turn timing off."
			}
			r.add(fmt.Sprintf("timing.warning.%d", i+1), "warning", w+".", fix)
		}
	}
	doctorModelPolicy(&r, cfg)
	doctorEffortCeiling(&r, cfg)
	if dir, name, err := envvar.RegistryDir.Path(); err == nil && dir != "" {
		r.add("registry.directory", "ok", name+" is set: commands use the registry in "+dir+" when no --directory is given.", "Unset it to use the default registry.")
	}
	doctorVariables(&r)
	doctorUserDirectory(&r, userdir.Look())
	doctorCortexRoot(&r, lookCortexRoot())
	if status, message, fix := sessionDirectoryCheck(); status != "" {
		r.add("session.directory", status, message, fix)
	}
	doctorFile(&r, "config.permissions", *path, false)
	doctorConfigLocation(&r, cfg)
	if cfg.Loop.Fallbacks != "" {
		doctorFile(&r, "fallbacks.permissions", cfg.Loop.Fallbacks, false)
	}
	wakePolicy := describeWakePolicy(cfg.Loop, cfg.Path())
	if cfg.Loop.PromptFile != "" {
		doctorPromptFile(&r, cfg.Loop.PromptFile, wakePolicy)
	} else if cfg.Loop.SendsNothing() {
		r.add("task", "ok", "No task is configured and none is needed: this loop only observes its session and sends it nothing.", "")
	} else {
		r.add("task", "ok", "Task is configured inline; its text is not displayed.", "")
	}
	if s := wakePolicy; s != nil {
		status := "ok"
		if s.Source == prompt.PolicyCustom || s.Source == prompt.PolicyGenerated || s.RecordState == "unavailable" {
			status = "warning"
		}
		fix := ""
		if s.CommandPrefix == prefixOtherBuild || s.CommandPrefix == prefixMissing {
			status, fix = "warning", "Preview the fix with prompt-policy apply --refresh-prefix; nothing is rewritten without --yes."
		}
		if len(s.CommandPrograms) > 0 || s.CommandProgramsNotLooked > 0 || s.CommandProgramsUnchecked {
			status = "warning"
			if fix == "" {
				fix = "Edit the prompt by hand so its commands run this installation's program."
			}
		}
		if s.Source == prompt.PolicyUnavailable {
			status = "error"
			fix = "Inspect the prompt file and its access; no prompt content was accepted."
		} else if s.RecordState == "unavailable" {
			fix = "Inspect the policy record; the accepted prompt is used without policy updates."
		}
		r.add("wake_policy", status, s.Message, fix)
	}
	doctorFile(&r, "state.directory", cfg.Loop.StateDir, true)
	doctorStateAccess(&r, cfg.Loop.StateDir, doctorOSAccess)
	doctorDiskSpace(&r, cfg.Loop.StateDir)
	host := readHost(context.Background())
	if !*offline && cfg.Loop.Network.Enabled() {
		host.Session.DNS = hostcheck.System.ReadNames(context.Background())
	}
	doctorHost(&r, host)
	for _, name := range []string{control.FileName, state.FileName, "health.json", state.LogName, daemoninfo.FileName, report.DeliveryFile, "delivery.lock", report.SessionpipeGateFile, report.SessionpipeLock + ".lock"} {
		p := filepath.Join(cfg.Loop.StateDir, name)
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			doctorFile(&r, "state."+name, p, false)
		}
	}
	notifications := report.InspectDeliveries(cfg.Loop.StateDir)
	r.Notifications = &notifications
	doctorDeliveries(&r, notifications)
	ctl, ctlErr := control.Load(cfg.Loop.StateDir)
	if ctlErr != nil {
		fix := "Repair control.json before enabling supervision; do not discard an existing stop or pause."
		if _, remedy := controlFreezeDiagnostic(cfg); remedy != "" {
			fix = remedy
		}
		r.add("control", "error", "Control state could not be read.", fix)
	} else {
		if ctl.PendingTransfer != nil {
			r.add("transfer", "error", "BB transfer is pending; automatic work and resume are held.", "Inspect status for the transfer ID, then use transfer recover. Do not discard the recovery record.")
		} else if ctl.BBTarget != "" && (cfg.Loop.BB == nil || cfg.Loop.BB.Thread != ctl.BBTarget) {
			r.add("transfer", "error", "Configuration does not match the transferred BB target.", "Select the current loop configuration.")
		}
		r.ControlState = ctl.Summary()
		r.holds = controlHolds(ctl)
		r.add("control", "ok", "Control state: "+r.ControlState+".", "")
		if j := readLaunchJob(cfg.Loop.StateDir); j != nil {
			r.add("daemon.launch_job", "ok", "The daemon runs as the "+j.Kind+" job "+j.Label+", outside BB, so it keeps running when BB quits.", "End it with "+launchStopCommand(j.Kind, j.Label, j.Target)+" or by terminating its PID.")
		}
		r.Archived, r.ArchiveLapsed = loopArchive(cfg.Loop.StateDir, ctl)
		if wt := waitOf(cfg.Loop.StateDir, ctl); wt != nil {
			r.add("loop.wait", "ok", "The loop is "+wt.Text+".", "")
		}
		if a := r.Archived; a != nil {
			r.add("loop.archived", "ok", "The loop is archived "+archiveSince(a)+": it is listed apart, needs nobody and is checked by no daemon; warnings about its routes are not given.", "")
		}
		if a := r.ArchiveLapsed; a != nil {
			r.add("loop.archived", "warning", "An archive record "+archiveSince(a)+" is ignored: the loop supervises again, resumed by a build from before archiving.", "Run looptender unarchive -c "+shellQuote(cfg.Path())+" to remove the record, or pause the loop to archive it again.")
		}
	}
	switch v := describeUsageWatch(cfg.Loop.StateDir); {
	case v == nil:
	case v.Unreadable:
		r.add("usage_watch", "warning", "The usage watch setting cannot be read, so the watch is off.", "Set it again with usage-watch --account, or turn it off with usage-watch --off.")
	default:
		if known, _ := usageWatchAccountKnown(v.Account); !known {
			r.add("usage_watch", "warning", "The usage watch is on, but the accounts catalog has no entry for its account, so no quota is read.", "Name an entry from accounts list with usage-watch --account.")
		} else {
			r.add("usage_watch", "ok", "The usage watch is on: its account's quota is read every "+v.Every+", and the agent is warned once a window when it would run out within "+v.WarnWithin+".", "")
		}
	}
	st, stateErr := state.Load(cfg.Loop.StateDir)
	if stateErr != nil {
		r.add("state", "error", "Tick state could not be read.", "Inspect or restore state.json; preserve the active session and control file.")
	} else {
		doctorHeartbeat(&r, st, ctl, ctlErr == nil, *stale)
	}
	if cfg.FallbackSet != nil {
		if _, err := health.Load(cfg.Loop.StateDir); err != nil {
			r.add("health", "error", "Recorded fallback health could not be read.", "Inspect health.json before relying on fallbacks.")
		}
	}
	if stateErr == nil {
		r.Target = st.Target()
		a := cfg.Loop.Agent
		valid := true
		if r.Target != state.Primary {
			candidate, ok := effectiveRoutes(cfg, st).Find(r.Target)
			if !ok || candidate.Disabled {
				valid = false
				r.add("target", "error", "Recorded active target is missing or disabled in the fallback configuration.", "Review the intended target and use retarget explicitly before resuming.")
			} else if created, known := st.CandidateAgent(candidate); !known {
				valid = false
				r.add("target", "error", "Recorded active target starts a new BB thread at handoff, and no created thread is recorded for it.", "Retarget to the primary or another fallback before resuming.")
			} else {
				a = created
			}
		}
		if valid {
			ref := refOf(a)
			r.TargetAgent = &ref
			r.QuotaGroup = a.Group
		}
	}
	if current := os.Getenv("BB_THREAD_ID"); current != "" && cfg.Loop.BB != nil && current != cfg.Loop.BB.Thread {
		if c, err := control.Load(cfg.Loop.StateDir); err == nil && c.Ownership != nil && c.Ownership.ThreadID != current && !c.Ownership.FollowedFrom(current) {
			r.add("target.current_thread", "ok", "The configured primary is a different BB conversation from this caller, which is not the loop's owner; this command only reads.", "")
		} else {
			r.add("target.current_thread", "warning", "The configured primary is a different BB conversation from this caller.", "Review the configured thread ID; this command does not transfer supervision.")
		}
	}
	var hasBB bool
	var bbResolvedCLI, bbHostID string
	queryCtx, cancel := context.WithTimeout(e.ctx, *timeout)
	d := inspectDaemon(queryCtx, cfg.Loop.StateDir, version, *offline)
	cancel()
	billing := billingSourceFor(d)
	checkAgent := func(id string, a config.Agent) {
		if s := savedSession(cfg.Loop.StateDir, id, a.Adapter); s != nil {
			if r.Sessions == nil {
				r.Sessions = make(map[string]*sessionStatus)
			}
			r.Sessions[id] = s
			status := "unavailable"
			if s.State == "saved" {
				status = "ok"
			} else if s.State == "unavailable" {
				status = "warning"
			}
			r.add("agent."+id+".session", status, s.Message, "")
		}
		workspace, resolvedBB, hostID, permission := doctorAgentWithBB(e.ctx, &r, id, a, *offline, *timeout, run)
		if r.Archived == nil {
			doctorBillingEnvironment(&r, id, a, os.LookupEnv, billing)
			doctorAccountBilling(&r, id, a)
			doctorHeadlessPermission(&r, id, a, id != state.Primary && cfg.Loop.FollowsStandard())
			doctorAllowList(&r, id, a, cfg.Loop)
			doctorAwayHook(&r, id, a)
			doctorTaskAccess(&r, id, a, cfg.Loop)
			doctorRequestFolder(&r, id, a, cfg.Loop.StateDir)
			doctorCodexCompletion(&r, id, a, cfg.Loop.StateDir)
			if a.BB != nil && a.BB.Thread != "" {
				doctorBBCompletion(&r, id, permission, cfg.Loop.StateDir, *offline)
			}
		}
		if a.BB != nil {
			hasBB = true
			prefer := r.Target == id || (r.Target == "" && id == state.Primary)
			if resolvedBB != "" && (bbResolvedCLI == "" || prefer) {
				bbResolvedCLI = resolvedBB
			}
			if hostID != "" && (bbHostID == "" || prefer) {
				bbHostID = hostID
			}
		}
		if id == state.Primary && a.Sessionpipe != nil {
			doctorSessionpipeSession(e.ctx, &r, "agent."+id+".session", cfg.Loop.StateDir, *a.Sessionpipe, ctlErr == nil && ctl.AwaitingUser)
		}
		if id == state.Primary && a.WakesObserved() {
			doctorSessionpipeWake(&r, "agent."+id+".wake", cfg.Loop.StateDir, *a.Sessionpipe, time.Now(), cfg.Loop.Progress.MinWakeInterval.Duration)
		}
		if a.BB != nil && a.BB.Thread != "" {
			if *offline {
				r.add("agent."+id+".workspace", "unavailable", "Working-directory comparison skipped in offline mode.", "")
			} else if workspace == "" {
				r.add("agent."+id+".workspace", "unavailable", "BB did not verify this thread or report its working directory, so it was not compared with the progress repositories.", "")
			} else {
				status, message := workspaceVerdict(e.ctx, workspace, cfg.Loop.Progress.Repositories, *timeout)
				fix := ""
				if status == "warning" {
					fix = workspaceFix
				}
				r.add("agent."+id+".workspace", status, message, fix)
			}
		}
		if a.Custom != nil {
			if moves := a.Custom.FailoverMappings(cfg.Loop.Errors.FailoverOn); len(moves) > 0 {
				r.add("agent."+id+".failover", "warning", "This definition decides what moves work to a fallback: "+strings.Join(moves, "; ")+".", "Map only a real provider limit to a class the loop fails over on. Leave a refusal, a policy block or an account restriction unmapped: it is then unknown, which never moves work.")
			} else {
				r.add("agent."+id+".failover", "ok", "Nothing in this definition maps the agent's output to a class the loop fails over on.", "")
			}
		}
	}
	checkAgent("primary", cfg.Loop.Agent)
	defaultLogins := []loopRoute{{"primary", cfg.Loop.Agent}}
	enabledCandidates := 0
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			if c.Disabled {
				continue
			}
			if cfg.Loop.Agent.Group == "" || c.Group != cfg.Loop.Agent.Group {
				enabledCandidates++
			}
			checkAgent(c.ID, c.Agent)
			doctorACPFallbackUse(&r, c.ID, 0)
			if *acpChecks {
				doctorACPChecks(e.ctx, &r, c.ID, c.Agent, *timeout)
			}
			defaultLogins = append(defaultLogins, loopRoute{c.ID, c.Agent})
		}
	}
	doctorACPFallbackUse(&r, state.Primary, enabledCandidates)
	if *acpChecks {
		doctorACPChecks(e.ctx, &r, state.Primary, cfg.Loop.Agent, *timeout)
	}
	if r.Archived == nil {
		doctorDefaultLogins(&r, defaultLogins, d)
	}
	doctorBBConcurrencyLimit(e.ctx, &r, cfg.Loop.StateDir, hasBB, *offline, *timeout, bbResolvedCLI, bbHostID, run)
	doctorRouteAccounts(&r, cfg, "")
	if r.Archived == nil {
		doctorBillingLeftOut(&r, cfg)
		doctorMetered(&r, cfg, time.Now())
		doctorMeteredProviderCap(&r, cfg)
		doctorSecondAccounts(&r, cfg)
	}
	if home, err := os.UserHomeDir(); err == nil {
		doctorAccountDefaultDirectories(&r, doctorAccountsCatalog, home)
	}
	doctorRouter(e.ctx, &r, "", *offline)
	r.Daemon, r.NextCheck = &d, d.NextCheck
	schedulerStatus, buildStatus := "unavailable", "unavailable"
	if d.State == "responsive" {
		schedulerStatus = "ok"
		if d.ConfigUnavailableSince != nil {
			schedulerStatus = "error"
		}
	}
	if d.BinaryComparison == "match" {
		buildStatus = "ok"
	} else if d.BinaryComparison == "different" {
		buildStatus = "warning"
	}
	r.add("scheduler", schedulerStatus, d.Message, "Service installation and external schedulers are not verified; a responding daemon can still be waiting on a stuck check.")
	doctorServiceBootStart(e.ctx, &r, cfg.Loop.StateDir, *offline)
	doctorServicePath(&r, cfg)
	doctorConfiguredPrograms(&r, cfg)
	r.add("supervisor.live_version", buildStatus, "Live daemon build comparison: "+d.BinaryComparison+".", "A different build label does not establish which is newer; empty and dev labels cannot identify a build.")
	if b := describeBuildAdoption(cfg.Loop.StateDir, d, time.Now()); b != nil {
		status, fix := "ok", ""
		switch {
		case !b.Supervised:
			status, fix = "error", "Start supervision again; the installed build can be checked with its own validate command."
		case b.Outcome == adoptRefused || b.Outcome == adoptReturned || b.Outcome == "unreadable":
			status, fix = "warning", "Restarting supervision runs the installed build; set loop.daemon.adopt_installed_build: false to keep a daemon on the build it started with."
		}
		r.add("supervisor.build_change", status, b.Message, fix)
	}
	if !cfg.Loop.Daemon.AdoptsInstalledBuild() {
		r.add("supervisor.adopt_installed_build", "ok", "loop.daemon.adopt_installed_build is false: a running daemon keeps the build it started with until it is restarted.", "")
	}
	if *bbAutomation != "" {
		s := inspectBBAutomation(e.ctx, *bbCLI, *bbAutomation, *bbProject, *offline, *timeout, run)
		r.BBAutomation = &s
		doctorAutomationResult(&r, s)
	}
	doctorCheckVersion(&r, st.LastCheck, stateErr == nil, ctlErr == nil && !ctl.Enabled)
	r.add("supervisor.builds", "ok", "Builds: "+buildNames(st, d)+".", "")
	var followSch scheduleStatus
	if stateErr == nil && ctlErr == nil {
		followSch = describeSchedule(&cfg.Loop, st, ctl, &d, r.CheckedAt)
	}
	if answer, text := followsInstalls(d, followSch); answer != "unknown" || d.State == "responsive" {
		level, fix := "ok", ""
		if answer == "no" && d.version != dockBuildLabel(version) {
			level, fix = "warning", "Restart supervision to run the installed build: for a service, `looptender service install` again; otherwise end the daemon and start it with `looptender start --background`."
		}
		r.add("supervisor.follows_installs", level, "Daemon follows new installs: "+text+".", fix)
	}
	doctorFailedChecks(&r, st, stateErr == nil)
	doctorAgentPending(&r, cfg.Loop.StateDir, st.LastCheck)
	doctorAppFormat(&r, cfg.Loop.StateDir, time.Now())
	doctorReportChannel(&r, cfg.Loop.Report)
	doctorUnreadWorktrees(&r, cfg.Loop)
	doctorAgentReach(e.ctx, &r, cfg)
	doctorDaemonClaims(&r, st, stateErr == nil, d)
	held := loopHeld(ctl, ctlErr != nil)
	if r.Archived != nil {
		held = "archived"
	}
	doctorRoutes(&r, cfg, *path, st, stateErr == nil, held, r.CheckedAt)
	if !*telegramCheck {
		doctorTelegramNotices(&r, awayTelegramNotices())
	}
	if rep := cfg.Loop.Report; rep != nil && rep.Format == "telegram" && !*telegramCheck {
		if dir, err := resolveTelegramDir(""); err == nil {
			doctorTelegramPoller(&r, dir)
		}
	}
	if stateErr == nil {
		if ctl, err := control.Load(cfg.Loop.StateDir); err == nil {
			sch := describeSchedule(&cfg.Loop, st, ctl, &d, r.CheckedAt)
			if level, text, fix, ok := scheduleDoctorLine(sch); ok {
				r.add("supervisor.schedule", level, text, fix)
			}
			if t := tickCadenceSentence(sch, r.CheckedAt); t != "" && d.State != "responsive" {
				r.add("supervisor.ticks", "ok", "No daemon answers, and the loop is "+t+".", "")
			}
			noteTickCadence(&d, nil, sch, r.CheckedAt)
			r.NextCheck = d.NextCheck
			doctorCarryOn(&r, cfg, ctl, st, r.CheckedAt, *stale)
		}
	}
	if _, err := state.LoadLedger(cfg.Loop.StateDir); err != nil {
		r.add("supervisor.send_record", "error", "The send record sends.json cannot be read, so no check sends anything.", "Restore sends.json from a copy. Deleting it loses the record of sends not yet counted, which may then be repeated, and resets the count against loop.limits.max_sends.")
	} else {
		r.add("supervisor.send_record", "ok", "The send record sends.json is readable.", "")
	}
	if refusal := currentStartRefusal(cfg.Loop.StateDir, st.CheckedAt, d); refusal != nil && refusal.ServiceStopped {
		r.add("supervisor.service_stopped", "error", "Nothing supervises this loop: "+refusal.serviceSummary()+".", refusal.serviceFix())
	} else if refusal.ownershipStop() {
		r.add("supervisor.stopped", "error", "Nothing supervises this loop: "+refusal.sentence()+".", "Start supervision from the BB thread that owns the loop (looptender start --background from it), or with no BB_THREAD_ID from a terminal.")
	} else if refusal != nil {
		r.add("supervisor.start_refused", "warning", "Supervisor start refused: "+refusal.sentence()+".", "Start supervision from the BB thread that owns the loop, or transfer ownership deliberately first (enable --take-over from the new owning thread). A start from a terminal inherits that terminal's BB_THREAD_ID.")
	}
	if stateErr == nil && st.StartRefused != nil {
		fix := "Stop the daemon, make sure the looptender binary at its path is the one you mean to run, and start the daemon again. Nothing is sent or counted until then."
		if strings.Contains(st.StartRefused.Reason, winbatch.ErrUnsafe.Error()) {
			fix = "Correct what the reason names in the loop's configuration. Nothing is sent or counted until then."
		}
		if st.StartRefused.Reason == sessionpipe.ReasonLimitUnconfirmed {
			fix = "Make sure the tier-1 limits file is still written by sessionpipe and is private to your account; the limits check in this report says what it found. The next check tries again by itself. Nothing is sent or counted until then."
		}
		r.add("runner.wrapper", "error", fmt.Sprintf("No turn can be started, since %s: %s.", st.StartRefused.Since.Format(time.RFC3339), st.StartRefused.Reason), fix)
	}
	doctorTickBudget(&r, cfg.Loop)
	doctorNetworkCheck(e.ctx, &r, cfg.Loop, st, *offline, *path)
	r.add("probes", "unavailable", "No model requests or paid probes were made. Login status does not establish credential validity, model access, or quota health.", "Preview with fallbacks check --dry-run. Run fallbacks check without --dry-run only when you intend paid probes; manual probes are outside the scheduled daily cap.")
	return printDoctor(e, r, *asJSON)
}

func doctorCheckVersion(r *doctorReport, check *state.Check, stateReadable, disabled bool) {
	comparison := "unknown"
	if stateReadable {
		comparison = compareCheckVersion(check, r.Version)
	}
	switch comparison {
	case "match":
		r.add("supervisor.version", "ok", "The last recorded tick used this build label. This does not verify the currently running scheduler's binary.", "")
	case "different":
		if disabled {
			r.add("supervisor.version", "ok", "The last recorded tick used a different build label. The loop is disabled, so no scheduler is expected to run it and this is not judged.", "")
			break
		}
		r.add("supervisor.version", "warning", "The last recorded tick used a different build label; the scheduler may still use another binary.", "Compare the scheduler's executable with this installation; inspect a new tick before deciding whether the mismatch persists.")
	default:
		r.add("supervisor.version", "unavailable", "Comparable tick build history is unavailable; an empty or dev label cannot identify a build.", "Record a tick from a versioned binary, then compare it with the scheduler's executable.")
	}
}

func doctorTickBudget(r *doctorReport, l config.Loop) {
	message := fmt.Sprintf("One check's optional work is budgeted at %s.", l.TickTimeout.Duration)
	if l.TickTimeoutGrown() {
		message = fmt.Sprintf("One check's optional work is budgeted at %s: tick_timeout is not set and was raised from the %s default to fit fallbacks probe.timeout.", l.TickTimeout.Duration, config.DefaultTickTimeout)
	}
	if w := l.TickTimeoutWarning(); w != "" {
		r.add("supervisor.tick_timeout", "warning", message+" A slow check may outlast a five-minute scheduler timeout.", "With an external scheduler, raise its timeout or lower fallbacks probe.timeout; the daemon and managed services have no such timeout.")
		return
	}
	r.add("supervisor.tick_timeout", "ok", message, "")
}

func doctorNetworkCheck(ctx context.Context, r *doctorReport, l config.Loop, st state.File, offline bool, cfgPath string) {
	timeout := l.NetworkCheckTimeout()
	switch {
	case config.ObservedOnly(l.Adapter) && !l.Agent.WakesObserved():
		r.add("network.check", "ok", "This loop only observes its session and sends it nothing, so it never makes the connectivity check; it was not tested.", "")
		return
	case !l.Network.Enabled():
		r.add("network.check", "ok", "The connectivity check is off; wakes, re-prompts, handoffs and probes are attempted whatever the network is doing.", "")
		return
	case timeout == 0:
		r.add("network.check", "warning", l.NetworkCheckWarning(), "")
		return
	}
	if offline {
		r.add("network.check", "unavailable", "The connectivity check was not tested because --offline was given.", "Run doctor without --offline to test it.")
		return
	}
	found := netretry.Probe{URL: l.Network.URL, Command: l.Network.Command, Timeout: timeout}.Check(ctx)
	advice := adviseNetworkCheck(found, l.Network, st.NetworkDistrusted, cfgPath)
	r.add("network.check", advice.Status, advice.Message, advice.Fix)
}

func doctorFailedChecks(r *doctorReport, st state.File, stateReadable bool) {
	switch {
	case !stateReadable:
		r.add("supervisor.failed_checks", "unavailable", "Check history is unavailable.", "")
	case st.FailedChecks == 0:
		r.add("supervisor.failed_checks", "ok", "The last recorded check completed.", "")
	case st.LastCheck != nil && st.LastCheck.Outcome == "succeeded" && st.LastCheck.ObservedState == "unknown":
		r.add("supervisor.failed_checks", "warning", fmt.Sprintf("The last %d recorded checks in a row failed to observe or act, since %s; the last one read the agent's state as unknown.", st.FailedChecks, st.FailedSince.Format(time.RFC3339)), "Find out why the agent's status cannot be told: run the status command or the provider CLI the loop uses. Nothing is sent while the state is unknown.")
	default:
		r.add("supervisor.failed_checks", "warning", fmt.Sprintf("The last %d recorded checks in a row failed to observe or act, since %s.", st.FailedChecks, st.FailedSince.Format(time.RFC3339)), "Run `looptender status` for the reason of the last check and read the errors in the run log; fix the provider CLI, network or repository it names.")
	}
}

func printDoctor(e env, r doctorReport, asJSON bool) int {
	code := exitOK
	for _, c := range r.Checks {
		if c.Status == "error" {
			code = exitFailed
		}
	}
	if asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return code
	}
	fmt.Fprintf(e.stdout, "looptender doctor (%s)\n", r.Version)
	fmt.Fprintln(e.stdout, doctorVerdict(r))
	if r.Loop != "" {
		fmt.Fprintf(e.stdout, "loop: %s; control: %s; target: %s\n", r.Loop, r.ControlState, r.Target)
	}
	printDevice(e.stdout, "device: %s\n", r.Device)
	if r.TargetAgent != nil {
		fmt.Fprintf(e.stdout, "agent: %s; provider: %s; quota group: %s\n", r.TargetAgent.Adapter, r.TargetAgent.Provider, r.QuotaGroup)
		if r.TargetAgent.BBThread != "" {
			fmt.Fprintf(e.stdout, "thread: %s\n", r.TargetAgent.BBThread)
		} else if r.TargetAgent.Workdir != "" {
			fmt.Fprintf(e.stdout, "project: %s\n", r.TargetAgent.Workdir)
		}
	}
	if r.LastCheckAt != nil {
		fmt.Fprintf(e.stdout, "last check: %s\n", when(*r.LastCheckAt))
	}
	fmt.Fprintf(e.stdout, "next check: %s\n", r.NextCheck)
	if r.Daemon != nil && r.Daemon.State == "responsive" {
		fmt.Fprintf(e.stdout, "daemon: %s; dry run %t; live build %s\n", r.Daemon.Phase, r.Daemon.DryRun, r.Daemon.BinaryComparison)
	}
	if r.Router != nil {
		stateWord := "off"
		if r.Router.Enabled {
			stateWord = "on"
		}
		fmt.Fprintf(e.stdout, "router: %s (directory %s, answering %v, pointed %d, service %s)\n", stateWord, r.Router.Directory, r.Router.Answering, r.Router.PointedCount, r.Router.Service)
	}
	for _, c := range r.Checks {
		fmt.Fprintf(e.stdout, "[%s] %s: %s\n", c.Status, c.ID, c.Message)
		if c.Fix != "" {
			fmt.Fprintf(e.stdout, "  %s\n", c.Fix)
		}
	}
	ids := make([]string, 0, len(r.Sessions))
	for id := range r.Sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if s := r.Sessions[id]; s.ID != "" {
			fmt.Fprintf(e.stdout, "saved session (%s): %s (live identity unverified)\n", id, s.ID)
		}
	}
	return code
}

func doctorHeartbeat(r *doctorReport, st state.File, ctl control.File, controlKnown bool, stale time.Duration) {
	if st.CheckedAt.IsZero() {
		status := "unavailable"
		if controlKnown && ctl.Enabled {
			status = "warning"
		}
		r.add("heartbeat", status, "No completed tick is recorded.", "After reviewing setup, run a tick or start your supervisor; enable alone does not schedule checks.")
		return
	}
	r.LastCheckAt = &st.CheckedAt
	age := r.CheckedAt.Sub(st.CheckedAt)
	switch {
	case age < -time.Minute:
		r.add("heartbeat", "warning", "The last check is in the future.", "Check host clocks and whether --now was used for a test tick.")
	case age > stale && controlKnown && !ctl.Enabled:
		r.add("heartbeat", "ok", "The last check exceeds the configured stale-after threshold. The loop is disabled, so no check is expected and this is not judged.", "")
	case age > stale:
		r.add("heartbeat", "warning", "The last check exceeds the configured stale-after threshold.", "Inspect the supervisor and its logs, or adjust --stale-after above your external scheduler interval.")
	default:
		r.add("heartbeat", "ok", "A tick was recorded within the configured threshold; this is historical evidence, not a live scheduler check.", "")
	}
}

func doctorFile(r *doctorReport, id, path string, directory bool) {
	var info os.FileInfo
	var err error
	if directory {
		info, err = os.Stat(path)
	} else {
		info, err = snapshot.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			info, err = os.Stat(path)
		}
	}
	if errors.Is(err, os.ErrNotExist) && directory {
		r.add(id, "unavailable", "Runtime directory does not exist yet.", "It is created by control commands or ticks; doctor leaves it untouched.")
		return
	}
	if err != nil {
		r.add(id, "error", "Configured file or directory is missing or inaccessible.", "Check the configured path and access permissions.")
		return
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		r.add(id, "error", "Configured path has the wrong file type.", "Use a directory for state and regular files for configuration, task, and records.")
		return
	}
	open := os.Open
	if !directory {
		open = snapshot.Open
	}
	f, err := open(path)
	if err != nil {
		r.add(id, "error", "Configured path could not be opened for reading.", "Review its access permissions.")
		return
	}
	_ = f.Close()
	doctorFileMetadata(r, id, path, directory, info)
}

func doctorPromptFile(r *doctorReport, path string, s *wakePolicyStatus) {
	if s == nil || s.Source == prompt.PolicyUnavailable {
		r.add("task", "error", "Prompt content is unavailable.", "Inspect the prompt file and its access.")
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		r.add("task", "unavailable", "Prompt content was read, but current permission metadata is unavailable.", "")
		return
	}
	doctorFileMetadata(r, "task", path, false, info)
}

func doctorFileMetadata(r *doctorReport, id, path string, directory bool, info os.FileInfo) {
	doctorACL(r, id+".acl", path, directory, doctorACLMetadata)
	if runtime.GOOS == "windows" {
		r.add(id, "unavailable", "Configured path is readable; Windows mode bits do not establish privacy. See the separate DACL metadata check; runtime access is checked separately for supported paths.", "Review access permissions for private configuration and state.")
	} else if info.Mode().Perm()&0o077 != 0 {
		r.add(id, "warning", "Configured path grants group or other access.", "Review permissions; keep task, account references, and runtime records private. Doctor never changes permissions.")
	} else {
		r.add(id, "ok", "Configured path is readable and has owner-only Unix mode bits. This mode-bit check does not establish write access or ACL privacy.", "")
	}
}

func doctorAgent(ctx context.Context, r *doctorReport, id string, a config.Agent, offline bool, timeout time.Duration, run doctorRun) (workspace string) {
	ws, _, _, _ := doctorAgentWithBB(ctx, r, id, a, offline, timeout, run)
	return ws
}

func doctorAgentWithBB(ctx context.Context, r *doctorReport, id string, a config.Agent, offline bool, timeout time.Duration, run doctorRun) (workspace, resolvedBBCLI, bbHostID string, permission bbThreadPermission) {
	prefix := "agent." + id
	var cli, accountKey, workdir string
	var extraArgs []string
	var env map[string]string
	switch {
	case a.BB != nil:
		cli = a.BB.CLI
	case a.Claude != nil:
		cli, accountKey, env = a.Claude.CLI, "CLAUDE_CONFIG_DIR", a.Claude.Env
		workdir, extraArgs = a.Claude.Workdir, a.Claude.ExtraArgs
	case a.Codex != nil:
		cli, accountKey, env = a.Codex.CLI, "CODEX_HOME", a.Codex.Env
		workdir, extraArgs = a.Codex.Workdir, a.Codex.ExtraArgs
	case a.Cursor != nil:
		cli, workdir, env = a.Cursor.CLI, a.Cursor.Workdir, a.Cursor.Env
		r.add(prefix+".account", "unavailable", "Grok Build (formerly Cursor) quota, usage windows and reset times have no structured interface and are not checked. Account identity is never displayed; existing CLI configuration and environment are inherited.", "")
		r.add(prefix+".models", "unavailable", doctorCursorModels(a.Cursor.Model), "Check the model with Grok Build's own model listing; doctor does not parse it.")
		r.add(prefix+".workspace", "unavailable", "Whether Grok Build trusts the configured project directory cannot be checked. In a directory it does not trust, every turn exits with an error before it starts; keepgoing never passes a trust or approval flag.", "Open the project once with Grok Build's own CLI and answer its trust question before starting supervision.")
		if a.Cursor.ACP() {
			r.add(prefix+".capabilities", "unavailable", grokACPNotice, "Review docs/cursor.md#the-acp-transport before starting supervision.")
		} else {
			r.add(prefix+".capabilities", "unavailable", initCursorNotice, "Review the Grok Build integration limits before starting supervision.")
		}
	case a.Antigravity != nil:
		cli, workdir, env = a.Antigravity.CLI, a.Antigravity.Workdir, a.Antigravity.Env
		r.add(prefix+".mode", "ok", a.Antigravity.ModeDescription(), "")
		r.add(prefix+".account", "unavailable", "Antigravity login is inherited from the environment; doctor does not verify account identity or query /usage. Use `looptender accounts usage` for model-free quota reads.", "")
		r.add(prefix+".capabilities", "unavailable", "Antigravity runs as a standalone ACP loop (`agy acp --stdio`). Permission requests and questions sent as ACP forms hold the loop for a person; a question asked only in message text cannot be distinguished from a returned turn. Fallbacks and switch-back need antigravity.model.", "Review docs/antigravity.md before running unattended loops.")
	case a.ACP != nil:
		doctorACP(ctx, r, prefix, a.ACP, offline, timeout)
		return
	case a.Sessionpipe != nil:
		doctorSessionpipe(ctx, r, prefix, a.Sessionpipe, offline, timeout, run)
		return
	case a.Custom != nil:
		workdir, env = a.Custom.Workdir, a.Custom.Env
		spec, set, ok := runner.Resolve(a)
		if !ok {
			r.add(prefix+".cli", "error", "The defined agent has no usable definition.", "Run validate and correct the custom agent's definition.")
			return
		}
		if info, err := os.Stat(workdir); err != nil || !info.IsDir() {
			r.add(prefix+".workdir", "error", "The defined agent's working directory is missing or not a directory.", "Correct custom.workdir; a relative path resolves against the configuration file.")
		} else {
			r.add(prefix+".workdir", "ok", "The defined agent's working directory exists.", "")
		}
		d := a.Custom.Definition
		commands := []struct {
			id, name string
			argv     config.Argv
		}{{".cli", "start", d.Start}, {".cli.resume", "resume", d.Resume}}
		if d.Probe != nil {
			commands = append(commands, struct {
				id, name string
				argv     config.Argv
			}{".cli.probe", "probe", d.Probe.Argv})
		}
		if d.Limits != nil {
			commands = append(commands, struct {
				id, name string
				argv     config.Argv
			}{".cli.limits", "limits", d.Limits.Argv})
		}
		for _, c := range commands {
			if len(c.argv) == 0 || len(c.argv[0].Parts) != 1 {
				continue
			}
			if c.id != ".cli" && c.argv[0].Parts[0] == set.CLI {
				continue
			}
			if _, err := exec.LookPath(c.argv[0].Parts[0]); err != nil {
				r.add(prefix+c.id, "error", "The defined agent's "+c.name+" executable is missing or not executable.", "Install it or correct the first argument of the definition's "+c.name+" command and the scheduler PATH. A path resolves against the configuration file.")
			} else {
				r.add(prefix+c.id, "ok", "The defined agent's "+c.name+" executable resolves. It was not run.", "")
			}
		}
		can, cannot := spec.Abilities()
		r.add(prefix+".capabilities", "ok", "Defined agent "+spec.Provider+". keepgoing can: "+strings.Join(can, "; ")+".", "")
		if len(cannot) > 0 {
			r.add(prefix+".limits", "unavailable", "With this definition keepgoing cannot: "+strings.Join(cannot, "; ")+".", "Declare the capability with the rule that lets it be observed, if the agent's documented interface supports it.")
		}
		if spec.Probe.Command != nil {
			r.add(prefix+".probe", "warning", "The probe is the command the definition gives, with a fixed short prompt. keepgoing cannot tell what it does: if it is the agent's ordinary turn command, each probe is a full paid turn with tools and side effects.", "Use the agent's cheapest documented check for the probe, and see fallbacks check --dry-run for when probes run.")
		}
		r.add(prefix+".account", "unavailable", "A defined agent's account and login are not queried; its environment is passed through.", "")
		return
	case a.Process != nil:
		r.add(prefix+".cli", "unavailable", "Custom process commands are not executed by doctor.", "Check their structured status contract separately.")
		return
	}
	if accountKey != "" {
		if path, ok := env[accountKey]; ok {
			if !filepath.IsAbs(path) {
				r.add(prefix+".account", "warning", "The explicit account directory is not absolute; its value is not displayed.", "Set an absolute existing account directory so turns and checks use the same account.")
			} else {
				info, err := os.Stat(path)
				if err != nil || !info.IsDir() {
					r.add(prefix+".account", "error", "The explicit account directory is missing or inaccessible; its value is not displayed.", "Check the target's account-directory override. Do not create or switch logins to repair diagnostics.")
				} else {
					r.add(prefix+".account", "ok", "Explicit account directory exists; credentials and account identity were not read.", "")
				}
			}
		} else {
			r.add(prefix+".account", "unavailable", "Account selection inherits the launching environment and provider defaults.", "Check the scheduler's environment; doctor does not infer a subscription from directory names.")
		}
	}
	resolved, err := exec.LookPath(cli)
	if err != nil {
		r.add(prefix+".cli", "error", "Configured CLI is missing or not executable.", "Install the supported CLI or correct its configured path and the scheduler PATH.")
		r.add(prefix+".login", "unavailable", "Login status cannot be queried without the configured CLI.", "")
		return
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		r.add(prefix+".cli", "error", "Configured CLI path could not be resolved.", "Check the launching directory and configured executable.")
		r.add(prefix+".login", "unavailable", "Login status cannot be queried without the configured CLI.", "")
		return
	}
	r.add(prefix+".cli", "ok", "Configured CLI resolves to an executable.", "")
	if workdir != "" {
		if info, err := os.Stat(workdir); err != nil || !info.IsDir() {
			r.add(prefix+".workdir", "error", "The working directory is missing or not a directory, so no turn can start there.", "Create it or correct the adapter's workdir; doctor does not create it.")
			r.add(prefix+".login", "unavailable", "Login status is not queried without the working directory.", "")
			r.add(prefix+".version", "unavailable", "CLI version is not queried without the working directory.", "")
			return
		}
	}
	if offline {
		r.add(prefix+".login", "unavailable", "Login status query skipped in offline mode.", "")
		r.add(prefix+".version", "unavailable", "CLI version query skipped in offline mode.", "")
		if a.BB != nil {
			r.add(prefix+".target", "unavailable", "BB target query skipped in offline mode.", "")
		}
		return
	}
	call := func(args ...string) ([]byte, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return run(cmdCtx, resolved, args, env, workdir)
	}
	out, err := call("--version")
	version := ""
	if err == nil {
		version = doctorAgentVersion(a.Adapter, out)
		if a.Cursor != nil && a.Cursor.ACP() && version == "" {
			version = doctorGrokBinaryVersion(out)
		}
	}
	printCursor := a.Cursor != nil && !a.Cursor.ACP()
	grokBinary, cursorCLI := "", false
	if err == nil && printCursor {
		grokBinary = doctorGrokBinaryVersion(out)
		cursorCLI = version != ""
	}
	if err != nil {
		r.add(prefix+".version", "unavailable", "CLI version command failed, timed out, or exceeded its output limit.", "Check the executable and supported --version interface; raw output is withheld.")
	} else if grokBinary != "" {
		doctorCursorGrokBinaryVersion(r, prefix+".version", grokBinary, a.Cursor.FreshStartVersions)
	} else if v := version; v != "" && printCursor {
		doctorCursorVersion(r, prefix+".version", v)
	} else if v != "" {
		doctorAgentTestedVersion(r, prefix+".version", a, v)
	} else {
		r.add(prefix+".version", "unavailable", "CLI returned an unrecognized version format; raw output is withheld.", "Check the installed CLI version manually.")
	}
	if a.BB != nil {
		resolvedBBCLI = resolved
		r.add(prefix+".login", "unavailable", "BB-managed provider authentication is not queried by doctor.", "Verify the selected account through BB's provider controls.")
		if a.BB.NewThread && a.BB.Thread == "" {
			r.add(prefix+".target", "unavailable", "This fallback starts a new BB thread at handoff; there is no thread to inspect until then.", "")
		} else {
			out, err := call("thread", "show", a.BB.Thread, "--json")
			workspace = doctorBB(r, prefix+".target", a.BB.Thread, out, err)
			if err == nil {
				bbHostID = bb.ParseThreadHostID(out)
				permission = readBBThreadPermission(out, a.BB.Thread, func() ([]byte, error) { return call(bbSandboxSettingArgs()...) })
			}
		}
	} else if len(extraArgs) > 0 && (a.Claude == nil || !onlyAllowsTools(extraArgs)) {
		r.add(prefix+".login", "unavailable", "Login status skipped because extra_args may change the turn's authentication configuration.", "Verify the effective account with the provider's controls; doctor does not replay arbitrary turn arguments.")
	} else if a.Claude != nil {
		out, err := call("auth", "status", "--json")
		doctorClaudeLoginWithBasis(r, prefix+".login", out, err, a.BillingBasis())
	} else if a.Cursor != nil && a.Cursor.ACP() {
		doctorGrokACPLogin(r, prefix+".login", a, env)
	} else if a.Cursor != nil {
		if doctorCursorEnvCredential(env) {
			r.add(prefix+".login", "unavailable", "A Grok Build API key or token is supplied through the environment. The status command describes the stored login, which may not be the credential a turn uses, so it was not queried.", "Verify the key with Grok Build; doctor does not read or test it.")
		} else if grokBinary != "" {
			r.add(prefix+".login", "unavailable", "Login status was not queried: this executable is the Grok binary, which has no status command and would read the word as a prompt.", "Check the login with Grok Build's own commands; doctor never signs in or out. With cursor.transport: acp, doctor reports the stored login file instead.")
		} else if !cursorCLI {
			r.add(prefix+".login", "unavailable", "Login status was not queried: the executable did not identify itself as an agent CLI version whose status command is known.", "Check the installed CLI version and its login by hand; doctor never signs in or out.")
		} else {
			out, err := call("status", "--format", "json")
			doctorCursorLogin(r, prefix+".login", out, err)
		}
	} else if a.Codex != nil {
		_, err := call("login", "status")
		doctorCodexLogin(r, prefix+".login", err)
	} else if a.Antigravity != nil {
		if !doctorVersionAtLeast(version, antigravityLoginStatusSince) {
			r.add(prefix+".login", "unavailable", "Login status was not queried: `agy login --status` is documented from agy "+antigravityLoginStatusSince+", and this CLI did not report that version or a later one.", antigravityLoginFix)
		} else {
			_, err := call("login", "--status")
			doctorAntigravityLogin(r, prefix+".login", err)
		}
	}
	return workspace, resolvedBBCLI, bbHostID, permission
}

func doctorBBConcurrencyLimit(ctx context.Context, r *doctorReport, stateDir string, hasBB, offline bool, timeout time.Duration, resolvedCLI, hostID string, run doctorRun) {
	if !hasBB {
		return
	}
	hint := bbConcurrencyHint(&bb.ConcurrencyLimit{HostID: hostID})
	add := func(status, msg, fix string) {
		r.insertAfter("host.load", doctorCheck{
			ID:      "host.bb_concurrency_limit",
			Status:  status,
			Message: msg,
			Fix:     fix,
		})
	}
	if offline {
		add("unavailable", "BB host concurrency limit query skipped in offline mode.", "Check live status with `bb concurrency-limit status --json`; adjust with `"+hint+"`.")
		return
	}
	if resolvedCLI == "" {
		add("unavailable", "BB host concurrency limit could not be queried because the BB CLI executable could not be resolved.", "Fix the configured BB CLI path; inspect with `bb concurrency-limit status --json` and adjust with `"+hint+"`.")
		return
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := run(cmdCtx, resolvedCLI, []string{"concurrency-limit", "status", "--json"}, nil, "")
	if err == nil {
		if lim, perr := bb.ParseConcurrencyLimit(out, hostID); perr == nil {
			checkedAt := time.Now().UTC()
			lim.CheckedAt = &checkedAt
			r.BBConcurrency = &lim
			if info, serr := os.Stat(stateDir); serr == nil && info.IsDir() {
				_ = state.SaveBBConcurrency(stateDir, &state.BBConcurrency{
					CheckedAt:            checkedAt,
					HostID:               lim.HostID,
					HostStatus:           lim.HostStatus,
					EffectiveLimit:       lim.EffectiveLimit,
					AutomaticLimit:       lim.AutomaticLimit,
					AvailableParallelism: lim.AvailableParallelism,
					Override:             lim.Override,
					GlobalLimit:          lim.GlobalLimit,
				})
			}
			add("ok", "BB effective host concurrency limit is "+bbConcurrencySummary(&lim)+".", "Adjust this host's limit with: "+bbConcurrencyHint(&lim)+".")
			return
		}
	}
	add("unavailable", "BB host concurrency limit could not be read from the configured BB CLI (older BB without the command, error, malformed output, or timeout); host checks still stand.", "Check `bb concurrency-limit status --json`; adjust with `"+hint+"`.")
}

var doctorVersionPattern = regexp.MustCompile(`^(?:(?:codex-cli|claude|Claude Code|bb|bb version) )?v?([0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6})(?: \(Claude Code\))?$`)

func doctorVersion(raw []byte) string {
	m := doctorVersionPattern.FindStringSubmatch(strings.TrimSpace(string(raw)))
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

func doctorBB(r *doctorReport, id, expected string, raw []byte, cmdErr error) string {
	var resp struct {
		OK    *bool `json:"ok"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
		Thread *struct {
			ID         string `json:"id"`
			ArchivedAt any    `json:"archivedAt"`
			DeletedAt  any    `json:"deletedAt"`
		} `json:"thread"`
		Environment *struct {
			Path string `json:"path"`
		} `json:"environment"`
	}
	if json.Unmarshal(raw, &resp) == nil {
		if resp.Error != nil && resp.Error.Code == "thread_not_found" {
			r.add(id, "error", "Configured BB thread does not exist.", "Select the intended existing thread; doctor does not create or transfer it.")
			return ""
		}
		if cmdErr == nil && (resp.OK == nil || *resp.OK) && resp.Error == nil && resp.Thread != nil && resp.Thread.ID == expected {
			if resp.Thread.ArchivedAt != nil || resp.Thread.DeletedAt != nil {
				r.add(id, "error", "Configured BB thread is archived or deleted.", "Review the intended target before resuming.")
				return ""
			}
			r.add(id, "ok", "BB returned the configured thread identity; conversation content was not inspected.", "")
			if resp.Environment != nil {
				return resp.Environment.Path
			}
			return ""
		}
	}
	r.add(id, "unavailable", "BB target identity could not be verified from the command's structured response.", "Check BB availability and the configured thread ID. Raw output and error text are withheld.")
	return ""
}

func doctorExec(ctx context.Context, cli string, args []string, overrides map[string]string, workdir string) ([]byte, error) {
	return doctorExecLimit(64*1024)(ctx, cli, args, overrides, workdir)
}

func doctorExecLimit(limit int) doctorRun {
	return func(ctx context.Context, cli string, args []string, overrides map[string]string, workdir string) ([]byte, error) {
		return doctorExecBounded(ctx, cli, args, overrides, workdir, limit)
	}
}

func doctorExecBounded(ctx context.Context, cli string, args []string, overrides map[string]string, workdir string, limit int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Dir = workdir
	cmd.WaitDelay = time.Second
	cmd.Env = os.Environ()
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cmd.Env = append(cmd.Env, k+"="+overrides[k])
	}
	buf := &doctorBuffer{remaining: limit}
	cmd.Stdout = buf
	cmd.Stderr = io.Discard
	winbatch.Quote(cmd)
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if buf.exceeded {
		return nil, errors.New("diagnostic output limit exceeded")
	}
	return buf.Bytes(), err
}

type doctorBuffer struct {
	buffer    bytes.Buffer
	remaining int
	exceeded  bool
}

func (b *doctorBuffer) Write(p []byte) (int, error) {
	if len(p) > b.remaining {
		b.exceeded = true
		return 0, errors.New("diagnostic output limit exceeded")
	}
	b.remaining -= len(p)
	return b.buffer.Write(p)
}

func (b *doctorBuffer) Bytes() []byte { return b.buffer.Bytes() }

func doctorAgentVersion(adapter string, raw []byte) string {
	if adapter == "cursor" {
		v := strings.TrimSpace(string(raw))
		if config.CursorVersionPattern.MatchString(v) {
			return v
		}
		return ""
	}
	return doctorVersion(raw)
}

func doctorVariables(r *doctorReport) {
	location := map[envvar.Var]bool{}
	for _, v := range envvar.Locations {
		location[v] = true
	}
	var earlier []string
	for _, v := range envvar.Set {
		id := "environment." + strings.ToLower(string(v))
		switch _, name, err := v.Path(); {
		case location[v] && err != nil:
			if v != envvar.SessionDir {
				r.add(id, "error", v.Name()+" and "+v.Legacy()+" are set to different places. Commands that read either refuse until they agree.", "Unset "+v.Legacy()+", or set both to the same place.")
			}
		case !location[v] && v.Disagrees():
			r.add(id, "warning", v.Name()+" and "+v.Legacy()+" are set to different values. "+v.Name()+" is the one used.", "Unset "+v.Legacy()+".")
		case name == v.Legacy():
			earlier = append(earlier, name)
		}
	}
	if len(earlier) > 0 {
		r.add("environment.earlier_names", "ok", "Read under an earlier name: "+strings.Join(earlier, ", ")+". Earlier names still work; the current names begin "+envvar.Prefix+" in place of "+envvar.LegacyPrefix+".", "")
	}
}

func doctorUserDirectory(r *doctorReport, f userdir.Found) {
	const holds = "the loop registry, the standard route list, session claims and the panel's files"
	const guide = "See \"Per-user directories\" in docs/configuration.md."
	list := func(paths []string) string { return strings.Join(paths, ", ") }
	linked := ""
	if len(f.Linked) > 0 {
		linked = " In " + list(f.Linked) + " the two names are one directory, one being a link to the other."
	}
	switch {
	case f.Name == userdir.LegacyName && len(f.Unread) > 0:
		r.add("user.directory", "warning", "Per-user files ("+holds+") are read from directories named "+userdir.LegacyName+", the tool's earlier name ("+doctorUsed(f)+"). These, kept under the name "+userdir.Name+", are not read while that is so: "+list(f.Unread)+". A loop registered only there is not listed, and a route list there is not followed. Session claims are honoured under both names, so loops run by this release or later never act on one session at once."+linked,
			"Nothing is removed or moved for you, and nothing here needs removing. "+guide)
	case f.Name == userdir.LegacyName && len(f.Unknown) > 0:
		r.add("user.directory", "warning", "Per-user files ("+holds+") are kept in directories named "+userdir.LegacyName+", the tool's earlier name, because "+doctorUsed(f)+"."+linked,
			"Make "+list(f.Unknown)+" readable by this user, so what it holds can decide the name. "+guide)
	case f.Name == userdir.LegacyName:
		r.add("user.directory", "ok", "Per-user files ("+holds+") are kept in directories named "+userdir.LegacyName+", the tool's earlier name, because "+doctorUsed(f)+". Nothing is moved; a computer without them uses "+userdir.Name+"."+linked, "")
	default:
		r.add("user.directory", "ok", "Per-user files ("+holds+") are kept in directories named "+userdir.Name+" under the user configuration and state directories."+linked, "")
	}
}

func doctorUsed(f userdir.Found) string {
	switch {
	case len(f.Used) > 0 && len(f.Unknown) > 0:
		return "this computer already has them there: " + strings.Join(f.Used, ", ") + "; and " + strings.Join(f.Unknown, ", ") + " could not be inspected"
	case len(f.Used) > 0:
		return "this computer already has them there: " + strings.Join(f.Used, ", ")
	case len(f.Unknown) > 0:
		return strings.Join(f.Unknown, ", ") + " could not be inspected, which counts as the earlier name"
	}
	return "an entry of that name was found"
}

func doctorRouteAccounts(r *doctorReport, cfg *config.Config, catalogDir string) {
	results, readable := routeAccountChecks(cfg, catalogDir)
	if !readable {
		r.add("accounts.catalog", "warning", "The accounts catalog could not be read, so the accounts routes name were not compared with it. Supervision is not affected.", "Run looptender accounts list to see why.")
	}
	for _, x := range results {
		id := "agent." + x.ID + ".account"
		text := accounts.RouteCheckText(x.Check)
		switch {
		case x.Refused:
			r.add(id, "error", "Account "+x.Account+": "+text+".", "Set this route's account to the ID of a catalog entry for the same provider and directory (looptender accounts list), or remove it.")
		case x.Check == accounts.RouteCatalogUnavailable:
		case x.Check == accounts.RouteNotInCatalog:
			r.add(id, "warning", "Account "+x.Account+": "+text+". This BB thread route's account is assigned by you; not verified.", "Check the ID with looptender accounts list.")
		case x.Check == accounts.RouteNotVerified:
			r.add(id, "ok", "Account "+x.Label+": "+text+". BB has no account per thread.", "")
		default:
			r.add(id, "ok", "Account "+x.Label+": "+text+".", "")
		}
	}
}
