package supervise

import (
	"context"
	"errors"
	"maps"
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
	laneActMargin   = laneMoveMargin - laneTimeout
	laneMoveNotices = 3
)

type LaneMovesNote struct {
	Moved   int            `json:"moved,omitempty"`
	Failed  int            `json:"failed,omitempty"`
	Unknown int            `json:"unknown,omitempty"`
	Stays   map[string]int `json:"stays,omitempty"`
	Waiting string         `json:"waiting,omitempty"`
	Back    int            `json:"back,omitempty"`
	GoesOn  int            `json:"goesOn,omitempty"`
}

type laneMoves struct {
	rec     *state.LaneMoves
	mover   adapter.LaneMover
	steps   []decide.LaneStep
	note    *LaneMovesNote
	spent   decide.SpentModels
	blocked []decide.BlockedLimit
	obs     decide.Observation
}

type laneAtLimit struct {
	id    string
	facts decide.LaneFacts
}

func MovesLanes(l config.Loop, fb *config.Fallbacks) bool {
	return fb != nil && slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)) && l.Adapter == "bb" && l.BB != nil && l.BB.Thread != "" && l.BB.Model != "" && l.Provider != "" &&
		slices.ContainsFunc(fb.Candidates, func(c config.Candidate) bool {
			return !c.Disabled && c.SwitchesInPlace() && c.BB.Thread == l.BB.Thread && c.Provider == l.Provider && c.BB.MovesLanes()
		})
}

func (t *tick) laneSteps(fb *config.Fallbacks, target string, obs decide.Observation, summary health.Summary) (steps []decide.LaneStep, limits decide.SpentModels, blocked []decide.BlockedLimit) {
	first := t.loop.PrimaryCandidate()
	spent := map[string]bool{}
	latest, others, err := state.LoadUsageLimits(t.loop.StateDir)
	if err != nil {
		limits.All = true
	}
	if latest != nil {
		others = append(others, *latest)
	}
	for _, u := range others {
		if !u.ResetsAt.After(t.now) || u.Provider != "" && u.Provider != first.Provider {
			continue
		}
		spent[u.Target] = true
		blocked = append(blocked, decide.BlockedLimit{Window: u.Window, ResetsAt: u.ResetsAt})
	}
	limits = limits.With(blocked, t.now)
	usable := func(c config.Candidate) bool {
		return !c.Disabled && !c.BillingBasis().API() && t.routeHold(c.Agent) == ""
	}
	steps = []decide.LaneStep{{ID: state.Primary, Model: first.BB.Model, Effort: first.BB.Reasoning, Group: first.Group, Usable: usable(first), Spent: err != nil || spent[state.Primary]}}
	for _, c := range fb.Candidates {
		if c.Adapter != "bb" || c.BB == nil || c.BB.Thread != first.BB.Thread {
			continue
		}
		moves := c.SwitchesInPlace() && c.BB.MovesLanes() && c.Provider == first.Provider
		ready := moves && !c.Disabled && !c.BillingBasis().API() && !spent[c.ID] && t.stepReady(c)
		if c.ID == target {
			ready = ready && obs.State != decide.Error
		} else {
			ready = ready && summary.Meets && slices.Contains(summary.Healthy, c.ID)
		}
		steps = append(steps, decide.LaneStep{ID: c.ID, Model: c.BB.Model, Effort: c.BB.Reasoning, Group: c.Group, MovesLanes: moves, Ready: ready,
			GoesBack: moves && !c.Disabled && c.BB.LanesComeBack(), Usable: c.Provider == first.Provider && usable(c), Spent: err != nil || spent[c.ID]})
	}
	return steps, limits, blocked
}

