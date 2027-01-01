package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func checkTransferSources(cfg *config.Config, allowStop bool) error {
	if err := cfg.CheckSources(); err != nil {
		return err
	}
	return checkTransferRecord(cfg, allowStop)
}

func checkTransferRecord(cfg *config.Config, allowStop bool) error {
	if info, err := snapshot.LstatRecord(filepath.Join(cfg.Loop.StateDir, control.FileName)); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("control.json must not be a symlink; use the original state directory")
	}
	var ctl control.File
	if readTransferRecord(cfg.Loop.StateDir, control.FileName, &ctl) != nil {
		return errors.New("control state unavailable")
	}
	if ctl.SupersededBy != "" && !(allowStop && ctl.Stop) {
		return control.ErrSuperseded
	}
	if p := ctl.PendingTransfer; p != nil {
		if !p.Valid() || !ctl.AwaitingUser || cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.HasRouteList() {
			return errors.New("transfer recovery record unavailable or inconsistent")
		}
		digest := cfg.SourceDigest()
		if !((digest == p.Before && cfg.Loop.BB.Thread == p.From) || (digest == p.After && cfg.Loop.BB.Thread == p.To)) {
			return errors.New("configuration does not match pending transfer")
		}
		if allowStop && ctl.Stop {
			return nil
		}
		return control.ErrTransferPending
	}
	if namesAnotherTarget(cfg, ctl) {
		return errors.New("configuration does not match the transferred BB target; use the current loop configuration")
	}
	return nil
}

func namesAnotherTarget(cfg *config.Config, ctl control.File) bool {
	return ctl.BBTarget != "" && (!transferThreadID.MatchString(ctl.BBTarget) || cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.BB.Thread != ctl.BBTarget)
}

func targetChanged(cfg *config.Config) bool {
	var ctl control.File
	return cfg.IsLoaded() && readTransferRecord(cfg.Loop.StateDir, control.FileName, &ctl) == nil && ctl.PendingTransfer == nil && namesAnotherTarget(cfg, ctl)
}

func transferCaller(ctl control.File, to string, takeOver bool) error {
	if err := control.CheckOwner(ctl, "", false); err != nil {
		return errors.New("ownership metadata unavailable")
	}
	if ctl.Ownership != nil && ctl.Ownership.Generation == ^uint64(0) {
		return errors.New("loop ownership generation exhausted")
	}
	caller := os.Getenv("BB_THREAD_ID")
	if caller == to && takeOver {
		return nil
	}
	if err := control.CheckOwner(ctl, caller, false); err != nil {
		return errors.New("transfer caller is not the owner; the destination thread may explicitly use --take-over")
	}
	return nil
}

