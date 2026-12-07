package rungraph

import (
	"time"

	rd "github.com/looptender/looptender/internal/rundiscovery"
)

type Gate struct {
	Enabled, Paused, Stop, AwaitingUser, Completed, PendingTransfer bool
}

type Boundary struct {
	Gate      Gate
	Operation string
	At        time.Time
	NewRunID  string
	Routine   rd.RoutineRef
}

func (g *Graph) Sync(b Boundary) (bool, error) {
	s := g.state()
	source := SourceReconciled
	if b.Operation != "" {
		source = SourceControl
	}
	event := rd.Event{At: b.At}
	explicit := b.Operation == "enable" || b.Operation == "start"
	switch {
	case b.Gate.Completed && !s.Completed:
		event.Kind = rd.Complete
	case !b.Gate.Completed && s.Completed:
		event.Kind, event.NewID = rd.Resume, b.NewRunID
		if b.Operation == "resume" {
			event.Routine = b.Routine
		}
	case s.Current.ID != "" || s.Completed || !b.Gate.Enabled:
		return false, nil
	case explicit:
		event.Kind, event.NewID, event.Routine = rd.Enable, b.NewRunID, b.Routine
	case !b.Gate.Paused && !b.Gate.Stop && !b.Gate.AwaitingUser && !b.Gate.PendingTransfer:
		event.Kind, event.NewID, event.AdoptionEligible = rd.Adopt, b.NewRunID, true
	default:
		return false, nil
	}
	next, err := rd.Apply(s, event)
	if err != nil {
		return false, err
	}
	g.Completed = next.Completed
	g.Waiting = nil
	if next.Current.ID == s.Current.ID {
		if r := g.run(s.Current.ID); r != nil && r.ClosedAt.IsZero() && !next.Current.ClosedAt.IsZero() {
			r.ClosedAt, r.ClosedSource = next.Current.ClosedAt, source
		}
		return true, nil
	}
	e := next.Current
	g.Runs = append(g.Runs, Run{ID: e.ID, Origin: e.Origin, RecordedAt: e.RecordedAt, Source: source, Reopens: e.Reopens, Routine: routineOf(e.Routine)})
	g.CurrentRun = e.ID
	return true, nil
}

func (g *Graph) Begin(a Attempt) error {
	a.Run, a.Outcome, a.Source, a.ReturnedAt = g.CurrentRun, rd.Intent, SourceAdapter, time.Time{}
	retained := make([]rd.Attempt, len(g.Attempts))
	for i, prior := range g.Attempts {
		retained[i] = prior.contract()
	}
	if _, err := rd.BeginAttempt(g.state(), a.contract(), retained...); err != nil || a.Target == "" || len(a.Target) > maxTarget || a.ContextBytes < 0 {
		return rd.ErrInvalid
	}
	g.Attempts = append(g.Attempts, a)
	return nil
}

func (g *Graph) Discard(id string) (bool, error) {
	for i := range g.Attempts {
		if g.Attempts[i].ID != id {
			continue
		}
		if g.Attempts[i].Action != "child_retry" || g.Attempts[i].Outcome != rd.Intent {
			return false, rd.ErrInvalid
		}
		g.Attempts = append(g.Attempts[:i], g.Attempts[i+1:]...)
		return true, nil
	}
	return false, rd.ErrInvalid
}

func (g *Graph) Finish(id string, outcome rd.Outcome, at time.Time) (bool, error) {
	for i := range g.Attempts {
		if g.Attempts[i].ID != id {
			continue
		}
		done, err := rd.FinishAttempt(g.Attempts[i].contract(), outcome, at)
		if err != nil {
			return false, err
		}
		changed := g.Attempts[i].Outcome != done.Outcome
		g.Attempts[i].Outcome, g.Attempts[i].ReturnedAt = done.Outcome, done.ReturnedAt
		return changed, nil
	}
	return false, rd.ErrInvalid
}

