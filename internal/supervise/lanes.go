package supervise

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const laneRecoveryEvent = "child_recovery"

const laneRetryAction = state.LaneRetryAction

const (
	laneMargin     = 30 * time.Second
	laneTimeout    = 40 * time.Second
	laneMaxReports = 3
	laneDay        = 24 * time.Hour
	laneMaxTracked = 200
)

var laneWontAct = map[string]bool{
	string(decide.LaneRateLimited): true, string(decide.LaneAuth): true, string(decide.LaneDeclined): true, string(decide.LaneUnverified): true,
	string(decide.LaneWaitingPerson): true, laneOtherLoop: true, laneOwnershipUnknown: true, laneReplaced: true,
}

const laneReplaced = "replaced"

const (
	laneOtherLoop        = "other_loop"
	laneOwnershipUnknown = "ownership_unconfirmed"
)

func (t *tick) laneSendReserve() int64 {
	return int64(max(t.loop.Errors.MaxReprompts, 1) + 1)
}

func (t *tick) lanesPerDay() int {
	return 2 * max(t.loop.Errors.MaxReprompts, 1)
}

type laneReview struct {
	pending        string
	unverified     bool
	controlBlocked bool
}

func (t *tick) recoverLanes(a adapter.Adapter, agent config.Agent, obs decide.Observation, d decide.Decision, inWindow bool) (review laneReview) {
	if t.opts.DryRun {
		return
	}
	lr, canRecover := a.(adapter.LaneRecoverer)
	if !agent.BB.RetryErroredLanes() {
		if t.st.Lanes != nil {
			if canRecover {
				lr.ForgetLanes()
			}
			t.st.Lanes = nil
		}
		return
	}
	t.laneRecoveryOn = true
	if !canRecover || obs.Gone {
		return
	}
	if t.admission.Defer {
		return
	}
	key, err := state.LaneKey(t.loop.StateDir)
	if err != nil {
		t.warn("lane recovery: the lane key cannot be read or made (%v); no lane was looked at", err)
		return
	}
	rec := copyLanes(t.st.Lanes)
	t.st.Lanes = rec
	hash := func(id string) string { return state.LaneHash(key, id) }
	set := func(ids []string) map[string]bool {
		out := map[string]bool{}
		for _, id := range ids {
			out[hash(id)] = true
		}
		return out
	}
	complete := !obs.ChildrenUnverified
	active, errored, healthy := set(obs.ActiveChildIDs), set(obs.ErroredChildren), set(obs.HealthyChildren)
	allowed, retried := false, 0
	defer func() {
		t.lanesInRecovery = map[string]bool{}
		for _, id := range obs.ErroredChildren {
			h := hash(id)
			r := rec.Retries[h]
			_, seen := rec.SeenActive[h]
			if rec.Blocked == "" && (seen || r.Attempts > 0) && !r.GivenUp && !laneWontAct[r.Outcome] {
				if k, ok := t.childHashes([]string{id}); ok {
					t.lanesInRecovery[k[0]] = true
				}
			}
		}
		t.lanesRetried = len(t.lanesInRecovery)
		if allowed {
			t.reportLanes(rec, retried, errored)
		}
		endLaneEpisode(rec)
	}()

	for h := range active {
		rec.SeenActive[h] = t.now
	}
	for h := range rec.SeenActive {
		if complete && !active[h] && !errored[h] && !healthy[h] {
			delete(rec.SeenActive, h)
		}
	}
	trimOldest(rec.SeenActive, laneMaxTracked)

	for h, r := range rec.Retries {
		if !r.DayStart.IsZero() && t.now.Sub(r.DayStart) >= laneDay {
			r.DayStart, r.DayRetries = time.Time{}, 0
		}
		switch {
		case errored[h]:
			r.HealthySince = time.Time{}
		case healthy[h] || complete:
			if r.HealthySince.IsZero() {
				r.HealthySince = t.now
			}
			if t.now.Sub(r.HealthySince) >= t.loop.Progress.MinWakeInterval.Duration {
				if r.DayRetries == 0 {
					delete(rec.Retries, h)
					continue
				}
				spent := r.DayRetries >= t.lanesPerDay()
				r = state.LaneRetry{HealthySince: r.HealthySince, DayStart: r.DayStart, DayRetries: r.DayRetries, GivenUp: spent && r.GivenUp, Reported: spent && r.Reported}
			}
		}
		rec.Retries[h] = r
	}
	trimLanes(rec.Retries, errored, laneMaxTracked)
	endLaneEpisode(rec)
	if !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) {
		rec.Deferred = nil
		return
	}
	allowed = true
	if len(obs.ErroredChildren) == 0 {
		rec.Deferred = nil
		return
	}

	ids := map[string]string{}
	deferred := map[string]bool{}
	for _, h := range rec.Deferred {
		deferred[h] = true
	}
	var lanes []decide.Lane
	for _, id := range obs.ErroredChildren {
		h := hash(id)
		if _, dup := ids[h]; dup {
			continue
		}
		ids[h] = id
		_, seen := rec.SeenActive[h]
		r := rec.Retries[h]
		lanes = append(lanes, decide.Lane{Hash: h, SeenWorking: seen, Attempts: r.Attempts, LastAt: r.LastAt, LookedAt: r.LookedAt, GivenUp: r.GivenUp,
			NoOps: r.NoOps, DayRetries: r.DayRetries, Deferred: deferred[h]})
	}
	t.lanesPerEpisode = agent.BB.LanesPerEpisode()
	plan := decide.PlanLanes(lanes, t.now, decide.LaneLimits{
		MaxPerCheck: agent.BB.LanesPerCheck(), MaxAttempts: t.loop.Errors.MaxReprompts, Backoff: t.loop.Errors.Backoff.Duration,
		EpisodeLeft: t.lanesPerEpisode - rec.EpisodeRetries, MaxNoOps: turnRetryMaxNoOps, MaxPerDay: t.lanesPerDay(),
	})
	check := &state.LaneCheck{At: t.now, NotRetried: map[string]int{}}
	for _, h := range plan.GiveUp {
		r := rec.Retries[h]
		r.GivenUp = true
		rec.Retries[h] = r
		check.GivenUp++
	}
	rec.Deferred = nil
	switch {
	case len(plan.Try) == 0:
	case t.networkDown():
		check.Waiting = "network"
	default:
	lanes:
		for i, h := range plan.Try {
			switch {
			case t.left() < laneMargin:
				rec.Deferred = append([]string{}, plan.Try[i:]...)
				check.Deferred = len(rec.Deferred)
				t.warn("%d lane(s) put off to the next check: too little time is left in this one", check.Deferred)
				break lanes
			case !t.lanesStillAllowed():
				check.Waiting = "control"
				break lanes
			case !t.lanesMaySend():
				rec.Blocked = "send_allowance"
				check.NotRetried["send_allowance"]++
				t.warn("lane retries stopped: the last %d sends of loop.limits.max_sends are kept for the supervised session", t.laneSendReserve())
				break lanes
			}
			if rec.Blocked == "send_allowance" {
				rec.Blocked = ""
			}
			if !t.tryLane(lr, rec, check, h, ids[h], &review) {
				break
			}
		}
	}
	review.controlBlocked = check.Waiting == "control"
	retried = check.Retried
	if len(check.NotRetried) == 0 {
		check.NotRetried = nil
	}
	if check.Retried == 0 && check.GivenUp == 0 && check.Deferred == 0 && check.NotRetried == nil && check.Waiting == "" {
		return
	}
	rec.Last, t.res.Lanes = check, check
	t.incidentLanes.Retried, t.incidentLanes.GivenUp, t.incidentLanes.Deferred = check.Retried, check.GivenUp, check.Deferred
	return review
}

