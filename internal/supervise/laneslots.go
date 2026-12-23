package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) laneSlotsInput(obs decide.Observation) decide.LaneSlots {
	s := decide.LaneSlots{Slots: t.loop.Progress.LaneSlots}
	if s.Slots <= 0 || obs.State != decide.Idle || obs.ActiveChildren <= 0 || obs.ActiveChildren >= s.Slots {
		return s
	}
	s.Overloaded = t.res.Admission != nil && t.res.Admission.Level == decide.LoadOverloaded
	if !obs.TurnCompletedAt.IsZero() {
		s.TurnEndKnown, s.SinceTurnEnd = true, t.now.Sub(obs.TurnCompletedAt)
	}
	native, atCap, ok := t.workingNativeLanes()
	if !ok {
		return s
	}
	s.AtCap = atCap
	ids := native
	for _, id := range obs.ActiveChildIDs {
		ids = append(ids, "direct:"+id)
	}
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != obs.ActiveChildren || !decide.LanesSettledOrWorking(obs.DirectChildren) {
		return s
	}
	last, err := state.LoadLaneSlotsNotice(t.loop.StateDir)
	if err != nil {
		t.warn("%v", err)
		return s
	}
	sum := sha256.Sum256([]byte(strings.Join(ids, "\x00")))
	t.laneSlotsSet = hex.EncodeToString(sum[:])
	s.Verified = true
	s.Changed = last == nil || last.Lanes != t.laneSlotsSet
	return s
}

func (t *tick) workingNativeLanes() (ids []string, atCap, ok bool) {
	if !t.nativeLanes.Exists {
		return nil, false, true
	}
	f, _, err := nativelane.Load(t.loop.StateDir)
	if err != nil {
		return nil, false, false
	}
	for _, l := range f.Lanes {
		if l.State == nativelane.Running {
			ids = append(ids, "lane:"+l.ID+"@"+l.SpawnedAt.UTC().Format(time.RFC3339Nano))
		}
	}
	atCap = f.Enabled && (len(ids) >= f.MaxActive || nativelane.SpawnedSince(f, t.now.Add(-24*time.Hour)) >= f.MaxPerDay)
	return ids, atCap, true
}

func (t *tick) recordLaneSlotsNotice(d decide.Decision) error {
	if !d.LaneSlotsWake {
		return nil
	}
	if err := state.SaveLaneSlotsNotice(t.loop.StateDir, t.laneSlotsSet, t.now); err != nil {
		return fmt.Errorf("the free lane slots notice could not be recorded, so it was not sent: %w", err)
	}
	return nil
}

func (t *tick) recordedReadyAssignments() int {
	if !t.loop.AssignmentLifecycle || t.loop.BB == nil {
		return 0
	}
	b, err := control.AssignmentBindingFor(t.loop.StateDir, t.cfg.Path(), t.loop.Name, t.loop.BB.Thread, t.ctl)
	if err != nil {
		return 0
	}
	r, err := control.LoadAssignments(t.loop.StateDir)
	if err != nil {
		return 0
	}
	return control.AssignmentsReady(r, b)
}
