package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func shutdownBinding(cfg *config.Config, path, caller string, lease *ownerLease) (string, error) {
	if err := checkTransferSources(cfg, false); err != nil {
		return "", err
	}
	if err := checkOwnership(cfg.Loop.StateDir, lease); err != nil {
		return "", err
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return "", err
	}
	if err := control.CheckOwner(ctl, caller, false); err != nil {
		return "", err
	}
	if err := control.CheckTransferReady(ctl); err != nil {
		return "", err
	}
	goal, err := control.LoadGoal(cfg.Loop.StateDir)
	if err != nil {
		return "", err
	}
	if goal != nil && goal.OwningLoop != cfg.Loop.Name {
		return "", errors.New("goal belongs to another loop")
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return "", err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal([]any{path, cfg.SourceDigest(), cfg, ctl, goal, st.Target()})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func shutdownRefusal(reason daemoninfo.ShutdownReason, detail error) error {
	return &daemoninfo.ShutdownRefusal{Reason: reason, Detail: detail}
}

func shutdownLockRefusal(err error) error {
	if errors.Is(err, lock.ErrHeld) {
		return shutdownRefusal(daemoninfo.ShutdownBusy, nil)
	}
	return shutdownRefusal(daemoninfo.ShutdownRecordsUnreadable, nil)
}

func shutdownControls(stateDir, caller string) (string, *control.Goal, error) {
	unreadable := shutdownRefusal(daemoninfo.ShutdownRecordsUnreadable, nil)
	if control.CheckControlPath(stateDir) != nil {
		return "", nil, unreadable
	}
	ctl, err := control.Load(stateDir)
	if err != nil {
		return "", nil, unreadable
	}
	if err := control.CheckOwner(ctl, caller, false); err != nil {
		return "", nil, shutdownRefusal(daemoninfo.ShutdownOwnerChanged, err)
	}
	if err := control.CheckTransferReady(ctl); err != nil {
		return "", nil, shutdownRefusal(daemoninfo.ShutdownTransfer, err)
	}
	goal, err := control.LoadGoal(stateDir)
	if err != nil {
		return "", nil, unreadable
	}
	st, err := state.Load(stateDir)
	if err != nil {
		return "", nil, unreadable
	}
	h := sha256.New()
	for _, name := range []string{control.FileName, control.GoalName} {
		raw, err := snapshot.ReadRecord(filepath.Join(stateDir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", nil, unreadable
		}
		fmt.Fprintf(h, "%t:%d:", err == nil, len(raw))
		h.Write(raw)
	}
	fmt.Fprintf(h, "%q", st.Target())
	return hex.EncodeToString(h.Sum(nil)), goal, nil
}

func shutdownConfigPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(dir, filepath.Base(abs))
	}
	return abs
}

func shutdownConfigProof(path string) daemoninfo.ShutdownProof {
	path = shutdownConfigPath(path)
	sum := sha256.Sum256([]byte(path))
	proof := daemoninfo.ShutdownProof{ConfigPath: hex.EncodeToString(sum[:]), Source: "unavailable"}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return proof
	}
	if raw, err := snapshot.ReadRegular(path, config.MaxFileBytes); err == nil {
		sum := sha256.Sum256(raw)
		proof.Source = hex.EncodeToString(sum[:])
	}
	return proof
}

func checkShutdownRequest(started *config.Config, path string, req daemoninfo.ShutdownRequest, lease *ownerLease) error {
	stateDir := started.Loop.StateDir
	fresh, loadErr := config.Load(path)
	if req.Proof == nil {
		if loadErr != nil || fresh.Loop.StateDir != stateDir {
			return shutdownRefusal(daemoninfo.ShutdownConfigurationChanged, nil)
		}
		binding, err := shutdownBinding(fresh, path, req.Caller, lease)
		if err != nil {
			return err
		}
		if binding != req.Binding {
			return errors.New("shutdown binding changed")
		}
		return nil
	}
	controls, goal, err := shutdownControls(stateDir, req.Caller)
	if err != nil {
		return err
	}
	if err := checkOwnership(stateDir, lease); err != nil {
		return shutdownRefusal(daemoninfo.ShutdownOwnerChanged, err)
	}
	if goal != nil && goal.OwningLoop != started.Loop.Name && (loadErr != nil || goal.OwningLoop != fresh.Loop.Name) {
		return shutdownRefusal(daemoninfo.ShutdownOwnerChanged, nil)
	}
	own := shutdownConfigProof(path)
	switch {
	case own.ConfigPath != req.Proof.ConfigPath:
		return shutdownRefusal(daemoninfo.ShutdownOtherConfiguration, nil)
	case own.Source != req.Proof.Source:
		return shutdownRefusal(daemoninfo.ShutdownConfigurationChanged, nil)
	case controls != req.Proof.Controls:
		return shutdownRefusal(daemoninfo.ShutdownControlsChanged, nil)
	}
	return nil
}

func enableDaemonShutdown(m *daemoninfo.Server, cfg *config.Config, path string, lease *ownerLease, cancel context.CancelFunc) func() {
	var mu sync.Mutex
	var held *lock.Lock
	closed := false
	m.EnableShutdown(func(req daemoninfo.ShutdownRequest) error {
		mu.Lock()
		defer mu.Unlock()
		if closed || held != nil {
			return shutdownRefusal(daemoninfo.ShutdownBusy, nil)
		}
		tick, err := lock.Acquire(cfg.Loop.StateDir)
		if err != nil {
			return shutdownLockRefusal(err)
		}
		retain := false
		defer func() {
			if !retain {
				tick.Release()
			}
		}()
		ctl, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Control)
		if err != nil {
			return shutdownLockRefusal(err)
		}
		defer ctl.Release()
		if err := checkShutdownRequest(cfg, path, req, lease); err != nil {
			return err
		}
		held, retain = tick, true
		cancel()
		return nil
	})
	return func() {
		mu.Lock()
		defer mu.Unlock()
		closed = true
		if held != nil {
			held.Release()
		}
	}
}

