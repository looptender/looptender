package supervise

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	laneMoveMargin  = 90 * time.Second
	laneMoveNotices = 3
)

type LaneMovesNote struct {
	Moved   int            `json:"moved,omitempty"`
	Failed  int            `json:"failed,omitempty"`
	Unknown int            `json:"unknown,omitempty"`
	Stays   map[string]int `json:"stays,omitempty"`
	Waiting string         `json:"waiting,omitempty"`
}

type laneMoves struct {
	rec   *state.LaneMoves
	mover adapter.LaneMover
	steps []decide.LaneStep
	note  *LaneMovesNote
	login bool
}

func MovesLanes(l config.Loop, fb *config.Fallbacks) bool {
	return fb != nil && slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)) && l.Adapter == "bb" && l.BB != nil && l.BB.Thread != "" && l.BB.Model != "" &&
		slices.ContainsFunc(fb.Candidates, func(c config.Candidate) bool {
			return !c.Disabled && c.SwitchesInPlace() && c.BB.Thread == l.BB.Thread && c.BB.MovesLanes()
		})
}

func (t *tick) laneSteps(target string, obs decide.Observation, summary health.Summary) (steps []decide.LaneStep, login bool) {
	first := t.loop.PrimaryCandidate()
	spent := map[string]bool{}
	latest, others, err := state.LoadUsageLimits(t.loop.StateDir)
	if err != nil {
		login = true
	}
	if latest != nil {
		others = append(others, *latest)
	}
	for _, u := range others {
		if !u.ResetsAt.After(t.now) || u.Provider != "" && first.Provider != "" && u.Provider != first.Provider {
			continue
		}
		spent[u.Target] = true
		login = login || u.Window.AllModels()
	}
	steps = []decide.LaneStep{{ID: state.Primary, Model: first.BB.Model, Effort: first.BB.Reasoning, Group: first.Group}}
	for _, c := range t.fb.Candidates {
		if !c.SwitchesInPlace() || c.BB.Thread != first.BB.Thread {
			continue
		}
		ready := !c.Disabled && !c.BillingBasis().API() && !spent[c.ID] && t.stepReady(c)
		if c.ID == target {
			ready = ready && obs.State != decide.Error
		} else {
			ready = ready && summary.Meets && slices.Contains(summary.Healthy, c.ID)
		}
		steps = append(steps, decide.LaneStep{ID: c.ID, Model: c.BB.Model, Effort: c.BB.Reasoning, Group: c.Group, MovesLanes: c.BB.MovesLanes(), Ready: ready})
	}
	return steps, login
}

func (m *laneMoves) limited(model string, now time.Time, retry time.Duration) bool {
	for _, l := range m.rec.Lanes {
		if !decide.SameModel(l.From, model) {
			continue
		}
		until := l.ResetsAt
		if until.IsZero() {
			until = l.At.Add(retry)
		}
		if until.After(now) {
			return true
		}
	}
	return false
}

func (t *tick) moveLanes(a adapter.Adapter, agent config.Agent, obs decide.Observation, d decide.Decision, inWindow bool, summary health.Summary) {
	if t.opts.DryRun {
		return
	}
	dir := t.loop.StateDir
	if !MovesLanes(t.loop, t.fb) {
		return
	}
	mover, ok := a.(adapter.LaneMover)
	if !ok || obs.Gone || agent.BB == nil || agent.BB.Thread != t.loop.BB.Thread {
		return
	}
	key, err := state.LaneKey(dir)
	if err != nil {
		t.warn("lanes at a limit: the lane key cannot be read or made (%v); no lane was moved", err)
		return
	}
	rec, err := state.LoadLaneMoves(dir)
	if err != nil {
		t.warn("%s cannot be read or is not this build's, so no lane is moved; remove it to start a new record", state.LaneMovesName)
		return
	}
	if rec == nil {
		rec = &state.LaneMoves{}
	}
	if rec.Seen == nil {
		rec.Seen = map[string]time.Time{}
	}
	if rec.Lanes == nil {
		rec.Lanes = map[string]state.LaneMove{}
	}
	t.laneMoves = &laneMoves{rec: rec, mover: mover, note: &LaneMovesNote{Stays: map[string]int{}}}
	m := t.laneMoves
	ids := map[string]string{}
	for _, id := range obs.ErroredChildren {
		ids[state.LaneHash(key, id)] = id
	}
	t.followLanes(rec, key, obs, ids)
	if !t.saveLaneMoves() {
		return
	}
	if len(ids) == 0 || t.admission.Defer || !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) {
		return
	}
	m.steps, m.login = t.laneSteps(t.res.Target, obs, summary)
	due := make([]string, 0, len(ids))
	for h := range ids {
		l := rec.Lanes[h]
		if l.Unsettled() || l.LookedAt.IsZero() || t.now.Sub(l.LookedAt) >= t.loop.Errors.Backoff.Duration {
			due = append(due, h)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		x, y := rec.Lanes[due[i]], rec.Lanes[due[j]]
		if x.Unsettled() != y.Unsettled() {
			return x.Unsettled()
		}
		if !x.LookedAt.Equal(y.LookedAt) {
			return x.LookedAt.Before(y.LookedAt)
		}
		return due[i] < due[j]
	})
	if len(due) > 0 && t.networkDown() {
		m.note.Waiting = "network"
		due = nil
	}
	due = due[:min(len(due), t.loop.BB.LanesPerCheck())]
	for _, h := range due {
		if t.left() < laneMoveMargin {
			m.note.Waiting = "time"
			break
		}
		if !t.lanesStillAllowed() {
			m.note.Waiting = "control"
			break
		}
		if _, tracked := rec.Lanes[h]; !tracked && len(rec.Lanes) >= state.MaxLaneMoves {
			t.warn("%d lanes are on record already, so another lane at a limit is not moved", state.MaxLaneMoves)
			break
		}
		stays, goOn := t.moveLane(m, h, ids[h])
		l := rec.Lanes[h]
		l.Stays, l.LookedAt = stays, t.now
		rec.Lanes[h] = l
		if stays != "" {
			m.note.Stays[string(stays)]++
		}
		if !t.saveLaneMoves() || !goOn {
			break
		}
	}
	if m.note.Moved+m.note.Failed+m.note.Unknown+len(m.note.Stays) > 0 || m.note.Waiting != "" {
		t.res.LaneMoves = m.note
	}
}

