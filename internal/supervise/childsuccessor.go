package supervise

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

// A BB thread cannot change provider. A child lane moved to a coordinator on
// another provider therefore stays on its own, and after a usage limit there
// it stays blocked until the limit resets. Replacing it means starting a
// successor thread on the coordinator's provider that continues it: one
// `bb thread spawn` with the coordinator as parent, in the child's project
// and environment, with an explicit model and permission mode, a title a
// person can recognise, and a fixed first prompt ending "Continue from
// @thread:<old child>." looptender reads only the child's structured display and lifecycle metadata, and
// the old child is not messaged, stopped, archived or re-parented.
//
// After a handoff to a created thread it runs by default, once, for the
// children that handoff moved (bb.replace_blocked_children: false turns it
// off); after a manual transfer a person runs transfer replace-children.
// Creation uses the bb.new_thread rules: the intent, with a unique title, is
// saved and counted before the spawn; after any failure the title is looked
// for, and exactly one match is the thread; an outcome that cannot be proven
// is not retried and leaves the intent for a person. At most
// config.ChildSuccessorsPerRun per coordinator, and loop.limits.
// max_child_successors over the loop's life.

// ChildSuccessorMaker is the part of bb that replacing a child needs.
type ChildSuccessorMaker interface {
	ListChildren(ctx context.Context, parent string) ([]bb.ListedChild, error)
	InfoOf(ctx context.Context, thread string) (bb.ThreadInfo, error)
	// InspectLane gives a child's verified status and error class; the
	// maker is built for the coordinator thread, the lanes' parent.
	InspectLane(ctx context.Context, id string) decide.LaneFacts
	FindByTitle(ctx context.Context, p bb.Place, title string) ([]string, error)
	Spawn(ctx context.Context, r bb.SpawnRequest) (string, error)
}

// ReplacePlan is one run's request.
type ReplacePlan struct {
	Loop        string
	Coordinator string
	Provider    string // the coordinator's provider: successors run on it
	Model       string
	Reasoning   string
	Permission  string // the successors' permission mode
	// Ceiling, when set, is a permission mode no successor may exceed: the
	// coordinator's own.
	Ceiling string
	// UnknownChildPermission, when set, caps a successor whose old lane's
	// permission mode BB does not report. A successor never gets more than
	// the lane it replaces had, when that is known.
	UnknownChildPermission string
	// AllOldProvider replaces every live child on another provider, not
	// only those blocked on a usage limit. Only a person asks for it.
	AllOldProvider bool
	Lifetime       int // loop.limits.max_child_successors
	DryRun         bool
	// MemoryDir is the loop's stat-verified project memory directory, or
	// empty. A successor's prompt points at it before the earlier thread.
	MemoryDir string
	// Only, when not nil, is the set of children that may be replaced: for
	// a handoff, those its child move moved. Nil means every child.
	Only []string
	// Now is the time the run judges by: the check's time, so a lane's
	// reported reset is compared with the clock the observation used. Zero
	// is the wall clock.
	Now time.Time
	// Reserve, when set, records each creation as a send against
	// loop.limits.max_sends before it is made; state.ErrSendLimit stops the
	// run with the rest counted in SendLimit.
	Reserve func() error
}

// ReplaceResult counts what a run found and did.
type ReplaceResult struct {
	Eligible    int `json:"eligible"`
	WouldCreate int `json:"wouldCreate"`
	Created     int `json:"created"`
	Replaced    int `json:"replaced"` // successors on record for this coordinator's lanes
	CappedRun   int `json:"cappedPerRun,omitempty"`
	CappedLife  int `json:"cappedLifetime,omitempty"`
	SendLimit   int `json:"stoppedBySendLimit,omitempty"`
	Unknown     int `json:"unknown,omitempty"` // children that could not be inspected
	// Uninspectable counts children skipped for good after
	// state.MaxSuccessorInspectFailures passes without an inspection.
	Uninspectable int  `json:"uninspectable,omitempty"`
	Unsettled     bool `json:"unsettled,omitempty"`
	// Complete is a pass that looked at every candidate and was not cut
	// short by a hold, time, the send limit or a failure. Caps still end
	// it as complete: nothing more may be created for it.
	Complete bool `json:"complete,omitempty"`
	// Title names an unsettled creation so a person can look for it. It is
	// the generated title, optionally carrying source display metadata.
	Title string `json:"title,omitempty"`
	// Listed is false when the coordinator's children could not be listed.
	Listed bool `json:"listed"`
	// Skipped names each live child on another provider, or whose provider
	// could not be learned, that was not counted, with the reason, so a person can see what was left out. It
	// holds thread IDs and is not part of the recorded result.
	Skipped []SkippedLane `json:"-"`
}

