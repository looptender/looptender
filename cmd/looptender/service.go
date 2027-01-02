package main

import (
	"context"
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
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/servicebudget"
	"github.com/looptender/looptender/internal/snapshot"
)

const serviceRecordName = "service-launchd.json"

type serviceReport struct {
	Budget            *serviceBudgetStatus `json:"budget,omitempty"`
	Backend           string               `json:"backend"`
	Operation         string               `json:"operation"`
	DryRun            bool                 `json:"dryRun"`
	Recorded          bool                 `json:"recorded"`
	DefinitionPresent bool                 `json:"definitionPresent"`
	Label             string               `json:"label"`
	Definition        string               `json:"definition"`
	Registration      string               `json:"registration"`
	Message           string               `json:"message"`
	ActiveState       string               `json:"activeState,omitempty"`
	UnitFileState     string               `json:"unitFileState,omitempty"`
	BootStart         string               `json:"bootStart,omitempty"`
	BootStartFix      string               `json:"bootStartFix,omitempty"`
	bootStartMessage  string
	earlierDefinition bool
	updateCommand     string
	Execution         *serviceExecution `json:"execution,omitempty"`
	Binding           *serviceBinding   `json:"binding,omitempty"`
	Executable        *serviceBinary    `json:"executable,omitempty"`
	Health            *serviceHealth    `json:"health,omitempty"`
	Daemon            *daemonStatus     `json:"daemon,omitempty"`
}

func supervisedSession() bool {
	return os.Getenv(control.SupervisedLoopVar) != "" || os.Getenv("KEEPGOING_SUPERVISED_LOOP") != "" || menuOriginMarked()
}

