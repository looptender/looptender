package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	limitsUnlikelyReset = 24 * time.Hour
	limitsSwitchingText = "While another Claude subscription has room: subscription switching uses that one first, and nothing else changes. The rest of this applies when none has room."
)

type limitsStop struct {
	kind   decide.AtLimitKind
	gap    string
	text   string
	do     string
	action string
}

var limitsStops = map[supervise.LimitStop]limitsStop{
	supervise.LimitStopDeadline:         {decide.AtLimitHolds, limitsGapAllowance, "Its deadline has passed, so it holds for a person and nothing moves.", "edit_config", "Change loop.limits.deadline, then resume it."},
	supervise.LimitStopSendLimit:        {decide.AtLimitHolds, limitsGapAllowance, "It has used all the messages it may send, so it holds for a person and nothing moves.", "resume", "Resume it in Studio to give it a new allowance."},
	supervise.LimitStopBudget:           {decide.AtLimitHolds, limitsGapAllowance, "It has reached its token or cost ceiling, so it holds for a person and nothing moves.", "edit_config", "Raise loop.limits.max_tokens or loop.limits.max_cost_estimate, then resume it."},
	supervise.LimitStopPersonClaim:      {decide.AtLimitHeld, limitsGapPersonHere, "A person is working in this session, so nothing moves until they release it or their time in it ends.", "none", "Release the session when you are done with it."},
	supervise.LimitStopClaimUnusable:    {decide.AtLimitHolds, limitsGapPersonHere, "The record of a person working in this session cannot be used, so it holds for a person and nothing moves.", "settle", "Release the session from a terminal, then resume the loop."},
	supervise.LimitStopNoProgress:       {decide.AtLimitHolds, limitsGapAllowance, "At its last check nothing had changed in its repositories for longer than its no-progress limit. Unless something has changed since, it holds for a person and nothing moves.", "resume", "Resume it in Studio to give it a new allowance."},
	supervise.LimitStopProgressUnknown:  {decide.AtLimitStopped, limitsGapAllowance, "Its record of progress cannot be used, so nothing moves.", "inspect", "Check that progress.json in its state folder can be read and that this computer's clock is right."},
	supervise.LimitStopNewThreadPending: {kind: decide.AtLimitHolds, text: "It holds for a person, because an earlier new conversation is unconfirmed."},
	supervise.LimitStopProvider:         {decide.AtLimitHolds, limitsGapCurrentHeld, "The provider it runs on now restricted this device's use of it, so it holds for a person and nothing moves. This is not a limit.", "review_account", "Review the restriction on the Accounts page."},
	supervise.LimitStopAccount:          {decide.AtLimitHolds, limitsGapCurrentHeld, "The account it runs on now is on hold, so it holds for a person and nothing moves. This is not a limit.", "review_account", "Review the hold on the Accounts page."},
	supervise.LimitStopHoldsUnreadable:  {decide.AtLimitHolds, limitsGapCurrentHeld, "Holds on accounts cannot be read, so it holds for a person and nothing moves.", "inspect", "Repair the holds record on the Accounts page."},
	supervise.LimitStopWindow:           {decide.AtLimitWaits, limitsGapHours, "It is outside its working hours, so nothing moves until they start.", "edit_config", "Change loop.window in its configuration if these hours are wrong."},
	supervise.LimitStopRefusal:          {decide.AtLimitWaits, limitsGapRefusal, "The provider declined its last turns and none has gone through since, so nothing moves. A refusal is not a limit.", "settle", "Read what was declined and decide how it should go on."},
}

var limitsNotCheckingStop = limitsStop{gap: limitsGapNotChecking, do: "inspect", action: "Find out why its checks stopped, and start its supervisor again."}

