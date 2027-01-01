package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

type ProviderStart func(context.Context, config.Agent, string, string, func() bool) error
type ProviderCheck func(File, Lane) (ProviderPlan, bool)

func StartProviderSession(ctx context.Context, agent config.Agent, dir, prompt string, allowed func() bool) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	h, ok := runner.New(agent, dir)
	if !ok {
		return ErrMoveHeld
	}
	return h.StartFreshLane(ctx, prompt, allowed)
}

func (l Lane) providerFolders(dir string) (os.FileInfo, os.FileInfo, bool) {
	facts, reason := readSpawnFacts(dir, l.ID)
	if reason != "" || laneRepositoryProblem(l, facts) != "" {
		return nil, nil, false
	}
	for _, path := range []string{Dir(dir), LaneDir(dir, l.ID), TurnDir(dir, l.ID)} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return nil, nil, false
		}
	}
	work, err := snapshot.Lstat(l.Worktree)
	if err != nil || !work.IsDir() {
		return nil, nil, false
	}
	out, err := snapshot.Lstat(OutDir(dir, l.ID))
	return work, out, err == nil && out.IsDir()
}

func (l Lane) archived(dir string) bool {
	for _, name := range []string{HandoffPath(dir, l.ID), LegacyHandoffPath(dir, l.ID)} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	fi, err := os.Lstat(filepath.Join(OutDir(dir, l.ID), archiveName(len(l.Moves))))
	if l.Limit.Archive == "" {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && fi.Mode().IsRegular()
}

func (l Lane) reserveProvider(plan ProviderPlan, now time.Time) Lane {
	m := Move{From: l.Route, To: plan.Pending.To, FromModel: l.Limit.Model, ToModel: plan.Agent.Model(), Effort: plan.Agent.Effort(), At: now.UTC(),
		Turn: l.Limit.Turn, ResetsAt: l.Limit.ResetsAt, Archive: l.Limit.Archive, Families: l.Limit.Families,
		Provider: &ProviderChange{FromAdapter: l.Adapter, FromLogin: l.MoveLogin, FromSession: l.SessionID, AllModels: l.Limit.AllModels}}
	l.Moves = append(slices.Clone(l.Moves), m)
	l.Adapter, l.Route, l.State = plan.Agent.Adapter, m.To, Unknown
	l.MoveLogin, l.MoveSettings = MoveLogin(plan.Agent), moveSettings(plan.Agent)
	l.SessionID, l.SessionHome = "", SessionHomeOf(plan.Agent, os.Getenv)
	l.PendingMove, l.Limit, l.SettledAt, l.ErrorClass, l.Outcome = nil, nil, nil, "", ""
	return l
}

func MoveProvider(ctx context.Context, dir string, expected Lane, plan ProviderPlan, clock func() time.Time, check ProviderCheck, start ProviderStart, savedHold func(*control.File) error) (bool, error) {
	if ctx.Err() != nil || clock == nil || check == nil || start == nil || expected.Limit == nil || expected.ProviderRule == nil {
		return false, ErrMoveHeld
	}
	work, out, ok := expected.providerFolders(dir)
	if !ok {
		return false, ErrMoveHeld
	}
	task, ok := expected.originalTask(dir)
	if !ok {
		return false, ErrMoveHeld
	}
	valid := func(f File, l Lane) bool {
		w, o, ok := l.providerFolders(dir)
		if !ok || !os.SameFile(work, w) || !os.SameFile(out, o) {
			return false
		}
		next, ok := check(f, l)
		if !ok || !reflect.DeepEqual(next, plan) || ctx.Err() != nil {
			return false
		}
		if runner.Dir(TurnDir(dir, l.ID)).LaneStopRequested() {
			return false
		}
		ctl, err := control.LoadWithSavedHold(dir, savedHold)
		return err == nil && decide.ControlAdmitsLanes(ctl.Gate())
	}
	var source, reserved Lane
	err := update(dir, func(f *File) (bool, error) {
		for i, l := range f.Lanes {
			if !reflect.DeepEqual(l, expected) {
				continue
			}
			if !valid(*f, l) {
				return false, ErrMoveHeld
			}
			if err := f.prepareMove(dir, i, plan.Pending); err != nil {
				return false, err
			}
			source = f.Lanes[i]
			if err := archiveHandoff(dir, source); err != nil {
				return false, err
			}
			if !source.archived(dir) || !valid(*f, source) {
				return false, ErrMoveHeld
			}
			reserved = source.reserveProvider(plan, clock())
			if !reserved.validMoves() {
				return false, ErrMoveHeld
			}
			f.Lanes[i] = reserved
			return true, nil
		}
		return false, ErrMoveHeld
	})
	if err != nil {
		return false, err
	}
	permitted := false
	guard := func() bool {
		f, _, err := Load(dir)
		if err != nil || !source.archived(dir) {
			return false
		}
		at := slices.IndexFunc(f.Lanes, func(l Lane) bool { return reflect.DeepEqual(l, reserved) })
		if at < 0 || permitted {
			return false
		}
		before := f
		before.Lanes = slices.Clone(f.Lanes)
		before.Lanes[at] = source
		if !valid(before, source) {
			return false
		}
		latest, _, err := Load(dir)
		if err != nil || !reflect.DeepEqual(f, latest) || runner.Dir(TurnDir(dir, source.ID)).LaneStopRequested() {
			return false
		}
		ctl, err := control.LoadWithSavedHold(dir, savedHold)
		permitted = err == nil && decide.ControlAdmitsLanes(ctl.Gate()) && ctx.Err() == nil
		return permitted
	}
	prompt := "Continue this lane's original task. Inspect the unfinished work in this worktree first.\n\n" + task + HandoffInstructions(source.ID)
	if err := start(ctx, plan.Agent, reserved.currentTurn(dir), prompt, guard); err != nil {
		return true, err
	}
	if !permitted {
		return true, ErrMoveHeld
	}
	return true, confirmMove(dir, reserved)
}
