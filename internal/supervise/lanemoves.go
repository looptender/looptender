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
}

type laneMoves struct {
	rec   *state.LaneMoves
	mover adapter.LaneMover
	steps []decide.LaneStep
	note  *LaneMovesNote
	spent decide.SpentModels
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

func (t *tick) laneSteps(fb *config.Fallbacks, target string, obs decide.Observation, summary health.Summary) (steps []decide.LaneStep, limits decide.SpentModels) {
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
		limits = limits.With([]decide.BlockedLimit{{Window: u.Window, ResetsAt: u.ResetsAt}}, t.now)
	}
	steps = []decide.LaneStep{{ID: state.Primary, Model: first.BB.Model, Effort: first.BB.Reasoning, Group: first.Group}}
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
		steps = append(steps, decide.LaneStep{ID: c.ID, Model: c.BB.Model, Effort: c.BB.Reasoning, Group: c.Group, MovesLanes: moves, Ready: ready})
	}
	return steps, limits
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
	if len(ids) == 0 || t.admission.Defer || !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) {
		return
	}
	m.steps, m.spent = t.laneSteps(configured, t.res.Target, obs, summary)
	m.spent = m.spent.With(mover.SessionLimits(), t.now)
	due := make([]string, 0, len(ids))
	unread := func(l state.LaneMove) bool { return l.Stays == decide.LaneStayUnread }
	for h := range ids {
		l := rec.Lanes[h]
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
	due = due[:min(len(due), t.loop.BB.LanesPerCheck())]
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
			break
		}
	}
	if m.note.Moved+m.note.Failed+m.note.Unknown+len(m.note.Stays) > 0 || m.note.Waiting != "" {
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
			l.Phase, l.On, l.Was = state.LaneMoveUnknown, l.To, l.From
			t.warn("a lane was given another model, and it is not known whether it was told to continue; it is left alone")
		}
		if !failed && listed[h] {
			l.Stays = ""
			if l.Unsettled() && working[h] {
				l.Phase, l.On, l.Was, l.Left, l.Updating = state.LaneMoveNotSetBack, "", "", "", false
				t.warn("a lane started working while its model was being changed; it is left as it is")
			}
			if well[h] && l.ForPerson() && l.WorkedAt.IsZero() {
				l.WorkedAt = t.now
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
		case state.LaneMoveMoved:
			return decide.LaneStayMoved, true
		case state.LaneMoveUnknown:
			return decide.LaneStayUnknown, true
		case state.LaneMoveNotSetBack:
			return decide.LaneStayNotSetBack, true
		}
	} else if held := l.Phase == state.LaneMoveMoved || l.Phase == state.LaneMoveUnknown || l.Phase == state.LaneMoveNotSetBack; held && !p.Failure.Turn.Known() {
		if why := decide.LaneParked(p, t.loop.Provider); why != "" && why != decide.LaneStayTurnUnread {
			return why, true
		}
		return map[state.LaneMovePhase]decide.LaneStay{state.LaneMoveMoved: decide.LaneStayMoved, state.LaneMoveUnknown: decide.LaneStayUnknown, state.LaneMoveNotSetBack: decide.LaneStayNotSetBack}[l.Phase], true
	}
	if _, seen := m.rec.Seen[r.hash]; !seen {
		return decide.LaneStayNotSeen, true
	}
	if why := decide.LaneStaysAtLimit(p, t.loop.Provider, t.now, t.loop.Errors.WaitIfResetWithin.Duration); why != "" {
		return why, true
	}
	if m.limits(t).All {
		return decide.LaneStayAccountLimit, true
	}
	return w.start()
}

func (m *laneMoves) readySteps(t *tick) []decide.LaneStep {
	steps := slices.Clone(m.steps)
	for i := range steps {
		steps[i].Ready = steps[i].Ready && state.PlainModelName(steps[i].Model) && !m.limited(steps[i].Model, t.now, t.returnPolicy().RetryEvery)
	}
	return steps
}

func (w *laneMoving) start() (decide.LaneStay, bool) {
	t, m, old, o := w.t, w.m, w.move, w.seen.Options
	if !state.PlainModelName(o.Model) {
		return decide.LaneStayModelUnread, true
	}
	step, why := decide.NextLaneStep(m.readySteps(t), o.Model, m.limits(t), func(id string) bool { return !old.Tried[id].IsZero() })
	if why != "" {
		return why, true
	}
	if !old.CanTry() {
		return decide.LaneStayTried, true
	}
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
	tried[step.ID] = t.now
	w.move = state.LaneMove{Phase: state.LaneMoveChanging, Turn: w.seen.Failure.Turn, Seq: seq, Step: step.ID, From: o.Model, To: step.Model, On: old.On, Was: old.Was,
		Provider: o.Provider, Effort: o.Reasoning, Ceiling: decide.LaneEffort(o.Reasoning, step.Effort), Permission: o.Permission, Shown: shownNow(o),
		At: at, ResetsAt: w.seen.Facts.ResetsAt, Tried: tried, LookedAt: t.now}
	if old.On != "" && old.On != o.Model {
		w.move.On, w.move.Was = "", ""
	}
	if !w.save() {
		return "", false
	}
	return w.change()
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
	return w.change()
}

func (w *laneMoving) accept() bool {
	w.move.Shown, w.move.Updating = shownNow(w.seen.Options), false
	return w.save()
}

func (w *laneMoving) stillWanted() bool {
	t, l := w.t, w.move
	if !state.SendReserved(t.loop.StateDir, l.Seq, t.savedSends) || decide.LaneLimitPasses(w.seen.Facts, t.now, t.loop.Errors.WaitIfResetWithin.Duration) != "" {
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
	switch decide.LaneParked(p, t.loop.Provider) {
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
		l.Phase, l.Told, l.On, l.Was = state.LaneMoveMoved, false, l.To, l.From
		w.keep()
		w.m.note.Moved++
		t.laneMoved(w.id)
		return "", true
	case errors.As(err, new(adapter.ErrNotStarted)):
		if !w.look() {
			l.Phase = state.LaneMoveUndoing
			w.keep()
			return w.stopped(laneUnread)
		}
		return w.undo()
	}
	l.Phase, l.On, l.Was = state.LaneMoveUnknown, l.To, l.From
	w.keep()
	w.m.note.Unknown++
	t.warn("a lane was given another model, and it is not known whether it was told to continue; it is left alone")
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
	w.t.warn("a lane at a limit was not moved to step %s; it has its own model again and was told nothing", l.Step)
	return "", true
}

func (w *laneMoving) leave() (decide.LaneStay, bool) {
	ours := slices.ContainsFunc(w.expected(), func(o decide.ThreadOptions) bool { return sameLaneOptions(o, w.from()) })
	if ours && w.seen.Options.Read && sameLaneOptions(w.seen.Options, w.from()) {
		w.move.Phase, w.move.Shown, w.move.Updating, w.move.Left = state.LaneMoveFailed, shownNow(w.from()), false, ""
		w.keep()
		w.m.note.Failed++
		return decide.LaneStayBusy, true
	}
	w.move.Phase, w.move.On, w.move.Was, w.move.Updating = state.LaneMoveNotSetBack, "", "", false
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
