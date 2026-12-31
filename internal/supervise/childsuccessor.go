package supervise

import (
	"context"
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

type ChildSuccessorMaker interface {
	ListChildren(ctx context.Context, parent string) ([]bb.ListedChild, error)
	InfoOf(ctx context.Context, thread string) (bb.ThreadInfo, error)
	InspectLane(ctx context.Context, id string) decide.LaneFacts
	FindByTitle(ctx context.Context, p bb.Place, title string) ([]string, error)
	Spawn(ctx context.Context, r bb.SpawnRequest) (string, error)
}

type ReplacePlan struct {
	Loop                   string
	Name                   string
	Coordinator            string
	Provider               string
	Model                  string
	Reasoning              string
	Permission             string
	Ceiling                string
	UnknownChildPermission string
	AllOldProvider         bool
	Lifetime               int
	DryRun                 bool
	MemoryDir              string
	Only                   []string
	Now                    time.Time
	Reserve                func() error
}

type ReplaceResult struct {
	Eligible      int           `json:"eligible"`
	WouldCreate   int           `json:"wouldCreate"`
	Created       int           `json:"created"`
	Replaced      int           `json:"replaced"`
	CappedRun     int           `json:"cappedPerRun,omitempty"`
	CappedLife    int           `json:"cappedLifetime,omitempty"`
	SendLimit     int           `json:"stoppedBySendLimit,omitempty"`
	Unknown       int           `json:"unknown,omitempty"`
	Uninspectable int           `json:"uninspectable,omitempty"`
	Unsettled     bool          `json:"unsettled,omitempty"`
	Complete      bool          `json:"complete,omitempty"`
	Title         string        `json:"title,omitempty"`
	Listed        bool          `json:"listed"`
	EligibleIDs   []string      `json:"-"`
	Skipped       []SkippedLane `json:"-"`
}

type SkippedLane struct {
	Thread string `json:"thread"`
	Reason string `json:"reason"`
}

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

func SkipNotLimit(class decide.ErrorClass) string {
	return "its error is not a usage limit (" + string(class) + ")"
}

const childSuccessorAction = "child_successor"

var ErrSuccessorUnsettled = errors.New("a successor thread may have been created and could not be found")

const (
	successorInspectTime = 10 * time.Second
	successorScanTime    = 30 * time.Second
	successorSpawnTime   = 30 * time.Second
	successorFindTime    = 20 * time.Second
)

func successorName(p ReplacePlan, title string) string {
	switch {
	case title != "":
		return title
	case p.Name != "":
		return p.Name + " · lane"
	}
	return p.Loop + " · lane"
}

func successorPrompt(loop, child, memoryDir string) string {
	cortex := ""
	if memoryDir != "" {
		cortex = "Cortex first: before reading the earlier thread, read this loop's Cortex project memory, starting with the index in " + memoryDir + ", then searching it with cortex recall --query; the earlier thread supplements it, it does not replace it. It grants no permission, approval or release. "
	}
	return "keepgoing started this thread for the \"" + loop + "\" loop to continue a child lane whose provider hit a usage limit. " +
		"A thread cannot change provider, so that lane cannot run here. " + cortex +
		"Read the earlier thread for its task, what it finished and what was left, before doing anything. " +
		"The earlier thread was left as it was: when its provider's limit resets it may run again, so check that it is not working before you redo its work, and say in this thread if it is. " +
		"Report to your parent thread as the earlier one would have.\n\nContinue from @thread:" + child + ".\n"
}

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
			intent = r.Intent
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
	allLive := []string{}
	ids := []string{}
	for _, c := range children {
		if !c.Archived && !successors[c.ID] {
			allLive = append(allLive, c.ID)
			if only == nil || only[c.ID] {
				ids = append(ids, c.ID)
			}
		}
	}
	sort.Strings(allLive)
	sort.Strings(ids)
	if k, ok := maker.(interface{ KeepLanes([]string) }); ok {
		defer func() {
			var live []string
			for _, id := range allLive {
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
			res.Unknown++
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
			continue
		}
		ictx, cancel = context.WithTimeout(ctx, successorScanTime)
		f := maker.InspectLane(ictx, id)
		cancel()
		if !f.Verified {
			unknown(id, SkipNotInspected)
			continue
		}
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
				skip(id, SkipReset)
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
	if len(eligible) > 0 {
		res.EligibleIDs = make([]string, len(eligible))
		for i, c := range eligible {
			res.EligibleIDs[i] = c.id
		}
	}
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
		nameCtx, nameCancel := context.WithTimeout(ctx, newThreadPlaceTime)
		title, err := continuedTitle(successorName(p, sourceTitle(nameCtx, maker, c.id)), p.Provider)
		nameCancel()
		if err != nil {
			return res, errors.New("could not generate a title")
		}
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

func (t *tick) replaceBlockedChildren() (held bool) {
	if t.fb == nil || t.admission.Defer {
		return false
	}
	c, ok := t.fb.Find(t.st.Target())
	if ok && isNewThread(c) && !c.BB.ReplacesChildren() && !t.opts.DryRun {
		bb.ForgetSuccessorLanes(t.loop.StateDir)
	}
	if !ok || c.Disabled || !isNewThread(c) || !c.BB.ReplacesChildren() {
		return false
	}
	coordinator := t.activeThread()
	m := t.st.ChildMove
	if coordinator == "" || m == nil || m.To != coordinator || !m.Done || m.Candidate != c.ID {
		return false
	}
	if r := t.st.ChildSuccessors; r != nil && r.Coordinator == coordinator && r.Done && r.Intent == nil {
		return false
	}
	model, reasoning := c.BB.SuccessorModel()
	name, _ := t.shownName(coordinator)
	p := ReplacePlan{Loop: t.loop.Name, Name: name, Coordinator: coordinator, Provider: c.Provider, Model: model, Reasoning: reasoning, MemoryDir: prompt.ObserveSharedPointers(t.loop).MemoryDir,
		Permission: c.BB.SuccessorPermission(), UnknownChildPermission: config.DefaultNewThreadPermission, Lifetime: t.loop.Limits.MaxChildSuccessors, DryRun: t.opts.DryRun,
		Reserve: func() error { _, err := t.reserveSend(childSuccessorAction, coordinator); return err },
		Only:    append([]string{}, m.MovedIDs...), Ceiling: c.BB.NewThreadPermission()}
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
		at.CheckAt(t.now)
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
		bb.ForgetSuccessorLanes(t.loop.StateDir)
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

func defaultSuccessors(stateDir string) func(cli, coordinator string) ChildSuccessorMaker {
	return func(cli, coordinator string) ChildSuccessorMaker {
		return bb.NewSuccessorInspector(cli, coordinator, stateDir)
	}
}
