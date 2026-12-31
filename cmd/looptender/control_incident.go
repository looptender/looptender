package main

import (
	"errors"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	rd "github.com/looptender/looptender/internal/rundiscovery"
)

var errControlHistory = errors.New("control saved; incident history write failed; diagnostic evidence is incomplete")

func updateControlWithHistory(dir, operation string, fn func(*control.File) error, routine ...rd.RoutineRef) (control.File, error) {
	return updateControlFromAnnotated(dir, operation, "", fn, nil, routine...)
}

func updateControlAnnotated(dir, operation string, fn func(*control.File) error, annotate func(control.File, *incident.ControlChange), routine ...rd.RoutineRef) (control.File, error) {
	return updateControlFromAnnotated(dir, operation, "", fn, annotate, routine...)
}

var controlOrigins = map[string]bool{"panel": true, "telegram": true, "studio_remote": true, "bb_plugin_form": true, "bb_plugin": true, requestToolOrigin: true}

func updateControlFrom(dir, operation, origin string, fn func(*control.File) error, routine ...rd.RoutineRef) (control.File, error) {
	return updateControlFromAnnotated(dir, operation, origin, fn, nil, routine...)
}

func updateControlFromAnnotated(dir, operation, origin string, fn func(*control.File) error, annotate func(control.File, *incident.ControlChange), routine ...rd.RoutineRef) (control.File, error) {
	return updateControlWith(dir, operation, origin, false, fn, annotate, routine...)
}

func updateHoldFromAnnotated(dir, operation, origin string, fn func(*control.File) error, annotate func(control.File, *incident.ControlChange), routine ...rd.RoutineRef) (control.File, error) {
	return updateControlWith(dir, operation, origin, true, fn, annotate, routine...)
}

const busyControlsWait = 2 * time.Second

func whileControlsAreBusy(save func() (control.File, error)) (control.File, error) {
	for until := time.Now().Add(busyControlsWait); ; time.Sleep(20 * time.Millisecond) {
		f, err := save()
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(until) {
			return f, err
		}
	}
}

func updateControlWith(dir, operation, origin string, hold bool, fn func(*control.File) error, annotate func(control.File, *incident.ControlChange), routine ...rd.RoutineRef) (control.File, error) {
	recorded := operation
	if controlOrigins[origin] {
		recorded = origin + "_" + operation
	}
	var r incident.Record
	update := control.UpdateChecked
	if operation == "completion_renewal" && origin == "" {
		update = func(dir string, fn func(*control.File) error) (control.File, error) {
			return control.UpdateCheckedValidated(dir, freezeWireLimit, validateRenewalControl, fn)
		}
	}
	if operation == "pause" && origin == "" {
		update = func(dir string, fn func(*control.File) error) (control.File, error) {
			return control.UpdateCheckedValidated(dir, freezeWireLimit, validateOrdinaryPauseRecord, fn)
		}
	}
	if hold {
		update = func(dir string, fn func(*control.File) error) (control.File, error) {
			return whileControlsAreBusy(func() (control.File, error) {
				if operation == "pause" && origin == "" {
					return saveHoldIn(dir, freezeWireLimit, validateOrdinaryPauseRecord, fn)
				}
				return saveHoldIn(dir, 0, nil, fn)
			})
		}
	}
	f, err := update(dir, func(f *control.File) error {
		r = incident.Record{Kind: "control", CheckStartedAt: time.Now().UTC(), Build: version,
			ControlBefore: incident.Gate(f.Gate()), ControlChange: &incident.ControlChange{Operation: recorded}}
		owner, generation := ownerIdentity(*f)
		r.ControlChange.OwnerPresentBefore = f.Ownership != nil
		if err := fn(f); err != nil {
			return err
		}
		nextOwner, nextGeneration := ownerIdentity(*f)
		r.ControlAfter = incident.Gate(f.Gate())
		r.ControlChange.OwnerPresentAfter = f.Ownership != nil
		r.ControlChange.OwnershipChanged = owner != nextOwner || generation != nextGeneration
		if annotate != nil {
			annotate(*f, r.ControlChange)
		}
		return nil
	})
	if err != nil {
		return f, err
	}
	if hold && !folderInPlace(dir) {
		return f, errControlHistory
	}
	if !f.Paused {
		removeOpenMarker(dir)
	}
	recordRunBoundary(dir, operation, routine...)
	obs := time.Now().UTC()
	if obs.Before(f.UpdatedAt) {
		obs = f.UpdatedAt
	}
	r.ControlChange.SaveObservedAt = obs
	if err := incident.Append(dir, r); err != nil {
		return f, errControlHistory
	}
	return f, nil
}

func recordQuestionEnded(dir, id string) {
	if id == "" {
		return
	}
	now := time.Now().UTC()
	r := incident.Record{Kind: "control", CheckStartedAt: now, Build: version, ControlChange: &incident.ControlChange{Operation: "question_withdrawn", QuestionID: id, SaveObservedAt: now, Caller: "unavailable"}}
	if c, err := control.Load(dir); err == nil {
		r.ControlBefore, r.ControlAfter = incident.Gate(c.Gate()), incident.Gate(c.Gate())
	}
	_ = incident.Append(dir, r)
}

func ownerIdentity(f control.File) (string, uint64) {
	if f.Ownership == nil {
		return "", 0
	}
	return f.Ownership.ThreadID, f.Ownership.Generation
}
