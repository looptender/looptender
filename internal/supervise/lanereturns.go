package supervise

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func (m *laneMoves) returning(listed map[string]string, on bool, now time.Time) (open, wayBack []string) {
	for h := range listed {
		switch l := m.rec.Lanes[h]; {
		case l.Return.Open:
			open = append(open, h)
		case on && l.MayReturn(now):
			wayBack = append(wayBack, h)
		}
	}
	m.longestUnread(open)
	m.longestUnread(wayBack)
	return open, wayBack
}

func (m *laneMoves) longestUnread(hashes []string) {
	sort.Slice(hashes, func(i, j int) bool {
		x, y := m.rec.Lanes[hashes[i]].Return.LookedAt, m.rec.Lanes[hashes[j]].Return.LookedAt
		if !x.Equal(y) {
			return x.Before(y)
		}
		return hashes[i] < hashes[j]
	})
}

func (m *laneMoves) step(is func(decide.LaneStep) bool) decide.LaneStep {
	if at := slices.IndexFunc(m.steps, is); at >= 0 {
		return m.steps[at]
	}
	return decide.LaneStep{}
}

func (m *laneMoves) wayBack(t *tick, l state.LaneMove) (int, decide.LaneStay) {
	if l.Return.Tries >= effortTries {
		return -1, decide.LaneStayNotTaken
	}
	return decide.ChooseLaneReturn(m.waysBack(t, l), t.returnPolicy(), l.Return.Today(t.now), t.now)
}

func (m *laneMoves) waysBack(t *tick, l state.LaneMove) []decide.LaneWayBack {
	ways := make([]decide.LaneWayBack, len(l.Back))
	for i, b := range l.Back {
		to := m.step(func(s decide.LaneStep) bool { return decide.SameModel(s.Model, b.Model) })
		ways[i] = decide.LaneWayBack{At: b.At, ResetsAt: b.ResetsAt, WorkedAt: m.stepWorkedAt(t, to.ID),
			GoesBack: m.step(func(s decide.LaneStep) bool { return s.ID == b.Step }).GoesBack,
			Listed:   to.Usable, Limited: to.Usable && m.stillLimited(t, to, b)}
	}
	return ways
}

func (m *laneMoves) stillLimited(t *tick, to decide.LaneStep, b state.LaneBack) bool {
	retry := t.returnPolicy().RetryEvery
	if to.Spent || !t.stepRested(to.ID) || m.limited(b.Model, t.now, retry) || len(m.rec.LoginLimits(t.loop.Provider, t.now, retry)) > 0 ||
		decide.FreshLimits(m.blocked, retry, t.now).Covers(b.Model) {
		return true
	}
	since := b.At
	if b.ResetsAt.After(since) {
		since = b.ResetsAt
	}
	if t.reg != nil {
		if e := t.reg.Candidates[to.ID]; e != nil && e.Last != nil && !e.Last.OK && e.Last.At.After(since) {
			return true
		}
	}
	return t.res.Target == to.ID && m.obs.State == decide.Error
}

func (m *laneMoves) stepWorkedAt(t *tick, id string) time.Time {
	var at time.Time
	if t.reg != nil {
		if e := t.reg.Candidates[id]; e != nil && e.Last != nil && e.Last.OK {
			at = e.Last.At
		}
	}
	if own := m.mover.SessionWorkedAt(); t.res.Target == id && own.After(at) && own.After(t.st.LastHandoffAt) && !own.After(t.now) {
		at = own
	}
	return at
}

func (t *tick) readyToReturn(m *laneMoves, hashes []string, idle map[string]string) []string {
	if len(hashes) == 0 {
		return nil
	}
	var ready []string
	for _, h := range hashes {
		l := m.rec.Lanes[h]
		if !l.MayReturn(t.now) {
			continue
		}
		if l.Return.Tries >= effortTries && t.now.Sub(l.Return.LookedAt) >= state.LaneTriedStepsFor {
			l.Return.Tries = 0
		}
		at, why := m.wayBack(t, l)
		switch {
		case at < 0:
			l.Return.Stays = why
		case idle[h] == "":
			l.Return.Stays = decide.LaneStayNotIdle
		case l.Return.LookedAt.IsZero() || t.now.Sub(l.Return.LookedAt) >= t.loop.Errors.Backoff.Duration:
			ready = append(ready, h)
		}
		m.rec.Lanes[h] = l
	}
	if !t.saveLaneMoves() {
		return nil
	}
	return ready
}

