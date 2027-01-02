package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/lock"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/state"
)

type startReady func(control.File, bool) error

type startAcknowledgedKey struct{}

func withStartAcknowledged(ctx context.Context, done func()) context.Context {
	return context.WithValue(ctx, startAcknowledgedKey{}, done)
}

func startAcknowledged(ctx context.Context) {
	if done, ok := ctx.Value(startAcknowledgedKey{}).(func()); ok {
		done()
	}
}

var startGoalInput io.Reader = os.Stdin

func startCommand(e env, args []string, ready startReady) int {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	foreground := fs.Bool("foreground", false, "run in this terminal (default)")
	background := fs.Bool("background", false, "detach the daemon; return after startup succeeds")
	allowShare := fs.Bool("allow-second-loop", false, "start this loop even though another enabled loop supervises the same session")
	asJSON := fs.Bool("json", false, "with --background: print the result as one JSON object; with --foreground: print each check as a line of JSON on a terminal too")
	routine := fs.String("routine", "", "scheduler entry that started this loop: source/routine or source/routine/invocation")
	var goal startGoalOptions
	fs.StringVar(&goal.goal, "goal", "", "a plain text file holding the goal: sets up a loop for it in this project, shows one review, and on a typed yes starts a headless agent that reads the file every turn; a person's step, from a terminal (see docs/any-editor.md)")
	fs.StringVar(&goal.agent, "agent", "", "with --goal: claude or codex (default: the one that is installed; with both, the first route of your standard list, else a question)")
	fs.StringVar(&goal.project, "project", "", "with --goal: the Git project the agent works in (default: this folder, else the goal file's folder)")
	fs.StringVar(&goal.name, "name", "", "with --goal: the loop's name (default: the project folder's name and the goal file's name)")
	fs.BoolVar(&goal.readOnly, "read-only", false, "with --goal: add no permission to the agent, so it keeps its own settings and may be unable to change files or finish")
	fs.BoolVar(&goal.progressBeside, "progress-beside", false, "with --goal, on macOS and Linux: also write the progress file beside the goal file, as NAME.progress.md in its folder, which the review names")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if goal.goal != "" {
		set := map[string]bool{}
		fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
		if fs.NArg() != 0 || ready != nil || (*foreground && *background) || set["c"] || set["json"] || set["routine"] || set["allow-second-loop"] {
			e.errf("start: --goal takes --agent, --project, --name, --read-only, --progress-beside and --foreground or --background, and nothing else")
			return exitUsage
		}
		goal.foreground = *foreground
		return startFromGoal(e, goal, startGoalInput, exec.LookPath)
	}
	if goal.agent != "" || goal.project != "" || goal.name != "" || goal.readOnly || goal.progressBeside {
		e.errf("start: --agent, --project, --name, --read-only and --progress-beside apply only with --goal")
		return exitUsage
	}
	if fs.NArg() != 0 || (*foreground && *background) || (ready != nil && *background) {
		e.errf("start: choose --foreground or --background, with no positional arguments")
		return exitUsage
	}
	if *asJSON && !*background && !*foreground {
		e.errf("start: --json needs --background or --foreground")
		return exitUsage
	}
	if !*asJSON && !*background && ready == nil {
		e = plainChecks(e)
	}
	*asJSON = *asJSON && *background
	routineSet := false
	fs.Visit(func(fl *flag.Flag) { routineSet = routineSet || fl.Name == "routine" })
	if routineSet {
		r, err := rd.ParseRoutine(*routine)
		if err != nil {
			e.errf("%s", routineUsageMsg)
			if *asJSON {
				_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitUsage, Reason: "invalid_routine"})
			}
			return exitUsage
		}
		e.ctx = context.WithValue(e.ctx, routineKey{}, r)
	}
	if resolved, err := configPath(fs, *path); err != nil {
		e.errf("start: %v", err)
		if *asJSON {
			reason := "ambiguous_default_config"
			if errors.Is(err, errEmptyConfig) {
				reason = "empty_config_path"
			}
			_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitUsage, Reason: reason})
		}
		return exitUsage
	} else {
		*path = resolved
	}
	if *asJSON {
		out := &startJSONWriter{}
		code := startResolved(env{e.ctx, out, e.stderr}, *path, true, *allowShare, nil)
		if out.written {
			_, _ = e.stdout.Write(out.buf.Bytes())
		} else if code != exitOK {
			_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: code})
		}
		return code
	}
	return startResolved(e, *path, *background, *allowShare, ready)
}

