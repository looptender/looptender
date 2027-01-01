package supervise

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	stopNoticeTime   = 20 * time.Second
	returnHeldReason = "the loop's controls changed while its lanes were moved for the return; no brief was sent"
)

type LaneNotifier interface {
	SetParentQuietly(ctx context.Context, child, parent string) error
	SetNotices(ctx context.Context, child, value string) error
	ReadChild(ctx context.Context, child string) (listed bb.ListedChild, gone bool, err error)
}

type laneQuiet struct {
	t         *tick
	threads   ChildMover
	notifier  LaneNotifier
	left      func() time.Duration
	candidate string
	from, to  string
	rows      map[string]bb.ListedChild
	fresh     map[string]bool
}

func laneTurnRunning(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active", "running", "starting", "pending", "stopping":
		return true
	}
	return false
}

func (t *tick) loadLaneNotices() {
	rec, err := state.LoadLaneNotices(t.loop.StateDir)
	if err != nil {
		t.noticesUnread = true
		t.warn("%v; no lane's notification setting is changed", err)
	}
	if rec == nil {
		rec = &state.LaneNotices{}
	}
	if rec.Lanes == nil {
		rec.Lanes = map[string]state.LaneNotice{}
	}
	t.notices = rec
}

func (t *tick) saveLaneNotices() bool {
	if t.noticesUnread || t.opts.DryRun {
		return false
	}
	if err := state.SaveLaneNotices(t.loop.StateDir, t.notices); err != nil {
		t.warn("%s could not be saved", state.LaneNoticesName)
		return false
	}
	return true
}

func (t *tick) laneCLI(candidate string) string {
	if t.fb != nil {
		if c, ok := t.fb.Find(candidate); ok && c.BB != nil && c.BB.CLI != "" {
			return c.BB.CLI
		}
	}
	if candidate == "" && t.loop.Agent.BB != nil && t.loop.Agent.BB.CLI != "" {
		return t.loop.Agent.BB.CLI
	}
	return config.DefaultBBCLI
}

func (t *tick) laneQuiet(threads ChildMover, candidate, from, to string, left func() time.Duration) *laneQuiet {
	notifier, _ := threads.(LaneNotifier)
	return &laneQuiet{t: t, threads: threads, notifier: notifier, left: left, candidate: candidate, from: from, to: to,
		rows: map[string]bb.ListedChild{}, fresh: map[string]bool{}}
}

func (t *tick) restoreLaneNotices(stopping bool) {
	if t.opts.DryRun || t.noticesUnread || len(t.notices.Lanes) == 0 {
		return
	}
	left := t.left
	if stopping {
		until := t.opts.Clock().Add(stopNoticeTime)
		left = func() time.Duration { return min(t.left(), until.Sub(t.opts.Clock())) }
	}
	candidates := map[string]bool{}
	for _, l := range t.notices.Lanes {
		candidates[l.Candidate] = true
	}
	for _, c := range slices.Sorted(maps.Keys(candidates)) {
		t.laneQuiet(t.opts.Threads(t.laneCLI(c)), c, "", "", left).restore()
	}
}

func (q *laneQuiet) see(children []bb.ListedChild) {
	for _, c := range children {
		q.rows[c.ID] = c
	}
}

func (q *laneQuiet) timeForMove() time.Duration {
	return 2*childMoveTime + 3*childListTime + time.Duration(len(q.fresh))*time.Second
}

func (q *laneQuiet) run(call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(q.t.ctx, childMoveTime)
	defer cancel()
	return call(ctx)
}

func (q *laneQuiet) setParent(child string) error {
	plain := func(loud bool) error {
		if loud {
			q.noteLoud()
		}
		return q.run(func(ctx context.Context) error { return q.threads.SetParent(ctx, child, q.to) })
	}
	t, setting := q.t, q.rows[child].Notices
	if t.noticesUnread {
		return plain(false)
	}
	if setting != state.LaneNoticesOn || q.notifier == nil {
		return plain(setting == "" || setting == state.LaneNoticesOn)
	}
	if !t.notices.HasRoom(child) {
		return plain(true)
	}
	earlier, had := t.notices.Lanes[child]
	t.notices.Lanes[child] = state.LaneNotice{Restore: state.LaneNoticesOn, From: q.from, To: q.to, Candidate: q.candidate,
		Working: laneTurnRunning(q.rows[child].Status) || earlier.Working, At: t.now}
	if !t.saveLaneNotices() {
		delete(t.notices.Lanes, child)
		if had {
			t.notices.Lanes[child] = earlier
		}
		return plain(true)
	}
	err := q.run(func(ctx context.Context) error { return q.notifier.SetParentQuietly(ctx, child, q.to) })
	if err == nil {
		q.fresh[child] = true
		return nil
	}
	t.warn("BB did not move a lane with its notifications held back (%v); its parent is changed without that", err)
	return plain(true)
}

