package supervise

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	childListTime = 10 * time.Second
	childMoveTime = 5 * time.Second
)

func childrenFollow(c config.Candidate) (string, bool) {
	if !isNewThread(c) || !c.BB.ChildrenFollow() {
		return "", false
	}
	return c.BB.CLI, true
}

func (t *tick) planChildMove(candidate, from, to string) {
	if t.opts.DryRun || from == "" || to == "" || from == to || t.fb == nil {
		return
	}
	c, ok := t.fb.Find(candidate)
	if !ok {
		return
	}
	if _, follow := childrenFollow(c); !follow {
		return
	}
	if m := t.st.ChildMove; m != nil && m.From == from && m.To == to {
		if !m.Done {
			t.runChildMove()
		}
		return
	}
	if t.notices.Loud > 0 {
		t.notices.Loud, t.notices.LoudAt = 0, time.Time{}
		t.saveLaneNotices()
	}
	t.carryUnfinishedMove(from, to)
	t.st.ChildMove = &state.ChildMove{From: from, To: to, Candidate: candidate, At: t.now}
	if !t.saveChildMove() {
		t.warn("the move of child threads could not be recorded in state.json; no child was moved")
		return
	}
	t.runChildMove()
}

func (t *tick) saveChildMove() bool {
	saved, err := state.Load(t.loop.StateDir)
	if err != nil {
		return false
	}
	saved.ChildMove = t.st.ChildMove
	return state.Save(t.loop.StateDir, saved) == nil
}

func (t *tick) heldNow() bool {
	c, err := control.Load(t.loop.StateDir)
	if err != nil {
		return true
	}
	return c.Stop || c.Paused || c.AwaitingUser || c.Completed || !c.Enabled
}

func (t *tick) completeChildMove() {
	if t.opts.DryRun || t.settleLanesAhead() {
		return
	}
	m := t.st.ChildMove
	if m == nil || m.Done || m.Left {
		return
	}
	switch t.childMoveCurrent(m) {
	case childMoveRun:
		t.runChildMove()
	case childMoveDrop:
		t.warn("a pending move of child threads was dropped: it no longer matches the thread the loop is on; nothing was moved")
		t.st.ChildMove = nil
		t.saveChildMove()
	}
}

type childMoveVerdict int

const (
	childMoveRun childMoveVerdict = iota
	childMoveDefer
	childMoveDrop
)

func (t *tick) childMoveCurrent(m *state.ChildMove) childMoveVerdict {
	active := t.activeThread()
	if m.Transfer != "" {
		if m.Candidate == "" && active != "" && active == m.To && t.st.Target() == state.Primary && TransferMoveCurrent(t.loop.StateDir, m) {
			return childMoveRun
		}
		return childMoveDrop
	}
	created := t.st.NewThreads[m.Candidate]
	switch {
	case m.Candidate == "" || active != m.To || active == "":
	case t.st.Target() == m.Candidate && created.Thread == m.To && (created.Continues == m.From || t.isRouteThread(m.From)):
		return childMoveRun
	case t.st.Target() != m.Candidate && created.Thread == m.From:
		return childMoveRun
	}
	if in := t.st.NewThreadIntent; in != nil && in.Candidate == m.Candidate && in.Continues == m.From && in.From == t.st.Target() {
		return childMoveDefer
	}
	return childMoveDrop
}

func (t *tick) isRouteThread(thread string) bool {
	if a := t.loop.Agent; a.Adapter == "bb" && a.BB != nil && a.BB.Thread == thread {
		return true
	}
	return t.fb != nil && slices.ContainsFunc(t.fb.Candidates, func(c config.Candidate) bool {
		return c.Adapter == "bb" && c.BB != nil && !c.BB.NewThread && c.BB.Thread == thread
	})
}

func TransferMoveCurrent(stateDir string, m *state.ChildMove) bool {
	c, err := control.Load(stateDir)
	return err == nil && m.Transfer != "" && c.PendingTransfer == nil && c.SupersededBy == "" && c.BBTarget == m.To
}

type childPlace int

const (
	childStill childPlace = iota
	childMoved
	childGone
)

type ChildMover interface {
	ListChildren(ctx context.Context, parent string) ([]bb.ListedChild, error)
	SetParent(ctx context.Context, child, parent string) error
}

type ChildMoveEnv struct {
	Left        func() time.Duration
	Held        func() bool
	Save        func()
	SaveChecked func() error
	Warn        func(string)
	quiet       *laneQuiet
}