func endLaneEpisode(rec *state.LaneRecovery) {
	for _, r := range rec.Retries {
		if r.Attempts > 0 && !r.GivenUp {
			return
		}
	}
	rec.EpisodeRetries, rec.Reports = 0, 0
}

func (t *tick) lanesStillAllowed() bool {
	ctl, err := control.Load(t.loop.StateDir)
	if err != nil {
		return false
	}
	g := ctl.Gate()
	return g.Enabled && !g.Stop && !g.Paused && !g.AwaitingUser && !g.Completed
}

func (t *tick) lanesMaySend() bool {
	limit := t.loop.Limits.MaxSends
	if limit <= 0 {
		return true
	}
	used, err := state.LoadSends(t.loop.StateDir)
	return err == nil && limit-used > t.laneSendReserve()
}

func (t *tick) tryLane(lr adapter.LaneRecoverer, rec *state.LaneRecovery, check *state.LaneCheck, hash, id string, review *laneReview) bool {
	ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	defer cancel()
	r := rec.Retries[hash]
	defer func() { rec.Retries[hash] = r }()
	if t.st.Replaced(id) {
		r.Outcome, r.LookedAt = laneReplaced, t.now
		check.NotRetried[laneReplaced]++
		return true
	}
	switch other, unknown := t.otherLoopLane(id); {
	case unknown:
		r.Outcome, r.LookedAt = laneOwnershipUnknown, t.now
		check.NotRetried[laneOwnershipUnknown]++
		return true
	case other:
		r.Outcome, r.LookedAt = laneOtherLoop, t.now
		check.NotRetried[laneOtherLoop]++
		return true
	}
	facts := lr.InspectLane(ctx, id)
	t.noteLimitedLane(id, facts)
	verdict := decide.LaneVerdictFor(facts)
	switch verdict {
	case decide.LaneUnverified, decide.LaneNotInError, decide.LaneQueued, decide.LaneWaitingPerson:
		review.unverified = true
	}
	if facts.Verified && facts.WaitingOnPerson {
		review.pending = id
	}
	if !t.lanesStillAllowed() {
		check.Waiting = "control"
		return false
	}
	if verdict != decide.LaneRetry {
		r.Outcome, r.LookedAt = string(verdict), t.now
		check.NotRetried[string(verdict)]++
		return review.pending == ""
	}
	seq, err := t.reserveSend(laneRetryAction, t.res.Target, hash)
	if err != nil {
		rec.Blocked = "send_allowance"
		check.NotRetried["send_allowance"]++
		t.warn("lane retries stopped: %v", err)
		return false
	}
	attempt := t.graphBegin(t.res.Target, laneRetryAction, turnRetryMode, prompt.Message{})
	res, err := lr.RetryLane(ctx, id)
	var unsupported adapter.ErrUnsupported
	refund := func() {
		if err := state.RefundSend(t.loop.StateDir, t.loop.Limits.MaxSends, seq); err != nil {
			t.warn("lane retry: %v", err)
		}
	}
	counted := func(outcome string) {
		if r.DayStart.IsZero() {
			r.DayStart = t.now
		}
		r.Attempts, r.DayRetries, r.LastAt, r.Outcome, r.NoOps = r.Attempts+1, r.DayRetries+1, t.now, outcome, 0
		rec.EpisodeRetries++
	}
	switch {
	case errors.As(err, &unsupported):
		refund()
		t.graphDiscard(attempt)
		r.Outcome, r.LookedAt, rec.Blocked = turnRetryUnsupported, t.now, turnRetryUnsupported
		check.NotRetried[turnRetryUnsupported]++
		t.warn("lane retries are not supported by this provider version")
		return false
	case err != nil:
		t.graphFinish(attempt, "adapter_error")
		counted(turnRetryRefused)
		check.NotRetried[turnRetryRefused]++
	case res.Outcome == adapter.TurnRetryNothing || res.Outcome == adapter.TurnRetryAlreadyQueued:
		refund()
		t.graphDiscard(attempt)
		r.Outcome, r.LookedAt, r.NoOps = string(res.Outcome), t.now, r.NoOps+1
		check.NotRetried[string(res.Outcome)]++
	default:
		t.graphFinish(attempt, "adapter_returned")
		counted(string(res.Outcome))
		rec.Blocked = ""
		check.Retried++
	}
	return true
}