func transferApply(e env, args []string, run doctorRun, afterStep func(string) error) int {
	cmd := args[0]
	fs := flag.NewFlagSet("transfer "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	providerFlags := providerTransferFlags(fs)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	from := fs.String("from", "", "expected current BB primary (apply)")
	to := fs.String("thread", "", "new existing BB primary (apply)")
	id := fs.String("id", "", "pending transfer identity (recover)")
	takeOver := fs.Bool("take-over", false, "explicitly authorize the destination BB caller to take ownership")
	leaveChildren := fs.Bool("leave-children", false, "leave the source thread's child threads where they are (by default they move to the destination); recover uses it only when apply was interrupted before recording its choice")
	asJSON := fs.Bool("json", false, "machine-readable result")
	timeout := fs.Duration("timeout", 5*time.Second, "timeout per BB metadata query (at most 30s)")
	via := fs.String("via", "", viaFlagHelp)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("transfer %s: %s; see transfer %s --help", cmd, transferFlagProblem(fs, args[1:], cmd), cmd)
		return exitUsage
	}
	for _, f := range []struct {
		name  string
		given bool
	}{{"from", *from != ""}, {"thread", *to != ""}, {"id", *id != ""}} {
		if f.given && !slices.Contains(transferOnlyFlags[f.name], cmd) {
			e.errf("transfer %s: %s; see transfer %s --help", cmd, transferOnlyMessage(f.name), cmd)
			return exitUsage
		}
	}
	if fs.NArg() != 0 || *timeout <= 0 || *timeout > 30*time.Second || (cmd == "apply" && (!transferThreadID.MatchString(*from) || !transferThreadID.MatchString(*to) || *from == *to || *id != "")) || (cmd == "recover" && (*id == "" || *from != "" || *to != "")) {
		e.errf("transfer: apply requires distinct --from and --thread; recover requires --id; timeout must be greater than zero and at most 30s")
		return exitUsage
	}
	if err := providerFlags.validate(fs, cmd == "recover"); err != nil {
		e.errf("transfer: %v", err)
		return exitUsage
	}
	origin, ok := viaOrigin(*via)
	if !ok {
		e.errf("transfer: --via must be %s or %s", viaBBPluginForm, viaBBPlugin)
		return exitUsage
	}
	fail := func(err error) int {
		e.errf("transfer: %v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	if !configDefault(e, "transfer", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("transfer: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if refuseChangedConfig(e, cfg, "transfer "+cmd) {
		return exitFailed
	}
	if cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.HasRouteList() {
		return fail(errors.New("apply/recover support only a single BB primary without fallbacks"))
	}
	if err := transferPrivatePaths(*path, cfg); err != nil {
		return fail(err)
	}
	tick, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return fail(err)
	}
	defer tick.Release()
	if cfg.CheckSources() != nil {
		return fail(errors.New("configuration changed; reload and retry"))
	}
	var ctl control.File
	if readTransferRecord(cfg.Loop.StateDir, control.FileName, &ctl) != nil {
		return fail(errors.New("control record unavailable"))
	}
	if ctl.SupersededBy != "" {
		return fail(control.ErrSuperseded)
	}
	if *via != "" {
		destination := *to
		if cmd == "recover" {
			destination = ""
			if ctl.PendingTransfer != nil {
				destination = ctl.PendingTransfer.To
			}
		}
		if why := viaCallerProblem(destination); why != "" {
			return fail(errors.New("--via refused: " + why))
		}
	}
	var p control.PendingBBTransfer
	var edit *config.BBTransferEdit
	if cmd == "apply" {
		if err := checkTransferSources(cfg, false); err != nil {
			return fail(err)
		}
		if cfg.Loop.BB.Thread != *from {
			return fail(errors.New("expected source thread changed; preview again"))
		}
		if err := transferCaller(ctl, *to, *takeOver); err != nil {
			return fail(err)
		}
		route, routeErr := providerFlags.plan(cfg.Loop.Provider)
		if routeErr != nil {
			return fail(routeErr)
		}
		if route != nil {
			if err := modelPolicyRefusalFor(cfg.Loop.ModelPolicy, "the loop after the move", config.PolicyRoleLoop, route.Provider, route.Model, route.Reasoning); err != nil {
				return fail(err)
			}
		}
		edit, err = cfg.PrepareBBProviderTransfer(*to, route)
		if err != nil {
			return fail(err)
		}
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return fail(errors.New("could not allocate transfer identity"))
		}
		p = control.PendingBBTransfer{Version: 1, ID: "move_" + hex.EncodeToString(random[:]), From: *from, To: *to, Before: cfg.SourceDigest(), After: edit.AfterDigest()}
		if route != nil {
			p.Version, p.FromProvider, p.ToProvider, p.Group, p.Model, p.Reasoning = 2, cfg.Loop.Provider, route.Provider, route.Group, route.Model, route.Reasoning
		}
	} else {
		if ctl.PendingTransfer == nil {
			if code, handled := recoverTransferChildren(e, cfg, ctl, *id, *takeOver, *asJSON, run); handled {
				return code
			}
		}
		if ctl.PendingTransfer == nil || !ctl.PendingTransfer.Valid() || ctl.PendingTransfer.ID != *id || !ctl.AwaitingUser {
			return fail(errors.New("pending transfer identity or recovery record does not match"))
		}
		p = *ctl.PendingTransfer
		if err := transferCaller(ctl, p.To, *takeOver); err != nil {
			return fail(err)
		}
		if cfg.SourceDigest() == p.Before && cfg.Loop.BB.Thread == p.From {
			edit, err = cfg.PrepareBBProviderTransfer(p.To, transferRecordedRoute(p))
			if err != nil || edit.AfterDigest() != p.After {
				return fail(errors.New("configuration no longer matches the planned replacement"))
			}
		} else if cfg.SourceDigest() != p.After || cfg.Loop.BB.Thread != p.To {
			return fail(errors.New("configuration differs from both recorded transfer versions; restore a matching version before recovery"))
		}
	}
	if !transferLabel.MatchString(cfg.Loop.Provider) || !transferLabel.MatchString(cfg.Loop.Group) || (cfg.Loop.BB.Model != "" && !transferLabel.MatchString(cfg.Loop.BB.Model)) || (cfg.Loop.BB.Reasoning != "" && !transferLabel.MatchString(cfg.Loop.BB.Reasoning)) {
		return fail(errors.New("configured labels are unsupported; inspect them privately"))
	}
	source, sourcePath, err := inspectTransferTarget(e.ctx, cfg.Loop.BB.CLI, p.From, *timeout, run)
	if err != nil {
		return fail(errors.New("source BB identity unavailable"))
	}
	dest, destPath, err := inspectTransferTarget(e.ctx, cfg.Loop.BB.CLI, p.To, *timeout, run)
	if err != nil {
		return fail(errors.New("destination BB identity unavailable"))
	}
	sourceProvider, destProvider := cfg.Loop.Provider, cfg.Loop.Provider
	if p.Version == 2 {
		sourceProvider, destProvider = p.FromProvider, p.ToProvider
	}
	if source.Host != dest.Host || source.Provider != sourceProvider || dest.Provider != destProvider {
		return fail(errors.New("BB project, environment, host, working directory or provider differs; transfer refused"))
	}
	if source.Project != dest.Project || source.Environment != dest.Environment || filepath.Clean(sourcePath) != filepath.Clean(destPath) {
		return fail(fmt.Errorf("BB project, environment, host, working directory or provider differs; transfer refused. The source thread is in environment %s of project %s, and transfer apply moves a loop only to a thread there. Create the destination in that environment, or use Move to… in Looptender Studio, which starts the new thread there. Nothing changed", source.Environment, source.Project))
	}
	if e.ctx.Err() != nil {
		return fail(errors.New("operation interrupted before transfer"))
	}
	if cfg.CheckSources() != nil {
		return fail(errors.New("configuration changed during validation"))
	}
	if err := checkTransferLocal(cfg); err != nil {
		return fail(err)
	}
	if cmd == "apply" {
		_, err = updateControlFrom(cfg.Loop.StateDir, "transfer_begin", origin, func(f *control.File) error {
			if f.PendingTransfer != nil {
				return control.ErrTransferPending
			}
			if f.BBTarget != "" && f.BBTarget != p.From {
				return errors.New("target binding changed")
			}
			if err := transferCaller(*f, p.To, *takeOver); err != nil {
				return err
			}
			if cfg.CheckSources() != nil {
				return errors.New("configuration changed before transfer")
			}
			p.Hold = control.TransferHold(f.AwaitingUser, *takeOver)
			f.PendingTransfer = &p
			f.BBTarget = p.From
			f.AwaitingUser = true
			return nil
		})
		if err != nil {
			e.errf("transfer identity: %s; inspect status before retrying; a saved pending transfer requires recover", p.ID)
			return fail(err)
		}
	}
	checkpoint := func(step string) error {
		if e.ctx.Err() != nil {
			return errors.New("operation interrupted; recovery required")
		}
		if afterStep != nil {
			return afterStep(step)
		}
		return nil
	}
	pendingFail := func(err error) int {
		e.errf("transfer remains pending: %s; use transfer recover with this --id", p.ID)
		return fail(err)
	}
	if err := recordTransferChildMove(cfg.Loop.StateDir, p, *leaveChildren); err != nil {
		return pendingFail(errors.New("could not record the child thread move"))
	}
	if err := checkpoint("held"); err != nil {
		return pendingFail(err)
	}
	if err := resetTransferState(cfg.Loop.StateDir, p.Version == 2); err != nil {
		return pendingFail(err)
	}
	if err := checkpoint("state"); err != nil {
		return pendingFail(err)
	}
	if edit != nil {
		if planRecordedConfigEdit(cfg, p.After) != nil {
			return pendingFail(errors.New("the replacement could not be recorded, so the configuration was not changed"))
		}
		if err := edit.Commit(); err != nil {
			return pendingFail(err)
		}
	}
	if err := checkpoint("config"); err != nil {
		return pendingFail(err)
	}
	fresh, err := config.Load(*path)
	if err != nil || fresh.Loop.StateDir != cfg.Loop.StateDir || fresh.SourceDigest() != p.After {
		return pendingFail(errors.New("replacement configuration could not be verified"))
	}
	if settleRecordedConfigEdit(fresh) != nil {
		return pendingFail(errors.New("the replacement could not be recorded"))
	}
	f, err := updateControlFrom(cfg.Loop.StateDir, "transfer_finish", origin, func(f *control.File) error {
		if f.PendingTransfer == nil || *f.PendingTransfer != p || !f.AwaitingUser {
			return errors.New("pending transfer changed")
		}
		if err := transferCaller(*f, p.To, *takeOver); err != nil {
			return err
		}
		if fresh.CheckSources() != nil {
			return errors.New("replacement configuration changed")
		}
		if err := checkTransferLocal(fresh); err != nil {
			return err
		}
		f.PendingTransfer = nil
		if err := control.BindBBTarget(f, p.To); err != nil {
			return err
		}
		control.FinishTransferHold(f, p.Hold, time.Now())
		return nil
	})
	if err != nil && !errors.Is(err, errControlHistory) {
		return pendingFail(err)
	}
	markMoved(cfg.Loop.StateDir)
	children := moveTransferChildren(e, cfg.Loop.StateDir, p.To, cfg.Loop.BB.CLI, p.ID, run)
	result := struct {
		Outcome                  string               `json:"outcome"`
		ID                       string               `json:"id"`
		From                     string               `json:"from"`
		To                       string               `json:"to"`
		AwaitingUser             bool                 `json:"awaitingUser"`
		Generation               uint64               `json:"ownerGeneration"`
		ModelAccountVerification string               `json:"modelAccountVerification"`
		Children                 *transferChildResult `json:"children,omitempty"`
		RemainingSteps           []takeoverStep       `json:"remainingSteps"`
	}{"applied", p.ID, p.From, p.To, f.AwaitingUser, f.Ownership.Generation, "unavailable", children, remainingTakeoverSteps(p.From, p.To, takeoverHold(f, p.To))}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(result) != nil {
			return exitFailed
		}
	} else {
		fmt.Fprintf(e.stdout, "Transferred %s -> %s (owner generation %d); %s.\n", p.From, p.To, f.Ownership.Generation, transferHoldText(p.Hold, f))
		if p.Version == 2 {
			fmt.Fprintln(e.stdout, "Destination labels recorded; account annotation, probe and timing settings cleared. Account and model identity remain unverified.")
		} else {
			fmt.Fprintln(e.stdout, "Model/reasoning and quota-group labels were retained; account and model identity remain unverified.")
		}
		printTransferChildren(e.stdout, children, p.ID)
		printTakeoverSteps(e.stdout, result.RemainingSteps)
	}
	if err != nil {
		return fail(err)
	}
	return exitOK
}

