package rungraph

import (
	"regexp"
	"time"

	rd "github.com/looptender/looptender/internal/rundiscovery"
)

var childKey = regexp.MustCompile(`^[0-9a-f]{24}$`)

const FileName = "graph.json"

const SchemaVersion = 3

const oldestSchemaVersion = 1

const (
	MaxBytes          = 256 * 1024
	MaxRuns           = 32
	MaxAttempts       = 128
	MaxLinks          = 256
	MaxRegistrations  = 16
	MaxUnrecorded     = 16
	MaxTriggersPerRun = 8
	MaxChildren       = 200
	maxTarget         = 128
)

type Source string

const (
	SourceControl     Source = "control_command"
	SourceReconciled  Source = "control_state"
	SourceAdapter     Source = "adapter_call"
	SourceConfigured  Source = "configured_target"
	SourceRunnerFile  Source = "runner_session_file"
	SourceCreated     Source = "created_thread"
	SourceGoal        Source = "goal_record"
	SourceRegistered  Source = "registered_control"
	SourceRegistryAdd Source = "registry_add"
	SourceExternal    Source = "external"
	SourceChildren    Source = "child_listing"
)

func (s Source) valid() bool {
	switch s {
	case SourceControl, SourceReconciled, SourceAdapter, SourceConfigured, SourceRunnerFile, SourceCreated, SourceGoal, SourceRegistered, SourceRegistryAdd, SourceExternal, SourceChildren:
		return true
	}
	return false
}