func (t *tick) followLanes(rec *state.LaneMoves, key []byte, obs decide.Observation, errored map[string]string) {
	working, listed := map[string]bool{}, map[string]bool{}
	for _, id := range obs.ActiveChildIDs {
		h := state.LaneHash(key, id)
		working[h], listed[h], rec.Seen[h] = true, true, t.now
	}
	for _, id := range obs.HealthyChildren {
		listed[state.LaneHash(key, id)] = true
	}
	gone := func(h string) bool {
		_, failed := errored[h]
		return !obs.ChildrenUnverified && !failed && !listed[h]
	}
	for h := range rec.Seen {
		if gone(h) {
			delete(rec.Seen, h)
		}
	}
	trimOldest(rec.Seen, state.MaxLanesSeen)
	if t.now.Sub(rec.DayStart) >= laneDay {
		rec.DayStart, rec.DayMoves = time.Time{}, 0
	}
	for h, l := range rec.Lanes {
		if gone(h) {
			delete(rec.Lanes, h)
			continue
		}
		for step, at := range l.Tried {
			if t.now.Sub(at) >= state.LaneTriedStepsFor {
				delete(l.Tried, step)
			}
		}
		if _, failed := errored[h]; !failed && listed[h] {
			l.Stays = ""
			switch {
			case l.Phase == state.LaneMoveSending && working[h]:
				l.Phase = state.LaneMoveMoved
			case working[h] && l.Phase != state.LaneMoveMoved, l.Phase == state.LaneMoveChanging:
				l = l.Reset()
			}
		}
		if l.Phase == state.LaneMoveSending {
			l.Phase = state.LaneMoveUnknown
			t.warn("a lane was given another model, and it is not known whether it was told to continue; it is left alone")
		}
		rec.Lanes[h] = l
	}
}

func (t *tick) saveLaneMoves() bool {
	if err := state.SaveLaneMoves(t.loop.StateDir, t.laneMoves.rec); err != nil {
		t.warn("the record of lane moves could not be saved, so no lane is moved: %v", err)
		return false
	}
	return true
}

