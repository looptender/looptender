package supervise

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/adapter/contract"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func stopAgent(a config.Agent, st state.File) (agent config.Agent, reachable bool) {
	if a.Adapter != "bb" || a.BB == nil {
		return a, true
	}
	cli, ok := ReachableBBCLI(a.BB.CLI, st.BBPath)
	if !ok {
		return a, false
	}
	if cli != a.BB.CLI && cli != config.DefaultBBCLI {
		bb := *a.BB
		bb.CLI = cli
		a.BB = &bb
	}
	return a, true
}

func ReachableBBCLI(cli, recorded string) (string, bool) {
	if cli == "" {
		cli = config.DefaultBBCLI
	}
	if strings.ContainsRune(cli, '/') || strings.ContainsRune(cli, os.PathSeparator) || filepath.IsAbs(cli) {
		return cli, true
	}
	if _, err := exec.LookPath(cli); err == nil {
		return cli, true
	}
	if !UsableCLIPath(recorded) {
		return cli, false
	}
	return recorded, true
}

func UsableCLIPath(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o002 != 0 {
		return false
	}
	return executableByOwner(info)
}

func StopReachable(cfg *config.Config) bool {
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return true
	}
	fb, _ := EffectiveRoutes(cfg, st)
	t := &tick{cfg: cfg, loop: cfg.Loop, fb: fb, st: st, res: &Result{}}
	_, agent := t.resolve(st.Target())
	_, ok := stopAgent(agent, st)
	return ok
}

type StopReach string

const (
	StopCutsTurn     StopReach = "cuts_turn"
	StopOnlyNextSend StopReach = "only_next_send"
	StopOnlyChecks   StopReach = "only_checks"
	StopReachUnknown StopReach = "unknown"
)

func StopReachOf(a config.Agent) StopReach {
	if config.ObservedOnly(a.Adapter) {
		return StopOnlyChecks
	}
	c, ok := contract.For(a.Adapter)
	if !ok {
		return StopReachUnknown
	}
	stops := c.Declared().Stoppable
	switch c.Stop {
	case contract.StopConfiguredCommand:
		stops = a.Process != nil && len(a.Process.StopCommand) > 0
	case contract.StopDeclared:
		stops = a.Custom != nil && a.Custom.Definition.Capabilities.CanBeStopped
	}
	if stops {
		return StopCutsTurn
	}
	return StopOnlyNextSend
}

func CurrentStopReach(cfg *config.Config) StopReach {
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return StopReachUnknown
	}
	fb, _ := EffectiveRoutes(cfg, st)
	t := &tick{cfg: cfg, loop: cfg.Loop, fb: fb, st: st, res: &Result{}}
	_, agent := t.resolve(st.Target())
	return StopReachOf(agent)
}

func recordBBProgram(stateDir, path, searchPath string) {
	if rec, err := state.LoadBBProgram(stateDir); err == nil && rec != nil && rec.Path == path && rec.SearchPath == searchPath {
		return
	}
	_ = state.SaveBBProgram(stateDir, path, searchPath)
}
