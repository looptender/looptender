package nativelane

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

// Turn is what one read of a running lane's turn established.
type Turn struct {
	// Read: the turn was read; nothing is concluded otherwise.
	Read bool
	// Running: the turn is still going.
	Running bool
	// Clean: it ended without a structured error.
	Clean bool
	// Class is the structured error class of a turn that did not end clean.
	Class decide.ErrorClass
}

// Handoff is what the lane's handoff document established.
type Handoff struct {
	Valid   bool
	Outcome string
}

// Classify is the lane's next state from one read. It is pure: a turn
// ending is never completion by itself, and only a valid handoff settles it.
func Classify(t Turn, h Handoff) (state, outcome, class string) {
	switch {
	case !t.Read || t.Running:
		return Running, "", ""
	case !t.Clean:
		c := string(t.Class)
		if c == "" {
			c = string(decide.ErrUnknown)
		}
		return Errored, "", c
	case h.Valid:
		return Settled, h.Outcome, ""
	default:
		return NoHandoff, "", ""
	}
}

// Resolver returns the agent of a configured route.
type Resolver func(route string) (config.Agent, bool)

// RouteResolver resolves a route of cfg: "primary", or the id of an enabled
// candidate in the loop's fallbacks file.
func RouteResolver(cfg *config.Config) Resolver {
	return func(route string) (config.Agent, bool) {
		if route == "primary" {
			return cfg.Loop.Agent, true
		}
		if cfg.FallbackSet != nil {
			for _, c := range cfg.FallbackSet.Candidates {
				if c.ID == route && !c.Disabled {
					return c.Agent, true
				}
			}
		}
		return config.Agent{}, false
	}
}

func readTurn(ctx context.Context, stateDir string, l Lane, resolve Resolver) Turn {
	st, err := runner.Dir(TurnDir(stateDir, l.ID)).Status()
	if err != nil || st.Phase == runner.NeverRun {
		return Turn{}
	}
	if st.Phase == runner.Running {
		return Turn{Read: true, Running: true}
	}
	route, ok := resolve(l.Route)
	if !ok {
		// The route was removed since. Reading the result needs only the
		// adapter's parser, so its other settings are not needed.
		route = config.Agent{Adapter: l.Adapter, Claude: &config.Claude{}}
	}
	agent, err := LaneAgent(route, l.Worktree, HandoffPath(stateDir, l.ID), l.ID)
	if err != nil {
		return Turn{}
	}
	h, ok := runner.New(agent, TurnDir(stateDir, l.ID))
	if !ok {
		return Turn{}
	}
	obs, err := h.Observe(ctx)
	if err != nil {
		return Turn{}
	}
	switch obs.State {
	case decide.Active:
		return Turn{Read: true, Running: true}
	case decide.Idle:
		return Turn{Read: true, Clean: true}
	case decide.Error:
		return Turn{Read: true, Class: obs.ErrorClass}
	}
	return Turn{}
}

func readHandoff(stateDir, id string) Handoff {
	p := HandoffPath(stateDir, id)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return Handoff{}
	}
	f, err := os.Open(p)
	if err != nil {
		return Handoff{}
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, control.AssignmentInputLimit+1))
	if err != nil {
		return Handoff{}
	}
	h, err := control.ParseLaneHandoff(b, id)
	if err != nil {
		return Handoff{}
	}
	return Handoff{Valid: true, Outcome: h.Outcome}
}

// Summary is what a check needs from a loop's lanes.
type Summary struct {
	Exists  bool
	Running int
	// Unannounced are finished lanes the parent has not been told about.
	Unannounced []Lane
	// NoticeAttempts is the most rejected sends of any unannounced lane.
	NoticeAttempts int
}

// IDs are the unannounced lanes' IDs.
func (s Summary) IDs() []string {
	ids := make([]string, 0, len(s.Unannounced))
	for _, l := range s.Unannounced {
		ids = append(ids, l.ID)
	}
	return ids
}

// Settle reads every running lane of a loop and records the ones that have
// finished. A loop with no lanes record is not touched. With write false
// (a dry run) nothing is saved.
func Settle(ctx context.Context, stateDir string, resolve Resolver, now time.Time, write bool) (Summary, error) {
	f, exists, err := Load(stateDir)
	if err != nil || !exists {
		return Summary{Exists: exists}, err
	}
	reads := map[string][3]string{}
	for _, l := range f.Lanes {
		if l.State != Running {
			continue
		}
		state, outcome, class := Classify(readTurn(ctx, stateDir, l, resolve), readHandoff(stateDir, l.ID))
		if state != Running {
			reads[l.ID] = [3]string{state, outcome, class}
		}
	}
	apply := func(f *File) bool {
		changed := false
		at := now.UTC()
		for i := range f.Lanes {
			r, ok := reads[f.Lanes[i].ID]
			if !ok || f.Lanes[i].State != Running {
				continue
			}
			f.Lanes[i].State, f.Lanes[i].Outcome, f.Lanes[i].ErrorClass, f.Lanes[i].SettledAt = r[0], r[1], r[2], &at
			changed = true
		}
		return changed
	}
	if len(reads) > 0 {
		if write {
			err = update(stateDir, func(cur *File) (bool, error) {
				ok := apply(cur)
				f = *cur
				return ok, nil
			})
			if err != nil {
				return Summary{Exists: true}, err
			}
		} else {
			apply(&f)
		}
	}
	return summarize(f), nil
}

func summarize(f File) Summary {
	s := Summary{Exists: true}
	for _, l := range f.Lanes {
		switch {
		case l.State == Running:
			s.Running++
		case l.Finished() && l.AnnouncedAt == nil:
			s.Unannounced = append(s.Unannounced, l)
			s.NoticeAttempts = max(s.NoticeAttempts, l.NoticeAttempts)
		}
	}
	return s
}

// NoticeSent records the result of a send that carried a notice for ids:
// announced when the adapter accepted it, one more attempt otherwise.
func NoticeSent(stateDir string, ids []string, sendErr error, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	at := now.UTC()
	return update(stateDir, func(f *File) (bool, error) {
		changed := false
		for i := range f.Lanes {
			l := &f.Lanes[i]
			if !want[l.ID] || l.AnnouncedAt != nil {
				continue
			}
			if sendErr == nil {
				l.AnnouncedAt = &at
			} else {
				l.NoticeAttempts++
			}
			changed = true
		}
		return changed, nil
	})
}

// NoticeLine is the fixed line a wake carries for one finished lane. It
// holds the lane's ID, state and handoff outcome, never its output.
func NoticeLine(l Lane, configPath string) string {
	what := l.State
	switch l.State {
	case Settled:
		what = "settled, outcome " + l.Outcome
	case NoHandoff:
		what = "turn ended without a valid handoff"
	case Errored:
		what = "turn ended in error (" + l.ErrorClass + ")"
	}
	return fmt.Sprintf("Looptender lane %s: %s. Details: looptender lanes show -c %s %s", l.ID, what, configPath, l.ID)
}