func (g *Graph) Relate(l Link) (bool, error) {
	l.Run = g.CurrentRun
	if _, err := rd.Relate(g.state(), l.contract()); err != nil || !l.Source.valid() || len(l.Target) > maxTarget || (l.Kind != rd.SessionLink && l.Target != "") {
		return false, rd.ErrInvalid
	}
	want := l.contract()
	for _, prior := range g.Links {
		have := prior.contract()
		have.RecordedAt, have.AttemptID = want.RecordedAt, want.AttemptID
		if have == want && prior.Target == l.Target {
			return false, nil
		}
	}
	g.Links = append(g.Links, l)
	return true, nil
}

func (g *Graph) Register(id string, source Source, at time.Time) (bool, error) {
	if _, err := rd.Register(rd.State{LoopID: g.LoopID}, id, at); err != nil || (source != SourceRegistered && source != SourceRegistryAdd) {
		return false, rd.ErrInvalid
	}
	for i, r := range g.Registrations {
		if r.ID == id {
			if r.Source == SourceRegistryAdd && source == SourceRegistered {
				g.Registrations[i].Source = SourceRegistered
				return true, nil
			}
			return false, nil
		}
	}
	if len(g.Registrations) >= MaxRegistrations {
		drop := 0
		for i, r := range g.Registrations {
			if r.Source == SourceRegistryAdd {
				drop = i
				break
			}
		}
		g.Registrations = append(g.Registrations[:drop], g.Registrations[drop+1:]...)
		g.Dropped.Registrations++
	}
	g.Registrations = append(g.Registrations, Registration{ID: id, RecordedAt: at, Source: source})
	return true, nil
}

func (g *Graph) Skip(target, reason string, at time.Time) (bool, error) {
	if g.run(g.CurrentRun) == nil || target == "" || len(target) > maxTarget || reason != ReasonSessionID || at.IsZero() {
		return false, rd.ErrInvalid
	}
	for _, u := range g.Unrecorded {
		if u.Run == g.CurrentRun && u.Target == target && u.Reason == reason {
			return false, nil
		}
	}
	if len(g.Unrecorded) >= MaxUnrecorded {
		g.Unrecorded = g.Unrecorded[1:]
		g.Dropped.Unrecorded++
	}
	g.Unrecorded = append(g.Unrecorded, Unrecorded{Run: g.CurrentRun, Target: target, Reason: reason, RecordedAt: at})
	return true, nil
}

func (g *Graph) Trigger(r rd.RoutineRef, at time.Time) (bool, error) {
	run := g.run(g.CurrentRun)
	if run == nil || g.Completed {
		return false, nil
	}
	if run.Routine != nil && routineRef(run.Routine) == r {
		return false, nil
	}
	changed, err := g.Relate(Link{Kind: rd.InvocationLink, Routine: routineOf(r), Source: SourceExternal, RecordedAt: at})
	if err != nil || !changed {
		return changed, err
	}
	var own []int
	for i, l := range g.Links {
		if l.Run == run.ID && l.Kind == rd.InvocationLink {
			own = append(own, i)
		}
	}
	if len(own) > MaxTriggersPerRun {
		drop := own[1]
		g.Links = append(g.Links[:drop], g.Links[drop+1:]...)
		g.Dropped.Triggers++
	}
	return true, nil
}

func (g *Graph) Wait(target, listing string, children []Child, at time.Time) (bool, error) {
	if g.run(g.CurrentRun) == nil || g.Completed {
		return false, nil
	}
	if listing != ListingComplete {
		listing, children = ListingIncomplete, nil
	}
	w := &Waiting{Run: g.CurrentRun, Target: target, CheckedAt: at, Listing: listing, Children: append([]Child{}, children...), Source: SourceChildren}
	previous, version := g.Waiting, g.SchemaVersion
	g.Waiting, g.SchemaVersion = w, SchemaVersion
	if !g.valid() {
		g.Waiting, g.SchemaVersion = previous, version
		return false, rd.ErrInvalid
	}
	return true, nil
}