// SkippedLane is a child on another provider that a run did not count.
type SkippedLane struct {
	Thread string `json:"thread"`
	Reason string `json:"reason"`
}

// Reasons a child on another provider is not counted.
const (
	SkipNotInspected = "could not be inspected"
	SkipOutOfTime    = "not inspected: the run ran out of time"
	SkipGaveUp       = "skipped after repeated failed inspections"
	SkipLogUnread    = "its log could not be read to the end"
	SkipInputUnknown = "its pending input could not be checked"
	SkipNotErrored   = "not in error"
	SkipWaiting      = "waiting on a person"
	SkipQueued       = "has queued input"
	SkipRetrying     = "a provider retry is on the way"
	SkipReset        = "its usage limit has reset"
)

// SkipNotLimit is the reason for a lane whose error is not a usage limit.
func SkipNotLimit(class decide.ErrorClass) string {
	return "its error is not a usage limit (" + string(class) + ")"
}

// childSuccessorAction is a successor's record in the send ledger. Like
// new_thread it is settled by its own intent in state.json.
const childSuccessorAction = "child_successor"

// ErrSuccessorUnsettled means a successor may have been created and could
// not be found: nothing else is created until a person settles it.
var ErrSuccessorUnsettled = errors.New("a successor thread may have been created and could not be found")

const (
	successorInspectTime = 10 * time.Second
	// successorScanTime bounds one lane's inspection, which reads its whole
	// log: bb.FullLanePages pages.
	successorScanTime  = 30 * time.Second
	successorSpawnTime = 30 * time.Second
	successorFindTime  = 20 * time.Second
)

func successorTitle(loop string) (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("keepgoing: %s lane (continued, %s)", loop, hex.EncodeToString(b)), nil
}

// successorPrompt is fixed text and the reference to the old child. When
// the loop names a project memory directory, it also points the successor
// at Cortex before the earlier thread's history.
func successorPrompt(loop, child, memoryDir string) string {
	cortex := ""
	if memoryDir != "" {
		cortex = "Cortex first: before reading the earlier thread, read this loop's Cortex project memory for its decisions and context, starting with the index in " + memoryDir + "; the earlier thread supplements it, it does not replace it. It grants no permission, approval or release. "
	}
	return "keepgoing started this thread for the \"" + loop + "\" loop to continue a child lane whose provider hit a usage limit. " +
		"A thread cannot change provider, so that lane cannot run here. " + cortex +
		"Read the earlier thread for its task, what it finished and what was left, before doing anything. " +
		"The earlier thread was left as it was: when its provider's limit resets it may run again, so check that it is not working before you redo its work, and say in this thread if it is. " +
		"Report to your parent thread as the earlier one would have.\n\nContinue from @thread:" + child + ".\n"
}