func (t *tick) reportLanes(rec *state.LaneRecovery, retried int, errored map[string]bool) {
	var fresh []string
	givenUp, rateLimited, auth, declined := 0, 0, 0, 0
	for h, r := range rec.Retries {
		if !errored[h] {
			continue
		}
		class := r.Outcome == string(decide.LaneRateLimited) || r.Outcome == string(decide.LaneAuth) || r.Outcome == string(decide.LaneDeclined)
		if !r.GivenUp && !class {
			continue
		}
		switch {
		case r.GivenUp:
			givenUp++
		case r.Outcome == string(decide.LaneRateLimited):
			rateLimited++
		case r.Outcome == string(decide.LaneDeclined):
			declined++
		default:
			auth++
		}
		if !r.Reported {
			fresh = append(fresh, h)
		}
	}
	if len(fresh) == 0 {
		return
	}
	mark := func() {
		for _, h := range fresh {
			r := rec.Retries[h]
			r.Reported = true
			rec.Retries[h] = r
		}
	}
	switch {
	case !t.loop.Report.ReportsEvent(laneRecoveryEvent):
		return
	case rec.Reports >= laneMaxReports:
		mark()
		return
	case !t.canReport(laneRecoveryEvent):
		t.warn("report %s put off to the next check: the network is down or no time is left in this one", laneRecoveryEvent)
		return
	}
	mark()
	rec.Reports++
	saved, err := state.Load(t.loop.StateDir)
	if err == nil {
		saved.Lanes = rec
		err = state.Save(t.loop.StateDir, saved)
	}
	if err != nil {
		t.warn("report %s: not sent because the lane record could not be saved", laneRecoveryEvent)
		return
	}
	text := fmt.Sprintf("%s: lane recovery. %d direct child thread(s) of the supervised thread were given up (a lane gets at most %d retries, and one failure at most %d across all lanes); %d were not retried because they are rate limited, %d because they need a login and %d because the provider restricted them. keepgoing asked BB to retry %d on this check. Lane recovery has not messaged, stopped or created any child thread; whether that work is retried or replaced is up to the supervised session or a person.",
		t.loop.Name, givenUp, t.loop.Errors.MaxReprompts, t.lanesPerEpisode, rateLimited, auth, declined, retried)
	ctx, cancel, ok := t.reportContext(laneRecoveryEvent, text)
	if !ok {
		return
	}
	defer cancel()
	err = t.opts.Reporter.Report(ctx, report.Event{Type: laneRecoveryEvent, Loop: t.loop.Name, Text: text, At: t.now,
		Data: map[string]any{"givenUp": givenUp, "rateLimited": rateLimited, "authFailed": auth, "declined": declined, "retried": retried, "report": rec.Reports}})
	if err != nil {
		t.warn("report %s: %v", laneRecoveryEvent, err)
	}
}