type Graph struct {
	SchemaVersion int            `json:"schemaVersion"`
	LoopID        string         `json:"loopId"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	Completed     bool           `json:"completed,omitempty"`
	CurrentRun    string         `json:"currentRun,omitempty"`
	Registrations []Registration `json:"registrations"`
	Runs          []Run          `json:"runs"`
	Attempts      []Attempt      `json:"attempts"`
	Links         []Link         `json:"links"`
	Unrecorded    []Unrecorded   `json:"unrecorded"`
	Waiting       *Waiting       `json:"waiting,omitempty"`
	Dropped       Dropped        `json:"dropped"`

	index map[string]*Node
}

type Dropped struct {
	Runs          uint64 `json:"runs"`
	Attempts      uint64 `json:"attempts"`
	Links         uint64 `json:"links"`
	Registrations uint64 `json:"registrations"`
	Unrecorded    uint64 `json:"unrecorded"`
	Triggers      uint64 `json:"triggers"`
}

const (
	ChildActive   = "active"
	ChildAwaiting = "awaiting_input"
	ChildErrored  = "error"
)

const (
	ListingComplete   = "complete"
	ListingIncomplete = "incomplete"
)

type Child struct {
	Key    string `json:"key"`
	Status string `json:"status"`
}

type Waiting struct {
	Run       string    `json:"run"`
	Target    string    `json:"target"`
	CheckedAt time.Time `json:"checkedAt"`
	Listing   string    `json:"listing"`
	Children  []Child   `json:"children"`
	Source    Source    `json:"source"`
}

func Holds(status string) bool { return status == ChildActive || status == ChildAwaiting }

const ReasonSessionID = "session_id_not_recordable"

type Unrecorded struct {
	Run        string    `json:"run"`
	Target     string    `json:"target"`
	Reason     string    `json:"reason"`
	RecordedAt time.Time `json:"recordedAt"`
}

type Registration struct {
	ID         string    `json:"id"`
	RecordedAt time.Time `json:"recordedAt"`
	Source     Source    `json:"source"`
}

type Routine struct {
	Source     string `json:"source"`
	Routine    string `json:"routine"`
	Invocation string `json:"invocation,omitempty"`
}

type Run struct {
	ID           string    `json:"id"`
	Origin       rd.Origin `json:"origin"`
	RecordedAt   time.Time `json:"recordedAt"`
	Source       Source    `json:"source"`
	ClosedAt     time.Time `json:"closedAt,omitzero"`
	ClosedSource Source    `json:"closedSource,omitempty"`
	Reopens      string    `json:"reopens,omitempty"`
	Routine      *Routine  `json:"routine,omitempty"`
}

type Attempt struct {
	ID           string     `json:"id"`
	Run          string     `json:"run"`
	Target       string     `json:"target"`
	Action       string     `json:"action"`
	Mode         string     `json:"mode"`
	GoalID       string     `json:"goalId,omitempty"`
	GoalRevision uint64     `json:"goalRevision,omitempty"`
	ContextBytes int        `json:"contextBytes,omitempty"`
	RecordedAt   time.Time  `json:"recordedAt"`
	Outcome      rd.Outcome `json:"outcome"`
	ReturnedAt   time.Time  `json:"returnedAt,omitzero"`
	Source       Source     `json:"source"`
}

type Link struct {
	Run          string      `json:"run"`
	Kind         rd.LinkKind `json:"kind"`
	Target       string      `json:"target,omitempty"`
	Provider     string      `json:"provider,omitempty"`
	Session      string      `json:"session,omitempty"`
	GoalID       string      `json:"goalId,omitempty"`
	GoalRevision uint64      `json:"goalRevision,omitempty"`
	Routine      *Routine    `json:"routine,omitempty"`
	Attempt      string      `json:"attempt,omitempty"`
	Source       Source      `json:"source"`
	RecordedAt   time.Time   `json:"recordedAt"`
}

func routineRef(r *Routine) rd.RoutineRef {
	if r == nil {
		return rd.RoutineRef{}
	}
	return rd.RoutineRef{Source: r.Source, Routine: r.Routine, Invocation: r.Invocation}
}

func routineOf(r rd.RoutineRef) *Routine {
	if r == (rd.RoutineRef{}) {
		return nil
	}
	return &Routine{Source: r.Source, Routine: r.Routine, Invocation: r.Invocation}
}

func (r Run) episode() rd.Episode {
	return rd.Episode{ID: r.ID, Origin: r.Origin, RecordedAt: r.RecordedAt, ClosedAt: r.ClosedAt, Reopens: r.Reopens, Routine: routineRef(r.Routine)}
}

func (a Attempt) contract() rd.Attempt {
	return rd.Attempt{ID: a.ID, RunID: a.Run, Action: a.Action, Mode: a.Mode, Goal: rd.GoalRef{ID: a.GoalID, Revision: a.GoalRevision},
		RecordedAt: a.RecordedAt, Outcome: a.Outcome, ReturnedAt: a.ReturnedAt}
}

func (l Link) contract() rd.Link {
	return rd.Link{RunID: l.Run, Kind: l.Kind, Session: rd.SessionRef{Provider: l.Provider, ID: l.Session},
		Goal: rd.GoalRef{ID: l.GoalID, Revision: l.GoalRevision}, Routine: routineRef(l.Routine), AttemptID: l.Attempt, RecordedAt: l.RecordedAt}
}

func (g *Graph) run(id string) *Run {
	for i := range g.Runs {
		if g.Runs[i].ID == id {
			return &g.Runs[i]
		}
	}
	return nil
}

func (g *Graph) state() rd.State {
	s := rd.State{LoopID: g.LoopID, Completed: g.Completed}
	if r := g.run(g.CurrentRun); r != nil {
		s.Current = r.episode()
	}
	return s
}

func (g *Graph) carriesContext() bool {
	for _, a := range g.Attempts {
		if a.ContextBytes != 0 {
			return true
		}
	}
	return false
}

func (g *Graph) valid() bool {
	if g.SchemaVersion < oldestSchemaVersion || g.SchemaVersion > SchemaVersion || g.LoopID == "" || g.UpdatedAt.IsZero() || (g.SchemaVersion < 2 && g.Waiting != nil) || (g.SchemaVersion < 3 && g.carriesContext()) ||
		len(g.Runs) > MaxRuns || len(g.Attempts) > MaxAttempts || len(g.Links) > MaxLinks ||
		len(g.Registrations) > MaxRegistrations || len(g.Unrecorded) > MaxUnrecorded {
		return false
	}
	if (g.CurrentRun != "" && (len(g.Runs) == 0 || g.Runs[len(g.Runs)-1].ID != g.CurrentRun)) || !g.state().Valid() {
		return false
	}
	runs, attempts, registrations := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range g.Runs {
		closed := !r.ClosedAt.IsZero()
		if runs[r.ID] || !r.Source.valid() || closed != (r.ClosedSource != "") || (closed && !r.ClosedSource.valid()) ||
			(!closed && r.ID != g.CurrentRun) || !(rd.State{LoopID: g.LoopID, Current: r.episode(), Completed: closed}).Valid() {
			return false
		}
		runs[r.ID] = true
	}
	for _, a := range g.Attempts {
		if attempts[a.ID] || !runs[a.Run] || !a.contract().Valid() || a.Source != SourceAdapter || a.Target == "" || len(a.Target) > maxTarget {
			return false
		}
		attempts[a.ID] = true
	}
	triggers := map[string]int{}
	for _, l := range g.Links {
		if !runs[l.Run] || !l.contract().Valid() || !l.Source.valid() || len(l.Target) > maxTarget || (l.Kind != rd.SessionLink && l.Target != "") {
			return false
		}
		if l.Kind == rd.InvocationLink {
			if triggers[l.Run]++; triggers[l.Run] > MaxTriggersPerRun {
				return false
			}
		}
	}
	for _, r := range g.Registrations {
		if _, err := rd.Register(rd.State{LoopID: g.LoopID}, r.ID, r.RecordedAt); err != nil || registrations[r.ID] || (r.Source != SourceRegistered && r.Source != SourceRegistryAdd) {
			return false
		}
		registrations[r.ID] = true
	}
	for _, u := range g.Unrecorded {
		if !runs[u.Run] || u.Target == "" || len(u.Target) > maxTarget || u.Reason != ReasonSessionID || u.RecordedAt.IsZero() {
			return false
		}
	}
	if w := g.Waiting; w != nil {
		open := g.run(g.CurrentRun)
		if open == nil || g.Completed || w.Run != g.CurrentRun || w.Target == "" || len(w.Target) > maxTarget || w.CheckedAt.IsZero() || w.Source != SourceChildren ||
			len(w.Children) > MaxChildren || (w.Listing != ListingComplete && w.Listing != ListingIncomplete) || (w.Listing == ListingIncomplete && len(w.Children) != 0) {
			return false
		}
		keys := map[string]bool{}
		for _, c := range w.Children {
			if !childKey.MatchString(c.Key) || keys[c.Key] || (c.Status != ChildActive && c.Status != ChildAwaiting && c.Status != ChildErrored) {
				return false
			}
			keys[c.Key] = true
		}
	}
	return true
}

func (g *Graph) trim() {
	for i := 0; len(g.Links) > MaxLinks && i < len(g.Links); {
		if g.Links[i].Kind != rd.InvocationLink {
			i++
			continue
		}
		g.Links = append(g.Links[:i], g.Links[i+1:]...)
		g.Dropped.Triggers++
	}
	for len(g.Runs) > MaxRuns || len(g.Attempts) > MaxAttempts || len(g.Links) > MaxLinks {
		if len(g.Runs) > 1 && g.Runs[0].ID != g.CurrentRun {
			id := g.Runs[0].ID
			g.Runs = g.Runs[1:]
			g.Dropped.Runs++
			attempts := g.Attempts[:0]
			for _, a := range g.Attempts {
				if a.Run == id {
					g.Dropped.Attempts++
				} else {
					attempts = append(attempts, a)
				}
			}
			g.Attempts = attempts
			links := g.Links[:0]
			for _, l := range g.Links {
				if l.Run == id && l.Kind == rd.InvocationLink {
					g.Dropped.Triggers++
				} else if l.Run == id {
					g.Dropped.Links++
				} else {
					links = append(links, l)
				}
			}
			g.Links = links
			unrecorded := g.Unrecorded[:0]
			for _, u := range g.Unrecorded {
				if u.Run != id {
					unrecorded = append(unrecorded, u)
				}
			}
			g.Unrecorded = unrecorded
			continue
		}
		if len(g.Attempts) > MaxAttempts {
			g.Attempts = g.Attempts[1:]
			g.Dropped.Attempts++
		}
		if len(g.Links) > MaxLinks {
			g.Links = g.Links[1:]
			g.Dropped.Links++
		}
	}
}