// ReplaceChildren runs one replacement for p.Coordinator. rec is the record
// in state, updated in place; lifetime is the loop's count, updated in place.
// env.Save is called after every change, before any further bb command.
func ReplaceChildren(ctx context.Context, maker ChildSuccessorMaker, rec **state.ChildSuccessors, lifetime *int, p ReplacePlan, env ChildMoveEnv) (ReplaceResult, error) {
	res := ReplaceResult{}
	now := p.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	r := *rec
	if r == nil || r.Coordinator != p.Coordinator {
		carried := map[string]state.ChildSuccessor{}
		var intent *state.ChildSuccessorIntent
		if r != nil {
			for k, v := range r.Replaced {
				carried[k] = v
			}
			intent = r.Intent // an unsettled creation is never forgotten
		}
		r = &state.ChildSuccessors{Coordinator: p.Coordinator, Provider: p.Provider, Replaced: carried, Intent: intent}
		*rec = r
		if !p.DryRun {
			env.Save()
		}
	}
	if r.Replaced == nil {
		r.Replaced = map[string]state.ChildSuccessor{}
	}
	// An earlier creation whose outcome was never recorded is settled first.
	if in := r.Intent; in != nil {
		if p.DryRun {
			res.Unsettled, res.Title = true, in.Title
			return res, ErrSuccessorUnsettled
		}
		fctx, cancel := context.WithTimeout(ctx, successorFindTime)
		ids, err := maker.FindByTitle(fctx, bb.Place{Project: in.Project, Environment: in.Environment}, in.Title)
		cancel()
		switch {
		case err == nil && len(ids) == 1:
			r.Replaced[in.Child] = state.ChildSuccessor{Thread: ids[0], Title: in.Title, At: now}
			r.Intent = nil
			env.Save()
		case err == nil && len(ids) == 0 && (!in.Asked || in.NotStarted):
			// Proven not created: bb was never asked, or its CLI never
			// started, and nothing has the title. Not counted.
			r.Intent = nil
			r.Created = max(r.Created-1, 0)
			*lifetime = max(*lifetime-1, 0)
			env.Save()
			env.Warn("replacing blocked child lanes: an earlier creation was never made; it is not counted")
		default:
			res.Unsettled, res.Title = true, in.Title
			return res, ErrSuccessorUnsettled
		}
	}
	lctx, cancel := context.WithTimeout(ctx, successorInspectTime)
	children, err := maker.ListChildren(lctx, p.Coordinator)
	cancel()
	if err != nil {
		env.Warn("replacing blocked child lanes: the coordinator's children could not be listed; nothing was created")
		return res, nil
	}
	res.Listed = true
	successors := map[string]bool{}
	for _, s := range r.Replaced {
		successors[s.Thread] = true
	}
	type candidate struct {
		id         string
		place      bb.Place
		permission string
	}
	var eligible []candidate
	var only map[string]bool
	if p.Only != nil {
		only = map[string]bool{}
		for _, id := range p.Only {
			only[id] = true
		}
	}
	ids := []string{}
	for _, c := range children {
		if !c.Archived && !successors[c.ID] && (only == nil || only[c.ID]) {
			ids = append(ids, c.ID)
		}
	}
	sort.Strings(ids)
	// Lane summaries are kept only for children this pass may still replace.
	if k, ok := maker.(interface{ KeepLanes([]string) }); ok {
		defer func() {
			var live []string
			for _, id := range ids {
				if _, done := r.Replaced[id]; !done {
					live = append(live, id)
				}
			}
			k.KeepLanes(live)
		}()
	}
	skip := func(id, reason string) {
		res.Skipped = append(res.Skipped, SkippedLane{Thread: id, Reason: reason})
	}
	unknown := func(id, reason string) {
		// A child that cannot be inspected keeps the pass open, but only
		// for a few passes: then it is skipped for good and counted.
		skip(id, reason)
		if p.DryRun {
			res.Unknown++
			return
		}
		if r.InspectFailures == nil {
			r.InspectFailures = map[string]int{}
		}
		r.InspectFailures[id]++
		if r.InspectFailures[id] >= state.MaxSuccessorInspectFailures {
			res.Uninspectable++
			return
		}
		res.Unknown++
	}
	for _, id := range ids {
		if _, done := r.Replaced[id]; done {
			continue
		}
		if r.InspectFailures[id] >= state.MaxSuccessorInspectFailures {
			res.Uninspectable++
			skip(id, SkipGaveUp)
			continue
		}
		if env.Left() < successorInspectTime+successorScanTime {
			res.Unknown++ // out of time, not a failed inspection
			skip(id, SkipOutOfTime)
			continue
		}
		ictx, cancel := context.WithTimeout(ctx, successorInspectTime)
		info, err := maker.InfoOf(ictx, id)
		cancel()
		if err != nil {
			unknown(id, SkipNotInspected)
			continue
		}
		if info.Provider == p.Provider {
			continue // it can run under the coordinator's provider
		}
		ictx, cancel = context.WithTimeout(ctx, successorScanTime)
		f := maker.InspectLane(ictx, id)
		cancel()
		if !f.Verified {
			unknown(id, SkipNotInspected)
			continue
		}
		// Never a lane that waits for a person, has queued input or a
		// provider retry on the way.
		switch {
		case f.WaitingOnPerson:
			skip(id, SkipWaiting)
			continue
		case f.Queued > 0:
			skip(id, SkipQueued)
			continue
		case f.Retrying:
			skip(id, SkipRetrying)
			continue
		}
		if !p.AllOldProvider {
			// An errored lane whose input or log could not be read may be
			// blocked on a limit: it is not known, never silently left out.
			switch {
			case !f.Errored:
				skip(id, SkipNotErrored)
				continue
			case !f.InputKnown:
				unknown(id, SkipInputUnknown)
				continue
			case !f.ClassKnown:
				unknown(id, SkipLogUnread)
				continue
			case f.Class != decide.ErrRateLimit:
				skip(id, SkipNotLimit(f.Class))
				continue
			case !f.ResetsAt.IsZero() && !f.ResetsAt.After(now):
				skip(id, SkipReset) // a retry, not a duplicate
				continue
			}
		}
		perm := p.Permission
		limit := info.Permission
		if limit == "" {
			limit = p.UnknownChildPermission
		}
		for _, ceiling := range []string{limit, p.Ceiling} {
			if config.PermissionRank(ceiling) >= 0 && config.PermissionRank(ceiling) < config.PermissionRank(perm) {
				perm = ceiling
			}
		}
		eligible = append(eligible, candidate{id, info.Place, perm})
	}
	res.Eligible = len(eligible)
	res.Replaced = len(r.Replaced)
	if p.Lifetime <= 0 {
		p.Lifetime = config.DefaultMaxChildSuccessors
	}
	room := min(config.ChildSuccessorsPerRun-r.Created, p.Lifetime-*lifetime)
	room = max(room, 0)
	res.WouldCreate = min(len(eligible), room)
	if over := len(eligible) - res.WouldCreate; over > 0 {
		if config.ChildSuccessorsPerRun-r.Created <= p.Lifetime-*lifetime {
			res.CappedRun = over
		} else {
			res.CappedLife = over
		}
	}
	if p.DryRun {
		return res, nil
	}
	r.SkippedRun, r.SkippedLife = res.CappedRun, res.CappedLife
	env.Save()
	complete := res.Unknown == 0
	for _, c := range eligible[:res.WouldCreate] {
		if env.Left() < newThreadPlaceTime+successorSpawnTime+successorFindTime || env.Held() {
			complete = false
			break
		}
		title, err := successorTitle(p.Loop)
		if err != nil {
			return res, errors.New("could not generate a title")
		}
		nameCtx, nameCancel := context.WithTimeout(ctx, newThreadPlaceTime)
		title = continuationTitle(nameCtx, maker, c.id, title)
		nameCancel()
		if env.Held() || env.Left() < successorSpawnTime+successorFindTime {
			complete = false
			break
		}
		r.Intent = &state.ChildSuccessorIntent{Child: c.id, Title: title, Project: c.place.Project, Environment: c.place.Environment, RequestedAt: now}
		r.Created++
		*lifetime++
		env.Save()
		if p.Reserve != nil {
			if err := p.Reserve(); err != nil {
				complete = false
				// Nothing was asked of bb: the attempt is not counted.
				r.Intent = nil
				r.Created--
				*lifetime--
				env.Save()
				if errors.Is(err, state.ErrSendLimit) {
					res.SendLimit = res.WouldCreate - res.Created
					return res, nil
				}
				return res, err
			}
		}
		// Saved before bb is asked, and bb is not asked unless it was: an
		// intent on disk without the mark is one bb never saw.
		r.Intent.Asked = true
		saveErr := error(nil)
		if env.SaveChecked != nil {
			saveErr = env.SaveChecked()
		} else {
			env.Save()
		}
		if saveErr != nil {
			r.Intent.Asked = false
			complete = false
			env.Warn("replacing blocked child lanes: the record could not be saved, so no successor was asked for; a later check tries again")
			break
		}
		sctx, cancel := context.WithTimeout(ctx, successorSpawnTime)
		thread, err := maker.Spawn(sctx, bb.SpawnRequest{Place: c.place, Provider: p.Provider, Model: p.Model, Reasoning: p.Reasoning,
			Permission: c.permission, Title: title, Prompt: successorPrompt(p.Loop, c.id, p.MemoryDir), Parent: p.Coordinator})
		cancel()
		if err != nil {
			r.Intent.NotStarted = errors.Is(err, bb.ErrSpawnNotStarted)
			fctx, cancel := context.WithTimeout(ctx, successorFindTime)
			found, ferr := maker.FindByTitle(fctx, c.place, title)
			cancel()
			switch {
			case ferr == nil && len(found) == 1:
				thread = found[0]
			case ferr == nil && len(found) == 0 && errors.Is(err, bb.ErrSpawnRefused):
				// Refused, and no such thread is listed: nothing was created.
				r.Intent = nil
				r.Created--
				*lifetime--
				env.Save()
				env.Warn(fmt.Sprintf("replacing a blocked child lane: bb refused to create its successor: %v", err))
				complete = false
				continue
			default:
				env.Save()
				res.Unsettled, res.Title = true, title
				return res, ErrSuccessorUnsettled
			}
		}
		r.Replaced[c.id] = state.ChildSuccessor{Thread: thread, Title: title, At: now}
		r.Intent = nil
		res.Created++
		res.Replaced = len(r.Replaced)
		env.Save()
	}
	res.Complete = complete
	return res, nil
}