func (t *tick) returnLanes(m *laneMoves, hashes []string, listed map[string]string, room *int) bool {
	for _, h := range hashes {
		switch {
		case *room <= 0:
			return true
		case t.left() < laneMoveMargin:
			m.note.Waiting = "time"
			return false
		case !t.lanesStillAllowed():
			m.note.Waiting = "control"
			return false
		}
		*room--
		t.returnLane(m, h, listed[h])
		if !t.saveLaneMoves() {
			return false
		}
	}
	return true
}

type laneReturning struct{ *laneMoving }

func (t *tick) returnLane(m *laneMoves, hash, id string) {
	ctx, cancel := context.WithTimeout(t.ctx, min(laneTimeout, t.left()))
	defer cancel()
	w := laneReturning{&laneMoving{t: t, m: m, hash: hash, id: id, ctx: ctx, move: m.rec.Lanes[hash]}}
	w.move.Return.LookedAt = t.now
	session, ok := m.mover.LaneSession(id)
	if w.session = session; !ok || !w.look() {
		w.wait(decide.LaneStayUnread)
		return
	}
	if w.move.Return.Open {
		switch w.settle() {
		case laneReturnDone:
			return
		case laneReturnRaised:
			if w.move.Return.Undoing || w.move.Return.Tries >= effortTries {
				w.stepBack()
				return
			}
			w.move.Return.Tries++
			w.change()
			return
		}
	}
	w.begin()
}

func (w laneReturning) begin() {
	at, why := w.m.wayBack(w.t, w.move)
	if at < 0 {
		w.wait(why)
		return
	}
	if why, held := w.may(); held || why != "" {
		w.halt(why)
		return
	}
	to, r := w.move.Back[at], &w.move.Return
	r.Open, r.Model, r.Effort, r.Before, r.Tries, r.Stays = true, to.Model, to.Effort, w.move.Shown, r.Tries+1, ""
	w.change()
}

func (w laneReturning) may() (why decide.LaneStay, held bool) {
	t := w.t
	if why := decide.LaneIdle(w.seen, t.loop.Provider); why != "" {
		return why, false
	}
	if !sameLaneOptions(w.seen.Options, w.shown()) {
		return decide.LaneStayPersonChose, false
	}
	if t.st.Replaced(w.id) {
		return decide.LaneStayReplaced, false
	}
	if other, unknown := t.otherLoopLane(w.id); other || unknown {
		return decide.LaneStayOtherLoop, false
	}
	return "", !t.lanesStillAllowed()
}

func (w laneReturning) wait(why decide.LaneStay) {
	w.move.Return.Stays = why
	w.keep()
}

func (w laneReturning) halt(why decide.LaneStay) {
	switch why {
	case "":
		w.m.note.Waiting = "control"
		w.keep()
	case decide.LaneStayPersonChose:
		w.leaveToPerson(why)
	default:
		w.wait(why)
	}
}

func (w laneReturning) leaveToPerson(why decide.LaneStay) {
	w.move = w.move.LeftToPerson(why)
	w.keep()
}

func (w laneReturning) now() bool {
	w.seen = w.m.mover.LaneNow(w.ctx, w.id, w.seen)
	if why, held := w.may(); held || why != "" {
		w.halt(why)
		return false
	}
	return true
}

type laneReturnState int

const (
	laneReturnDone laneReturnState = iota
	laneReturnRaised
	laneReturnUnchanged
)