type startJSON struct {
	ReferenceUnavailable bool   `json:"referenceUnavailable,omitempty"`
	SchemaVersion        int    `json:"schemaVersion"`
	Outcome              string `json:"outcome"`
	PID                  int    `json:"pid,omitempty"`
	Control              string `json:"control,omitempty"`
	ExitCode             int    `json:"exitCode,omitempty"`
	Reason               string `json:"reason,omitempty"`
	Launch               string `json:"launch,omitempty"`
	Job                  string `json:"job,omitempty"`
}

type startJSONWriter struct {
	buf     bytes.Buffer
	written bool
}

func (w *startJSONWriter) Write(p []byte) (int, error) {
	w.written = true
	return w.buf.Write(p)
}

func startResolved(e env, path string, background, allowShare bool, ready startReady) int {
	abs, err := filepath.Abs(path)
	if err != nil {
		e.errf("start: cannot resolve config path")
		return exitUsage
	}
	cfg, err := config.Load(abs)
	if err != nil {
		e.errf("start: configuration or fallbacks cannot be read or validated; run doctor for diagnostics")
		return exitUsage
	}
	_, asJSON := e.stdout.(*startJSONWriter)
	if refuseReplacedStateFolder(e, cfg, "start") {
		return exitFailed
	}
	if a, archived := archivedNow(cfg.Loop.StateDir); archived {
		e.errf("start refused, nothing changed: loop %s is archived (since %s). Unarchive it first with `looptender unarchive -c %s`, which resumes nothing.", cfg.Loop.Name, a.At.UTC().Format(time.RFC3339), shellQuote(abs))
		return exitFailed
	}
	if code, ok := refuseStartForSuccession(e, cfg, "start", asJSON); !ok {
		return code
	}
	if problem := startFirstSessionProblem(cfg, abs); problem != "" {
		e.errf("%s", problem)
		if asJSON {
			_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitFailed, Reason: "first_session_needs_person"})
		}
		return exitFailed
	}
	if background {
		if err := checkDaemonWritable(cfg); err != nil {
			e.errf("start refused, nothing changed: %v.", err)
			return exitFailed
		}
		if !checkSecondLoop(e, cfg, "start", allowShare, asJSON) {
			return exitFailed
		}
		if code, handled := reportRunningBackgroundDaemon(e, cfg, asJSON); handled {
			return code
		}
		if err := checkConfigLocation(e, cfg, "start"); err != nil {
			recordConfigLocation(e, cfg)
			e.errf("start refused, nothing changed: %v", err)
			if asJSON {
				_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitFailed, Reason: configLocationReason})
			}
			return exitFailed
		}
		executable, err := launchExecutable()
		if err != nil {
			e.errf("start: cannot locate the keepgoing executable")
			return exitFailed
		}
		slot, ok := plainStartSlot(e, cfg, ready, asJSON)
		if !ok {
			return exitFailed
		}
		admitted, ok := startAdmitsFirstSession(e, cfg, ready, slot)
		if !ok {
			return exitFailed
		}
		refused, outer := false, e.ctx
		e.ctx = withStartNothingRan(e.ctx, &refused)
		code := startViaService(e, executable, abs, cfg, allowShare)
		if code != exitOK && refused {
			startNothingRan(outer)
			if admitted {
				removeFirstSession(cfg.Loop.StateDir)
			}
		}
		switch {
		case code == exitOK:
			_ = slot.end(coordinatorLaunchDone, "")
		case !slot.pending():
		case refused:
			_ = slot.end(coordinatorLaunchFailed, plainStartRefused)
			e.errf("start: no supervisor was started for loop %s and the loop is not held. This attempt is counted as one of the day's coordinator launches.", cfg.Loop.Name)
		default:
			e.errf("start: %s. To go on after checking it, run: looptender resume -c %s", unclearTerminalStartText(cfg.Loop.Name, abs, holdUnclearTerminalStart(slot, cfg.Loop.StateDir)), shellQuote(abs))
		}
		return code
	}
	return startForeground(e, cfg, abs, ready, allowShare)
}