// replaceBlockedChildren runs, past the holds, for a loop on a thread it
// created for a candidate that opted in with bb.replace_blocked_children,
// once that handoff's child move is done. held reports that a creation could
// not be settled and the loop was held for a person.
func (t *tick) replaceBlockedChildren() (held bool) {
	if t.fb == nil || t.admission.Defer {
		return false // creating a conversation waits for admission
	}
	c, ok := t.fb.Find(t.st.Target())
	if ok && isNewThread(c) && !c.BB.ReplacesChildren() && !t.opts.DryRun {
		bb.ForgetSuccessorLanes(t.loop.StateDir) // switched off: nothing is kept
	}
	if !ok || c.Disabled || !isNewThread(c) || !c.BB.ReplacesChildren() {
		return false
	}
	coordinator := t.activeThread()
	m := t.st.ChildMove
	if coordinator == "" || m == nil || m.To != coordinator || !m.Done || m.Candidate != c.ID {
		return false // the children are not all here yet
	}
	if r := t.st.ChildSuccessors; r != nil && r.Coordinator == coordinator && r.Done && r.Intent == nil {
		return false // this handoff's one pass is done
	}
	model, reasoning := c.BB.SuccessorModel()
	p := ReplacePlan{Loop: t.loop.Name, Coordinator: coordinator, Provider: c.Provider, Model: model, Reasoning: reasoning, MemoryDir: prompt.ObserveSharedPointers(t.loop).MemoryDir,
		Permission: c.BB.SuccessorPermission(), UnknownChildPermission: config.DefaultNewThreadPermission, Lifetime: t.loop.Limits.MaxChildSuccessors, DryRun: t.opts.DryRun,
		Reserve: func() error { _, err := t.reserveSend(childSuccessorAction, coordinator); return err },
		// Only the children this handoff moved, and never more than the
		// coordinator's own permission.
		Only: append([]string{}, m.MovedIDs...), Ceiling: c.BB.NewThreadPermission()}
	saveChecked := func() error {
		saved, err := state.Load(t.loop.StateDir)
		if err != nil {
			return err
		}
		saved.ChildSuccessors, saved.ChildSuccessorsCreated = t.st.ChildSuccessors, t.st.ChildSuccessorsCreated
		return state.Save(t.loop.StateDir, saved)
	}
	save := func() { _ = saveChecked() }
	maker := t.opts.Successors(c.BB.CLI, coordinator)
	if at, ok := maker.(interface{ CheckAt(time.Time) }); ok {
		at.CheckAt(t.now) // the lanes are read on the check's clock, as the session is
	}
	p.Now = t.now
	res, err := ReplaceChildren(t.ctx, maker, &t.st.ChildSuccessors, &t.st.ChildSuccessorsCreated, p,
		ChildMoveEnv{Left: t.left, Held: t.heldNow, Save: save, SaveChecked: saveChecked, Warn: func(s string) { t.warn("%s", s) }})
	if res.Listed || res.Unsettled {
		t.res.Successors = &res
	}
	if res.Complete && !t.opts.DryRun && t.st.ChildSuccessors != nil {
		t.st.ChildSuccessors.Done = true
		save()
		bb.ForgetSuccessorLanes(t.loop.StateDir) // the pass is over
	}
	if errors.Is(err, ErrSuccessorUnsettled) && !t.opts.DryRun {
		d := decide.Decision{Action: decide.AwaitUser, Reason: fmt.Sprintf("keepgoing asked BB to create a successor thread titled %q for a blocked child lane and cannot tell whether it exists. "+
			"Nothing else was created. Look for it in BB; if it exists under another title, stop or archive it. Then resume to look again, or, if BB does not list it, run keepgoing transfer replace-children --discard-pending-successor and resume", res.Title)}
		t.res.Action, t.res.Reason = string(d.Action), d.Reason
		if err := t.act(nil, d); err != nil {
			t.warn("could not hold the loop: %v", err)
		}
		return true
	}
	if err != nil && !errors.Is(err, ErrSuccessorUnsettled) {
		t.warn("replacing blocked child lanes: %v", err)
	}
	if res.Created > 0 {
		t.report("handoff", fmt.Sprintf("%s: created %d successor thread(s) on %s for child lanes blocked on another provider's usage limit; the blocked lanes were left as they were", t.loop.Name, res.Created, c.Provider),
			map[string]any{"successorsCreated": res.Created, "successorsEligible": res.Eligible})
	}
	return false
}

// defaultSuccessors builds bb for replacing blocked lanes: whole lane logs,
// with summaries kept in the loop's state directory between checks.
func defaultSuccessors(stateDir string) func(cli, coordinator string) ChildSuccessorMaker {
	return func(cli, coordinator string) ChildSuccessorMaker {
		return bb.NewSuccessorInspector(cli, coordinator, stateDir)
	}
}
