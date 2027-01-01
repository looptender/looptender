package supervise

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

const (
	laneStopAction = "stop:lane"
	laneStopReport = "stop_lanes"
	laneStopMargin = 3 * time.Second
	laneStopCall   = 20 * time.Second
)

var laneStopHook func(id string)

const (
	parentStopped        = "stopped"
	parentStopFailed     = "stop_failed"
	parentStoppedEarlier = "stopped_earlier"
	parentNotRunning     = "not_running"
	parentNotObserved    = "not_observed"
)

func (t *tick) stopLanes(a adapter.Adapter) {
	if t.stopLanesFor.IsZero() {
		return
	}
	prev := t.st.LaneStop
	if prev != nil && !prev.For.Equal(t.stopLanesFor) {
		prev = nil
	}
	if !decide.LaneStopsDue(decide.Control{Stop: true}, true, prev != nil && prev.Outcome != "incomplete", t.opts.DryRun) {
		if t.opts.DryRun {
			t.res.LaneStop = &state.LaneStop{For: t.stopLanesFor, At: t.now, Outcome: "dry_run"}
		}
		return
	}
	t.laneStopRecords()
	t.st.Lanes = nil
	rec := &state.LaneStop{For: t.stopLanesFor, At: t.now, Outcome: "done", Failed: map[string]int{}}
	doneBefore, dequeuedBefore, failedBefore := map[string]bool{}, map[string]bool{}, map[string]string{}
	if prev != nil {
		rec.Reported, rec.ListingTries, rec.Parent = prev.Reported, prev.ListingTries, prev.Parent
		for _, h := range prev.StoppedLanes {
			doneBefore[h] = true
		}
		for _, h := range prev.DequeuedLanes {
			dequeuedBefore[h] = true
		}
		for h, c := range prev.FailedLanes {
			failedBefore[h] = c
		}
	}
	t.st.LaneStop, t.laneStop = rec, rec
	ls, ok := a.(adapter.LaneStopper)
	if !ok {
		rec.Outcome = "not_applicable"
		return
	}
	key, err := state.LaneKey(t.loop.StateDir)
	if err != nil {
		t.warn("lane stops cannot be recorded before they are made (%v); they are made anyway", err)
	}
	name := func(id string) string {
		if key == nil {
			return ""
		}
		return state.LaneHash(key, id)
	}
	add := func(list *[]string, h string) {
		if h != "" && !slices.Contains(*list, h) {
			*list = append(*list, h)
		}
	}
	failed := func(h, class string) {
		rec.Failed[class]++
		if h != "" {
			if rec.FailedLanes == nil {
				rec.FailedLanes = map[string]string{}
			}
			rec.FailedLanes[h] = class
		}
	}
	record := func(h string) {
		if h == "" {
			return
		}
		if _, err := t.reserveSend(laneStopAction, h, t.stopLanesFor.Format(time.RFC3339Nano)); err != nil {
			t.warn("a lane stop could not be recorded before it was made, so a later check may make it again: %v", err)
		}
	}
	warnedCancel := false
	act := func(k adapter.LaneInfo, h string, action decide.LaneStopAction) {
		if action == decide.LaneStopDequeue {
			record(h)
			if laneStopHook != nil {
				laneStopHook(k.ID)
			}
			n, err := t.deleteLaneQueue(ls, k.ID)
			switch {
			case err != nil:
				failed(h, laneErrorClass(err))
			case n > 0:
				rec.Dequeued++
				rec.QueuedDeleted += n
				add(&rec.DequeuedLanes, h)
			case k.Status == "pending":
				rec.NotStarted++
			default:
				rec.AlreadyIdle++
			}
			return
		}
		if action == decide.LaneStopQueued {
			owner, err := t.cancelLaneRetry(ls, k.ID)
			switch {
			case err == nil && owner == decide.RetryOwn:
				rec.RetriesCancelled++
			case err == nil && owner == decide.RetryUndelivered:
				rec.UndeliveredKept++
			case err == nil && owner == decide.RetrySuperseded:
				rec.SupersededKept++
			case err == nil && owner == decide.RetryAbsent:
				rec.OtherQueuedKept++
			case err == nil && owner == decide.RetryGone:
			case errors.As(err, new(adapter.ErrUnsupported)):
				rec.QueuedNotCancelled++
				if !warnedCancel {
					warnedCancel = true
					t.warn("this BB cannot cancel a queued provider retry; lanes in error with a retry queued are stopped, and their queued retries are not cancelled")
				}
			default:
				rec.QueuedNotCancelled++
			}
		}
		record(h)
		if laneStopHook != nil {
			laneStopHook(k.ID)
		}
		if err := t.stopLane(ls, k.ID); err != nil {
			failed(h, laneErrorClass(err))
		} else {
			rec.Stopped++
			add(&rec.StoppedLanes, h)
		}
	}
	var own *adapter.LaneInfo
	var ownAction decide.LaneStopAction
	listingFailed := false
	budget := decide.LaneStopMaxThreads
	root := ls.LaneRoot()
	level := []string{root}
	seen := map[string]bool{root: true}
	outOfTime := func() bool {
		if t.left() >= laneStopMargin {
			return false
		}
		rec.Outcome, rec.IncompleteBecause, rec.NotCheckedAtLeast = "incomplete", "time", true
		t.warn("the stop of the lanes was not finished in this check's time; the next check goes on with it")
		return true
	}
walk:
	for depth := 1; len(level) > 0; depth++ {
		var next []string
		for _, p := range level {
			if outOfTime() {
				break walk
			}
			if depth > decide.LaneStopMaxDepth || budget <= 0 {
				_, n, err := t.laneChildren(ls, p, 0)
				rec.NotChecked += n
				if err != nil || n > 0 {
					rec.NotCheckedAtLeast = true
				}
				continue
			}
			kids, notChecked, err := t.laneChildren(ls, p, budget)
			if err != nil {
				listingFailed = true
				if rec.ListingTries+1 >= state.LaneStopListingTries {
					rec.ListingsUnread++
				}
			}
			rec.NotChecked += notChecked
			if notChecked > 0 {
				rec.NotCheckedAtLeast = true
			}
			for _, k := range kids {
				if seen[k.ID] {
					continue
				}
				seen[k.ID] = true
				budget--
				h := name(k.ID)
				n := decide.LaneNode{Verified: k.Verified, Status: k.Status, Queued: k.Queued, StopRecorded: h != "" && t.laneStopsRecorded[h], DropQueued: t.stopLanesDropQueued}
				if k.Verified {
					n.OtherLoop, n.OwnershipUnknown = t.otherLoopLane(k.ID)
				}
				action := decide.LaneStopFor(n)
				switch {
				case h != "" && doneBefore[h] && decide.LaneStopDescend(action):
					rec.Stopped++
					add(&rec.StoppedLanes, h)
					action = decide.LaneStopIdle
				case h != "" && dequeuedBefore[h] && decide.LaneStopDescend(action):
					rec.Dequeued++
					add(&rec.DequeuedLanes, h)
					action = decide.LaneStopIdle
				case h != "" && failedBefore[h] != "" && (action == decide.LaneStopRunning || action == decide.LaneStopQueued || action == decide.LaneStopDequeue):
					failed(h, failedBefore[h])
					action = decide.LaneStopIdle
				default:
					switch action {
					case decide.LaneStopUnverified, decide.LaneStopUnknown, decide.LaneStopOwnershipUnknown:
						rec.Failed[string(action)]++
					case decide.LaneStopOtherLoop:
						rec.OtherLoop++
					case decide.LaneStopIdle:
						rec.AlreadyIdle++
					case decide.LaneStopKeepQueued:
						rec.NotStarted++
						rec.QueuedKept += k.Queued
					case decide.LaneStopStoppedEarlier:
						rec.Stopped++
						add(&rec.StoppedLanes, h)
					case decide.LaneStopRunning, decide.LaneStopQueued, decide.LaneStopDequeue:
						if t.opts.CallerThread != "" && k.ID == t.opts.CallerThread {
							kk := k
							own, ownAction = &kk, action
						} else {
							if outOfTime() {
								break walk
							}
							act(k, h, action)
						}
					}
				}
				if decide.LaneStopDescend(action) {
					next = append(next, k.ID)
				}
			}
		}
		if depth > decide.LaneStopMaxDepth || budget <= 0 && len(next) == 0 {
			break
		}
		level = next
	}
	if listingFailed && rec.Outcome != "incomplete" {
		rec.ListingTries++
		if rec.ListingTries < state.LaneStopListingTries {
			rec.Outcome, rec.IncompleteBecause = "incomplete", "listing"
			t.warn("a lane listing could not be read; the next check tries the stop of the lanes again (%d of %d)", rec.ListingTries, state.LaneStopListingTries)
		} else {
			rec.NotCheckedAtLeast = true
		}
	}
	if own != nil && rec.Outcome != "incomplete" {
		t.warn("this command runs in a lane the stop covers; it is stopped last")
		act(*own, name(own.ID), ownAction)
	}
}