func daemonAdoptedCurrentOwner(snap daemoninfo.Snapshot, ctl control.File) bool {
	if snap.DryRun || snap.ConfigUnavailableSince != nil || snap.Owner == nil {
		return false
	}
	if snap.Owner.Identity != "" {
		b, err := hex.DecodeString(snap.Owner.Identity)
		if err != nil || len(b) != 8 {
			return false
		}
	}
	if ctl.Ownership == nil {
		return !snap.Owner.Bound && snap.Owner.Generation == 0
	}
	return snap.Owner.Bound && snap.Owner.Generation == ctl.Ownership.Generation
}

var (
	previousOwnerExitWait = 10 * time.Second
	previousOwnerExitPoll = 250 * time.Millisecond
)

func daemonServesPreviousOwner(snap daemoninfo.Snapshot, ctl control.File) bool {
	return !snap.DryRun && snap.Owner != nil && ctl.Ownership != nil && snap.Owner.Generation < ctl.Ownership.Generation
}

func reportRunningBackgroundDaemon(e env, cfg *config.Config, asJSON bool) (int, bool) {
	var waitUntil time.Time
	var daemonGen, ownerGen uint64
	for {
		l, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Daemon)
		if err == nil {
			l.Release()
			return 0, false
		}
		if !errors.Is(err, lock.ErrHeld) {
			return 0, false
		}
		snap, ctl, ok := inspectRunningDaemon(e, cfg)
		if ok && ctl.Enabled && daemonAdoptedCurrentOwner(snap, ctl) {
			return reportAlreadyRunning(e, cfg, snap, ctl, asJSON), true
		}
		switch {
		case ok && daemonServesPreviousOwner(snap, ctl):
			daemonGen, ownerGen = snap.Owner.Generation, ctl.Ownership.Generation
			if waitUntil.IsZero() {
				waitUntil = time.Now().Add(previousOwnerExitWait)
			}
		case !ok && !waitUntil.IsZero():
		default:
			e.errf("start: another daemon is running for %s; use status to inspect it", cfg.Loop.Name)
			return exitSkipped, true
		}
		if !time.Now().Before(waitUntil) || !sleepContext(e.ctx, previousOwnerExitPoll) {
			e.errf("start: the supervisor running for %s was started for a previous owner (generation %d, now %d) and is exiting because the loop's ownership moved; nothing was started. Retry start in a moment, or use status to inspect it", cfg.Loop.Name, daemonGen, ownerGen)
			if asJSON {
				_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "failed", ExitCode: exitSkipped, Reason: "previous_owner_exiting"})
			}
			return exitSkipped, true
		}
	}
}

func inspectRunningDaemon(e env, cfg *config.Config) (daemoninfo.Snapshot, control.File, bool) {
	if checkTransferSources(cfg, false) != nil || validateOwner(cfg.Loop.StateDir, false) != nil {
		return daemoninfo.Snapshot{}, control.File{}, false
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return daemoninfo.Snapshot{}, control.File{}, false
	}
	snap, err := daemoninfo.Query(e.ctx, cfg.Loop.StateDir)
	if err != nil {
		return daemoninfo.Snapshot{}, control.File{}, false
	}
	return snap, ctl, true
}