func (m *laneMoves) limited(model string, now time.Time, retry time.Duration) bool {
	shut := func(from string, at, until time.Time) bool {
		if until.IsZero() {
			until = at.Add(retry)
		}
		return decide.SameModel(from, model) && until.After(now)
	}
	for _, l := range m.rec.Lanes {
		if !l.Here() && shut(l.From, l.At, l.ResetsAt) || slices.ContainsFunc(l.Back, func(b state.LaneBack) bool { return shut(b.Model, b.At, b.ResetsAt) }) {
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
	configured := t.cfg.FallbackSet
	on := MovesLanes(t.loop, configured)
	if !on {
		if left, err := state.LoadLaneMoves(dir); err != nil || !left.Unsettled() && !left.ForPerson() || t.loop.BB == nil || t.loop.BB.Model == "" {
			return
		}
		configured = &config.Fallbacks{}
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
		t.warn("%s cannot be read or is not this build's, so no lane is moved and the file stays as it is", state.LaneMovesName)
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
	idle := map[string]string{}
	for _, id := range obs.HealthyChildren {
		h := state.LaneHash(key, id)
		if idle[h] = id; rec.Lanes[h].Released && !rec.Lanes[h].Ended() && !rec.Lanes[h].ForPerson() {
			ids[h] = id
		}
	}
	listed := maps.Clone(idle)
	maps.Copy(listed, ids)
	for _, id := range obs.ActiveChildIDs {
		delete(idle, state.LaneHash(key, id))
	}
	for _, id := range obs.AwaitingChildren {
		listed[state.LaneHash(key, id)] = id
	}
	open, wayBack := m.returning(listed, on, t.now)
	if len(ids)+len(open)+len(wayBack) == 0 || t.admission.Defer || !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) {
		return
	}
	m.obs = obs
	m.steps, m.spent, m.blocked = t.laneSteps(configured, t.res.Target, obs, summary)
	m.blocked = append(m.blocked, mover.SessionLimits()...)
	m.spent = m.spent.With(mover.SessionLimits(), t.now)
	room := t.loop.BB.LanesPerCheck()
	if len(open) > 0 {
		if t.networkDown() {
			m.note.Waiting = "network"
		} else if !t.returnLanes(m, open, listed, &room) {
			t.noteLaneMoves(m)
			return
		}
	}
	due := make([]string, 0, len(ids))
	unread := func(l state.LaneMove) bool { return l.Stays == decide.LaneStayUnread }
	for h := range ids {
		l := rec.Lanes[h]
		if l.Return.Open {
			continue
		}
		rested := l.LookedAt.IsZero() || t.now.Sub(l.LookedAt) >= t.loop.Errors.Backoff.Duration
		if l.Unsettled() && !unread(l) || (on || l.Unsettled()) && rested {
			due = append(due, h)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		x, y := rec.Lanes[due[i]], rec.Lanes[due[j]]
		if a, b := x.Unsettled() && !unread(x), y.Unsettled() && !unread(y); a != b {
			return a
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
	due = due[:min(len(due), room)]
	room -= len(due)
	t.loginStillLimited(m, key, obs, len(due) > 0)
	read := t.readLanes(m, due, ids)
	if !t.saveLaneMoves() {
		return
	}
	for _, l := range read {
		if t.left() < laneActMargin {
			m.note.Waiting = "time"
			break
		}
		if !t.lanesStillAllowed() {
			m.note.Waiting = "control"
			break
		}
		if _, tracked := rec.Lanes[l.hash]; !tracked && len(rec.Lanes) >= state.MaxLaneMoves {
			t.warn("%d lanes are on record already, so another lane at a limit is not moved", state.MaxLaneMoves)
			break
		}
		stays, goOn := l.stays, true
		if stays == "" {
			stays, goOn = t.moveLane(m, l)
		}
		kept := rec.Lanes[l.hash]
		kept.Stays, kept.LookedAt = stays, t.now
		rec.Lanes[l.hash] = kept
		if stays != "" {
			m.note.Stays[string(stays)]++
		}
		if !t.saveLaneMoves() || !goOn {
			wayBack = nil
			break
		}
	}
	if ready := t.readyToReturn(m, wayBack, idle); len(ready) > 0 && m.note.Waiting == "" {
		if t.networkDown() {
			m.note.Waiting = "network"
		} else {
			t.returnLanes(m, ready, listed, &room)
		}
	}
	t.noteLaneMoves(m)
}

func (t *tick) noteLaneMoves(m *laneMoves) {
	if m.note.Moved+m.note.Failed+m.note.Unknown+m.note.Back+m.note.GoesOn+len(m.note.Stays) > 0 || m.note.Waiting != "" {
		t.res.LaneMoves = m.note
	}
}

func (t *tick) loginStillLimited(m *laneMoves, key []byte, obs decide.Observation, wanted bool) {
	rec, provider := m.rec, t.loop.Provider
	rec.EndLoginLimits(t.now, t.returnPolicy().RetryEvery)
	m.worked(t, m.mover.SessionWorkedAt())
	if !wanted {
		return
	}
	reported := map[string]bool{}
	for _, l := range rec.LoginLimits(provider, t.now, t.returnPolicy().RetryEvery) {
		reported[l.Lane] = true
	}
	for _, id := range obs.HealthyChildren {
		if !reported[state.LaneHash(key, id)] || t.left() < laneMoveMargin+laneTimeout {
			continue
		}
		ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
		m.worked(t, m.mover.LaneWorkedAt(ctx, id))
		cancel()
	}
}

func (m *laneMoves) worked(t *tick, at time.Time) {
	if !at.After(t.now) {
		m.rec.NoteLoginWorks(t.loop.Provider, at)
	}
}

func (m *laneMoves) limits(t *tick) decide.SpentModels {
	s := m.spent
	s.All = s.All || len(m.rec.LoginLimits(t.loop.Provider, t.now, t.returnPolicy().RetryEvery)) > 0
	return s
}

type laneRead struct {
	hash, id string
	session  adapter.LaneSession
	parked   decide.ParkedLane
	stays    decide.LaneStay
}

func (t *tick) readLanes(m *laneMoves, due []string, ids map[string]string) []laneRead {
	var out []laneRead
	for i, h := range due {
		margin := laneMoveMargin
		if i > 0 {
			margin += laneTimeout
		}
		if t.left() < margin {
			m.note.Waiting = "time"
			break
		}
		if !t.lanesStillAllowed() {
			m.note.Waiting = "control"
			break
		}
		out = append(out, t.readLane(m, h, ids[h]))
	}
	return out
}

func (t *tick) readLane(m *laneMoves, hash, id string) laneRead {
	r, l := laneRead{hash: hash, id: id}, m.rec.Lanes[hash]
	if _, seen := m.rec.Seen[hash]; !seen && !l.Unsettled() && !l.ForPerson() {
		r.stays = decide.LaneStayNotSeen
		return r
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	defer cancel()
	p, err := m.mover.ParkedLane(ctx, id)
	if err != nil {
		r.stays = decide.LaneStayUnread
		return r
	}
	p.Released = l.Released && p.Failure.Turn.SameTurn(l.Turn)
	if l.Released && !p.Released && p.Facts.ClassKnown {
		l.Released = false
		m.rec.Lanes[hash] = l
	}
	t.noteLimitedLane(id, p.Facts)
	m.fold(t, hash, p)
	session, ok := m.mover.LaneSession(id)
	if !ok {
		r.stays = decide.LaneStayUnread
	}
	r.parked, r.session = p, session
	return r
}

func (m *laneMoves) fold(t *tick, hash string, p decide.ParkedLane) {
	if p.Options.Provider == "" || p.Options.Provider != t.loop.Provider {
		return
	}
	m.worked(t, p.WorkedAt)
	for _, b := range p.Blocked {
		m.blocked = append(m.blocked, b)
		if !b.Window.AllModels() {
			m.spent = m.spent.With([]decide.BlockedLimit{b}, t.now)
			continue
		}
		if b.At.IsZero() || b.At.After(t.now) {
			b.At = t.now
		}
		m.rec.NoteLoginLimit(state.LoginLimit{Provider: t.loop.Provider, Window: b.Window, ResetsAt: b.ResetsAt, SeenAt: b.At, Lane: hash})
	}
}

func (t *tick) followLanes(rec *state.LaneMoves, key []byte, obs decide.Observation, errored map[string]string) {
	working, well, listed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range obs.ActiveChildIDs {
		h := state.LaneHash(key, id)
		working[h], well[h], listed[h], rec.Seen[h] = true, true, true, t.now
	}
	for _, id := range obs.HealthyChildren {
		h := state.LaneHash(key, id)
		well[h], listed[h] = true, true
	}
	for _, id := range obs.AwaitingChildren {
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
		for step, at := range l.Tried {
			if t.now.Sub(at) >= state.LaneTriedStepsFor {
				delete(l.Tried, step)
			}
		}
		_, failed := errored[h]
		switch {
		case failed || listed[h]:
			l.GoneAt = time.Time{}
		case gone(h) && l.GoneAt.IsZero():
			l.GoneAt = t.now
		}
		if gone(h) && len(l.Tried) == 0 && t.now.Sub(l.GoneAt) >= state.LaneShownFor {
			delete(rec.Lanes, h)
			continue
		}
		if l.Phase == state.LaneMoveSending {
			l = l.Landed(state.LaneMoveUnknown, t.now)
			t.warn(laneMayBeTold)
		}
		if !failed && listed[h] {
			l.Stays = ""
			switch {
			case !l.Unsettled() || !working[h]:
			case l.Here():
				l.Phase, l.Left, l.Updating = state.LaneMoveFailed, "", false
			default:
				l.Phase, l.On, l.Was, l.Back, l.Left, l.Updating = state.LaneMoveNotSetBack, "", "", nil, "", false
				t.warn("a lane started working while its model was being changed; it is left as it is")
			}
			if well[h] && l.ForPerson() && l.WorkedAt.IsZero() && (working[h] || !l.Released) {
				l.WorkedAt = t.now
			}
			if working[h] {
				l.Released = false
			}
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

type laneMoving struct {
	t        *tick
	m        *laneMoves
	hash, id string
	ctx      context.Context
	session  adapter.LaneSession
	move     state.LaneMove
	seen     decide.ParkedLane
}

type laneGuard int

const (
	laneSame laneGuard = iota
	laneChanged
	laneHeld
	laneUnread
)

func (t *tick) moveLane(m *laneMoves, r laneRead) (stays decide.LaneStay, goOn bool) {
	id, p, l := r.id, r.parked, m.rec.Lanes[r.hash]
	ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	defer cancel()
	w := &laneMoving{t: t, m: m, hash: r.hash, id: id, ctx: ctx, session: r.session, move: l, seen: p}
	if l.Unsettled() {
		return w.resume()
	}
	if t.st.Replaced(id) {
		return decide.LaneStayReplaced, true
	}
	if other, unknown := t.otherLoopLane(id); other || unknown {
		return decide.LaneStayOtherLoop, true
	}
	if p.Failure.Turn.SameTurn(l.Turn) {
		switch l.Phase {
		case state.LaneMoveMoved, state.LaneMoveReturned, state.LaneMoveTheirs, state.LaneMoveContinued:
			return decide.LaneStayMoved, true
		case state.LaneMoveUnknown:
			return decide.LaneStayUnknown, true
		case state.LaneMoveNotSetBack:
			return decide.LaneStayNotSetBack, true
		}
	} else if held := l.Ended() || l.Phase == state.LaneMoveUnknown || l.Phase == state.LaneMoveNotSetBack; held && !p.Failure.Turn.Known() {
		if why := decide.LaneParked(p, t.loop.Provider); why != "" && why != decide.LaneStayTurnUnread {
			return why, true
		}
		if l.Ended() {
			return decide.LaneStayMoved, true
		}
		return map[state.LaneMovePhase]decide.LaneStay{state.LaneMoveUnknown: decide.LaneStayUnknown, state.LaneMoveNotSetBack: decide.LaneStayNotSetBack}[l.Phase], true
	}
	if _, seen := m.rec.Seen[r.hash]; !seen {
		return decide.LaneStayNotSeen, true
	}
	wait := t.loop.Errors.WaitIfResetWithin.Duration
	if decide.LaneParkedPastRetry(p, t.loop.Provider, t.now, wait) == "" && decide.LaneModelKept(p) == "" {
		if to, free := w.up(); free {
			return w.start(to)
		}
	}
	to, why := laneTarget{}, decide.LaneStaysAtLimit(p, t.loop.Provider, t.now, wait)
	if why == "" && m.limits(t).All {
		why = decide.LaneStayAccountLimit
	}
	if why == "" {
		to, why = w.down()
	}
	if why != "" {
		to, why = w.here(why)
	}
	if why != "" {
		return why, true
	}
	return w.start(to)
}

const laneMayBeTold = "it is not known whether a lane that stopped at a usage limit was told to continue; it is left alone"

type laneTarget struct {
	step, model, ceiling string
	up                   bool
	resetsAt             time.Time
}

func (w *laneMoving) up() (laneTarget, bool) {
	l, o := w.move, w.seen.Options
	if !l.MayReturn(w.t.now) || l.On != o.Model || !sameLaneOptions(o, w.shown()) {
		return laneTarget{}, false
	}
	at, _ := w.m.wayBack(w.t, l)
	if at < 0 || l.Back[at].Model == o.Model {
		return laneTarget{}, false
	}
	b := l.Back[at]
	return laneTarget{step: b.Step, model: b.Model, ceiling: b.Effort, up: true, resetsAt: w.seen.Facts.ResetsAt}, true
}

func (w *laneMoving) tried(id string) bool { return !w.move.Tried[id].IsZero() }

func (w *laneMoving) down() (laneTarget, decide.LaneStay) {
	o := w.seen.Options
	if !state.PlainModelName(o.Model) {
		return laneTarget{}, decide.LaneStayModelUnread
	}
	step, why := decide.NextLaneStep(w.m.readySteps(w.t), o.Model, w.m.limits(w.t), w.tried)
	if why == "" && !w.move.CanTry() {
		why = decide.LaneStayTried
	}
	return laneTarget{step: step.ID, model: step.Model, ceiling: decide.LaneEffort(o.Reasoning, step.Effort), resetsAt: w.seen.Facts.ResetsAt}, why
}

func (w *laneMoving) here(why decide.LaneStay) (laneTarget, decide.LaneStay) {
	switch why {
	case decide.LaneStayResetPassed, decide.LaneStayAccountLimit, decide.LaneStayLastStep, decide.LaneStayStepsNotReady, decide.LaneStayTried:
	default:
		return laneTarget{}, why
	}
	p, l := w.seen, w.move
	if p.Facts.Queued != 0 || decide.LaneModelKept(p) != "" || !state.PlainModelName(p.Options.Model) {
		return laneTarget{}, why
	}
	if l.Here() && l.Turn.SameTurn(p.Failure.Turn) && l.Undos >= effortTries {
		return laneTarget{}, decide.LaneStayNotTold
	}
	step, stays := w.goesOn()
	if stays != "" {
		if why == decide.LaneStayResetPassed {
			why = stays
		}
		return laneTarget{}, why
	}
	o, f := p.Options, p.Failure
	return laneTarget{step: step, model: o.Model, ceiling: o.Reasoning, resetsAt: decide.LaneLimitReset(p.Facts.ResetsAt, f.At)}, ""
}

func (w *laneMoving) goesOn() (string, decide.LaneStay) {
	t, m, p := w.t, w.m, w.seen
	model := p.Options.Model
	on := m.step(func(s decide.LaneStep) bool { return decide.SameModel(s.Model, model) })
	switch _, why := decide.NextLaneStep(m.readySteps(t), model, m.limits(t), w.tried); why {
	case "":
		return "", decide.LaneStayResetPassed
	case decide.LaneStayNotListed:
		return "", why
	}
	b := state.LaneBack{Model: model, At: p.Failure.At, ResetsAt: decide.LaneLimitReset(p.Facts.ResetsAt, p.Failure.At)}
	way := decide.LaneWayBack{At: b.At, ResetsAt: b.ResetsAt, WorkedAt: m.stepWorkedAt(t, on.ID), GoesBack: true, Listed: on.Usable, Limited: on.Usable && m.stillLimited(t, on, b)}
	return on.ID, decide.LaneGoesOn(way, t.returnPolicy(), w.move.Return.Today(t.now), t.now)
}

func (m *laneMoves) readySteps(t *tick) []decide.LaneStep {
	steps := slices.Clone(m.steps)
	for i := range steps {
		steps[i].Ready = steps[i].Ready && state.PlainModelName(steps[i].Model) && !m.limited(steps[i].Model, t.now, t.returnPolicy().RetryEvery)
	}
	return steps
}

func (w *laneMoving) start(to laneTarget) (decide.LaneStay, bool) {
	t, m, old, o := w.t, w.m, w.move, w.seen.Options
	again := old.Phase == state.LaneMoveFailed && old.Turn.SameTurn(w.seen.Failure.Turn) && state.SendReserved(t.loop.StateDir, old.Seq, t.savedSends)
	if !again && m.rec.DayMoves >= t.loop.BB.LanesPerEpisode() {
		return decide.LaneStayDayCap, true
	}
	if !t.lanesStillAllowed() {
		m.note.Waiting = "control"
		return "", false
	}
	seq, at := old.Seq, old.At
	if !again {
		at = t.now
		if seq = t.laneCharges[w.hash]; seq <= old.Seq || !state.SendReserved(t.loop.StateDir, seq, t.savedSends) {
			if !t.lanesMaySend() {
				return decide.LaneStaySendAllowance, false
			}
			var err error
			if seq, err = t.reserveSend(state.LaneMoveAction, t.res.Target, w.hash); err != nil {
				return decide.LaneStaySendAllowance, false
			}
		}
		if m.rec.DayStart.IsZero() {
			m.rec.DayStart = t.now
		}
		m.rec.DayMoves++
	}
	tried := maps.Clone(old.Tried)
	if tried == nil {
		tried = map[string]time.Time{}
	}
	here, back := to.model == o.Model, old.Return.Kept()
	switch {
	case to.up:
		back.Tries, back.LookedAt = old.Return.Tries+1, t.now
	case !here:
		tried[to.step] = t.now
	}
	releases, undos := 0, 0
	if old.Turn.SameTurn(w.seen.Failure.Turn) {
		releases = old.Releases
		if here && old.Here() {
			undos = old.Undos
		}
	}
	w.move = state.LaneMove{Phase: state.LaneMoveChanging, Released: w.seen.Released, Releases: releases, Undos: undos, Back: old.Back, Return: back, Turn: w.seen.Failure.Turn, Seq: seq, Step: to.step, Up: to.up, From: o.Model, To: to.model, On: old.On, Was: old.Was,
		Provider: o.Provider, Effort: o.Reasoning, Ceiling: to.ceiling, Permission: o.Permission, Shown: shownNow(o),
		At: at, ResetsAt: to.resetsAt, Tried: tried, LookedAt: t.now}
	if old.On != "" && old.On != o.Model {
		w.move.On, w.move.Was, w.move.Back = "", "", nil
	}
	if !w.save() {
		return "", false
	}
	if here {
		return w.tell()
	}
	return w.pastRetry()
}

func (w *laneMoving) pastRetry() (decide.LaneStay, bool) {
	t, l := w.t, &w.move
	if w.seen.Facts.Queued == 0 {
		return w.change()
	}
	if l.Releases >= effortTries {
		return w.retryKept(decide.LaneStayOwnRetry)
	}
	if g := w.check(); g != laneSame {
		return w.stopped(g)
	}
	if w.seen.Facts.Queued == 0 {
		return w.change()
	}
	if l.Released, l.Releases, l.Left = true, l.Releases+1, ""; !w.save() {
		return "", false
	}
	own := adapter.OwnRetry{Owner: decide.RetryOwn, ID: w.seen.Retry.ID, SendAt: w.seen.Retry.SendAt, Queued: 1}
	kept, after := cancelReadRetry(w.ctx, t.left,
		func(ctx context.Context) (bool, error) { return w.m.mover.CancelLaneOwnRetry(ctx, w.id, own) },
		func(context.Context) decide.ThreadOptions {
			if !w.look() {
				return decide.ThreadOptions{}
			}
			return w.seen.Options
		})
	if kept == "" {
		return w.change()
	}
	t.warn("a lane at a limit was not moved: %s", kept)
	why := decide.LaneStayOwnRetry
	switch after {
	case decide.RetryTurnRunning:
		l.Released, why = false, decide.LaneStayBusy
	case decide.RetryMessageWaiting:
		l.Released, why = false, decide.LaneStayQueued
	case decide.RetryNotCancelled:
		l.Released = false
	}
	return w.retryKept(why)
}

func (w *laneMoving) retryKept(why decide.LaneStay) (decide.LaneStay, bool) {
	w.move.Phase = state.LaneMoveFailed
	w.forgetStep()
	w.keep()
	return why, true
}

func (w *laneMoving) forgetStep() {
	if !w.move.Up {
		delete(w.move.Tried, w.move.Step)
	}
}

func (w *laneMoving) untouched() bool {
	return w.move.Phase == state.LaneMoveChanging && w.move.Asked == "" && !w.move.Here()
}

func shownNow(o decide.ThreadOptions) state.LaneOptions {
	return state.LaneOptions{Model: o.Model, Effort: o.Reasoning}
}

func (w *laneMoving) resume() (decide.LaneStay, bool) {
	switch w.guard(w.seen, w.expected()) {
	case laneHeld:
		return w.stopped(laneHeld)
	case laneUnread:
		return decide.LaneStayUnread, true
	case laneChanged:
		return w.leave()
	}
	if !w.accept() {
		return "", false
	}
	l := w.move
	if l.Phase == state.LaneMoveUndoing || !w.stillWanted() {
		return w.undo()
	}
	if l.Shown.Model == l.To && !decide.EffortRaised(l.Ceiling, l.Shown.Effort) {
		return w.tell()
	}
	if w.untouched() {
		return w.pastRetry()
	}
	return w.change()
}

func (w *laneMoving) accept() bool {
	w.move.Shown, w.move.Updating = shownNow(w.seen.Options), false
	return w.save()
}

func (w *laneMoving) stillWanted() bool {
	t, l := w.t, w.move
	if !state.SendReserved(t.loop.StateDir, l.Seq, t.savedSends) {
		return false
	}
	switch {
	case l.Here():
		_, why := w.goesOn()
		return why == ""
	case l.Up:
		at, _ := decide.ChooseLaneReturn(w.m.waysBack(t, l), t.returnPolicy(), l.Return.Today(t.now), t.now)
		return at >= 0 && l.Back[at].Model == l.To && !decide.EffortRaised(l.Back[at].Effort, firstEffort(l.Asked, l.Ceiling))
	}
	if decide.LaneLimitPasses(w.seen.Facts, t.now, t.loop.Errors.WaitIfResetWithin.Duration) != "" {
		return false
	}
	s, stands := decide.LaneStepStands(w.m.readySteps(t), l.From, l.Step, w.m.limits(t))
	return stands && s.Model == l.To && !decide.EffortRaised(decide.LaneEffort(l.Effort, s.Effort), firstEffort(l.Asked, l.Ceiling))
}

func firstEffort(asked, ceiling string) string {
	if asked != "" {
		return asked
	}
	return ceiling
}

func (w *laneMoving) options(o state.LaneOptions) decide.ThreadOptions {
	return decide.ThreadOptions{Provider: w.move.Provider, Model: o.Model, Reasoning: o.Effort, Permission: w.move.Permission}
}

func (w *laneMoving) from() decide.ThreadOptions {
	return w.options(state.LaneOptions{Model: w.move.From, Effort: w.move.Effort})
}

func (w *laneMoving) shown() decide.ThreadOptions { return w.options(w.move.Shown) }

func (w *laneMoving) expected() []decide.ThreadOptions {
	switch l := w.move; {
	case !l.Updating:
		return []decide.ThreadOptions{w.shown()}
	case l.Phase == state.LaneMoveUndoing:
		return []decide.ThreadOptions{w.shown(), w.from()}
	default:
		return []decide.ThreadOptions{w.shown(), w.options(state.LaneOptions{Model: l.To, Effort: l.Asked})}
	}
}

func sameLaneOptions(a, b decide.ThreadOptions) bool {
	return a.Provider == b.Provider && a.Model == b.Model && a.Reasoning == b.Reasoning && a.Permission == b.Permission
}

func (w *laneMoving) guard(p decide.ParkedLane, as []decide.ThreadOptions) laneGuard {
	t := w.t
	stays := decide.LaneParked(p, t.loop.Provider)
	if w.untouched() {
		stays = decide.LaneParkedPastRetry(p, t.loop.Provider, t.now, t.loop.Errors.WaitIfResetWithin.Duration)
	}
	switch stays {
	case "":
	case decide.LaneStayUnread:
		return laneUnread
	default:
		return laneChanged
	}
	if p.Failure.Turn != w.move.Turn || t.st.Replaced(w.id) || !slices.ContainsFunc(as, func(o decide.ThreadOptions) bool { return sameLaneOptions(o, p.Options) }) {
		return laneChanged
	}
	switch other, unknown := t.otherLoopLane(w.id); {
	case other:
		return laneChanged
	case unknown:
		return laneUnread
	}
	if !t.lanesStillAllowed() {
		return laneHeld
	}
	return laneSame
}

func (w *laneMoving) check() laneGuard {
	w.seen = w.m.mover.LaneNow(w.ctx, w.id, w.seen)
	return w.guard(w.seen, []decide.ThreadOptions{w.shown()})
}

func (w *laneMoving) look() bool {
	p, err := w.m.mover.ParkedLane(w.ctx, w.id)
	if err != nil {
		p = decide.ParkedLane{}
	}
	p.Released = w.move.Released && p.Failure.Turn.SameTurn(w.move.Turn)
	w.seen = p
	w.m.fold(w.t, w.hash, p)
	return err == nil && p.Options.Read && p.Options.OptionsKnown
}

func (w *laneMoving) leftOn() {
	w.move.Left = ""
	if o := w.seen.Options; o.Read && o.OptionsKnown && state.PlainModelName(o.Model) {
		w.move.Left = o.Model
	}
	w.keep()
}

func (w *laneMoving) stopped(g laneGuard) (decide.LaneStay, bool) {
	if g != laneChanged {
		w.leftOn()
	}
	switch g {
	case laneHeld:
		w.m.note.Waiting = "control"
		return "", false
	case laneUnread:
		w.t.warn("a lane could not be read while its model was being changed; nothing more is changed there until a check can read it")
		return decide.LaneStayUnread, true
	}
	return w.leave()
}

func (w *laneMoving) change() (decide.LaneStay, bool) {
	l := &w.move
	for i, level := range decide.EffortsDownFrom(l.Ceiling) {
		if i == effortTries || i > 0 && !w.stillWanted() {
			break
		}
		if g := w.check(); g != laneSame {
			return w.stopped(g)
		}
		if l.Asked, l.Updating, l.Left = level, true, ""; !w.save() {
			return "", false
		}
		_ = w.session.SetModel(w.ctx, l.To, level)
		if !w.look() {
			return w.stopped(laneUnread)
		}
		now := w.seen.Options
		if now.Provider != l.Provider || now.Permission != l.Permission || now.Reasoning == "" || now.Model != l.To && !sameLaneOptions(now, w.shown()) {
			return w.stopped(w.guard(w.seen, []decide.ThreadOptions{w.shown()}))
		}
		if !w.accept() {
			return "", false
		}
		if now.Model == l.To && !decide.EffortRaised(l.Ceiling, now.Reasoning) {
			l.Asked = now.Reasoning
			return w.tell()
		}
	}
	return w.undo()
}

func (w *laneMoving) tell() (decide.LaneStay, bool) {
	t, l := w.t, &w.move
	if !w.stillWanted() {
		return w.undo()
	}
	if g := w.check(); g != laneSame {
		return w.stopped(g)
	}
	l.Phase, l.Left = state.LaneMoveSending, ""
	if !w.save() {
		return "", false
	}
	err := w.session.Send(w.ctx, prompt.LaneContinue, adapter.ModeAuto)
	switch {
	case err == nil:
		switch {
		case l.Here():
			w.m.note.GoesOn++
		case l.Up:
			w.m.note.Back++
		default:
			w.m.note.Moved++
		}
		w.move = l.Landed(state.LaneMoveMoved, t.now)
		w.keep()
		t.laneMoved(w.id)
		return "", true
	case errors.As(err, new(adapter.ErrNotStarted)):
		if l.Here() {
			l.Undos++
		}
		if !w.look() {
			l.Phase = state.LaneMoveUndoing
			w.keep()
			return w.stopped(laneUnread)
		}
		return w.undo()
	}
	w.move = l.Landed(state.LaneMoveUnknown, t.now)
	w.keep()
	w.m.note.Unknown++
	t.warn(laneMayBeTold)
	return decide.LaneStayUnknown, true
}

func (w *laneMoving) undo() (decide.LaneStay, bool) {
	l := &w.move
	l.Phase, l.Left = state.LaneMoveUndoing, ""
	if !sameLaneOptions(w.shown(), w.from()) {
		if l.Undos >= effortTries {
			return w.leave()
		}
		if g := w.check(); g != laneSame {
			return w.stopped(g)
		}
		if l.Undos, l.Updating = l.Undos+1, true; !w.save() {
			return "", false
		}
		_ = w.session.SetModel(w.ctx, l.From, l.Effort)
		if !w.look() {
			return w.stopped(laneUnread)
		}
		if !sameLaneOptions(w.seen.Options, w.from()) {
			return w.leave()
		}
		l.Shown = shownNow(w.seen.Options)
	}
	l.Phase, l.Updating = state.LaneMoveFailed, false
	w.keep()
	w.m.note.Failed++
	if l.Here() {
		w.t.warn("a lane whose usage limit has passed was not told to continue; nothing else was changed on it")
	} else {
		w.t.warn("a lane at a limit was not moved to step %s; it has its own model again and was told nothing", l.Step)
	}
	return "", true
}

func (w *laneMoving) leave() (decide.LaneStay, bool) {
	if w.move.Here() {
		w.move.Phase, w.move.Updating, w.move.Left = state.LaneMoveFailed, false, ""
		w.keep()
		if why := decide.LaneParked(w.seen, w.t.loop.Provider); why != "" {
			return why, true
		}
		return decide.LaneStayBusy, true
	}
	ours := slices.ContainsFunc(w.expected(), func(o decide.ThreadOptions) bool { return sameLaneOptions(o, w.from()) })
	if ours && w.seen.Options.Read && sameLaneOptions(w.seen.Options, w.from()) {
		if w.untouched() {
			w.forgetStep()
		}
		w.move.Phase, w.move.Shown, w.move.Updating, w.move.Left = state.LaneMoveFailed, shownNow(w.from()), false, ""
		w.keep()
		w.m.note.Failed++
		return decide.LaneStayBusy, true
	}
	w.move.Phase, w.move.On, w.move.Was, w.move.Back, w.move.Updating = state.LaneMoveNotSetBack, "", "", nil, false
	w.leftOn()
	w.m.note.Failed++
	w.t.warn("something else changed on a lane while its model was being changed; it is left as it is and not told to continue")
	return decide.LaneStayNotSetBack, true
}

func (w *laneMoving) keep() { w.m.rec.Lanes[w.hash] = w.move }

func (w *laneMoving) save() bool {
	w.keep()
	return w.t.saveLaneMoves()
}

func (t *tick) laneMoved(id string) {
	if k, ok := t.childHashes([]string{id}); ok {
		if t.lanesMoved == nil {
			t.lanesMoved = map[string]bool{}
		}
		t.lanesMoved[k[0]] = true
	}
	t.limitedLanes = slices.DeleteFunc(t.limitedLanes, func(l laneAtLimit) bool { return l.id == id })
	t.countLimitedLanes()
}

func (t *tick) noteLimitedLane(id string, f decide.LaneFacts) {
	if at := slices.IndexFunc(t.limitedLanes, func(l laneAtLimit) bool { return l.id == id }); at >= 0 {
		t.limitedLanes[at].facts = f
	} else {
		t.limitedLanes = append(t.limitedLanes, laneAtLimit{id, f})
	}
	t.countLimitedLanes()
}

func (t *tick) countLimitedLanes() {
	t.lanesAtLimit, t.lanesLimitUntil, t.lanesLimitWindow = 0, time.Time{}, decide.LimitWindow{}
	for _, l := range t.limitedLanes {
		t.noteLaneLimit(l.facts)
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
	return t.lanesBackText(m, told)
}

func (t *tick) lanesMovedSent(told []string, err error) {
	if err != nil || len(told) == 0 {
		return
	}
	for _, h := range told {
		l := t.laneMoves.rec.Lanes[h]
		l.Told, l.Return.Told = l.Phase == state.LaneMoveMoved || l.Phase == state.LaneMoveContinued, l.Phase == state.LaneMoveReturned
		t.laneMoves.rec.Lanes[h] = l
	}
	if err := state.SaveLaneMoves(t.loop.StateDir, t.laneMoves.rec); err != nil {
		t.warn("that the coordinator was told about lane moves could not be saved, so it may be told again: %v", err)
	}
}