func checkTransferLocal(cfg *config.Config) error {
	var st state.File
	if readTransferRecord(cfg.Loop.StateDir, state.FileName, &st) != nil || st.Target() != state.Primary {
		return errors.New("active primary state cannot be verified")
	}
	g, err := control.LoadGoal(cfg.Loop.StateDir)
	if err != nil || (g != nil && g.OwningLoop != cfg.Loop.Name) {
		return errors.New("goal metadata cannot be preserved until repaired")
	}
	return nil
}

func resetTransferState(dir string, providerChange bool) error {
	var st state.File
	if readTransferRecord(dir, state.FileName, &st) != nil || st.Target() != state.Primary {
		return errors.New("primary state unavailable; no reset performed")
	}
	if providerChange {
		st.StartRefused = nil
		st.Timing = nil
		st.ReapplyRoute = false
		st.TargetSetBy = ""
	}
	st.StallRetry = nil
	st.LastState = ""
	st.LastCheck = nil
	st.LastPromptSend = nil
	st.GoalCopy = nil
	st.CheckedAt = time.Time{}
	st.MovedAt, st.MovedControlAt = nil, nil
	st.StopRequestedSent = false
	st.AwaitingReported = false
	st.PrimaryResetsAt = time.Time{}
	st.LastSwitchBackTry = time.Time{}
	st.Returns, st.ReturnProbes, st.LimitLeaves, st.StepWait = nil, nil, nil, nil
	st.ClearBriefs()
	st.ClearChildErrors()
	if state.Save(dir, st) != nil {
		return errors.New("could not reset primary observations")
	}
	bb.ForgetSuccessorLanes(dir)
	target := filepath.Join(dir, "targets", "primary")
	for _, path := range []string{filepath.Join(dir, "targets"), target} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("primary cursor directory unavailable")
		}
	}
	path := filepath.Join(target, "bb-cursor.json")
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("primary cursor unavailable")
	}
	if snapshot.Remove(path) != nil {
		return errors.New("could not clear primary cursor")
	}
	return nil
}