func reportAlreadyRunning(e env, cfg *config.Config, snap daemoninfo.Snapshot, ctl control.File, asJSON bool) int {
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(startJSON{
			SchemaVersion: 1,
			Outcome:       "already_running",
			PID:           snap.ProcessID,
			Control:       ctl.Summary(),
		})
		return exitOK
	}
	switch {
	case snap.ProcessID > 0 && ctl.Ownership != nil && ctl.Ownership.Generation > 0:
		fmt.Fprintf(e.stdout, "daemon already running for %s (PID %d, owner generation %d); control: %s\nUse status to inspect, pause to hold, or stop to stop the agent.\n", cfg.Loop.Name, snap.ProcessID, ctl.Ownership.Generation, ctl.Summary())
	case snap.ProcessID > 0:
		fmt.Fprintf(e.stdout, "daemon already running for %s (PID %d); control: %s\nUse status to inspect, pause to hold, or stop to stop the agent.\n", cfg.Loop.Name, snap.ProcessID, ctl.Summary())
	case ctl.Ownership != nil && ctl.Ownership.Generation > 0:
		fmt.Fprintf(e.stdout, "daemon already running for %s (owner generation %d); control: %s\nUse status to inspect, pause to hold, or stop to stop the agent.\n", cfg.Loop.Name, ctl.Ownership.Generation, ctl.Summary())
	default:
		fmt.Fprintf(e.stdout, "daemon already running for %s; control: %s\nUse status to inspect, pause to hold, or stop to stop the agent.\n", cfg.Loop.Name, ctl.Summary())
	}
	return exitOK
}

func startForeground(e env, cfg *config.Config, path string, ready startReady, allowShare bool) int {
	if err := checkDaemonWritable(cfg); err != nil {
		e.errf("start refused, nothing changed: %v.", err)
		return exitFailed
	}
	l, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Daemon)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("start: another daemon is running for %s; use status to inspect it", cfg.Loop.Name)
		return exitSkipped
	}
	if err != nil {
		e.errf("start: cannot acquire daemon lock; run doctor for diagnostics")
		return exitFailed
	}
	defer l.Release()
	if err := checkConfigLocation(e, cfg, "start"); err != nil {
		return configLocationRefused(e, cfg, "start", err)
	}
	tick, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, "start", err)
	}
	defer tick.Release()
	if err := checkTransferSources(cfg, false); err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, "start", err)
	}
	if err := validateOwner(cfg.Loop.StateDir, false); err != nil {
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, "start", err)
	}
	if !checkSecondLoop(e, cfg, "start", allowShare) {
		return exitFailed
	}
	if err := startPreflight(e.ctx, cfg); err != nil {
		e.errf("start: %v; run doctor for diagnostics", err)
		return exitFailed
	}
	slot, ok := plainStartSlot(e, cfg, ready, false)
	if !ok {
		return exitFailed
	}
	defer func() { _ = slot.end(coordinatorLaunchFailed, plainStartNotEnabled) }()
	admitted, ok := startAdmitsFirstSession(e, cfg, ready, slot)
	if !ok {
		return exitFailed
	}
	on := false
	defer func() {
		if admitted && !on {
			removeFirstSession(cfg.Loop.StateDir)
		}
	}()
	monitor, err := daemoninfo.StartWithLease(cfg.Loop.StateDir, version, false, l.DiagnosticLease())
	if err != nil {
		e.errf("start: cannot open live daemon diagnostics; supervision was not enabled")
		return exitFailed
	}
	defer monitor.Close()
	defer l.RevokeDiagnostic()
	f, err := updateControlWithHistory(cfg.Loop.StateDir, "start", func(f *control.File) error {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if err := control.ClaimOwner(f, os.Getenv("BB_THREAD_ID"), false); err != nil {
			return err
		}
		f.Enabled = true
		return nil
	}, suppliedRoutine(e.ctx))
	if err != nil {
		if errors.Is(err, errControlHistory) {
			e.errf("start: %v; daemon was not started", err)
			return exitFailed
		}
		return refusedStart(e, cfg.Loop.StateDir, cfg.Loop.Name, "start", err)
	}
	noteSupervisor(cfg)
	registered := publishEnabledLoop(e, cfg)
	_ = tick.Release()
	_ = slot.end(coordinatorLaunchDone, "")
	on = true
	startAcknowledged(e.ctx)
	if ready != nil {
		if err := ready(f, registered); err != nil {
			e.errf("start: startup acknowledgement failed; daemon is exiting")
			return exitFailed
		}
		e.stderr = io.Discard
	} else {
		fmt.Fprintf(e.stdout, "started %s in foreground; control: %s (Ctrl-C ends the daemon)\n", cfg.Loop.Name, f.Summary())
		if _, plain := e.stdout.(*checkLines); plain {
			fmt.Fprintln(e.stdout, checkLinesIntro)
		}
	}
	mode := "foreground"
	if ready != nil {
		mode = "background"
	}
	adopter := newBuildAdopter(path, cfg.Loop.StateDir, mode, "", l)
	adopter.jsonChecks = outputIsTerminal(e.stdout)
	return daemonLoop(e, cfg, path, false, leaseOf(f), monitor, adopter)
}

