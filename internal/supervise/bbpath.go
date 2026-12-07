package supervise

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func stopAgent(a config.Agent, st state.File) (agent config.Agent, reachable bool) {
	if a.Adapter != "bb" || a.BB == nil {
		return a, true
	}
	cli := a.BB.CLI
	if cli == "" {
		cli = config.DefaultBBCLI
	}
	if strings.ContainsRune(cli, '/') || strings.ContainsRune(cli, os.PathSeparator) || filepath.IsAbs(cli) {
		return a, true
	}
	if _, err := exec.LookPath(cli); err == nil {
		return a, true
	}
	if !usableCLIPath(st.BBPath) {
		return a, false
	}
	bb := *a.BB
	bb.CLI = st.BBPath
	a.BB = &bb
	return a, true
}

func usableCLIPath(p string) bool {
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
