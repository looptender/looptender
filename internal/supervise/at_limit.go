package supervise

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/window"
)

type LimitStop string

const (
	LimitStopControl          LimitStop = "control"
	LimitStopDeadline         LimitStop = "deadline"
	LimitStopPersonClaim      LimitStop = "person_claim"
	LimitStopClaimUnusable    LimitStop = "person_claim_unusable"
	LimitStopSendLimit        LimitStop = "send_limit"
	LimitStopNoProgress       LimitStop = "no_progress"
	LimitStopProgressUnknown  LimitStop = "progress_unreadable"
	LimitStopNewThreadPending LimitStop = "new_thread_pending"
	LimitStopBudget           LimitStop = "budget"
	LimitStopProvider         LimitStop = "provider_restricted"
	LimitStopAccount          LimitStop = "account_held"
	LimitStopHoldsUnreadable  LimitStop = "holds_unreadable"
	LimitStopWindow           LimitStop = "outside_window"
	LimitStopRefusal          LimitStop = "refusal_unrecovered"
)

type RouteBlock string

const (
	RouteBlockBrief      RouteBlock = "brief"
	RouteBlockHeld       RouteBlock = "held"
	RouteBlockMetered    RouteBlock = "metered"
	RouteBlockResting    RouteBlock = "resting"
	RouteBlockReserve    RouteBlock = "reserve"
	RouteBlockNewThread  RouteBlock = "new_thread"
	RouteBlockUnapproved RouteBlock = "unapproved"
)

const (
	quotaThresholdReason  = "quota_threshold"
	personalReserveReason = "personal_reserve"
	reserveRoomUnread     = "no fresh usage reading confirming room above personal reserve"
)

type AtLimitOptions struct {
	Now                     time.Time
	ProviderRestrictionsDir string
	AccountQuota            func(accountID string) (probe.Usage, bool)
	AccountReserve          func(accountID string) (int, bool)
}

type RouteSkip struct {
	Block  RouteBlock
	Reason string
}

type LimitOutlook struct {
	Stop        LimitStop
	Target      string
	Agent       config.Agent
	Decision    decide.Decision
	Next        string
	EarlyNext   map[string]string
	Skipped     map[string]RouteSkip
	Healthy     []string
	Meets       bool
	SkipOnce    bool
	Checked     map[string]bool
	NothingMove decide.Decision
	TriesLater  bool
}

type routeSkip struct {
	block RouteBlock
	why   string
}

func (t *tick) failoverInput(obs decide.Observation, summary health.Summary) decide.Failover {
	f := decide.Failover{
		Eligible:          contains(t.loop.Errors.FailoverOn, string(obs.ErrorClass)),
		Available:         t.fb != nil && summary.Meets,
		WaitIfResetWithin: t.loop.Errors.WaitIfResetWithin.Duration,
		WaitedOut:         decide.LimitWaitedOut(obs, t.st.LastSendAttemptAt, t.now),
	}
	if obs.ResetsAt.After(t.now) {
		f.ResetIn = obs.ResetsAt.Sub(t.now)
	}
	return f
}

func (t *tick) withStandingHolds(in decide.Input, agent config.Agent) decide.Input {
	in.ProviderRestrictionUnreadable = t.providerRestrictionsErr != nil
	in.ProviderRestricted = t.providerRestrictionsErr == nil && t.providerRestricted(routeProvider(agent))
	in.AccountHoldsUnreadable = t.accountHoldsErr != nil
	in.AccountHeld = t.accountHoldsErr == nil && t.accountHeld(agent)
	return in
}

func (t *tick) handoffOrder(summary health.Summary) []string {
	order := append([]string(nil), summary.Healthy...)
	sort.SliceStable(order, func(i, j int) bool { return t.st.ExactCut[order[i]] < t.st.ExactCut[order[j]] })
	return order
}

