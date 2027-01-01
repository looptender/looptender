package nativelane

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

var ErrMoveHeld = errors.New("native lanes: the lane cannot move")

func ReserveMove(expected Lane, from config.Agent, to Request, setting string, now time.Time, moved int) (MovePlan, error) {
	return reserveMove(expected, from, to, setting, now, moved, archiveHandoff)
}

func reserveMove(expected Lane, from config.Agent, to Request, setting string, now time.Time, moved int, archive func(string, Lane) error) (MovePlan, error) {
	var plan MovePlan
	err := update(to.StateDir, func(f *File) (bool, error) {
		for i, l := range f.Lanes {
			if l.ID != expected.ID {
				continue
			}
			if !reflect.DeepEqual(l, expected) || RecordStatus(to.StateDir, l.ID).Reason != WritePending {
				return false, ErrMoveHeld
			}
			if to.MoveClock != nil {
				now = to.MoveClock().UTC()
			}
			var ok bool
			plan, ok = f.PlanMove(l, from, to, setting, now, moved)
			if !ok || !plan.Lane.validMoves() {
				return false, ErrMoveHeld
			}
			turn := runner.Dir(TurnDir(to.StateDir, l.ID))
			st, err := turn.Status()
			if err != nil || st.Phase != runner.Finished || st.Incomplete || st.Record.Abandoned || !st.ExitCodeKnown || turn.ResetPending() {
				return false, ErrMoveHeld
			}
			session, err := turn.InspectSession()
			if err != nil || session != l.SessionID || SessionHomeOf(from, os.Getenv) != l.SessionHome {
				return false, ErrMoveHeld
			}
			limit := turnLimit(st, l.Adapter, session, from.Model())
			if plan.fromUsage {
				keys, ok := runner.LimitedTurnWindows(st, l.Adapter, session)
				if !ok || len(keys) != 0 {
					return false, ErrMoveHeld
				}
			}
			if limit == nil || !limit.Turn.Equal(l.Limit.Turn) || !plan.fromUsage && limit.Covers(plan.Agent.Model()) {
				return false, ErrMoveHeld
			}
			ctl, err := control.LoadWithSavedHold(to.StateDir, to.SavedHold)
			if err != nil || !decide.ControlAdmitsLanes(ctl.Gate()) {
				return false, ErrMoveHeld
			}
			latest, others, err := state.LoadUsageLimits(to.StateDir)
			if err != nil {
				return false, ErrMoveHeld
			}
			if latest != nil {
				others = append(others, *latest)
			}
			for _, u := range others {
				if !u.ResetsAt.After(now) {
					continue
				}
				blocked, applies := UsageLimitFor(u, RouteProvider(from), l.MoveLogin)
				if applies && (u.Target == to.Route || blocked.Covers(plan.Agent.Model()) || decide.SameModel(blocked.Model, plan.Agent.Model())) {
					return false, ErrMoveHeld
				}
			}
			pending := PendingMove{Turn: l.Limit.Turn, To: to.Route, Settings: plan.Lane.MoveSettings}
			if err := f.prepareMove(to.StateDir, i, pending); err != nil {
				return false, err
			}
			plan.Lane.Moves[len(l.Moves)].Archive = f.Lanes[i].Limit.Archive
			if err := archive(to.StateDir, l); err != nil {
				return false, err
			}
			f.Lanes[i] = plan.Lane
			return true, nil
		}
		return false, ErrMoveHeld
	})
	if err != nil {
		return MovePlan{}, err
	}
	return plan, nil
}

func archiveName(prior int) string { return fmt.Sprintf("handoff.before-move-%d.json", prior+1) }

func archiveHandoff(dir string, l Lane) error {
	if _, err := os.Lstat(LegacyHandoffPath(dir, l.ID)); !errors.Is(err, fs.ErrNotExist) {
		return ErrMoveHeld
	}
	out := OutDir(dir, l.ID)
	if info, err := os.Lstat(out); err != nil || !info.IsDir() {
		return ErrMoveHeld
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer root.Close()
	name := archiveName(len(l.Moves))
	info, err := root.Lstat(handoffName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return ErrMoveHeld
	}
	if err := root.Link(handoffName, name); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		prior, err := root.Lstat(name)
		if err != nil || !os.SameFile(info, prior) {
			return ErrMoveHeld
		}
	}
	return root.Remove(handoffName)
}

func ClearPendingMove(dir string, expected Lane) error {
	return update(dir, func(f *File) (bool, error) {
		for i, l := range f.Lanes {
			if l.PendingMove != nil && reflect.DeepEqual(l, expected) {
				f.Lanes[i].PendingMove = nil
				return true, nil
			}
		}
		return false, ErrMoveHeld
	})
}

func (f *File) prepareMove(dir string, i int, pending PendingMove) error {
	l := f.Lanes[i]
	if l.PendingMove != nil {
		if *l.PendingMove != pending {
			return ErrMoveHeld
		}
		return nil
	}
	if info, err := snapshot.Lstat(HandoffPath(dir, l.ID)); err == nil {
		if !info.Mode().IsRegular() {
			return ErrMoveHeld
		}
		name := archiveName(len(l.Moves))
		if prior, err := snapshot.Lstat(filepath.Join(OutDir(dir, l.ID), name)); !errors.Is(err, fs.ErrNotExist) && (err != nil || !os.SameFile(info, prior)) {
			return ErrMoveHeld
		}
		limited := *l.Limit
		limited.Archive = name
		f.Lanes[i].Limit = &limited
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f.Lanes[i].PendingMove = &pending
	return save(dir, *f)
}