func startPreflight(ctx context.Context, cfg *config.Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return errors.New("recorded tick state cannot be read")
	}
	if st.Target() != state.Primary {
		c, ok := effectiveRoutes(cfg, st).Find(st.Target())
		if !ok || c.Disabled {
			return errors.New("recorded target is missing or disabled; retarget explicitly")
		}
	}
	if cfg.FallbackSet != nil {
		if _, err := health.Load(cfg.Loop.StateDir); err != nil {
			return errors.New("recorded fallback health cannot be read")
		}
	}
	r := doctorReport{}
	if cfg.Loop.PromptFile != "" {
		doctorFile(&r, "task", cfg.Loop.PromptFile, false)
	}
	check := func(id string, a config.Agent) {
		doctorAgent(ctx, &r, id, a, true, 0, nil)
		var workdir string
		if a.Cursor != nil {
			workdir = a.Cursor.Workdir
		} else if a.Claude != nil {
			workdir = a.Claude.Workdir
		} else if a.Codex != nil {
			workdir = a.Codex.Workdir
		}
		if workdir != "" {
			info, err := os.Stat(workdir)
			if err != nil || !info.IsDir() {
				r.add(id+".workdir", "error", "Agent working directory is missing or inaccessible.", "")
			}
		}
		if p := a.Process; p != nil {
			for _, argv := range [][]string{p.StatusCommand, p.ResumeCommand, p.StopCommand} {
				if len(argv) > 0 {
					if _, err := exec.LookPath(argv[0]); err != nil {
						r.add(id+".command", "error", "Process command is missing or not executable.", "")
					}
				}
			}
		}
	}
	check("primary", cfg.Loop.Agent)
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			if !c.Disabled {
				check(c.ID, c.Agent)
			}
		}
	}
	for _, c := range r.Checks {
		if c.Status == "error" {
			return fmt.Errorf("%s: %s", c.ID, c.Message)
		}
	}
	return nil
}

type startReply struct {
	ReferenceUnavailable bool   `json:"referenceUnavailable,omitempty"`
	Code                 int    `json:"code"`
	PID                  int    `json:"pid,omitempty"`
	Control              string `json:"control,omitempty"`
	Message              string `json:"message,omitempty"`
}