func (t *tick) runChildMove() {
	m := t.st.ChildMove
	threads := t.opts.Threads(t.laneCLI(m.Candidate))
	env := ChildMoveEnv{Left: t.left, Held: t.heldNow, Save: func() { t.saveChildMove() }, Warn: func(s string) { t.warn("%s", s) }}
	if m.Transfer == "" {
		env.quiet = t.laneQuiet(threads, m.Candidate, m.From, m.To, t.left)
	}
	MoveChildren(t.ctx, threads, m, env)
	t.res.ChildrenMoved, t.res.ChildrenPending = m.Moved, len(m.Remaining)
}

type ChildMoveSelection struct {
	Move            []string
	SkippedArchived int
	SkippedBeyond   int
	SkippedErrored  int
	SkippedActive   int
	SkippedQueued   int
}

func (s ChildMoveSelection) WorkingLeft() int {
	return s.SkippedErrored + s.SkippedActive + s.SkippedQueued
}

const (
	childErrored = iota
	childActive
	childQueued
	childResting
)

func childMovePriority(c bb.ListedChild) int {
	switch strings.ToLower(strings.TrimSpace(c.Status)) {
	case "error":
		return childErrored
	}
	switch {
	case laneTurnRunning(c.Status), c.Busy:
		return childActive
	case c.Queued:
		return childQueued
	}
	return childResting
}

func SelectChildrenForMove(children []bb.ListedChild, exclude string, limit int) ChildMoveSelection {
	var out ChildMoveSelection
	live := make([]bb.ListedChild, 0, len(children))
	for _, c := range children {
		switch {
		case exclude != "" && c.ID == exclude:
		case c.Archived:
			out.SkippedArchived++
		default:
			live = append(live, c)
		}
	}
	sort.Slice(live, func(i, j int) bool {
		pi, pj := childMovePriority(live[i]), childMovePriority(live[j])
		if pi != pj {
			return pi < pj
		}
		if !live[i].ActiveAt.Equal(live[j].ActiveAt) {
			return live[i].ActiveAt.After(live[j].ActiveAt)
		}
		return live[i].ID < live[j].ID
	})
	if limit > 0 && len(live) > limit {
		for _, c := range live[limit:] {
			switch childMovePriority(c) {
			case childErrored:
				out.SkippedErrored++
			case childActive:
				out.SkippedActive++
			case childQueued:
				out.SkippedQueued++
			}
		}
		out.SkippedBeyond = len(live) - limit
		live = live[:limit]
	}
	out.Move = make([]string, len(live))
	for i, c := range live {
		out.Move[i] = c.ID
	}
	return out
}

