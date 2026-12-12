package runner

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

type TurnNow string

const (
	TurnNeverRun   TurnNow = "never_run"
	TurnRunning    TurnNow = "running"
	TurnNotRunning TurnNow = "not_running"
)

func (d Dir) TurnNow() (TurnNow, error) {
	b, err := snapshot.ReadRecord(d.path("run.json"))
	if errors.Is(err, os.ErrNotExist) {
		return TurnNeverRun, nil
	}
	if err != nil {
		return "", errors.New("runner: the turn record could not be read")
	}
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		return "", errors.New("runner: the turn record has an unrecognized format")
	}
	if _, err := os.Lstat(d.path(turnLock + ".lock")); err == nil {
		guard, err := lock.AcquireNamedShared(string(d), turnLock)
		if errors.Is(err, lock.ErrHeld) {
			return TurnRunning, nil
		}
		if err != nil {
			return "", errors.New("runner: the turn lock could not be checked" + errnoText(err))
		}
		defer guard.Release()
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("runner: the turn lock could not be checked" + errnoText(err))
	}
	if _, err := os.Lstat(d.path("exit")); err == nil || rec.Abandoned || rec.Liveness == livenessLock {
		return TurnNotRunning, nil
	}
	live, err := d.wrapperLive(rec)
	if err != nil {
		return "", err
	}
	if live {
		return TurnRunning, nil
	}
	return TurnNotRunning, nil
}