func (w laneReturning) settle() laneReturnState {
	now, r := w.seen.Options, &w.move.Return
	before := w.options(r.Before)
	same := now.Provider == w.move.Provider && now.Permission == w.move.Permission
	onModel := same && now.Model == r.Model && now.Reasoning != ""
	switch {
	case onModel && !r.Undoing && (r.Updating || sameLaneOptions(now, w.shown())) && !decide.EffortRaised(r.Effort, now.Reasoning):
		w.move = w.move.CameBack(shownNow(now), w.t.now)
		w.keep()
		w.m.note.Back++
		return laneReturnDone
	case sameLaneOptions(now, before):
		w.move.Shown, w.move.Return = r.Before, w.closed()
		w.keep()
		return laneReturnUnchanged
	case onModel && decide.EffortRaised(r.Effort, now.Reasoning) && (r.Updating || sameLaneOptions(now, w.shown())):
		w.move.Shown, r.Updating = shownNow(now), false
		w.keep()
		return laneReturnRaised
	}
	w.leaveToPerson(decide.LaneStayPersonChose)
	return laneReturnDone
}

func (w laneReturning) closed() state.LaneReturn {
	r := w.move.Return
	if r.Undoing {
		r.Tries = max(r.Tries, effortTries)
	}
	r.Open, r.Updating, r.Undoing, r.Stays = false, false, false, decide.LaneStayNotTaken
	r.Model, r.Effort, r.Asked, r.Before = "", "", "", state.LaneOptions{}
	return r
}

func (w laneReturning) change() {
	r := &w.move.Return
	for i, level := range decide.EffortsDownFrom(r.Effort) {
		if i == effortTries {
			break
		}
		if !w.now() {
			return
		}
		if r.Asked, r.Updating = level, true; !w.save() {
			return
		}
		_ = w.session.SetModel(w.ctx, r.Model, level)
		if !w.look() {
			w.wait(decide.LaneStayUnread)
			return
		}
		if w.settle() != laneReturnRaised {
			return
		}
	}
	w.stepBack()
}

func (w laneReturning) stepBack() {
	r := &w.move.Return
	if r.Undoing && r.Tries > 2*effortTries {
		w.t.warn("a lane was put back on its earlier model at a higher effort than it had, and could not be changed again; look at it in BB")
		w.leaveToPerson(decide.LaneStayNotSetBack)
		return
	}
	if !w.now() {
		return
	}
	if r.Undoing, r.Updating, r.Tries = true, true, r.Tries+1; !w.save() {
		return
	}
	_ = w.session.SetModel(w.ctx, r.Before.Model, r.Before.Effort)
	if !w.look() {
		w.wait(decide.LaneStayUnread)
		return
	}
	w.settle()
}

func (t *tick) lanesBackText(m prompt.Message, told []string) (prompt.Message, []string) {
	type way struct {
		from, to string
		goesOn   bool
	}
	hashes := map[way][]string{}
	for h, l := range t.laneMoves.rec.Lanes {
		switch {
		case l.Phase == state.LaneMoveReturned && !l.Return.At.IsZero() && !l.Return.Told:
			k := way{l.Return.From, l.Return.To, l.Return.GoesOn}
			hashes[k] = append(hashes[k], h)
		case l.Phase == state.LaneMoveContinued && !l.Told:
			k := way{l.From, l.To, true}
			hashes[k] = append(hashes[k], h)
		}
	}
	ways := slices.SortedFunc(maps.Keys(hashes), func(a, b way) int {
		if n := strings.Compare(a.from+"\x00"+a.to, b.from+"\x00"+b.to); n != 0 || a.goesOn == b.goesOn {
			return n
		}
		if a.goesOn {
			return -1
		}
		return 1
	})
	for _, k := range ways[:min(len(ways), laneMoveNotices)] {
		if k.goesOn {
			m = prompt.WithLanesContinued(m, len(hashes[k]), k.from, k.to)
		} else {
			m = prompt.WithLanesBack(m, len(hashes[k]), k.from, k.to)
		}
		told = append(told, hashes[k]...)
	}
	return m, told
}