func (t *tick) finishLaneStop(parent string) {
	rec := t.laneStop
	if rec == nil {
		return
	}
	if rec.Parent == "" || parent == parentStopped || parent == parentStopFailed {
		rec.Parent = parent
	} else if parent == parentStoppedEarlier && rec.Parent != parentStopped && rec.Parent != parentStopFailed {
		rec.Parent = parent
	}
	if len(rec.Failed) == 0 {
		rec.Failed = nil
	}
	if len(rec.FailedLanes) == 0 {
		rec.FailedLanes = nil
	}
	view := rec.Counts()
	t.res.LaneStop = &view
	t.reportLaneStop(rec)
	t.res.LaneStop.Reported = rec.Reported
}

func (t *tick) laneStopRecords() {
	l, err := state.LoadLedger(t.loop.StateDir)
	if err != nil {
		return
	}
	want := t.stopLanesFor.Format(time.RFC3339Nano)
	for _, p := range l.Unrecorded(max(t.savedSends, l.Settled)) {
		if p.Key != want {
			continue
		}
		switch p.Action {
		case laneStopAction:
			if t.laneStopsRecorded == nil {
				t.laneStopsRecorded = map[string]bool{}
			}
			t.laneStopsRecorded[p.Target] = true
		case "report:" + laneStopReport:
			t.laneStopReportRecorded = true
		}
	}
}

