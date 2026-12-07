package supervise

import (
	"context"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
)

func (t *tick) observeNativeLanes(ctx context.Context, obs decide.Observation) decide.Observation {
	s, err := nativelane.Settle(ctx, t.loop.StateDir, nativelane.RouteResolver(t.cfg), t.now, !t.opts.DryRun)
	if err != nil {
		t.warn("the loop's Looptender lanes could not be read; child work is unverified: %v", err)
		obs.ChildrenUnverified = true
		t.nativeLanes = nativelane.Summary{}
		return obs
	}
	t.nativeLanes = s
	obs.ActiveChildren += s.Running
	return obs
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
