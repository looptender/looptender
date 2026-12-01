package supervise

import (
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// noteUsageLimit records the provider usage limit this check observed on
// the active target (state.UsageLimitFileName), with the window it is in
// and the Claude config directory the check runs under, or removes the
// record when the target is not at a limit. Nothing is decided from it: it
// is what status, the panel and reports say about the limit.
func (t *tick) noteUsageLimit(target string, agent config.Agent, obs decide.Observation) {
	if t.opts.DryRun {
		return
	}
	if obs.ErrorClass != decide.ErrRateLimit || !obs.ResetsAt.After(t.now) {
		if err := state.SaveUsageLimit(t.loop.StateDir, nil); err != nil {
			t.warn("the usage limit record could not be cleared: %v", err)
		}
		return
	}
	u := &state.UsageLimit{Target: target, Provider: agent.Provider, Window: obs.LimitWindow, ResetsAt: obs.ResetsAt.UTC(), ObservedAt: t.now}
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" && filepath.IsAbs(dir) && len(dir) <= 4096 {
		u.ConfigDir = filepath.Clean(dir)
	}
	if err := state.SaveUsageLimit(t.loop.StateDir, u); err != nil {
		t.warn("the usage limit could not be recorded: %v", err)
	}
}

// noteLaneLimit counts a lane lane recovery inspected that is at a provider
// usage limit with its reset still ahead, keeping the latest reset and its
// window, for the child-error notice. Nothing else reads a lane for it: a
// lane lane recovery does not inspect (it is off, or the lane was never seen
// working) is not counted.
func (t *tick) noteLaneLimit(f decide.LaneFacts) {
	if !f.Verified || !f.Errored || !f.ClassKnown || f.Class != decide.ErrRateLimit || !f.ResetsAt.After(t.now) {
		return
	}
	t.lanesAtLimit++
	if f.ResetsAt.After(t.lanesLimitUntil) {
		t.lanesLimitUntil, t.lanesLimitWindow = f.ResetsAt, f.Window
	}
}

// routeAccountVariable is the variable that selects each provider's account
// directory.
var routeAccountVariable = map[string]string{"claude-code": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}

// noteRouteAccount records which account directory this supervisor's own
// environment names for the provider of a BB route, when the supervisor was
// started from a BB thread: BB gives a thread's agent that environment, so
// it is what BB's threads of that provider run under. A supervisor started
// any other way (a service, a terminal) has an environment that says
// nothing about BB, and records nothing. Nothing is decided from the record:
// it is what status, the panel and the menu say.
func (t *tick) noteRouteAccount(agent config.Agent) {
	name := routeAccountVariable[agent.Provider]
	if t.opts.DryRun || agent.BB == nil || name == "" || os.Getenv("BB_THREAD_ID") == "" {
		return
	}
	dir := os.Getenv(name)
	if dir != "" && (!filepath.IsAbs(dir) || len(dir) > 4096) {
		return
	}
	if _, err := state.NoteRouteAccount(t.loop.StateDir, agent.Provider, dir, state.RouteAccountFromSupervisor, t.now); err != nil {
		t.warn("the route account observation could not be recorded: %v", err)
	}
}
