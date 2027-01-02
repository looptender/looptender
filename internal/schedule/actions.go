package schedule

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

func (st Store) Add(s Schedule) error {
	if s.Enabled() {
		return errors.New("a new schedule is always saved disabled")
	}
	return st.Update(func(f *File) error {
		if _, ok := f.Find(s.ID); ok {
			return fmt.Errorf("schedule %s already exists", s.ID)
		}
		for _, other := range f.Schedules {
			if s.IsCommand() && other.IsCommand() && other.Command == s.Command && other.Slug == s.Slug {
				return fmt.Errorf("schedule %s already runs %s for %s; a project has one", other.ID, s.Command, s.Slug)
			}
		}
		f.Schedules = append(f.Schedules, s)
		return nil
	})
}

func (st Store) Enable(id, revision string, now time.Time, routes RouteLookup) error {
	return st.Update(func(f *File) error {
		s, ok := f.Find(id)
		if !ok {
			return fmt.Errorf("no schedule %s", id)
		}
		rev, err := s.CurrentRevision(routes)
		if err != nil {
			return err
		}
		if revision != rev {
			return fmt.Errorf("schedule %s is at revision %s, not %s; review it with schedule show and enable that revision", id, rev, revision)
		}
		if s.EnabledRevision == rev {
			return nil
		}
		if err := s.Trigger.Validate(now); err != nil {
			return fmt.Errorf("schedule %s cannot be enabled: %w", id, err)
		}
		s.EnabledRevision, s.EnabledAt, s.EvaluatedThrough = rev, now.UTC(), now.UTC()
		return nil
	})
}

func (st Store) Disable(id string) error {
	return st.Update(func(f *File) error {
		s, ok := f.Find(id)
		if !ok {
			return fmt.Errorf("no schedule %s", id)
		}
		s.EnabledRevision, s.EnabledAt = "", time.Time{}
		for i := range f.Occurrences {
			if o := &f.Occurrences[i]; o.Schedule == id && o.State == StateRequested {
				o.State, o.Reason = StateSkipped, ReasonDisabled
			}
		}
		return nil
	})
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (st Store) RunNow(id, revision, key string, now time.Time, routes RouteLookup) (string, error) {
	if key == "" {
		b := make([]byte, 2)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		key = now.UTC().Format("20060102T1504Z") + "-" + hex.EncodeToString(b)
	} else if !keyPattern.MatchString(key) {
		return "", errors.New("--key is 1-64 letters, digits, '.', '_' or '-'")
	}
	occ := manualID(id, key)
	err := st.Update(func(f *File) error {
		s, ok := f.Find(id)
		if !ok {
			return fmt.Errorf("no schedule %s", id)
		}
		if _, ok := f.Occurrence(occ); ok {
			return nil
		}
		rev, err := s.CurrentRevision(routes)
		if err != nil {
			return err
		}
		if revision != rev {
			return fmt.Errorf("schedule %s is at revision %s, not %s", id, rev, revision)
		}
		if h, ok := f.Hold(id); ok {
			return fmt.Errorf("schedule %s is held by %s (%s); reconcile it first", id, h.ID, h.State)
		}
		if a, ok := f.ActiveFor(id); ok {
			return fmt.Errorf("schedule %s already has %s %s", id, a.ID, a.State)
		}
		f.record(Occurrence{ID: occ, Schedule: id, Kind: KindManual, State: StateRequested, Revision: rev, Recorded: now.UTC()})
		return nil
	})
	return occ, err
}

var reconcileOutcomes = map[string]bool{StateSucceeded: true, StateFailed: true, "abandoned": true}

func (st Store) Reconcile(id, occurrence, outcome string, now time.Time) error {
	if !reconcileOutcomes[outcome] {
		return errors.New("--outcome is succeeded, failed or abandoned")
	}
	return st.Update(func(f *File) error {
		o, ok := f.Occurrence(occurrence)
		if !ok || o.Schedule != id {
			return fmt.Errorf("schedule %s has no occurrence %s", id, occurrence)
		}
		if !o.Holding() {
			return fmt.Errorf("occurrence %s is %s; only unknown or held occurrences are reconciled", occurrence, o.State)
		}
		o.PriorState, o.State = o.State, StateReconciled
		o.ReconciledOutcome, o.ReconciledAt = outcome, now.UTC()
		return nil
	})
}