func MoveChildren(ctx context.Context, threads ChildMover, m *state.ChildMove, env ChildMoveEnv) {
	listOf := func(parent string) ([]bb.ListedChild, bool) {
		if env.Left() < childListTime {
			return nil, false
		}
		ctx, cancel := context.WithTimeout(ctx, childListTime)
		children, err := threads.ListChildren(ctx, parent)
		cancel()
		if err != nil {
			env.Warn("moving children to the new thread: could not list them; a later check tries again")
			return nil, false
		}
		if env.quiet != nil {
			env.quiet.see(children)
		}
		return children, true
	}
	placeOf := func() (func(string) childPlace, bool) {
		from, ok := listOf(m.From)
		if !ok {
			return nil, false
		}
		to, ok := listOf(m.To)
		if !ok {
			return nil, false
		}
		still, moved := map[string]bool{}, map[string]bool{}
		for _, c := range from {
			still[c.ID] = !c.Archived
		}
		for _, c := range to {
			moved[c.ID] = !c.Archived
		}
		return func(id string) childPlace {
			switch {
			case moved[id]:
				return childMoved
			case still[id]:
				return childStill
			}
			return childGone
		}, true
	}
	settle := func(place func(string) childPlace, tried int) {
		if m.Attempts == nil {
			m.Attempts = map[string]int{}
		}
		keep := []string{}
		for i, id := range m.Remaining {
			switch place(id) {
			case childMoved:
				m.Moved++
				m.MovedIDs = append(m.MovedIDs, id)
				delete(m.Attempts, id)
			case childGone:
				m.Skipped++
				delete(m.Attempts, id)
			default:
				if i < tried {
					m.Attempts[id]++
				}
				if m.Attempts[id] >= state.MaxChildMoveAttempts {
					m.Failed++
					delete(m.Attempts, id)
				} else {
					keep = append(keep, id)
				}
			}
		}
		m.Remaining = keep
	}
	if !m.Listed {
		from, ok := listOf(m.From)
		if !ok {
			return
		}
		sel := SelectChildrenForMove(from, m.To, state.MaxMovedChildren)
		m.Skipped += sel.SkippedArchived + sel.SkippedBeyond
		m.WorkingLeft = sel.WorkingLeft()
		if m.WorkingLeft > 0 {
			env.Warn(fmt.Sprintf("%d child thread(s) left on the predecessor beyond the %d-child cap include %d in error, %d active and %d with something queued; move or inspect them on the predecessor", sel.SkippedBeyond, state.MaxMovedChildren, sel.SkippedErrored, sel.SkippedActive, sel.SkippedQueued))
		}
		m.Remaining, m.Listed = sel.Move, true
		env.Save()
	} else if len(m.Remaining) > 0 {
		place, ok := placeOf()
		if !ok {
			return
		}
		settle(place, 0)
		env.Save()
	}
	needed := func() time.Duration { return childMoveTime + 2*childListTime }
	setParent := func(child string) error {
		ctx, cancel := context.WithTimeout(ctx, childMoveTime)
		defer cancel()
		return threads.SetParent(ctx, child, m.To)
	}
	if env.quiet != nil {
		needed, setParent = env.quiet.timeForMove, env.quiet.setParent
	}
	tried := 0
	for tried < len(m.Remaining) {
		if env.Left() < needed() || env.Held() {
			break
		}
		err := setParent(m.Remaining[tried])
		if err != nil {
			env.Warn(fmt.Sprintf("moving a child to the new thread failed: %v", err))
		}
		tried++
	}
	if tried > 0 && env.quiet != nil {
		env.quiet.restore()
	}
	if tried > 0 {
		place, ok := placeOf()
		if !ok {
			return
		}
		settle(place, tried)
	}
	m.Done = len(m.Remaining) == 0
	env.Save()
}

func (t *tick) workingLanesLeft(details map[string]any) string {
	m := t.st.ChildMove
	if m == nil || m.WorkingLeft == 0 || m.To != t.activeThread() {
		return ""
	}
	details["workingLanesLeft"] = m.WorkingLeft
	return fmt.Sprintf(". %d working lane(s) stayed with the earlier conversation: at most %d lanes move at once", m.WorkingLeft, state.MaxMovedChildren)
}

func childrenNote(o decide.Observation, replaces bool) string {
	total := len(o.HealthyChildren) + len(o.ErroredChildren)
	if total == 0 && o.ActiveChildren == 0 && !o.ChildrenUnverified {
		return ""
	}
	n := fmt.Sprintf("%d direct child thread(s), %d of them in error", max(total, o.ActiveChildren), len(o.ErroredChildren))
	if o.ChildrenUnverified {
		n += " (the listing was incomplete, so there may be more)"
	}
	note := "\n\nChild threads: once keepgoing records this handoff, it moves the direct child threads of the conversation you continue to this one. At the last check it saw " + n + ". " +
		"Moving a child changes only its parent. A thread cannot change provider, so a child in error because its provider hit a usage limit stays in error until that limit resets"
	if !replaces {
		return note + "; decide whether to redo its work here.\n"
	}
	idle := max(0, len(o.HealthyChildren)-o.ActiveChildren)
	errored := len(o.ErroredChildren)
	started := min(errored, config.ChildSuccessorsPerRun)
	return note + fmt.Sprintf(". Once the children are here, keepgoing starts a successor thread on this provider for each child blocked by a usage limit on another provider, as your child lane. "+
		"From the last check: %d child thread(s) were in error, so up to %d successor lane(s) will be started and %d blocked child thread(s) skipped at the cap of %d per handoff (only those blocked by a usage limit are replaced, so it may be fewer; keepgoing status gives the numbers actually started and skipped). "+
		"The %d idle child thread(s), and any child in error for another reason, are left for you to decide; a finished turn says nothing about unfinished work. "+
		"When the old provider's limit resets, BB may run a replaced child again: check before redoing work twice.\n", errored, started, max(errored-config.ChildSuccessorsPerRun, 0), config.ChildSuccessorsPerRun, idle)
}
