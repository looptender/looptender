package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
)

var LaneStartAdmitted = func() bool {
	s, _ := admission.Load()
	return !decide.Admit(s.DeferAt, ReadLoad(nil)).Defer
}

func (t *tick) startRequestedLanes(ctx context.Context) {
	if _, exists, err := nativelane.Load(t.loop.StateDir); err != nil || !exists {
		return
	}
	results, err := nativelane.StartRequested(ctx, t.loop.StateDir, t.loop.Name, nativelane.RouteResolver(t.cfg), nativelane.StartDeps{
		MoveRoutes:   t.cfg.FallbackSet,
		Deps:         nativelane.Deps{Now: func() time.Time { return t.now }, Git: nativelane.RunGit, Start: nativelane.StartHeadless},
		Admitted:     func() bool { return LaneStartAdmitted() && t.controlAdmitsLanes() && t.claimAdmitsLanes() },
		SpentUntil:   func(route string) (time.Time, error) { return nativelane.SpentUntil(t.loop.StateDir, route, t.now) },
		AllowedRepos: nativelane.LoopRepos(t.cfg),
		OwnFolders:   t.cfg.Loop.LanesOwnFoldersOnly,
		LoopAgents:   codexreach.Routes(t.cfg),
		Bounds:       func() config.LaneBounds { return config.ReadLaneBounds(t.cfg.Loop.ModelPolicy) },
		Agreement:    func() prompt.WorkingAgreement { return prompt.WorkingAgreementObserver(t.loop.StateDir) },
	})
	if err != nil {
		t.warn("the loop's lane requests could not be read; none was started: %v", err)
	}
	t.warnLaneRequests(results)
}

func (t *tick) controlAdmitsLanes() bool {
	ctl, err := control.Load(t.loop.StateDir)
	return err == nil && decide.ControlAdmitsLanes(ctl.Gate())
}

func (t *tick) claimAdmitsLanes() bool {
	return PersonClaimOf(t.loop.StateDir, t.now) == decide.PersonClaimNone
}

func (t *tick) refuseRequestedLanes(reason string) {
	if t.opts.DryRun {
		return
	}
	results, err := nativelane.RefusePending(t.loop.StateDir, t.loop.Name, t.now, reason)
	if err != nil {
		t.warn("the loop's lane requests could not be read: %v", err)
	}
	t.warnLaneRequests(results)
}

func (t *tick) warnLaneRequests(results []nativelane.Started) {
	for _, r := range results {
		switch {
		case r.Refused != "":
			t.warn("lane request %s refused, nothing started: %s", r.ID, r.Refused)
		case r.Err != nil:
			t.warn("lane %s recorded but its turn was not confirmed started; it is held and will not be retried: %v", r.ID, r.Err)
		}
	}
}

func (t *tick) refuseLaneRequestsWhileOff() {
	if t.opts.DryRun {
		return
	}
	if f, _, err := nativelane.Load(t.loop.StateDir); err == nil && !f.Enabled {
		t.refuseRequestedLanes("lanes are not enabled for this loop")
	}
}

func coordinatorRequestFolder(a config.Agent, stateDir string) config.Agent {
	if a.Adapter != "codex" || a.Codex == nil {
		return a
	}
	dir, err := nativelane.PrepareRequestFolder(stateDir)
	if err != nil {
		return a
	}
	c := *a.Codex
	c.AddDirs = []string{dir}
	a.Codex = &c
	return a
}

func (t *tick) observeNativeLanes(ctx context.Context, obs decide.Observation) decide.Observation {
	requested := 0
	if f, _, err := nativelane.Load(t.loop.StateDir); err != nil || f.Enabled {
		var scanErr error
		if requested, scanErr = nativelane.PendingCount(t.loop.StateDir); scanErr != nil {
			t.warn("lane request count unavailable: %v", scanErr)
			obs.ChildrenUnverified = true
		}
	}
	s, err := nativelane.SettleWithLimitEvidence(ctx, t.loop.StateDir, nativelane.RouteResolver(t.cfg), t.now, !t.opts.DryRun, t.cfg != nil && t.cfg.FallbackSet.AllowsNativeMoves())
	if err != nil {
		t.warn("the loop's Looptender lanes could not be read; child work is unverified: %v", err)
		obs.ChildrenUnverified = true
		t.nativeLanes = nativelane.Summary{}
		return obs
	}
	t.nativeLanes = s
	obs.ActiveChildren += s.Running + requested
	return obs
}

func (t *tick) wakeFacts() prompt.WakeFacts {
	obs := t.decisionInput.Obs
	children := obs.ActiveChildren + len(obs.AwaitingChildren) + len(obs.ErroredChildren) + len(obs.HealthyChildren)
	if obs.DirectChildren != nil {
		children += len(obs.DirectChildren.States)
	}
	assignments := t.loop.AssignmentCoordination != nil && t.loop.AssignmentCoordination.Enabled
	return prompt.WakeFacts{NoChildren: children == 0 && !obs.ChildrenUnverified && !t.nativeLanes.Exists && !assignments}
}

func (t *tick) laneNoticeText(d decide.Decision, text prompt.Message) (prompt.Message, []string) {
	in := t.decisionInput
	if d.Action != decide.Wake || len(t.nativeLanes.Unannounced) == 0 || in.LaneNoticeAttempts >= in.MaxLaneNotices {
		return text, nil
	}
	lines := make([]string, 0, len(t.nativeLanes.Unannounced))
	for _, l := range t.nativeLanes.Unannounced {
		lines = append(lines, nativelane.NoticeLine(l, t.cfg.Path()))
	}
	if d.LaneSettledWake && in.Obs.ActiveChildren > 0 {
		return prompt.LanesOnly(lines, in.Obs.ActiveChildren), t.nativeLanes.IDs()
	}
	return prompt.WithLanes(text, lines), t.nativeLanes.IDs()
}

func (t *tick) laneNoticeSent(ids []string, err error) {
	if len(ids) == 0 || t.opts.DryRun {
		return
	}
	if lerr := nativelane.NoticeSent(t.loop.StateDir, ids, err, t.now); lerr != nil {
		t.warn("the Looptender lanes notice could not be recorded: %v", lerr)
	}
}