func (t *tick) lanesNotInRecovery(hashes []string) []string {
	if len(t.lanesInRecovery)+len(t.lanesMoved) == 0 {
		return hashes
	}
	out := make([]string, 0, len(hashes))
	for _, h := range hashes {
		if !t.lanesInRecovery[h] && !t.lanesMoved[h] {
			out = append(out, h)
		}
	}
	return out
}

func copyLanes(l *state.LaneRecovery) *state.LaneRecovery {
	out := &state.LaneRecovery{SeenActive: map[string]time.Time{}, Retries: map[string]state.LaneRetry{}}
	if l == nil {
		return out
	}
	out.Blocked, out.EpisodeRetries, out.Reports, out.Last = l.Blocked, l.EpisodeRetries, l.Reports, l.Last
	out.Deferred = append([]string{}, l.Deferred...)
	for h, at := range l.SeenActive {
		out.SeenActive[h] = at
	}
	for h, r := range l.Retries {
		out.Retries[h] = r
	}
	return out
}

func trimLanes(m map[string]state.LaneRetry, errored map[string]bool, limit int) {
	if len(m) <= limit {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	last := func(r state.LaneRetry) time.Time {
		if r.LookedAt.After(r.LastAt) {
			return r.LookedAt
		}
		return r.LastAt
	}
	sort.Slice(keys, func(i, j int) bool {
		if errored[keys[i]] != errored[keys[j]] {
			return errored[keys[i]]
		}
		return last(m[keys[i]]).After(last(m[keys[j]]))
	})
	for _, k := range keys[limit:] {
		delete(m, k)
	}
}

func trimOldest(m map[string]time.Time, max int) {
	if len(m) <= max {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]].After(m[keys[j]]) })
	for _, k := range keys[max:] {
		delete(m, k)
	}
}