func (q *laneQuiet) noteLoud() {
	n := q.t.notices
	n.Loud++
	n.LoudAt = q.t.now
	q.t.saveLaneNotices()
}

func (q *laneQuiet) look(lanes []string) map[string]bb.ListedChild {
	found := map[string]bb.ListedChild{}
	parents := map[string]bool{}
	for _, id := range lanes {
		parents[q.t.notices.Lanes[id].To] = true
	}
	for _, p := range slices.Sorted(maps.Keys(parents)) {
		if q.left() < childListTime {
			break
		}
		ctx, cancel := context.WithTimeout(q.t.ctx, childListTime)
		children, err := q.threads.ListChildren(ctx, p)
		cancel()
		if err != nil {
			continue
		}
		for _, c := range children {
			if slices.Contains(lanes, c.ID) {
				found[c.ID] = c
			}
		}
	}
	for _, id := range lanes {
		if _, ok := found[id]; ok || q.left() < childMoveTime {
			continue
		}
		_ = q.run(func(ctx context.Context) error {
			c, gone, err := q.notifier.ReadChild(ctx, id)
			switch {
			case gone:
				delete(q.t.notices.Lanes, id)
			case err == nil:
				found[id] = c
			}
			return err
		})
	}
	return found
}

func (q *laneQuiet) restore() {
	t := q.t
	if t.noticesUnread {
		return
	}
	var lanes []string
	for _, id := range slices.Sorted(maps.Keys(t.notices.Lanes)) {
		if t.notices.Lanes[id].Candidate == q.candidate {
			lanes = append(lanes, id)
		}
	}
	if len(lanes) == 0 || q.notifier == nil {
		return
	}
	var asked []string
	rows := q.look(lanes)
	for _, id := range lanes {
		row, ok := rows[id]
		switch {
		case !ok:
		case row.Notices == state.LaneNoticesOff:
			if q.left() < childMoveTime {
				continue
			}
			err := q.run(func(ctx context.Context) error { return q.notifier.SetNotices(ctx, id, state.LaneNoticesOn) })
			switch {
			case err == nil:
				asked = append(asked, id)
			case row.Archived:
				delete(t.notices.Lanes, id)
			}
		case row.Notices == state.LaneNoticesOn && q.fresh[id]:
			delete(t.notices.Lanes, id)
			t.notices.Loud++
			t.notices.LoudAt = t.now
		case row.Notices != "":
			q.settle(id, row)
		}
	}
	if len(asked) > 0 {
		rows = q.look(asked)
		for _, id := range asked {
			if row, ok := rows[id]; ok && row.Notices != state.LaneNoticesOff && row.Notices != "" {
				q.settle(id, row)
			}
		}
	}
	clear(q.fresh)
	t.saveLaneNotices()
	if n := len(t.notices.Lanes); n > 0 {
		t.warn("%d lane(s) still have their notifications turned off after a move; the next check turns them on again", n)
	}
}

func (q *laneQuiet) settle(id string, row bb.ListedChild) {
	if q.t.notices.Lanes[id].Working && !row.Archived && !laneTurnRunning(row.Status) {
		q.t.notices.NoteFinished(id)
	}
	delete(q.t.notices.Lanes, id)
}

func (t *tick) lanesFollowBack(from string) bool {
	if t.noticesUnread || t.fb == nil {
		return false
	}
	c, ok := t.fb.Find(from)
	if !ok {
		return false
	}
	_, follow := childrenFollow(c)
	return follow
}

