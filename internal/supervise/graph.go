package supervise

import (
	"errors"
	"path/filepath"
	"sort"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) graphUpdate(fn func(*rungraph.Graph) (bool, error)) bool {
	if t.opts.DryRun {
		return false
	}
	if err := rungraph.Update(t.loop.StateDir, t.now, fn); err != nil {
		t.graphFailed = true
		return false
	}
	return true
}

var graphSyncHook func()

func (t *tick) graphSync() {
	if t.opts.DryRun {
		return
	}
	if graphSyncHook != nil {
		graphSyncHook()
	}
	runID, err := rungraph.NewID("run_")
	if err != nil {
		t.graphFailed = true
		return
	}
	goal, _ := control.LoadGoal(t.loop.StateDir)
	t.graphUpdate(func(g *rungraph.Graph) (bool, error) {
		ctl, err := control.Load(t.loop.StateDir)
		if err != nil {
			return false, nil
		}
		changed, err := g.Sync(rungraph.Boundary{Gate: rungraph.GateOf(ctl), At: t.now, NewRunID: runID})
		if err == nil && t.opts.Routine != (rd.RoutineRef{}) {
			var triggered bool
			triggered, err = g.Trigger(t.opts.Routine, t.now)
			changed = changed || triggered
		}
		if err != nil || goal == nil || g.CurrentRun == "" || g.Completed {
			return changed, err
		}
		s := goal.Summary()
		linked, err := g.Relate(rungraph.Link{Kind: rd.GoalLink, GoalID: s.ID, GoalRevision: s.Revision, Source: rungraph.SourceGoal, RecordedAt: t.now})
		return changed || linked, err
	})
}

func (t *tick) graphClose() {
	if t.graphClosed {
		return
	}
	t.graphClosed = true
	t.graphSession()
	t.graphWait()
	if t.graphFailed {
		t.warn("run reference record unavailable; discovery evidence is incomplete")
	}
}

func (t *tick) graphSession() { t.graphSessionOf(t.res.Target) }

func (t *tick) graphSessionOf(target string) {
	if t.opts.DryRun || target == "" {
		return
	}
	agent, created := t.loop.Agent, false
	if target != state.Primary {
		c, ok := t.fb.Find(target)
		if !ok {
			return
		}
		if agent, ok = t.st.CandidateAgent(c); !ok {
			return
		}
		created = isNewThread(c)
	}
	link := rungraph.Link{Kind: rd.SessionLink, Target: target, Provider: agent.Adapter, RecordedAt: t.now}
	switch agent.Adapter {
	case "bb":
		if agent.BB == nil {
			return
		}
		link.Session, link.Source = agent.BB.Thread, rungraph.SourceConfigured
		if created {
			link.Source = rungraph.SourceCreated
		}
	default:
		if !runner.KeepsSessionFile(agent.Adapter) {
			return
		}
		id, err := runner.Dir(filepath.Join(t.loop.StateDir, "targets", target)).InspectSession()
		if err != nil || id == "" {
			return
		}
		link.Session, link.Source = id, rungraph.SourceRunnerFile
	}
	skipped := false
	t.graphUpdate(func(g *rungraph.Graph) (bool, error) {
		if g.CurrentRun == "" || g.Completed {
			return false, nil
		}
		changed, err := g.Relate(link)
		if errors.Is(err, rd.ErrInvalid) {
			skipped, err = g.Skip(target, rungraph.ReasonSessionID, t.now)
			return skipped, err
		}
		return changed, err
	})
	if skipped {
		t.warn("target %q: its chat/session identifier cannot be recorded, so this run has no chat reference for it", target)
	}
}

func (t *tick) graphBegin(target, action, mode string, message prompt.Message) string {
	if t.opts.DryRun {
		return ""
	}
	id, err := rungraph.NewID("attempt_")
	if err != nil {
		t.graphFailed = true
		return ""
	}
	a := rungraph.Attempt{ID: id, Target: target, Action: action, Mode: mode, GoalID: message.GoalID, GoalRevision: message.GoalRevision, ContextBytes: message.ContextBytes, RecordedAt: t.now}
	if !t.graphUpdate(func(g *rungraph.Graph) (bool, error) { return true, g.Begin(a) }) {
		return ""
	}
	return id
}

func (t *tick) graphFinish(id, outcome string) {
	if id == "" {
		return
	}
	t.graphUpdate(func(g *rungraph.Graph) (bool, error) { return g.Finish(id, rd.Outcome(outcome), t.now) })
}

func (t *tick) graphDiscard(id string) {
	if id == "" {
		return
	}
	t.graphUpdate(func(g *rungraph.Graph) (bool, error) { return g.Discard(id) })
}

type graphWaiting struct {
	target   string
	listing  string
	children []rungraph.Child
	titles   map[string]string
}

func (t *tick) graphChildren(adapterKind, target string, obs decide.Observation, failed bool) {
	if adapterKind != "bb" || t.opts.DryRun {
		return
	}
	w := &graphWaiting{target: target, listing: rungraph.ListingIncomplete}
	t.waiting = w
	if failed || obs.ChildrenUnverified {
		return
	}
	status := map[string]string{}
	for _, id := range obs.ErroredChildren {
		status[id] = rungraph.ChildErrored
	}
	for _, id := range obs.ActiveChildIDs {
		status[id] = rungraph.ChildActive
	}
	for _, id := range obs.AwaitingChildren {
		status[id] = rungraph.ChildAwaiting
	}
	if len(obs.ActiveChildIDs) != obs.ActiveChildren || len(status) > rungraph.MaxChildren {
		return
	}
	byKey := map[string]string{}
	titles := map[string]string{}
	for id, st := range status {
		key := decide.ChildHashes([]string{id})[0]
		byKey[key] = st
		if title, ok := obs.ChildTitles[id]; ok {
			titles[key] = title
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		w.children = append(w.children, rungraph.Child{Key: key, Status: byKey[key]})
	}
	w.listing, w.titles = rungraph.ListingComplete, titles
}

func (t *tick) graphWait() {
	w := t.waiting
	if w == nil || t.opts.DryRun {
		return
	}
	recorded := t.graphUpdate(func(g *rungraph.Graph) (bool, error) { return g.Wait(w.target, w.listing, w.children, t.now) })
	if recorded && w.listing == rungraph.ListingComplete {
		_ = state.SaveLaneTitles(t.loop.StateDir, t.now, w.titles)
	}
}