func (t *tick) laneCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.ctx, max(time.Second, min(laneStopCall, t.left()-laneStopMargin/2)))
}

func (t *tick) laneChildren(ls adapter.LaneStopper, parent string, budget int) ([]adapter.LaneInfo, int, error) {
	ctx, cancel := t.laneCtx()
	defer cancel()
	return ls.LaneChildren(ctx, parent, budget)
}

func (t *tick) stopLane(ls adapter.LaneStopper, id string) error {
	ctx, cancel := t.laneCtx()
	defer cancel()
	return ls.StopLane(ctx, id)
}

func (t *tick) deleteLaneQueue(ls adapter.LaneStopper, id string) (int, error) {
	ctx, cancel := t.laneCtx()
	defer cancel()
	return ls.DeleteLaneQueue(ctx, id)
}

func (t *tick) cancelLaneRetry(ls adapter.LaneStopper, id string) (decide.RetryOwner, error) {
	ctx, cancel := t.laneCtx()
	defer cancel()
	return ls.CancelLaneRetry(ctx, id)
}

func laneErrorClass(err error) string {
	var e *adapter.LaneStopError
	if errors.As(err, &e) && e.Class != "" {
		return e.Class
	}
	return "failed"
}

func (t *tick) otherLoopLane(id string) (other, unknown bool) {
	dir, err := t.sessionDirectory()
	if err != nil {
		return false, true
	}
	sid := session.Identity{Kind: "bb", ID: id}
	known, err := session.Recorded(dir, sid)
	if err != nil {
		return false, true
	}
	mine := session.CleanPath(t.loop.StateDir)
	for _, s := range known {
		if s.StateDir != mine {
			return true, false
		}
	}
	if h := session.Peek(dir, sid); h != nil && h.PID != os.Getpid() && h.Loop != t.loop.Name {
		return true, false
	}
	return false, false
}