func transferPrivatePaths(path string, cfg *config.Config) error {
	bad := errors.New("transfer configuration and runtime state must be private paths outside checkouts")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return bad
	}
	configPath, err := canonicalFuturePath(path)
	if err != nil {
		return bad
	}
	dir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		return bad
	}
	for _, dest := range []string{filepath.Dir(configPath), dir} {
		for p := dest; ; p = filepath.Dir(p) {
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil || !errors.Is(err, os.ErrNotExist) {
				return bad
			}
			if filepath.Dir(p) == p {
				break
			}
		}
		for _, repo := range cfg.Loop.Progress.Repositories {
			root, err := canonicalFuturePath(repo)
			if err != nil || pathWithin(root, dest) {
				return bad
			}
		}
	}
	return nil
}

func transferHoldText(hold string, f control.File) string {
	switch {
	case hold == control.TransferHoldRelease && f.Supervising():
		return "the loop carries on: the transfer added no hold"
	case hold == control.TransferHoldRelease:
		return "the transfer added no hold; the loop is still " + f.Summary() + " from before"
	case hold == control.TransferHoldTransfer:
		return "awaiting resume; the thread it moved to owns it now and may resume it with looptender resume, or a person resumes it from Needs you in Looptender Studio"
	case hold == control.TransferHoldKept:
		return "the loop was already awaiting a person and still is; the transfer changed no hold; a person resumes it from Needs you in Looptender Studio"
	}
	return "awaiting explicit resume; a person resumes it from Needs you in Looptender Studio, or with looptender resume from a terminal outside BB"
}
