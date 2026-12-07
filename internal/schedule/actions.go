package schedule

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Add saves a new schedule, disabled.
func (st Store) Add(s Schedule) error {
	if s.Enabled() {
		return errors.New("a new schedule is always saved disabled")
	}
	return st.Update(func(f *File) error {
		if _, ok := f.Find(s.ID); ok {
			return fmt.Errorf("schedule %s already exists", s.ID)
		}
		f.Schedules = append(f.Schedules, s)
		return nil
	})
}

// Enable turns future fires on at revision, which must be the schedule's
// current revision. Slots before now are never fired or recorded missed.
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
		s.EnabledRevision, s.EnabledAt, s.EvaluatedThrough = rev, now.UTC(), now.UTC()
		return nil
	})
}

// Disable turns future fires off. It does not end a run in progress.
func (st Store) Disable(id string) error {
	return st.Update(func(f *File) error {
		s, ok := f.Find(id)
		if !ok {
			return fmt.Errorf("no schedule %s", id)
		}
		s.EnabledRevision, s.EnabledAt = "", time.Time{}
		return nil
	})
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// RunNow requests one manual occurrence at revision for the executor's next
// pass. The same key twice is one occurrence. It returns the occurrence ID.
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
			return nil // the same request again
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

// Reconcile outcomes a person can state.
var reconcileOutcomes = map[string]bool{StateSucceeded: true, StateFailed: true, "abandoned": true}

// Reconcile settles an unknown or held occurrence with the outcome a person
// states, which releases the schedule's hold. It runs nothing.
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