func (t *tick) reportLaneStop(rec *state.LaneStop) {
	if rec.Outcome == "incomplete" || rec.Reported || t.laneStopReportRecorded || t.opts.DryRun {
		rec.Reported = rec.Reported || t.laneStopReportRecorded
		return
	}
	if _, err := t.reserveSend("report:"+laneStopReport, t.res.Target, t.stopLanesFor.Format(time.RFC3339Nano)); err != nil {
		t.warn("the stop report is not sent, because the record of sending it could not be saved: %v", err)
		return
	}
	rec.Reported = true
	failed := 0
	classes := make([]string, 0, len(rec.Failed))
	for c, n := range rec.Failed {
		failed += n
		classes = append(classes, fmt.Sprintf("%s %d", c, n))
	}
	sort.Strings(classes)
	parent := map[string]string{
		parentStopped:        "stopped " + t.res.Target,
		parentStopFailed:     "the stop of " + t.res.Target + " failed",
		parentStoppedEarlier: t.res.Target + " was stopped by an earlier check for this stop",
		parentNotRunning:     t.res.Target + " was not running",
		parentNotObserved:    t.res.Target + " could not be observed, so it is not known whether it was running",
	}[rec.Parent]
	var text string
	if rec.Outcome == "not_applicable" {
		text = fmt.Sprintf("%s: %s; lanes: not applicable, this adapter has no child conversations", t.loop.Name, parent)
	} else {
		notChecked := fmt.Sprint(rec.NotChecked)
		if rec.NotCheckedAtLeast {
			notChecked = "at least " + notChecked
		}
		text = fmt.Sprintf("%s: %s; lanes: %d stopped, %d already idle, %d left to another loop, %d failed, %s not checked (past %d levels or %d threads)",
			t.loop.Name, parent, rec.Stopped, rec.AlreadyIdle, rec.OtherLoop, failed, notChecked, decide.LaneStopMaxDepth, decide.LaneStopMaxThreads)
		if rec.NotStarted > 0 {
			text += fmt.Sprintf("; %d not started: %d queued message(s) kept; BB may run them", rec.NotStarted, rec.QueuedKept)
		}
		if rec.Dequeued > 0 {
			text += fmt.Sprintf("; %d queued message(s) deleted from %d lane(s), as asked; their text was not kept", rec.QueuedDeleted, rec.Dequeued)
		}
		if len(classes) > 0 {
			text += " [" + strings.Join(classes, ", ") + "]"
		}
		if rec.QueuedNotCancelled > 0 {
			text += fmt.Sprintf("; %d queued retry(s) were not cancelled; "+LaneMayStartAgain, rec.QueuedNotCancelled)
		}
		if rec.UndeliveredKept > 0 {
			text += fmt.Sprintf("; %d message(s) that were never delivered were kept; "+LaneMayStartAgain, rec.UndeliveredKept)
		}
		if rec.SupersededKept > 0 {
			text += fmt.Sprintf("; %d message(s) that were never delivered were kept; "+BBNeverSendsIt, rec.SupersededKept)
		}
		if rec.OtherQueuedKept > 0 {
			text += fmt.Sprintf("; %d stopped lane(s) still have messages queued that are not retries; BB may run them", rec.OtherQueuedKept)
		}
		if rec.ListingsUnread > 0 {
			text += fmt.Sprintf("; %d listing(s) could not be read in full in %d checks, so not every lane below them was checked", rec.ListingsUnread, state.LaneStopListingTries)
		}
	}
	lanes := map[string]any{"outcome": rec.Outcome, "stopped": rec.Stopped, "alreadyIdle": rec.AlreadyIdle, "otherLoop": rec.OtherLoop,
		"failed": rec.Failed, "notChecked": rec.NotChecked, "notCheckedAtLeast": rec.NotCheckedAtLeast,
		"retriesCancelled": rec.RetriesCancelled, "queuedNotCancelled": rec.QueuedNotCancelled, "undeliveredKept": rec.UndeliveredKept, "supersededKept": rec.SupersededKept, "otherQueuedKept": rec.OtherQueuedKept, "dequeued": rec.Dequeued, "queuedDeleted": rec.QueuedDeleted, "notStarted": rec.NotStarted, "queuedKept": rec.QueuedKept}
	lanes["listingsUnread"] = rec.ListingsUnread
	t.report("stop", text, map[string]any{"target": t.res.Target, "parent": rec.Parent, "lanes": lanes})
}

