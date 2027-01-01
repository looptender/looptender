package nativelane

import (
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

type ProviderPlan struct {
	Pending PendingMove
	Agent   config.Agent
}

func (f File) PlanProviderMove(l Lane, cfg *config.Config, step string, bounds config.LaneBounds, now time.Time, moved int, savedHold func(*control.File) error) (ProviderPlan, bool) {
	var hold ProviderPlan
	if cfg == nil || cfg.FallbackSet == nil || l.ProviderRule == nil || l.Loop != cfg.Loop.Name || l.Tried(step) || f.LaneGit || !f.canMove(l, now, moved, true) {
		return hold, false
	}
	dir := cfg.Loop.StateDir
	stored, found := f.Find(l.ID)
	if !found || !reflect.DeepEqual(stored, l) || l.Worktree != filepath.Join(LaneDir(dir, l.ID), worktreeName) || RecordStatus(dir, l.ID).Reason != WritePending {
		return hold, false
	}
	from, ok := RouteResolver(cfg)(l.Route)
	if !ok || from.Adapter != l.Adapter || from.Model() != l.Limit.Model || MoveLogin(from) != l.MoveLogin || SessionHomeOf(from, os.Getenv) != l.SessionHome || CheckRoute(from, f.Provider()) != nil {
		return hold, false
	}
	handoff := HandoffPath(dir, l.ID)
	old, err := LaneAgentWith(from, l.Worktree, handoff, l.ID, cfg.Loop.LanesOwnFoldersOnly)
	if err != nil || providerSettings(old, handoff, os.Getenv) != l.MoveSettings {
		return hold, false
	}
	c, ok := cfg.FallbackSet.Find(step)
	if !ok {
		return hold, false
	}
	next, settings := providerTarget(c, old, l, dir, os.Getenv)
	if settings == "" || settings != l.ProviderRule.Steps[step] || bounds.Check(step, c.Provider, c.Model(), c.Effort()) != nil {
		return hold, false
	}
	pending := PendingMove{Turn: l.Limit.Turn, To: step, Settings: settings, FromSession: l.SessionID}
	if l.PendingMove != nil && *l.PendingMove != pending {
		return hold, false
	}
	turn := runner.Dir(TurnDir(dir, l.ID))
	st, err := turn.Status()
	if err != nil || turn.ResetPending() || turn.LaneStopRequested() {
		return hold, false
	}
	session, err := turn.InspectSession()
	limit := turnLimit(st, l.Adapter, session, from.Model())
	if err != nil || session != l.SessionID || limit == nil || !limit.Turn.Equal(pending.Turn) {
		return hold, false
	}
	spec, ok := runner.SpecFor(l.Adapter)
	if !ok {
		return hold, false
	}
	read := spec.Read(st)
	if read.UnsafeSession || read.Session != session || read.Completed || read.Waiting || read.Class != decide.ErrRateLimit {
		return hold, false
	}
	if _, ok := l.originalTask(dir); !ok {
		return hold, false
	}
	ctl, err := control.LoadWithSavedHold(dir, savedHold)
	if err != nil || !decide.ControlAdmitsLanes(ctl.Gate()) {
		return hold, false
	}
	return ProviderPlan{Pending: pending, Agent: next}, true
}