func (w *limitsPlanWorld) look(ctx context.Context, x *limitPlanFacts) error {
	x.target, x.cur, x.here = state.Primary, x.cfg.Loop.PrimaryCandidate(), x.cfg.Loop.Agent
	if config.ObservedOnly(x.cfg.Loop.Adapter) {
		x.next = decide.NextAtLimit(x.at.facts)
		return nil
	}
	now := w.opts.now
	x.target = x.st.Target()
	x.reset = limitsWaitUntil(*x, now)
	obs := decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	if c, ok := x.fb.Find(x.target); ok {
		x.cur = c
	}
	can := limitsAbilitiesOf(x.cur.Agent)
	switch {
	case x.reset != nil:
		obs.ResetsAt = *x.reset
	case can.SaysReset == limitsAbilityNo:
		obs.ResetUnknown = true
	default:
		obs.ResetsAt = now.Add(limitsUnlikelyReset + x.cfg.Loop.Errors.WaitIfResetWithin.Duration)
	}
	holds := ""
	if dir, err := accountsDirectory(w.opts.accountsDir); err == nil {
		holds = dir
	}
	var err error
	x.outlook, err = supervise.AtLimit(ctx, x.cfg, x.ctl, x.st, x.reg, obs, supervise.AtLimitOptions{Now: now, ProviderRestrictionsDir: holds, AccountQuota: tickAccountQuota, AccountReserve: tickAccountReserve})
	if err != nil {
		return err
	}
	if x.outlook.Target != x.target {
		x.target, x.cur = x.outlook.Target, x.cfg.Loop.PrimaryCandidate()
	}
	x.here = x.outlook.Agent
	x.checks = describeSchedule(&x.cfg.Loop, x.st, x.ctl, nil, now).sch
	facts := x.at.facts
	facts.Healthy, facts.Meets = x.outlook.Healthy, x.outlook.Meets
	facts.Router = atLimitRouted(x.at, w.switching)
	x.next = limitsNext(*x, decide.NextAtLimit(facts), can, w.opts.staleAfter)
	return nil
}

func atLimitRouted(a *atLimitFacts, sw *studioSwitching) bool {
	return sw != nil && sw.On && a.claudeDir != "" && slices.Contains(sw.pointed, a.claudeDir)
}

func limitsNext(x limitPlanFacts, r decide.AtLimit, can limitPlanAbilities, staleAfter time.Duration) decide.AtLimit {
	o := x.outlook
	at := func(kind decide.AtLimitKind, why string) decide.AtLimit {
		return decide.AtLimit{Kind: kind, Why: why, Router: r.Router}
	}
	early := map[string]string{decide.AtLimitEarlySwitchAt: "quota_threshold", decide.AtLimitEarlyReserve: "personal_reserve"}[r.Early]
	movesEarly := early != "" && o.EarlyNext[early] != "" && o.Decision.LimitWait != decide.WaitResetSoon
	switch {
	case o.Stop == supervise.LimitStopControl:
		return r
	case x.checks.Overdue:
		return at(decide.AtLimitStopped, limitsGapNotChecking)
	case x.st.CheckedAt.IsZero(), x.checks.For > staleAfter && x.checks.Basis != "usual":
		return at("unknown", limitsGapNotChecking)
	case o.Stop != "":
		return at(limitsStops[o.Stop].kind, string(o.Stop))
	case o.SkipOnce && (o.Decision.Action == decide.Handoff || movesEarly):
		return at(decide.AtLimitWaits, limitsWhySkipOnce)
	case o.Next != "":
		r.Kind, r.Why, r.Route = decide.AtLimitNext, "", decide.LimitRoute{ID: o.Next}
		return r
	case movesEarly:
		r.Kind, r.Why, r.Route = decide.AtLimitNext, decide.AtLimitWhyHandoffOff, decide.LimitRoute{ID: o.EarlyNext[early]}
		return r
	case can.SeesLimit == limitsAbilityNo:
		return at(decide.AtLimitHolds, limitsGapNotSeen)
	case o.NothingMove.SpendHold:
		return at(decide.AtLimitHolds, limitsWhySpend)
	case o.NothingMove.Action == decide.AwaitUser:
		return at(decide.AtLimitHolds, decide.AtLimitWhyNewThreadCap)
	case o.Decision.LimitWait == decide.WaitResetSoon:
		return at(decide.AtLimitWaits, limitsWhyResetSoon)
	}
	why := r.Why
	if r.Kind != decide.AtLimitWaits {
		why = decide.AtLimitWhyNoneReady
	}
	if o.NothingMove.Action == decide.Reprompt && !o.TriesLater {
		return at(decide.AtLimitHolds, why)
	}
	return at(decide.AtLimitWaits, why)
}

func limitsPayPerUse(reason string) (text string, action limitPlanAction) {
	switch {
	case strings.HasPrefix(reason, config.MeteredNotApproved):
		return "Paid by use, and no person has approved it for this coordinator.", limitPlanAction{Code: "approve_spend", Label: "Approve it from an ordinary terminal, in the folder with the loop's configuration.", Command: "looptender metered approve"}
	case strings.HasPrefix(reason, decide.MeteredNotAllowed), strings.HasPrefix(reason, decide.MeteredNoCeiling):
		return "Paid by use, and this coordinator's configuration does not allow it with a daily ceiling.", limitPlanAction{Code: "edit_config", Label: "Allow it under loop.metered in the loop's configuration, with a ceiling for each day."}
	case strings.HasPrefix(reason, decide.SpendCeiling):
		return "Paid by use, and today's spending ceiling is reached.", limitPlanAction{Code: "edit_config", Label: "Wait for the next day (UTC), or raise the ceiling in the loop's configuration and approve it again."}
	}
	return "Paid by use, and it is held back because today's spending is not known or its settings do not allow it.", limitPlanAction{Code: "inspect", Label: "Read what it says about spending, in the folder with the loop's configuration.", Command: "looptender metered show"}
}

