package bb

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func (a *Adapter) LaneSession(id string) (adapter.LaneSession, bool) {
	if _, direct := a.childProviders[id]; !direct || !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return nil, false
	}
	cfg := a.cfg
	cfg.Thread = id
	lane := NewWithRunner(cfg, a.run)
	lane.Timeout, lane.now = a.Timeout, a.now
	return lane, true
}

func (a *Adapter) ParkedLane(ctx context.Context, id string) (decide.ParkedLane, error) {
	var p decide.ParkedLane
	lanes := a.loadLanes()
	key := a.laneHash(id)
	if c := lanes[key].Cursor; c.TurnStarts > 0 && c.LastTurn == nil {
		delete(lanes, key)
	}
	var shown []byte
	run := a.run
	a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
		out, err := run(ctx, stdin, args...)
		if len(args) > 2 && args[0] == "thread" && args[1] == "show" && args[2] == id && shown == nil && err == nil {
			shown = out
		}
		return out, err
	}
	defer func() { a.run = run }()
	var own adapter.OwnRetry
	var failed error
	p.Facts = a.inspectLane(ctx, id, func(queued int) bool {
		if queued != 1 {
			return queued == 0
		}
		own, failed = a.readOwnRetry(ctx, id)
		if errors.As(failed, new(adapter.ErrUnsupported)) {
			failed = nil
		}
		return failed == nil && own.Only()
	})
	if p.OnlyOwnRetry = own.Only(); p.OnlyOwnRetry {
		p.Retry = decide.QueuedRow{ID: own.ID, SendAt: own.SendAt}
	}
	if failed != nil || !p.Facts.Verified {
		return p, failed
	}
	p.Options, p.Counted = shownOptions(shown)
	raw, _ := childShowBody(shown)
	p.ShownTurn = shownFailedTurn(raw)
	if p.Facts.ClassKnown {
		c := a.loadLanes()[key].Cursor
		p.Failure, p.Blocked, p.WorkedAt = c.failedTurn(), c.blockedLimits(), c.WorkedAt
	}
	return p, nil
}

func (a *Adapter) LaneNow(ctx context.Context, id string, last decide.ParkedLane) decide.ParkedLane {
	p := last
	p.Facts.Verified, p.Options, p.Counted, p.OnlyOwnRetry = false, decide.ThreadOptions{}, false, false
	pending, unknown := a.childPending(ctx, id)
	out, err := a.showThread(ctx, id)
	if err != nil || ctx.Err() != nil {
		return p
	}
	raw, _ := childShowBody(out)
	t, ok := a.shownLane(raw, id)
	if !ok {
		return p
	}
	p.Facts.Verified, p.Facts.Errored, p.Facts.Queued = true, t.Status == "error", *t.Queued
	p.Facts.WaitingOnPerson = pending
	p.OnlyOwnRetry = last.OnlyOwnRetry && last.Facts.Queued == 1 && *t.Queued == 1
	p.Facts.InputKnown = !unknown && (t.Pending == nil || string(t.Pending) == strconv.FormatBool(pending))
	p.Options, p.Counted = shownOptions(out)
	if p.ShownTurn = shownFailedTurn(raw); p.ShownTurn != last.ShownTurn {
		p.Failure = decide.LaneFailure{}
	}
	return p
}

func shownFailedTurn(raw json.RawMessage) string {
	var t struct {
		Failed *struct {
			Request string `json:"turnRequestId"`
		} `json:"failedTurn"`
	}
	if json.Unmarshal(raw, &t) != nil || t.Failed == nil || t.Failed.Request == "" {
		return ""
	}
	return requestIDKey(t.Failed.Request)
}

func shownOptions(out []byte) (decide.ThreadOptions, bool) {
	raw, _ := childShowBody(out)
	var t struct {
		Status     string `json:"status"`
		Provider   string `json:"providerId"`
		Queued     *int   `json:"queuedMessageCount"`
		Background *int   `json:"activeBackgroundAgentCount"`
	}
	var resp optionsResponse
	if json.Unmarshal(raw, &t) != nil || json.Unmarshal(out, &resp) != nil {
		return decide.ThreadOptions{}, false
	}
	if t.Queued == nil || t.Background == nil || *t.Queued < 0 || *t.Background < 0 {
		return decide.ThreadOptions{}, false
	}
	o := decide.ThreadOptions{Read: true, State: adapter.ParseState(t.Status), Queued: *t.Queued, Background: *t.Background, Provider: t.Provider}
	if resp.Options != nil {
		o.OptionsKnown = true
		o.Model, o.Reasoning, o.Permission = resp.Options.Model, resp.Options.Reasoning, resp.Options.Permission
	}
	return o, true
}

func (a *Adapter) SessionLimits() []decide.BlockedLimit { return a.loadCursor().blockedLimits() }

func (a *Adapter) SessionWorkedAt() time.Time { return a.loadCursor().WorkedAt }

func (a *Adapter) LaneWorkedAt(ctx context.Context, id string) time.Time {
	if _, direct := a.childProviders[id]; !direct || !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return time.Time{}
	}
	c, ok := a.scanLane(ctx, id)
	if !ok {
		return time.Time{}
	}
	return c.WorkedAt
}

var _ adapter.LaneMover = (*Adapter)(nil)