func serviceCommand(e env, args []string, h serviceHost) int {
	if len(args) == 0 {
		e.errf("usage: looptender service install|remove|status|budget|print-system-unit [-c config] [--dry-run] [--json]")
		return exitUsage
	}
	op, args := args[0], args[1:]
	if op == "budget" {
		return serviceBudgetCommand(e, args, h)
	}
	if op == "print-system-unit" {
		return servicePrintSystemUnitCommand(e, args)
	}
	if op != "install" && op != "remove" && op != "status" {
		e.errf("service: expected install, remove, status, budget, or print-system-unit")
		return exitUsage
	}
	fs := flag.NewFlagSet("service "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("path to config"))
	statePath := fs.String("state-dir", "", "remove/status: locate the recorded service even when config is broken")
	dry := fs.Bool("dry-run", false, "preview local changes without contacting the service manager or writing files")
	asJSON := fs.Bool("json", false, "print structured service status")
	budgetMax := fs.Int("max-starts", 0, "install: opt-in durable service-entry limit (1–20); pair with --start-window")
	budgetWindow := fs.Duration("start-window", 0, "install: suspend-inclusive entry window (60s–24h)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	explicitConfig := false
	budgetSelected := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "max-starts" || f.Name == "start-window" {
			budgetSelected = true
		}
		if f.Name == "c" {
			explicitConfig = true
		}
	})
	if budgetSelected && (op != "install" || *budgetMax <= 0 || *budgetWindow <= 0) || (op != "install" && (*budgetMax != 0 || *budgetWindow != 0)) || (*budgetMax == 0) != (*budgetWindow == 0) || *budgetWindow%time.Second != 0 || fs.NArg() != 0 || (*statePath != "" && (op == "install" || explicitConfig)) || (*dry && op == "status") {
		e.errf("service: --state-dir is for remove/status instead of -c; --dry-run is for install/remove; no positional arguments")
		return exitUsage
	}
	if op == "install" && supervisedSession() {
		e.errf("service install refused, nothing changed: this session is supervised by a loop; run it yourself in an ordinary terminal")
		return exitFailed
	}
	if (h.platform != "darwin" && h.platform != "linux") || h.uid < 0 || h.home == "" {
		e.errf("service: user-service management currently supports macOS GUI LaunchAgents and Linux systemd user services; use start or an external scheduler on this platform")
		return exitFailed
	}
	var cfg *config.Config
	var err error
	var dir, path string
	if *statePath != "" {
		dir = *statePath
	} else {
		if !configDefault(e, "service", fs, cfgPath) {
			return exitUsage
		}
		path, err = filepath.Abs(*cfgPath)
		if err == nil {
			cfg, err = config.Load(path)
		}
		if err != nil {
			e.errf("service: config cannot be read or validated; remove/status can use --state-dir to locate an existing record")
			return exitUsage
		}
		dir = cfg.Loop.StateDir
	}
	if op == "install" && refuseReplacedStateFolder(e, cfg, "service install") {
		return exitFailed
	}
	dir, err = canonicalFuturePath(dir)
	if err != nil {
		e.errf("service: cannot resolve state directory")
		return exitFailed
	}
	if op == "install" {
		if _, err := exec.LookPath(h.executable); err != nil {
			e.errf("service: current executable is unavailable; install a stable looptender binary first")
			return exitFailed
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			e.errf("service: cannot resolve config file")
			return exitFailed
		}
		if err := checkConfigLocation(e, cfg, "service"); err != nil {
			if !*dry {
				recordConfigLocation(e, cfg)
			}
			_, recorded, readErr := readServicePlan(h, dir)
			return refuseServiceConfigLocation(e, err, recorded && readErr == nil, *asJSON)
		}
		folders := agentWritableFolders(cfg)
		if p := folders.check(h.searchPath, h.executable); p.any() {
			_, recorded, err := readServicePlan(h, dir)
			return refuseServicePath(e, p, path, recorded && err == nil, args, *asJSON)
		}
		folders.warnArguments(e, "service", cfg)
		if !folders.project {
			e.errf("service: warning: %s %s", serviceNoProject, serviceNoProjectFix)
		}
	}
	for _, p := range []string{dir, h.definitionDir()} {
		if err := serviceOutsideCheckout(p); err != nil {
			e.errf("service: %v", err)
			return exitFailed
		}
	}
	if !*dry && op != "status" {
		l, err := lock.AcquireNamed(dir, lock.Service)
		if err != nil {
			return ownershipError(e, err)
		}
		defer l.Release()
	}
	if op == "install" {
		if err := checkOwnership(dir, nil); err != nil {
			return ownershipError(e, err)
		}
	}
	p, exists, err := readServicePlan(h, dir)
	if err != nil {
		e.errf("service: %v", err)
		return exitFailed
	}
	if !exists {
		if op == "install" && !budgetArtifactsAbsent(dir) {
			e.errf("service: retained budget history/stage refuses reinstall; no reset or reseed performed")
			return exitFailed
		}
		p, err = newServicePlan(h, dir, path)
		if op != "install" {
			p.Config = filepath.Join(dir, "unused.yaml")
			p.Executable = filepath.Join(dir, "unused")
			err = validateServicePlan(h, dir, p)
		}
		if err != nil {
			e.errf("service: %v", err)
			return exitFailed
		}
	}
	if op == "install" && *budgetMax != 0 {
		if exists {
			e.errf("service: already recorded; no budget upgrade performed")
			return exitFailed
		}
		if err := armServiceBudget(&p, *budgetMax, int64(*budgetWindow/time.Second), cfg); err != nil {
			e.errf("service: %v", err)
			return exitUsage
		}
	}
	r := serviceReport{Backend: p.Backend, Operation: op, DryRun: *dry, Recorded: exists, Label: p.Label, Definition: p.Definition, Registration: "not_checked"}
	definition, err := serviceDefinition(p)
	if err != nil {
		e.errf("service: cannot render definition")
		return exitFailed
	}
	actual, present, err := readServiceFile(p.Definition)
	if err != nil {
		e.errf("service: %v", err)
		return exitFailed
	}
	r.DefinitionPresent = present
	if present && (!exists || !managedServiceDefinition(p, actual)) {
		e.errf("service: definition is unrecorded or modified; refusing to manage it")
		return exitFailed
	}
	r.earlierDefinition = present && earlierServiceDefinition(p, actual)
	if op == "status" {
		if exists {
			r.Budget = inspectServiceBudget(dir, p)
		}
		if exists {
			b := inspectServiceBinary(e.ctx, p.Executable, h.executable)
			r.Executable = &b
		}
		if p.Backend == "systemd" {
			ss := inspectSystemd(e.ctx, h, p)
			r.Registration, r.ActiveState, r.UnitFileState = ss.registration, ss.active, ss.unitFile
			if exists || ss.registration == "loaded" {
				bs := inspectSystemdBootStart(e.ctx, p, ss)
				r.BootStart, r.BootStartFix, r.bootStartMessage = bs.Status, bs.Fix, bs.Message
			}
			if exists && ss.registration == "loaded" {
				x := inspectSystemdExecution(e.ctx, h, p, ss.active)
				r.Execution = &x
			}
		} else {
			r.Registration = serviceRegistration(e.ctx, h, p)
			if exists && r.Registration == "loaded" {
				r.Binding = &serviceBinding{State: "unavailable", Message: "macOS service-to-daemon identity is not supported. Registration and a responding loop daemon do not establish that the LaunchAgent owns that process."}
				r.Execution = &serviceExecution{State: "unavailable", Message: "macOS service startup and exit details are not supported. launchctl diagnostic text is not a stable API and is not parsed."}
			}
		}
		queryDaemon := func() daemonStatus { return inspectDaemon(e.ctx, dir, version, false) }
		var d daemonStatus
		if exists && p.Backend == "systemd" && r.Registration == "loaded" {
			var binding serviceBinding
			d, binding = inspectSystemdBinding(e.ctx, h, p, queryDaemon)
			r.Binding = &binding
		} else {
			d = queryDaemon()
		}
		r.Daemon = &d
		r.Message = "Registration is separate from daemon liveness; a responding daemon is not proven to belong to this service. Disabled overrides and other timers are not inspected."
		if p.Backend == "systemd" {
			r.Message = "Unit properties and loop daemon responsiveness are separate observations; see binding for any verified relationship. Unknown identity, overrides, or manager responses require inspection. Other timers are not inspected."
		}
		r.updateCommand = serviceUpdateCommand(p)
		health := assessServiceHealth(r)
		r.Health = &health
		code := exitOK
		if r.Registration == "unknown" || (r.Registration == "loaded" && !exists) {
			code = exitFailed
		}
		return printService(e, r, *asJSON, code)
	}
	if op == "remove" && !exists {
		e.errf("service: no managed record; no service or file was removed")
		return exitFailed
	}
	if op == "install" && r.earlierDefinition {
		if *dry {
			r.Message = "Would add OOMPolicy=continue to the unit file an earlier version wrote, and reload systemd. The service would not be restarted. No manager calls or file changes were made."
			return printService(e, r, *asJSON, exitOK)
		}
		return updateSystemdService(e, h, p, definition, r, *asJSON)
	}
	if *dry {
		if op == "install" && exists {
			e.errf("service: already recorded; use status or remove before reinstalling")
			return exitFailed
		}
		if op == "install" {
			if err := startPreflight(e.ctx, cfg); err != nil {
				e.errf("service: %v", err)
				return exitFailed
			}
		}
		r.Message = "Would create private service files and enable/bootstrap the LaunchAgent. No launchctl calls or file changes were made; loop controls and ownership remain unchanged."
		if op == "remove" {
			r.Message = "Would disable/bootout the recorded LaunchAgent, verify absence, and remove its files. No launchctl calls or file changes were made; loop controls and ownership remain unchanged."
		}
		if p.Backend == "systemd" {
			r.Message = "Would install/reload/enable/start the recorded user unit; remove would disable/stop it, remove its definition, reload, and verify absence. No manager calls or file changes were made; controls and ownership remain unchanged."
		}
		return printService(e, r, *asJSON, exitOK)
	}
	if op == "install" {
		return installService(e, h, cfg, p, exists, definition, r, *asJSON)
	}
	if p.Backend == "systemd" {
		return removeSystemdService(e, h, p, r, *asJSON)
	}
	if err := serviceManager(e.ctx, h, "disable", p.target()); err != nil {
		e.errf("service: %v; removal incomplete, files retained", err)
		return exitFailed
	}
	loaded := serviceRegistration(e.ctx, h, p)
	if loaded == "unknown" {
		e.errf("service: registration unknown; removal incomplete, files retained")
		return exitFailed
	}
	if loaded == "loaded" {
		if err := serviceManager(e.ctx, h, "bootout", p.target()); err != nil {
			e.errf("service: %v; removal incomplete, files retained", err)
			return exitFailed
		}
	}
	if serviceRegistration(e.ctx, h, p) != "absent" {
		e.errf("service: service absence not verified; removal incomplete, files retained")
		return exitFailed
	}
	daemonLock, err := waitServiceDaemonExit(e.ctx, dir)
	if err != nil {
		e.errf("service: daemon exit not verified; registration disabled, cleanup incomplete")
		return exitFailed
	}
	defer daemonLock.Release()
	if err := removeServiceFiles(h, dir, p); err != nil {
		e.errf("service: %v; registration disabled, cleanup incomplete", err)
		return exitFailed
	}
	r.Recorded, r.DefinitionPresent, r.Registration = false, false, "absent"
	r.Message = "Managed service disabled, unloaded, and removed. Loop controls are unchanged; no agent stop command was sent. Other schedulers were not removed."
	return printService(e, r, *asJSON, exitOK)
}

