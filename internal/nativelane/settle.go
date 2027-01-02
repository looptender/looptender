package nativelane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/textfile"
)

type Turn struct {
	NeedsPerson bool
	Limit       *Limit
	Read        bool
	Running     bool
	Clean       bool
	Class       decide.ErrorClass
	EndedAt     time.Time
}

type Handoff struct {
	Valid   bool
	Outcome string
	Problem string
	Path    string

	evidence []string
}

func Classify(t Turn, h Handoff) (state, outcome, class string) {
	switch {
	case !t.Read || t.Running:
		return Running, "", ""
	case t.NeedsPerson:
		return Settled, "waiting", ""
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

type Resolver func(route string) (config.Agent, bool)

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
		return cfg.LaneRoute(route)
	}
}

func readTurn(ctx context.Context, stateDir string, l Lane, resolve Resolver) Turn {
	return inspectTurn(ctx, stateDir, l, resolve, l.MoveSettings != "")
}

func inspectTurn(ctx context.Context, stateDir string, l Lane, resolve Resolver, collect bool) Turn {
	st, err := runner.Dir(l.currentTurn(stateDir)).Status()
	if err != nil || st.Phase == runner.NeverRun {
		return Turn{}
	}
	if st.Phase == runner.Running {
		return Turn{Read: true, Running: true}
	}
	if l.Adapter == "antigravity" {
		return inspectAntigravity(ctx, l.currentTurn(stateDir))
	}
	route, found := resolve(l.Route)
	agent := observeAgent(route, found, l, HandoffPath(stateDir, l.ID))
	h, ok := runner.New(agent, l.currentTurn(stateDir))
	if !ok {
		return Turn{}
	}
	sameLogin := found && route.Adapter == l.Adapter && l.MoveLogin != "" && MoveLogin(route) == l.MoveLogin
	observe := h.Observe
	if !sameLogin || l.ProviderChange() != nil {
		observe = h.ObserveRecordedTurn
	} else if collect {
		observe = h.ObserveForLaneMoves
	}
	obs, err := observe(ctx)
	if err != nil {
		return Turn{}
	}
	ended, _ := runner.Dir(l.currentTurn(stateDir)).FinishedAt()
	switch obs.State {
	case decide.Active:
		return Turn{Read: true, Running: true}
	case decide.Idle:
		return Turn{Read: true, Clean: true, EndedAt: ended}
	case decide.Error:
		turn := Turn{Read: true, Class: obs.ErrorClass, EndedAt: ended}
		if collect && obs.ErrorClass == decide.ErrRateLimit && !obs.SessionLost && !obs.DeferredInteraction {
			session, _ := runner.Dir(l.currentTurn(stateDir)).InspectSession()
			if l.SessionID != "" && session != l.SessionID {
				return turn
			}
			model := ""
			if sameLogin {
				model = route.Model()
			}
			turn.Limit = turnLimit(st, l.Adapter, session, model)
			if turn.Limit == nil || !l.freshTurn(turn.Limit.Turn) {
				turn.Limit = nil
				return turn
			}
			if sameLogin && l.Adapter == "claude" && l.ProviderChange() == nil && l.MoveSettings != "" && model != "" && turn.Limit.AllModels && !obs.LimitWindow.Known() {
				turn.Limit.Scope = ScopePending
			}
			turn.Limit.AllModels = !sameLogin || obs.MoveLoginBlocked || turn.Limit.AllModels || obs.LimitWindow.AllModels()
			if !obs.ResetsAt.IsZero() {
				turn.Limit.ResetsAt = &obs.ResetsAt
			}
		}
		return turn
	}
	return Turn{}
}

func readHandoff(stateDir, id string) Handoff {
	p := HandoffFor(stateDir, id)
	h := readHandoffAt(p, id)
	h.Path = p
	return h
}

func readHandoffAt(p, id string) Handoff {
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Handoff{Problem: "no handoff file was written"}
	case err != nil:
		return Handoff{Problem: "the handoff file could not be read"}
	case !fi.Mode().IsRegular():
		return Handoff{Problem: "the handoff path is not a regular file"}
	}
	b, _, err := textfile.ReadRegularNoFollow(p, control.AssignmentInputLimit)
	switch {
	case errors.Is(err, textfile.ErrTooLarge):
		return Handoff{Problem: fmt.Sprintf("the handoff file is larger than %d bytes", control.AssignmentInputLimit)}
	case errors.Is(err, textfile.ErrNotExist):
		return Handoff{Problem: "no handoff file was written"}
	case errors.Is(err, textfile.ErrNotRegular):
		return Handoff{Problem: "the handoff path is not a regular file"}
	case err != nil:
		return Handoff{Problem: "the handoff file could not be read"}
	}
	h, err := control.ParseLaneHandoff(b, id)
	if err != nil {
		return Handoff{Problem: HandoffProblem(b, id)}
	}
	return Handoff{Valid: true, Outcome: h.Outcome, evidence: h.EvidenceRefs}
}

func HandoffNotAccepted(stateDir, id string) (problem, path string) {
	h := readHandoff(stateDir, id)
	return h.Problem, h.Path
}

var safeFieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