func startChild(e env, args []string) int {
	args, ackFile, err := launchedChildArgs(args)
	ack := func(r startReply) error { return json.NewEncoder(e.stdout).Encode(r) }
	if ackFile != "" {
		ack = func(r startReply) error { return writeAck(ackFile, r) }
	}
	if err != nil {
		_ = ack(startReply{Code: exitFailed, Message: err.Error()})
		return exitFailed
	}
	var errs bytes.Buffer
	acknowledged := false
	code := startCommand(env{e.ctx, io.Discard, &errs}, args, func(f control.File, registered bool) error {
		err := ack(startReply{PID: os.Getpid(), Control: f.Summary(), ReferenceUnavailable: !registered})
		acknowledged = err == nil
		return err
	})
	if !acknowledged {
		_ = ack(startReply{Code: code, Message: errs.String()})
	}
	return code
}

var startDetached = startBackground

func startViaService(e env, executable, abs string, cfg *config.Config, allowShare bool) int {
	if code, ok := startLaunched(e, executable, abs, cfg, allowShare); ok {
		return code
	}
	if studioCoordinatorLaunchRun(e.ctx) {
		e.errf("start: no service manager took this loop's supervisor; a launch from Studio starts it only through the service manager, so nothing else was tried")
		return exitFailed
	}
	childLaunchWarning(e)
	return startDetached(e, executable, abs, allowShare)
}

func startBackground(e env, executable, path string, allowShare bool) int {
	if e.ctx.Err() != nil {
		e.errf("start: cancelled before launching daemon")
		startNothingRan(e.ctx)
		return exitFailed
	}
	args := []string{"__start-background", "-c", path}
	if allowShare {
		args = append(args, "--allow-second-loop")
	}
	if s := routineFlagString(suppliedRoutine(e.ctx)); s != "" {
		args = append(args, "--routine", s)
	}
	cmd := exec.Command(executable, args...)
	if err := detachDaemon(cmd); err != nil {
		e.errf("start: %v", err)
		startNothingRan(e.ctx)
		return exitFailed
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		e.errf("start: cannot create startup pipe")
		startNothingRan(e.ctx)
		return exitFailed
	}
	defer pipe.Close()
	if err := cmd.Start(); err != nil {
		e.errf("start: cannot launch background daemon")
		startNothingRan(e.ctx)
		return exitFailed
	}
	type result struct {
		reply startReply
		err   error
	}
	replies := make(chan result, 1)
	go func() {
		var r result
		r.err = json.NewDecoder(io.LimitReader(pipe, 8192)).Decode(&r.reply)
		replies <- r
	}()
	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	started := false
	defer func() {
		if !started {
			_ = cmd.Process.Kill()
		}
		go cmd.Wait()
	}()
	select {
	case <-ctx.Done():
		e.errf("start: startup cancelled or timed out; child terminated; inspect status before retrying")
		return exitFailed
	case r := <-replies:
		if r.err != nil || ctx.Err() != nil {
			e.errf("start: startup acknowledgement unavailable; child terminated; inspect status before retrying")
			return exitFailed
		}
		if r.reply.Code != exitOK {
			e.errf("%s", r.reply.Message)
			startNothingRan(e.ctx)
			return r.reply.Code
		}
		if r.reply.PID != cmd.Process.Pid || r.reply.Control == "" {
			e.errf("start: invalid startup acknowledgement; child terminated")
			return exitFailed
		}
		started = true
		return reportStarted(e, r.reply)
	}
}

func reportStarted(e env, reply startReply) int {
	if reply.ReferenceUnavailable {
		e.errf("%s", registryPublicationWarning)
	}
	if _, asJSON := e.stdout.(*startJSONWriter); asJSON {
		_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "started", PID: reply.PID, Control: reply.Control, ReferenceUnavailable: reply.ReferenceUnavailable})
		return exitOK
	}
	fmt.Fprintf(e.stdout, "started background daemon (PID %d); control: %s\nUse status to inspect, pause to hold, or stop to stop the agent. The daemon keeps running after stop; end it with daemon-shutdown and the same -c, or archive the loop. No service was installed.\n", reply.PID, reply.Control)
	return exitOK
}