func installService(e env, h serviceHost, cfg *config.Config, p servicePlan, exists bool, definition []byte, r serviceReport, asJSON bool) int {
	if exists {
		e.errf("service: already recorded; use status or remove before reinstalling")
		return exitFailed
	}
	daemonLock, err := lock.AcquireNamed(p.StateDir, lock.Daemon)
	if err != nil {
		e.errf("service: a daemon is running or its lock is unavailable; end it before installing")
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	defer daemonLock.Release()
	tick, err := lock.Acquire(p.StateDir)
	if err != nil {
		return ownershipError(e, err)
	}
	defer tick.Release()
	if err := checkOwnership(p.StateDir, nil); err != nil {
		return ownershipError(e, err)
	}
	if err := startPreflight(e.ctx, cfg); err != nil {
		e.errf("service: %v", err)
		return exitFailed
	}
	if p.SchemaVersion == 2 {
		cb, present, readErr := readBudgetServiceFile(filepath.Join(p.StateDir, control.FileName))
		var c control.File
		if readErr != nil || !present || control.CheckControlPath(p.StateDir) != nil || servicebudget.DecodeStrict(cb, &c, false) != nil {
			e.errf("service: budget arming requires an existing readable control record; no controls created or service activated")
			return exitFailed
		}
	}
	if p.Backend == "launchd" {
		launchLock, err := lock.AcquireNamed(p.StateDir, lock.Launch)
		if err != nil {
			return ownershipError(e, err)
		}
		clearStaleLaunchesUnderDaemonLock(p.StateDir, h.uid, time.Now())
		launchLock.Release()
	}
	if serviceRegistration(e.ctx, h, p) != "absent" {
		e.errf("service: existing or unknown registration; nothing installed")
		return exitFailed
	}
	if e.ctx.Err() != nil {
		e.errf("service: cancelled")
		return exitFailed
	}
	record, _ := json.MarshalIndent(p, "", "  ")
	if len(record) > 65536 || len(definition) > 65536 {
		e.errf("service: generated service files exceed 64 KiB; nothing installed")
		return exitFailed
	}
	if err := writeServiceFile(filepath.Join(p.StateDir, h.recordName()), record); err != nil {
		e.errf("service: cannot create private service record")
		return exitFailed
	}
	if p.SchemaVersion == 2 {
		if err := seedServiceBudget(p.StateDir, p); err != nil {
			e.errf("service: budget initialization unavailable; incomplete record retained, nothing activated")
			return exitFailed
		}
	}
	if err := writeServiceFile(p.Definition, definition); err != nil {
		e.errf("service: cannot create definition; installation incomplete, record retained")
		return exitFailed
	}
	tickErr := tick.Release()
	daemonErr := daemonLock.Release()
	if p.SchemaVersion == 2 && (tickErr != nil || daemonErr != nil) {
		e.errf("service: lock release uncertain; files retained, nothing activated")
		return exitFailed
	}
	if p.Backend == "systemd" {
		return activateSystemdService(e, h, p, r, asJSON)
	}
	for _, args := range [][]string{{"enable", p.target()}, {"bootstrap", p.domain(), p.Definition}} {
		if err := serviceManager(e.ctx, h, args...); err != nil {
			e.errf("service: %v; installation incomplete, files retained; use service status/remove", err)
			return exitFailed
		}
	}
	r.Registration = serviceRegistration(e.ctx, h, p)
	r.Recorded, r.DefinitionPresent = true, true
	if r.Registration != "loaded" {
		r.Message = "Files installed, but registration not verified; inspect service status or remove."
		return printService(e, r, asJSON, exitFailed)
	}
	r.Message = "LaunchAgent installed and registered. Loop controls and ownership are unchanged; use enable explicitly if disabled. Registration does not establish a healthy daemon or provider."
	return printService(e, r, asJSON, exitOK)
}

func printService(e env, r serviceReport, asJSON bool, code int) int {
	if asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		fmt.Fprintf(e.stdout, "service: %s; recorded %t; definition present %t; registration %s\n%s\n%s\n", r.Label, r.Recorded, r.DefinitionPresent, r.Registration, r.Definition, r.Message)
		if r.Budget != nil {
			fmt.Fprintf(e.stdout, "service budget: %s; reservations %d/%d; window %ds (separate from daemon health)\n", r.Budget.State, r.Budget.Reserved, r.Budget.Max, r.Budget.WindowSeconds)
		}
		if r.ActiveState != "" {
			fmt.Fprintf(e.stdout, "unit: active %s; enablement %s\n", r.ActiveState, r.UnitFileState)
		}
		if r.BootStart != "" {
			fmt.Fprintf(e.stdout, "boot start: %s; %s\n", r.BootStart, r.bootStartMessage)
			if r.BootStartFix != "" {
				fmt.Fprintf(e.stdout, "  Next: %s\n", r.BootStartFix)
			}
		}
		if r.Health != nil {
			fmt.Fprintf(e.stdout, "service health: %s\n", r.Health.Status)
			for _, f := range r.Health.Findings {
				fmt.Fprintf(e.stdout, "%s [%s]: %s\n  Next: %s\n", f.Status, f.Code, f.Message, f.Fix)
			}
		}
		if r.Binding != nil {
			fmt.Fprintf(e.stdout, "service binding: %s; %s\n", r.Binding.State, r.Binding.Message)
		}
		if r.Executable != nil {
			fmt.Fprintf(e.stdout, "service executable: %s; on-disk CLI comparison: %s\n%s\n", r.Executable.State, r.Executable.Comparison, r.Executable.Message)
		}
		if r.Execution != nil {
			x := r.Execution
			fmt.Fprintf(e.stdout, "service execution: %s; %s\n", x.State, x.Message)
			if x.State == "available" {
				fmt.Fprintf(e.stdout, "manager result: %s; main exit: %s", x.Result, x.MainExit)
				if x.MainStatus != nil {
					fmt.Fprintf(e.stdout, "; status: %d", *x.MainStatus)
				}
				fmt.Fprintln(e.stdout)
			}
		}
		if r.Daemon != nil {
			fmt.Fprintf(e.stdout, "loop daemon: %s; %s\n", r.Daemon.State, r.Daemon.NextCheck)
		}
	}
	return code
}