func (t *tick) moveLane(m *laneMoves, hash, id string) (stays decide.LaneStay, goOn bool) {
	rec := m.rec
	l := rec.Lanes[hash]
	switch l.Phase {
	case state.LaneMoveUnknown:
		return decide.LaneStayUnknown, true
	case state.LaneMoveNotSetBack:
		return decide.LaneStayNotSetBack, true
	}
	if _, seen := rec.Seen[hash]; !seen {
		return decide.LaneStayNotSeen, true
	}
	if t.st.Replaced(id) {
		return decide.LaneStayReplaced, true
	}
	if other, unknown := t.otherLoopLane(id); other || unknown {
		return decide.LaneStayOtherLoop, true
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	defer cancel()
	facts, own, err := m.mover.InspectParkedLane(ctx, id, false)
	if err != nil {
		return decide.LaneStayUnread, true
	}
	t.noteLimitedLane(id, facts)
	if why := decide.LaneStaysAtLimit(facts, own.Only(), t.now, t.loop.Errors.WaitIfResetWithin.Duration); why != "" {
		return why, true
	}
	if m.login {
		return decide.LaneStayAccountLimit, true
	}
	session, ok := m.mover.LaneSession(id)
	if !ok {
		return decide.LaneStayUnread, true
	}
	now := session.ThreadOptions(ctx)
	switch {
	case !now.Read || !now.OptionsKnown || now.Model == "":
		return decide.LaneStayUnread, true
	case !parked(now):
		return decide.LaneStayBusy, true
	case t.loop.Provider != "" && now.Provider != t.loop.Provider:
		return decide.LaneStayOtherProvider, true
	}
	if facts.TurnModel == "" {
		return decide.LaneStayModelUnread, true
	}
	if l.Phase == state.LaneMoveChanging {
		if decide.SameModel(now.Model, l.To) && decide.SameModel(facts.TurnModel, l.From) {
			return t.tellMovedLane(m, hash, id, session, now, 0)
		}
		if decide.SameModel(now.Model, l.From) {
			delete(l.Tried, l.Step)
		}
		l = l.Reset()
		rec.Lanes[hash] = l
	}
	if l.On != "" && !decide.SameModel(now.Model, l.On) {
		l.On, l.Was = "", ""
		rec.Lanes[hash] = l
	}
	if !decide.SameModel(now.Model, facts.TurnModel) {
		return decide.LaneStayModelChanged, true
	}
	steps := slices.Clone(m.steps)
	for i := range steps {
		steps[i].Ready = steps[i].Ready && state.PlainModelName(steps[i].Model) && !m.limited(steps[i].Model, t.now, t.returnPolicy().RetryEvery)
	}
	step, why := decide.NextLaneStep(steps, now.Model, func(id string) bool { return !l.Tried[id].IsZero() })
	if why != "" {
		return why, true
	}
	if rec.DayMoves >= t.loop.BB.LanesPerEpisode() {
		return decide.LaneStayDayCap, true
	}
	if !state.PlainModelName(now.Model) {
		return decide.LaneStayModelUnread, true
	}
	if !t.lanesStillAllowed() {
		m.note.Waiting = "control"
		return "", false
	}
	if !t.lanesMaySend() {
		return decide.LaneStaySendAllowance, false
	}
	seq, err := t.reserveSend(state.LaneMoveAction, t.res.Target, hash)
	if err != nil {
		return decide.LaneStaySendAllowance, false
	}
	if l.Tried == nil {
		l.Tried = map[string]time.Time{}
	}
	l.Tried[step.ID] = t.now
	l = state.LaneMove{Phase: state.LaneMoveChanging, Step: step.ID, From: now.Model, To: step.Model, Effort: now.Reasoning, Permission: now.Permission,
		At: t.now, ResetsAt: facts.ResetsAt, Tried: l.Tried, LookedAt: t.now, On: l.On, Was: l.Was}
	rec.Lanes[hash] = l
	if rec.DayStart.IsZero() {
		rec.DayStart = t.now
	}
	rec.DayMoves++
	if !t.saveLaneMoves() {
		t.refundLaneMove(seq)
		return "", false
	}
	if _, err := t.changeModel(session, now.Model, step.Model, now.Reasoning, decide.LaneEffort(now.Reasoning, step.Effort)); err != nil {
		t.refundLaneMove(seq)
		t.warn("a lane at a limit could not be given the model of step %s: %v", step.ID, err)
		l.Phase = state.LaneMoveFailed
		if errors.As(err, new(*notSetBackError)) {
			l.Phase = state.LaneMoveNotSetBack
		}
		rec.Lanes[hash] = l
		m.note.Failed++
		return "", true
	}
	return t.tellMovedLane(m, hash, id, session, now, seq)
}

func parked(o decide.ThreadOptions) bool {
	return o.State == decide.Error && o.Queued == 0 && o.Background == 0
}

func (t *tick) refundLaneMove(seq int64) {
	if seq == 0 {
		return
	}
	if err := state.RefundSend(t.loop.StateDir, t.loop.Limits.MaxSends, seq); err != nil {
		t.warn("lane move: %v", err)
	}
}

func (t *tick) tellMovedLane(m *laneMoves, hash, id string, session adapter.LaneSession, before decide.ThreadOptions, seq int64) (decide.LaneStay, bool) {
	l := m.rec.Lanes[hash]
	on, was := l.On, l.Was
	undo := func(phase state.LaneMovePhase) {
		t.refundLaneMove(seq)
		l.On, l.Was = on, was
		if left := t.trySetBack(session, state.ModelSetBack{Model: l.From, Effort: l.Effort, On: l.To}); left != nil {
			phase = state.LaneMoveNotSetBack
		}
		if l.Phase = phase; phase == "" {
			delete(l.Tried, l.Step)
			l = l.Reset()
		} else {
			m.note.Failed++
		}
		m.rec.Lanes[hash] = l
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(modelStepTimeout, t.left()))
	now, read := readTwice(ctx, session)
	cancel()
	switch {
	case !read || !parked(now) || !decide.SameModel(now.Model, l.To):
		t.refundLaneMove(seq)
		l.Phase = state.LaneMoveNotSetBack
		m.rec.Lanes[hash] = l
		m.note.Failed++
		t.warn("a lane was given another model and then could not be read, or something else had changed there; it is left as it is and not told to continue")
		return "", true
	case now.Provider != before.Provider || now.Permission != l.Permission || decide.EffortRaised(l.Effort, now.Reasoning):
		t.warn("a lane's provider, permission or effort was not what it was before its model changed, so it is set back and not told to continue")
		undo(state.LaneMoveFailed)
		return "", true
	case !t.lanesStillAllowed():
		undo("")
		m.note.Waiting = "control"
		return "", false
	}
	l.Phase, l.On, l.Was = state.LaneMoveSending, l.To, l.From
	m.rec.Lanes[hash] = l
	if !t.saveLaneMoves() {
		undo(state.LaneMoveFailed)
		return "", false
	}
	sctx, scancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	err := session.Send(sctx, prompt.LaneContinue, adapter.ModeAuto)
	scancel()
	switch {
	case err == nil:
		l.Phase, l.Told = state.LaneMoveMoved, false
		m.rec.Lanes[hash] = l
		m.note.Moved++
		t.laneMoved(id)
	case errors.As(err, new(adapter.ErrNotStarted)):
		undo(state.LaneMoveFailed)
	default:
		l.Phase = state.LaneMoveUnknown
		m.rec.Lanes[hash] = l
		m.note.Unknown++
		t.warn("a lane was given another model, and it is not known whether it was told to continue; it is left alone")
		return decide.LaneStayUnknown, true
	}
	return "", true
}

func (t *tick) laneMoved(id string) {
	if k, ok := t.childHashes([]string{id}); ok {
		if t.lanesMoved == nil {
			t.lanesMoved = map[string]bool{}
		}
		t.lanesMoved[k[0]] = true
	}
	delete(t.limitedLanes, id)
	t.countLimitedLanes()
}

func (t *tick) noteLimitedLane(id string, f decide.LaneFacts) {
	if t.limitedLanes == nil {
		t.limitedLanes = map[string]decide.LaneFacts{}
	}
	t.limitedLanes[id] = f
	t.countLimitedLanes()
}

func (t *tick) countLimitedLanes() {
	t.lanesAtLimit, t.lanesLimitUntil, t.lanesLimitWindow = 0, time.Time{}, decide.LimitWindow{}
	for _, f := range t.limitedLanes {
		t.noteLaneLimit(f)
	}
}

func (t *tick) lanesMovedText(d decide.Decision, m prompt.Message) (prompt.Message, []string) {
	if t.laneMoves == nil || !decide.OrdinaryWake(d) || m.NoticeOnly || !decide.CarriesAwayLine(d, t.decisionInput) {
		return m, nil
	}
	type move struct{ from, to string }
	hashes, counts, resets := map[move][]string{}, []move{}, map[move]time.Time{}
	for h, l := range t.laneMoves.rec.Lanes {
		if l.Phase != state.LaneMoveMoved || l.Told {
			continue
		}
		k := move{l.From, l.To}
		if len(hashes[k]) == 0 {
			counts = append(counts, k)
		}
		hashes[k] = append(hashes[k], h)
		if l.ResetsAt.After(resets[k]) {
			resets[k] = l.ResetsAt
		}
	}
	sort.Slice(counts, func(i, j int) bool {
		return counts[i].from+"\x00"+counts[i].to < counts[j].from+"\x00"+counts[j].to
	})
	var told []string
	for _, k := range counts[:min(len(counts), laneMoveNotices)] {
		m = prompt.WithLanesMoved(m, len(hashes[k]), k.from, k.to, resets[k])
		told = append(told, hashes[k]...)
	}
	return m, told
}

func (t *tick) lanesMovedSent(told []string, err error) {
	if err != nil || len(told) == 0 {
		return
	}
	for _, h := range told {
		l := t.laneMoves.rec.Lanes[h]
		l.Told = true
		t.laneMoves.rec.Lanes[h] = l
	}
	if err := state.SaveLaneMoves(t.loop.StateDir, t.laneMoves.rec); err != nil {
		t.warn("that the coordinator was told about lane moves could not be saved, so it may be told again: %v", err)
	}
}