const (
	LaneMayStartAgain = "BB may still send them at their time, which starts the lane again; delete them in BB to prevent that"
	BBNeverSendsIt    = "a newer turn overtook them, so BB never sends them by itself; send or delete them in BB"
)

type LaneCount struct {
	Applicable  bool
	Running     int
	Complete    bool
	Unreachable bool
	Queued      int
}

func CountLanes(ctx context.Context, cfg *config.Config, opts Options) LaneCount {
	if opts.NewAdapter == nil {
		opts.NewAdapter = factory.New
	}
	t := &tick{ctx: ctx, cfg: cfg, loop: cfg.Loop, fb: cfg.FallbackSet, opts: opts, now: time.Now().UTC(), res: &Result{}}
	if opts.SessionDir == "" {
		if dir, _, err := session.Dir(); err == nil {
			t.sessionDir = dir
		}
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return LaneCount{}
	}
	t.st = st
	t.fb, _ = EffectiveRoutes(cfg, st)
	target, agent := t.resolve(st.Target())
	agent, reachable := stopAgent(agent, st)
	if !reachable {
		return LaneCount{Applicable: true, Unreachable: true}
	}
	a, err := opts.NewAdapter(agent, cfg.Loop.StateDir, target)
	if err != nil {
		return LaneCount{}
	}
	ls, ok := a.(adapter.LaneStopper)
	if !ok {
		return LaneCount{}
	}
	out := LaneCount{Applicable: true, Complete: true}
	root := ls.LaneRoot()
	level, seen, budget := []string{root}, map[string]bool{root: true}, decide.LaneStopMaxThreads
	for depth := 1; len(level) > 0; depth++ {
		if depth > decide.LaneStopMaxDepth || budget <= 0 {
			out.Complete = false
			break
		}
		var next []string
		for _, p := range level {
			if ctx.Err() != nil {
				out.Complete = false
				return out
			}
			kids, notChecked, err := ls.LaneChildren(ctx, p, budget)
			if err != nil || notChecked > 0 {
				out.Complete = false
			}
			for _, k := range kids {
				if seen[k.ID] {
					continue
				}
				seen[k.ID] = true
				budget--
				n := decide.LaneNode{Verified: k.Verified, Status: k.Status, Queued: k.Queued}
				if k.Verified {
					n.OtherLoop, n.OwnershipUnknown = t.otherLoopLane(k.ID)
				}
				action := decide.LaneStopFor(n)
				if action == decide.LaneStopRunning || action == decide.LaneStopQueued {
					out.Running++
				}
				if action == decide.LaneStopKeepQueued {
					out.Queued += k.Queued
				}
				if decide.LaneStopDescend(action) {
					next = append(next, k.ID)
				}
			}
		}
		level = next
	}
	return out
}