func (t *tick) moveLanesAhead(from, fromThread, toThread string) bool {
	if t.opts.DryRun || fromThread == "" || toThread == "" || fromThread == toThread || !t.lanesFollowBack(from) {
		return false
	}
	t.notices.Ahead = &state.LanesAhead{From: fromThread, To: toThread, Candidate: from, At: t.now}
	t.notices.Loud, t.notices.LoudAt = 0, time.Time{}
	if !t.saveLaneNotices() {
		t.notices.Ahead = nil
		return false
	}
	t.carryUnfinishedMove(fromThread, toThread)
	before := t.st.ChildMove
	t.st.ChildMove = &state.ChildMove{From: fromThread, To: toThread, Candidate: from, At: t.now}
	if !t.saveChildMove() {
		t.st.ChildMove, t.notices.Ahead = before, nil
		t.saveLaneNotices()
		return false
	}
	t.runChildMove()
	return true
}

func (t *tick) carryUnfinishedMove(from, to string) {
	m := t.st.ChildMove
	if m == nil || m.Done || m.Left || m.Transfer != "" || m.Listed && len(m.Remaining) == 0 || m.From == from || m.From == to {
		return
	}
	if !t.notices.Carry(*m) || !t.saveLaneNotices() {
		t.warn("lanes of an earlier, unfinished move could not be recorded, so they stay with the conversation they were left in; look at them in BB")
		return
	}
	t.afterSave = append(t.afterSave, t.finishCarriedMoves)
}

func (t *tick) finishCarriedMoves() {
	active := t.activeThread()
	if t.opts.DryRun || t.noticesUnread || len(t.notices.Carried) == 0 || active == "" {
		return
	}
	for i := range t.notices.Carried {
		m := &t.notices.Carried[i]
		if m.From == active {
			m.Done = true
			continue
		}
		m.To = active
		threads := t.opts.Threads(t.laneCLI(m.Candidate))
		MoveChildren(t.ctx, threads, m, ChildMoveEnv{Left: t.left, Held: t.heldNow, Save: func() { t.saveLaneNotices() }, Warn: func(s string) { t.warn("%s", s) },
			quiet: t.laneQuiet(threads, m.Candidate, m.From, m.To, t.left)})
		if m.Failed > 0 {
			t.warn("%d lane(s) of an earlier move could not be moved and stay with the conversation they were left in; look at them in BB", m.Failed)
		}
	}
	t.notices.Carried = slices.DeleteFunc(t.notices.Carried, func(m state.ChildMove) bool { return m.Done })
	t.saveLaneNotices()
}

func (t *tick) bringLanesBack() {
	a, m := t.notices.Ahead, t.st.ChildMove
	if a == nil {
		return
	}
	back := false
	if m != nil && m.From == a.From && m.To == a.To {
		lanes := slices.Concat(m.MovedIDs, m.Remaining)
		t.st.ChildMove = nil
		if back = len(lanes) > 0; back {
			t.st.ChildMove = &state.ChildMove{From: a.To, To: a.From, Candidate: a.Candidate, At: t.now, Listed: true, Remaining: lanes}
		}
		if !t.saveChildMove() {
			t.st.ChildMove = m
			t.warn("bringing lanes back to the conversation the loop is still on could not be recorded; a later check tries again")
			return
		}
	}
	t.notices.Ahead = nil
	t.saveLaneNotices()
	if back {
		t.runChildMove()
	}
}

func (t *tick) settleLanesAhead() bool {
	a := t.notices.Ahead
	if a == nil {
		return false
	}
	if t.st.Target() == a.Candidate && t.activeThread() == a.From {
		t.bringLanesBack()
		return true
	}
	t.lanesArrived()
	return false
}

func (t *tick) lanesArrived() {
	if t.notices.Ahead == nil {
		return
	}
	t.notices.Ahead = nil
	t.saveLaneNotices()
}

func (t *tick) lanesFinishedText(d decide.Decision, m prompt.Message) (prompt.Message, []string) {
	if t.notices == nil || len(t.notices.Finished) == 0 || t.activeThread() == "" || !decide.OrdinaryWake(d) || m.NoticeOnly || !decide.CarriesAwayLine(d, t.decisionInput) {
		return m, nil
	}
	told := slices.Clone(t.notices.Finished)
	return prompt.WithLanesFinished(m, told), told
}

func (t *tick) lanesFinishedSent(told []string, err error) {
	if err != nil || len(told) == 0 {
		return
	}
	t.notices.Told(told)
	t.saveLaneNotices()
}
