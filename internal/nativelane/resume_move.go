package nativelane

import (
	"context"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

const resumeMessage = "Your last turn stopped at a usage limit. Check what is already done, continue the same task, and write the handoff at the end."

type ResumeTurn func(context.Context, MovePlan, string, func() bool) error

func ResumeHeadless(ctx context.Context, plan MovePlan, dir string, allowed func() bool) error {
	l := plan.Lane
	if len(l.Moves) == 0 || l.State != Unknown || l.Moves[len(l.Moves)-1].Started {
		return ErrMoveHeld
	}
	a := plan.Agent
	if a.Codex != nil {
		c := *a.Codex
		folder := filepath.Dir(HandoffPath(dir, l.ID))
		if len(c.AddDirs) != 1 || c.AddDirs[0] != folder || l.LaneRepository() {
			return ErrMoveHeld
		}
		c.WritableRoots = []string{folder}
		a.Codex = &c
	}
	h, ok := runner.New(a, TurnDir(dir, l.ID))
	if !ok {
		return ErrMoveHeld
	}
	move := l.Moves[len(l.Moves)-1]
	return h.ResumeLimited(ctx, resumeMessage, l.SessionID, move.Turn, func(keys []string) bool {
		if l.Adapter == "claude" && (len(keys) == 0) != plan.fromUsage {
			return false
		}
		limit := Limit{Model: move.FromModel}
		for _, key := range keys {
			limit.block(key)
		}
		return !limit.Covers(a.Model()) && allowed != nil && allowed()
	})
}

func MoveAtLimit(ctx context.Context, expected Lane, from config.Agent, to Request, setting string, now time.Time, moved int, allowed func() bool, resume ResumeTurn) (bool, error) {
	if ctx.Err() != nil || allowed == nil || resume == nil || !allowed() {
		return false, ErrMoveHeld
	}
	plan, err := ReserveMove(expected, from, to, setting, now, moved)
	if err != nil {
		return false, err
	}
	guard := func() bool {
		if ctx.Err() != nil || !allowed() {
			return false
		}
		configured, err := LaneAgentWith(to.Agent, expected.Worktree, HandoffPath(to.StateDir, to.ID), to.ID, to.OwnFolders)
		if err != nil || moveSettings(configured) != plan.Lane.MoveSettings || MoveLogin(configured) != plan.Lane.MoveLogin {
			return false
		}
		if to.MoveClock != nil {
			now = to.MoveClock().UTC()
		}
		if plan.fromUsage && to.ClaudeScope.Apply(expected, now).Limit.AllModels {
			return false
		}
		if reset := expected.Limit.ResetsAt; reset != nil && !reset.After(now) {
			return false
		}
		effective := to
		effective.Agent = plan.Agent
		effective.Bounds = config.ReadLaneBounds(to.Bounds.Policy)
		if checkBounds(effective) != nil || RecordStatus(to.StateDir, expected.ID).Reason != WritePending {
			return false
		}
		f, _, err := Load(to.StateDir)
		if err != nil || !f.Enabled || ActiveOrUnknown(f) > f.MaxActive || SpawnedSince(f, now.Add(-24*time.Hour)) > f.MaxPerDay {
			return false
		}
		l, ok := f.Find(expected.ID)
		if !ok || !reflect.DeepEqual(l, plan.Lane) {
			return false
		}
		ctl, err := control.LoadWithSavedHold(to.StateDir, to.SavedHold)
		return err == nil && decide.ControlAdmitsLanes(ctl.Gate())
	}
	if err := resume(ctx, plan, to.StateDir, guard); err != nil {
		return true, err
	}
	return true, confirmMove(to.StateDir, plan.Lane)
}

func confirmMove(dir string, reserved Lane) error {
	return update(dir, func(f *File) (bool, error) {
		for i, l := range f.Lanes {
			if reflect.DeepEqual(l, reserved) {
				f.Lanes[i].State = Running
				f.Lanes[i].Moves[len(l.Moves)-1].Started = true
				return true, nil
			}
		}
		return false, ErrMoveHeld
	})
}

func MoveSettingsChanged(cfg *config.Config, l Lane) bool {
	if l.MoveSettings == "" || l.Limit == nil {
		return false
	}
	a, ok := RouteResolver(cfg)(l.Route)
	if !ok {
		return true
	}
	old, err := LaneAgentWith(a, l.Worktree, HandoffPath(cfg.Loop.StateDir, l.ID), l.ID, cfg.Loop.LanesOwnFoldersOnly)
	return err != nil || moveSettings(old) != l.MoveSettings
}

type MoveNotice struct {
	ID   string
	Move Move
}

func MovesTold(dir string, notices []MoveNotice) error {
	return update(dir, func(f *File) (bool, error) {
		changed := false
		for _, notice := range notices {
			for i := range f.Lanes {
				if f.Lanes[i].ID != notice.ID {
					continue
				}
				for j, m := range f.Lanes[i].Moves {
					if m.Started && !m.Told && m.Turn.Equal(notice.Move.Turn) {
						f.Lanes[i].Moves[j].Told = true
						changed = true
					}
				}
			}
		}
		return changed, nil
	})
}

func FinalizeLimits(ctx context.Context, dir string, lanes []Lane, now time.Time) error {
	turns := map[string]time.Time{}
	for _, l := range lanes {
		if l.Limit != nil && !l.Limit.Final {
			turns[l.ID] = l.Limit.Turn
		}
	}
	if len(turns) == 0 {
		return nil
	}
	var ready File
	err := update(dir, func(f *File) (bool, error) {
		for i := range f.Lanes {
			l := &f.Lanes[i]
			if l.Limit == nil || l.Limit.Final || !turns[l.ID].Equal(l.Limit.Turn) {
				continue
			}
			l.PendingMove = nil
			l.Limit.Final = true
			ready.Lanes = append(ready.Lanes, *l)
		}
		return len(ready.Lanes) > 0, nil
	})
	if err == nil && len(ready.Lanes) > 0 {
		recordFinished(ctx, dir, ready, now)
	}
	return err
}