func limitsNoResetText(x limitPlanFacts) string {
	place := limitsPlaceOf(x.cur.Agent).said
	return place + " does not say when a limit resets, so it is asked to go on again and then holds for a person"
}

func limitsWaitWords(x limitPlanFacts) string {
	if x.next.Kind == decide.AtLimitHolds {
		return limitsNoResetText(x)
	}
	if x.reset == nil && x.outlook.TriesLater && limitsAbilitiesOf(x.cur.Agent).SaysReset == limitsAbilityNo {
		return "it is asked to go on again, and then tries again later and keeps checking its fallbacks"
	}
	return "it waits for the reset"
}

func limitsLoopSummary(x limitPlanFacts, l limitPlanLoop, now time.Time) string {
	head := "At a " + limitsWords(limitsLimitOwner(l.Now.limitPlanRoute), "limit: ")
	if config.ObservedOnly(x.cfg.Loop.Adapter) {
		return head + "nothing moves. Looptender can see this session but cannot move it."
	}
	text := head + limitsOutcomeText(x, l, now)
	if x.next.Router && x.next.Why != limitsGapNotChecking && x.outlook.Stop == "" {
		text += " Before that, subscription switching uses another Claude subscription while one has room."
	}
	return text
}

func limitsOutcomeText(x limitPlanFacts, l limitPlanLoop, now time.Time) string {
	if x.next.Why == limitsGapNotChecking {
		return limitsNotCheckingText(x, now)
	}
	if s, ok := limitsStops[x.outlook.Stop]; ok {
		return limitsLowerFirst(s.text)
	}
	switch x.next.Kind {
	case decide.AtLimitStopped, decide.AtLimitHeld:
		return "nothing moves. " + l.StateText
	case decide.AtLimitNext:
		for _, s := range l.Steps {
			if !s.Next {
				continue
			}
			where := map[string]string{limitsKindSame: "in the same conversation", limitsKindNew: "in a new conversation", limitsKindOther: "in another existing conversation", limitsKindHeadless: "in a session of its own, starting from a brief", limitsKindCommand: "through its command"}[s.Kind]
			text := limitsPassedOver(l.Steps, s.Rank) + s.words() + " takes over " + where + ". " + s.Reason.Text
			if x.next.Why == decide.AtLimitWhyHandoffOff {
				text += " It moves only early; at the limit itself moving on is off."
			}
			return text
		}
	}
	switch x.next.Why {
	case limitsGapNotSeen:
		return limitsPlaceOf(x.cur.Agent).said + " does not tell Looptender about it, so nothing moves. It is asked to go on again, and then holds for a person."
	case limitsWhySpend:
		return "it holds for a person, because every step that could take over is paid by use and held back."
	case decide.AtLimitWhyNewThreadCap:
		return "it holds for a person, because its new conversations are used up."
	case limitsWhySkipOnce:
		return "nothing moves at its next check, because a person resumed it after a message that may have been delivered. After that check it can move again."
	case limitsWhyResetSoon:
		return "it waits, because this limit resets in " + dockSpan(x.reset.Sub(now)) + "."
	}
	wait := limitsWaitWords(x)
	switch {
	case len(l.Steps) == 0 && len(l.Skipped) == 0:
		return wait + ". No fallbacks are set up."
	case x.next.Why == decide.AtLimitWhyHandoffOff:
		return wait + ", because moving on is switched off."
	case x.next.Kind == decide.AtLimitHolds:
		return "none of its fallbacks was ready at the last check. " + wait + "."
	case slices.ContainsFunc(l.Steps, func(s limitPlanStep) bool { return s.Check.NextAt != nil && !s.Check.NextAt.After(now) }):
		return wait + ", because none of its fallbacks was ready at the last check. A check that is due now runs first and can change that."
	}
	return wait + ", because none of its fallbacks can take over now."
}

func limitsNotCheckingText(x limitPlanFacts, now time.Time) string {
	switch {
	case x.st.CheckedAt.IsZero():
		return "it is not known whether anything would move, because no check is recorded yet."
	case !x.checks.Overdue:
		return "it is not known whether anything would move. Its last check was " + dockAgo(now, x.st.CheckedAt) + ", so whether it is still being checked is unknown."
	}
	return "nothing moves, because its checks have stopped. The last one was " + dockAgo(now, x.st.CheckedAt) + "."
}