func (t *tick) handoffSkip(from string, c config.Candidate, reason string, afterProbe bool) routeSkip {
	if v := decide.BriefGate(t.handoffBriefs(c.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration); v != decide.BriefAllowed {
		return routeSkip{RouteBlockBrief, string(v)}
	}
	if why := t.routeHold(c.Agent); why != "" {
		return routeSkip{RouteBlockHeld, why}
	}
	if g := t.meteredGate(c.ID); g != nil && g.Hold {
		return routeSkip{RouteBlockMetered, g.Reason}
	}
	if reason != personMoveReason && !t.stepRested(c.ID) {
		return routeSkip{RouteBlockResting, decide.StepRestingReason}
	}
	if reason == personalReserveReason {
		if why := t.reserveTargetSkip(from, c, nil, afterProbe); why != "" {
			return routeSkip{RouteBlockReserve, why}
		}
	}
	if why := t.newThreadGate(c, reason); why != "" {
		return routeSkip{RouteBlockNewThread, why}
	}
	return routeSkip{}
}

func (t *tick) scheduledProbeApplies(c config.Candidate, active, activeGroup string) bool {
	return c.ID != active && (activeGroup == "" || c.Group != activeGroup) && !probeSpends(c) && t.routeHold(c.Agent) == ""
}

func AtLimit(ctx context.Context, cfg *config.Config, ctl control.File, st state.File, reg *health.Registry, obs decide.Observation, opts AtLimitOptions) (LimitOutlook, error) {
	t := &tick{ctx: ctx, cfg: cfg, loop: cfg.Loop, fb: cfg.FallbackSet, st: st, ctl: ctl, reg: reg, now: opts.Now, res: &Result{},
		opts: Options{DryRun: true, Now: opts.Now, ProviderRestrictionsDir: opts.ProviderRestrictionsDir, AccountQuota: opts.AccountQuota, AccountReserve: opts.AccountReserve}}
	t.keepCurrentRoute()
	listed := t.fb
	t.loadMetered()
	t.loadProviderRestrictions()
	target, agent := t.resolveActive()
	t.res.Target = target
	gate := ctl.Gate()
	out := LimitOutlook{Target: target, Agent: agent, SkipOnce: st.SkipHandoffOnce, EarlyNext: map[string]string{}, Skipped: map[string]RouteSkip{}, Checked: map[string]bool{}}
	in := decide.Input{Obs: obs, Control: gate, InWindow: true, MaxReprompts: t.loop.Errors.MaxReprompts,
		MaxTokens: t.loop.Limits.MaxTokens, MaxCostEstimate: t.loop.Limits.MaxCostEstimate}
	if l, ok := state.LoadUsageLedger(t.loop.StateDir); ok {
		in.LedgerTokens, in.LedgerCostUSD = l.Totals.TotalTokens(), l.Totals.CostUSD
	}
	in = t.withStandingHolds(in, agent)
	inWindow, _, err := window.Inside(t.loop.Window, t.now)
	if err != nil {
		return out, err
	}
	in.InWindow = inWindow
	refusals := t.gaugeRefusals(obs)
	in.RefusalStreak, in.RefusalAskAfter = refusals.Streak, t.loop.Refusal.AskAfterCount()

	var summary health.Summary
	if t.fb != nil {
		summary = t.filterRestrictedSummary(health.Evaluate(t.fb, reg, t.now, target, agent.Group))
		out.Healthy, out.Meets = summary.Healthy, summary.Meets
		for _, c := range listed.Candidates {
			if why := t.metered.refused[c.ID]; why != "" && c.ID != target {
				out.Skipped[c.ID] = RouteSkip{RouteBlockUnapproved, why}
				continue
			}
			out.Checked[c.ID] = t.scheduledProbeApplies(c, target, agent.Group)
			if skip := t.handoffSkip(target, c, string(obs.ErrorClass), false); skip.why != "" {
				out.Skipped[c.ID] = RouteSkip{skip.block, skip.why}
			}
		}
	}
	t.newThreadCapped = false
	in.Failover = t.failoverInput(obs, summary)
	in.MeteredTurn, in.MeteredMove = t.meteredGate(target), t.meteredMove(summary)

	if out.Stop, out.Decision = t.limitGate(in, target, agent); out.Stop != "" {
		return out, nil
	}
	out.Decision = t.decide("at_limit", in)
	if out.Stop = limitStopOf(in, out.Decision); out.Stop != "" {
		return out, nil
	}
	for _, reason := range []string{quotaThresholdReason, personalReserveReason} {
		out.EarlyNext[reason] = t.firstUnskipped(target, summary, reason)
	}
	t.newThreadCapped = false
	if out.Decision.Action == decide.Handoff {
		if out.Next = t.firstUnskipped(target, summary, string(obs.ErrorClass)); out.Next != "" {
			return out, nil
		}
	}
	if out.Decision.SpendHold {
		out.NothingMove = out.Decision
		return out, nil
	}
	if t.newThreadCapped {
		out.NothingMove = decide.Decision{Action: decide.AwaitUser, Reason: decide.NewThreadCapReason}
		return out, nil
	}
	in.Failover.Available = false
	out.TriesLater = t.limitNeedsAStep(in) && t.aStepComesLater(target, agent.Group)
	in.Failover.StepLater = out.TriesLater
	out.NothingMove = t.decide("at_limit", in)
	return out, nil
}

func (t *tick) firstUnskipped(from string, summary health.Summary, reason string) string {
	if !summary.Meets {
		return ""
	}
	for _, id := range t.handoffOrder(summary) {
		c, _ := t.fb.Find(id)
		if skip := t.handoffSkip(from, c, reason, false); skip.why == "" || skip.why == reserveRoomUnread {
			return id
		}
	}
	return ""
}

func (t *tick) limitGate(in decide.Input, target string, agent config.Agent) (LimitStop, decide.Decision) {
	c := in.Control
	if c.Stop || !c.Enabled || c.Paused || c.AwaitingUser || c.Completed {
		return LimitStopControl, t.decide("at_limit", in)
	}
	if t.loop.Limits.DeadlineReached(t.now) {
		in.DeadlineReached = true
		return LimitStopDeadline, t.decide("at_limit", in)
	}
	if in.PersonClaim = PersonClaimOf(t.loop.StateDir, t.now); in.PersonClaim != decide.PersonClaimNone {
		if in.PersonClaim == decide.PersonClaimHeld {
			return LimitStopPersonClaim, t.decide("at_limit", in)
		}
		return LimitStopClaimUnusable, t.decide("at_limit", in)
	}
	if err := t.sendAllowance(); err != nil {
		in.SendLimitReached = errors.Is(err, state.ErrSendLimit)
		return LimitStopSendLimit, t.decide("at_limit", in)
	}
	reached, err := t.savedNoProgress(target, agent)
	if err != nil {
		return LimitStopProgressUnknown, decide.Decision{Action: decide.None}
	}
	if reached {
		in.NoProgressReached, in.LanesTracked = true, t.loop.Progress.Lanes
		return LimitStopNoProgress, t.decide("at_limit", in)
	}
	if t.st.NewThreadIntent != nil {
		return LimitStopNewThreadPending, decide.Decision{Action: decide.AwaitUser, Reason: unsettledReason(t.st.NewThreadIntent)}
	}
	return "", decide.Decision{}
}

func (t *tick) savedNoProgress(target string, agent config.Agent) (bool, error) {
	timeout := t.loop.Limits.NoProgressTimeout.Duration
	if timeout <= 0 {
		return false, nil
	}
	p, err := t.savedProgress()
	if err != nil || p == nil || !p.Reached(t.now, timeout) {
		return false, err
	}
	if !t.loop.Progress.Lanes {
		return true, nil
	}
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil || lp == nil || !lp.Fresh(t.laneFreshness(target, agent)) {
		return true, nil
	}
	_, extended := t.extendForLanes(*p, *lp, timeout)
	return !extended, nil
}

func limitStopOf(in decide.Input, d decide.Decision) LimitStop {
	switch {
	case d.BudgetLimitHold:
		return LimitStopBudget
	case in.ProviderRestrictionUnreadable, in.AccountHoldsUnreadable:
		return LimitStopHoldsUnreadable
	case in.ProviderRestricted:
		return LimitStopProvider
	case in.AccountHeld:
		return LimitStopAccount
	case !in.InWindow:
		return LimitStopWindow
	case d.LimitWait == decide.WaitRefusalUnrecovered, in.RefusalStreak > 0:
		return LimitStopRefusal
	}
	return ""
}
