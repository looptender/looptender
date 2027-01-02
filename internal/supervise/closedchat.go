package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

func (t *tick) chatStayedClosed(since time.Time, target string, agent config.Agent) bool {
	last := t.st.LastCheck
	if !config.ObservedOnly(agent.Adapter) || last == nil || last.DryRun || last.Target != target ||
		last.Reason != decide.ChatClosedReason || !last.At.Equal(since) || !t.checksKeptRunning(since) {
		return false
	}
	a, err := t.newAdapter(agent, t.loop.StateDir, target)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(t.ctx, observeTimeout)
	defer cancel()
	reader, ok := a.(interface {
		Peek(context.Context) (decide.Observation, error)
	})
	if !ok {
		return false
	}
	obs, err := reader.Peek(ctx)
	return err == nil && ctx.Err() == nil && obs.Gone
}

func (t *tick) checksKeptRunning(since time.Time) bool {
	usual := t.loop.Daemon.Interval.Duration
	for _, g := range t.st.RecentCheckGaps {
		usual = max(usual, g)
	}
	return t.now.Sub(since) <= missedGapFactor*usual
}

func (t *tick) chatClosedFor(obs decide.Observation, ctl control.File) time.Duration {
	if !obs.Gone || obs.GoneSince.IsZero() {
		return 0
	}
	since := obs.GoneSince
	if ctl.UpdatedAt.After(since) && !ctl.UpdatedAt.After(t.now.Add(time.Minute)) {
		since = ctl.UpdatedAt
	}
	return max(t.now.Sub(since), 0)
}