func readServicePlan(h serviceHost, dir string) (servicePlan, bool, error) {
	return readServicePlanUsing(h, dir, readServiceFile)
}
func readBudgetServicePlan(h serviceHost, dir string) (servicePlan, bool, error) {
	return readServicePlanUsing(h, dir, readBudgetServiceFile)
}
func readServicePlanUsing(h serviceHost, dir string, read func(string) ([]byte, bool, error)) (servicePlan, bool, error) {
	var p servicePlan
	b, exists, err := read(filepath.Join(dir, h.recordName()))
	if err != nil || !exists {
		return p, exists, err
	}
	if servicebudget.DecodeStrict(b, &p, false) != nil {
		return p, true, errors.New("invalid service record; raw values withheld")
	}
	return p, true, validateServicePlan(h, dir, p)
}

func readServiceFile(path string) ([]byte, bool, error) { return readServiceFileMode(path, false) }

func readBudgetServiceFile(path string) ([]byte, bool, error) { return readServiceFileMode(path, true) }
func readServiceFileMode(path string, checkedClose bool) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("service file inaccessible")
	}
	if !info.Mode().IsRegular() || info.Size() > 65536 {
		return nil, true, errors.New("service file must be a regular file of at most 64 KiB; symlinks are refused")
	}
	f, err := snapshot.Open(path)
	if err != nil {
		return nil, true, errors.New("service file cannot be read")
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, true, errors.New("service file changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(b) > 65536 {
		return nil, true, errors.New("service file cannot be read within the size limit")
	}
	if err := f.Close(); checkedClose && err != nil {
		closed = true
		return nil, true, errors.New("service file close unavailable")
	}
	closed = true
	return b, true, nil
}

func writeServiceFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	return err
}

func removeServiceFiles(h serviceHost, dir string, p servicePlan) error {
	current, exists, err := readServicePlan(h, dir)
	if err != nil || !exists || current != p {
		return errors.New("service record changed during removal")
	}
	b, present, err := readServiceFile(p.Definition)
	if err != nil || (present && !managedServiceDefinition(p, b)) {
		return errors.New("service definition changed during removal")
	}
	if present {
		if err := os.Remove(p.Definition); err != nil {
			return errors.New("cannot remove service definition")
		}
	}
	if p.SchemaVersion == 2 {
		_, journalErr := os.Lstat(filepath.Join(dir, serviceBudgetName))
		_, stageErr := os.Lstat(filepath.Join(dir, serviceBudgetStage))
		if journalErr != nil && stageErr != nil {
			return errors.New("armed setup incomplete; sole service record retained because no budget journal/stage witness is verified")
		}
	}
	if err := os.Remove(filepath.Join(dir, h.recordName())); err != nil {
		return errors.New("cannot remove service record")
	}
	clearServiceStopped(dir)
	return nil
}

func serviceOutsideCheckout(path string) error {
	p, err := canonicalFuturePath(path)
	if err != nil {
		return errors.New("cannot resolve service destination")
	}
	for ; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return errors.New("service runtime files must be outside Git checkouts")
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot inspect service destination")
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

func serviceDaemon(e env, args []string) int {
	fs := flag.NewFlagSet("service daemon", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", "config path")
	expected := fs.String("state-dir", "", "expected state directory")
	binding := fs.String("budget-binding", "", "required recorded armed-service identity")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || !filepath.IsAbs(*path) || !filepath.IsAbs(*expected) {
		return exitUsage
	}
	armedFlag := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "budget-binding" {
			armedFlag = true
		}
	})
	h := localServiceHost()
	if armedFlag {
		return armedServiceEntry(e, h, *path, *expected, *binding, productionServiceBudgetIO())
	}
	if legacyBudgetEvidence(h, *expected) {
		return budgetRefusal(e, "armed evidence requires exact armed invocation")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("service: configuration unavailable")
		return exitFailed
	}
	actual, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		e.errf("service: state directory unavailable")
		return exitFailed
	}
	if actual != *expected {
		e.errf("service: state directory changed; remove and reinstall the service explicitly")
		return stopRefusedService(e, actual, cfg.Loop.Name, startRefusal{Mode: "service", Reason: refusedStateDirChanged})
	}
	return daemonAs(e, cfg, *path, false, false, "service", *expected)
}

func waitServiceDaemonExit(parent context.Context, dir string) (*lock.Lock, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l, err := lock.AcquireNamed(dir, lock.Daemon)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, lock.ErrHeld) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