func HandoffProblem(b []byte, id string) string {
	if len(b) > control.AssignmentInputLimit {
		return fmt.Sprintf("the handoff file is larger than %d bytes", control.AssignmentInputLimit)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return "the handoff file is not one JSON object"
	}
	known := map[string]bool{}
	for _, name := range HandoffFields {
		known[name] = true
	}
	var unknown []string
	for name := range fields {
		if known[name] {
			continue
		}
		if !safeFieldName.MatchString(name) {
			return "the handoff has a field the lane handoff schema does not define"
		}
		unknown = append(unknown, name)
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return "the handoff has fields the lane handoff schema does not define: " + strings.Join(unknown, ", ")
	}
	var missing []string
	for _, name := range requiredHandoffFields {
		if _, ok := fields[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return "the handoff is missing required fields: " + strings.Join(missing, ", ")
	}
	var by struct {
		DeclaredBy string `json:"declaredBy"`
	}
	if json.Unmarshal(b, &by) == nil && by.DeclaredBy != id {
		return "declaredBy is not this lane's ID"
	}
	return "a field has a value the lane handoff schema does not allow (types, outcome, availability, blocker or refs)"
}

type Summary struct {
	Exists         bool
	Running        int
	Unannounced    []Lane
	NoticeAttempts int
	Records        map[string]Records
}

func (s Summary) IDs() []string {
	ids := make([]string, 0, len(s.Unannounced))
	for _, l := range s.Unannounced {
		ids = append(ids, l.ID)
	}
	return ids
}

func Settle(ctx context.Context, stateDir string, resolve Resolver, now time.Time, write bool) (Summary, error) {
	return SettleWithLimitEvidence(ctx, stateDir, resolve, now, write, false)
}

func SettleWithLimitEvidence(ctx context.Context, stateDir string, resolve Resolver, now time.Time, write, collect bool) (Summary, error) {
	f, exists, err := Load(stateDir)
	if err != nil || !exists {
		return Summary{Exists: exists}, err
	}
	type read struct {
		moves                                 int
		limit                                 *Limit
		state, outcome, class, session, login string
		at                                    time.Time
	}
	reads := map[string]read{}
	for _, l := range f.Lanes {
		if l.State != Running {
			continue
		}
		if collect {
			l.MoveLogin = l.loginForLimits(stateDir)
		}
		turn := inspectTurn(ctx, stateDir, l, resolve, collect || l.MoveSettings != "")
		state, outcome, class := Classify(turn, readHandoff(stateDir, l.ID))
		if state != Running {
			dir := runner.Dir(l.currentTurn(stateDir))
			var session string
			if l.Adapter == "antigravity" {
				session, _ = dir.InspectAntigravitySession()
			} else {
				session, _ = dir.InspectSession()
			}
			reads[l.ID] = read{len(l.Moves), turn.Limit, state, outcome, class, session, l.MoveLogin, SettledTime(turn.EndedAt, l.lastStart(), now)}
		}
	}
	apply := func(f *File) bool {
		changed := false
		for i := range f.Lanes {
			r, ok := reads[f.Lanes[i].ID]
			if !ok || f.Lanes[i].State != Running || len(f.Lanes[i].Moves) != r.moves {
				continue
			}
			at := r.at
			if r.limit != nil && (f.Lanes[i].MoveSettings == "" || f.Lanes[i].ProviderChange() != nil) {
				r.limit.Final = true
				f.Lanes[i].MoveLogin = r.login
			}
			f.Lanes[i].Limit = r.limit
			f.Lanes[i].State, f.Lanes[i].Outcome, f.Lanes[i].ErrorClass, f.Lanes[i].SettledAt = r.state, r.outcome, r.class, &at
			if r.session != "" {
				f.Lanes[i].SessionID = r.session
			}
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
	s := summarize(f)
	if write {
		ready := File{}
		for _, l := range f.Lanes {
			if l.Limit == nil || l.Limit.Final || l.Limit.AllModels && l.Limit.Scope == "" && l.ProviderRule == nil || l.AnnouncedAt != nil || l.NoticeAttempts > 0 {
				ready.Lanes = append(ready.Lanes, l)
			}
		}
		s.Records = recordFinished(ctx, stateDir, ready, now)
	}
	return s, nil
}

func (f File) Summary() Summary { return summarize(f) }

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

func NoticeLine(l Lane, configPath, stateDir string) string {
	what := l.State
	switch l.State {
	case Settled:
		what = "settled, outcome " + l.Outcome
		if l.PersonBlocked(stateDir) {
			what = "waiting for a person to review a permission request or question"
		}
	case NoHandoff:
		what = "turn ended without a valid handoff"
	case Errored:
		what = "turn ended in error (" + l.ErrorClass + ")"
		if l.Limit != nil && l.Limit.Scope != "" {
			what = "Claude usage limit, held without resuming"
		}
	}
	if change := l.ProviderChange(); change != nil {
		what += fmt.Sprintf(" on %s after moving from %s", l.Adapter, change.FromAdapter)
		if l.Limit != nil {
			what += ", held at another usage limit"
		}
	}
	return fmt.Sprintf("Looptender lane %s: %s. Details: looptender lanes show -c %s %s", l.ID, what, configPath, l.ID)
}