type shutdownTarget struct {
	stateDir   string
	fromConfig bool
	expected   daemoninfo.Snapshot
}

func registeredStateDirs(path string) []string {
	dir, err := registryDirectory("")
	if err != nil {
		return nil
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range f.Entries {
		if shutdownConfigPath(entry.ConfigPath) == shutdownConfigPath(path) {
			out = append(out, entry.StateDir)
		}
	}
	return out
}

func findShutdownTarget(ctx context.Context, cfg *config.Config, path, stateDir string) (shutdownTarget, error) {
	if stateDir != "" {
		stateDir = shutdownConfigPath(stateDir)
		expected, err := daemoninfo.Query(ctx, stateDir)
		if err != nil {
			return shutdownTarget{}, errors.New("no verified endpoint in the directory --state-dir names; end the supervisor through the terminal or service that runs it")
		}
		return shutdownTarget{stateDir, cfg != nil && shutdownConfigPath(cfg.Loop.StateDir) == stateDir, expected}, nil
	}
	if cfg != nil {
		if expected, err := daemoninfo.Query(ctx, cfg.Loop.StateDir); err == nil {
			return shutdownTarget{cfg.Loop.StateDir, true, expected}, nil
		}
	}
	var found []shutdownTarget
	for _, dir := range registeredStateDirs(path) {
		if expected, err := daemoninfo.Query(ctx, dir); err == nil {
			found = append(found, shutdownTarget{dir, false, expected})
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return shutdownTarget{}, errors.New("more than one supervisor is registered for this configuration; name one state directory with --state-dir")
	case cfg == nil:
		return shutdownTarget{}, errors.New("the configuration cannot be loaded and no running supervisor is registered for it; name the loop's state directory with --state-dir")
	}
	return shutdownTarget{}, errors.New("no verified endpoint; if state_dir was edited, name the earlier directory with --state-dir; use the original owned lifecycle manager for legacy daemons")
}

func requestShutdown(e env, cfg *config.Config, path, caller string, target shutdownTarget) error {
	explains := target.expected.ExplainsShutdown()
	if target.expected.Shutdown && !explains && (cfg == nil || !target.fromConfig) {
		return fmt.Errorf("shutdown unavailable: %s", olderShutdownAdvice)
	}
	tick, err := lock.Acquire(target.stateDir)
	if err != nil {
		return shutdownLockRefusal(err)
	}
	defer tick.Release()
	ctl, err := lock.AcquireNamed(target.stateDir, lock.Control)
	if err != nil {
		return shutdownLockRefusal(err)
	}
	defer ctl.Release()
	controls, _, err := shutdownControls(target.stateDir, caller)
	if err != nil {
		return err
	}
	binding := ""
	var proof *daemoninfo.ShutdownProof
	if explains {
		p := shutdownConfigProof(path)
		p.Controls, proof = controls, &p
	} else if binding, err = shutdownBinding(cfg, path, caller, nil); err != nil {
		return err
	}
	ctl.Release()
	tick.Release()
	err = daemoninfo.Shutdown(e.ctx, target.stateDir, target.expected, binding, caller, proof)
	var refusal *daemoninfo.ShutdownRefusal
	if errors.As(err, &refusal) && refusal.Reason == "" {
		return fmt.Errorf("%w; %s", err, olderShutdownAdvice)
	}
	return err
}

const olderShutdownAdvice = "a supervisor from an earlier build accepts only the configuration it read when it started, from a command of a matching build. If no check is running, put that configuration back or use that build's command, or end the supervisor through the terminal or service that runs it. Loop controls are unchanged"

func daemonShutdownCommand(e env, args []string) int {
	fs := flag.NewFlagSet("daemon-shutdown", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	stateDir := fs.String("state-dir", "", "the loop's state directory, when the configuration cannot be loaded or now names another one")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return exitUsage
	}
	if !configDefault(e, "config", fs, path) {
		return exitUsage
	}
	cfg, loadErr := config.Load(*path)
	if loadErr != nil {
		cfg = nil
	}
	target, err := findShutdownTarget(e.ctx, cfg, *path, *stateDir)
	if err != nil {
		e.errf("shutdown: %v", err)
		return exitFailed
	}
	if err := requestShutdown(e, cfg, *path, os.Getenv("BB_THREAD_ID"), target); err != nil {
		e.errf("%v", err)
		var refusal *daemoninfo.ShutdownRefusal
		if errors.As(err, &refusal) && refusal.Reason == daemoninfo.ShutdownBusy {
			return exitSkipped
		}
		return exitFailed
	}
	if cfg == nil {
		e.errf("warning: the configuration cannot be loaded; supervision cannot start again until it is repaired")
	}
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	defer cancel()
	for {
		_, epErr := snapshot.Lstat(filepath.Join(target.stateDir, daemoninfo.FileName))
		busy, lockErr := lock.Held(target.stateDir, lock.Daemon)
		if errors.Is(epErr, os.ErrNotExist) && lockErr == nil && !busy {
			fmt.Fprintln(e.stdout, "supervisor shutdown completed; loop controls preserved")
			return exitOK
		}
		if !sleepContext(ctx, 50*time.Millisecond) {
			e.errf("shutdown accepted but exit unverified; reconcile before any launch")
			return exitFailed
		}
	}
}
