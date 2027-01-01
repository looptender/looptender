package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
)

func limitsTargetKey(id string) string { return incident.TargetKey(id) }

func limitsMoveWhy(r incident.Record) string {
	switch {
	case r.Kind == "retarget":
		return "a person or a command moved it"
	case r.Returned != nil:
		if why := timelineReturnReasons[r.Returned.Reason]; why != "" {
			return "what it ran " + why
		}
		return "what it ran could not be used"
	case r.Action == "switch_back":
		return "what it ran before could be used again"
	case r.Observation.ErrorClass == string(decide.ErrRateLimit):
		return "a usage limit"
	}
	if why := dockReason(r.Cause); why != "" {
		return why
	}
	return "the reason is not in the record"
}

func limitsWaitWhy(cause string) string {
	switch cause {
	case string(decide.WaitResetSoon):
		return "the limit was about to reset"
	case "limit_no_fallback":
		return "no fallback could take over"
	case "limit_failover_disabled":
		return "moving on was switched off"
	case string(decide.WaitRefusalUnrecovered):
		return "a refusal was not settled"
	}
	return "the reason is not in the record"
}

func limitsGaps(x limitPlanFacts, l limitPlanLoop, now time.Time) []limitPlanGap {
	out := []limitPlanGap{}
	name := x.entry.Loop
	standard := x.cfg.Loop.FollowsStandard()
	add := func(code string, step int, text, do, action, command string) {
		out = append(out, limitPlanGap{Code: code, Step: step, Text: text, Action: limitPlanAction{Code: do, Label: action, Command: command}})
	}
	if limitsHeldState(l.State) {
		add(limitsGapHeld, 0, l.StateText, "resume", "Resume it in Studio when it should carry on.", "")
	}
	if x.next.Why == limitsGapNotChecking {
		s := limitsNotCheckingStop
		text := limitsNotCheckingText(x, now)
		add(s.gap, 0, strings.ToUpper(text[:1])+text[1:], s.do, s.action, "")
	}
	if s := limitsStops[x.outlook.Stop]; s.gap != "" {
		add(s.gap, 0, s.text, s.do, s.action, "")
	}
	if x.st.NewThreadIntent != nil {
		add(limitsGapUnconfirmed, 0, "A new conversation was asked for and has not been confirmed, so nothing else moves.", "settle", "Look for that conversation in BB, then resume the loop so it looks again.", "")
	}
	if config.ObservedOnly(x.cfg.Loop.Adapter) {
		add(limitsGapWatched, 0, limitsWatchedText, "none", "To give this work fallbacks, start it as a loop Looptender runs itself.", "")
		return out
	}
	addCommand := "looptender fallbacks add --loop " + name
	if standard {
		addCommand = "looptender routes add"
	}
	if len(l.Steps) == 0 {
		text := "No fallbacks are set up, so at a limit nothing takes over."
		switch {
		case x.cfg.RouteList.Unreadable:
			text = "The default fallbacks cannot be read, so at a limit nothing takes over."
		case len(l.Skipped) > 0:
			text = "None of its fallbacks can be used, so at a limit nothing takes over."
		}
		if x.cfg.RouteList.Unreadable {
			add(limitsGapNoFallback, 0, text, "repair_list", "Repair the default fallbacks.", "looptender routes check")
		} else {
			add(limitsGapNoFallback, 0, text, "add_step", "Add a step that draws on another limit.", addCommand)
		}
	}
	if l.Now != nil && l.Now.Can.SeesLimit == limitsAbilityNo {
		add(limitsGapNotSeen, 0, l.Now.RunsIn.said+" does not tell Looptender that a limit was reached, so nothing moves.", "edit_config", "Run it in a way that reports limits; docs/adapters.md lists what each one reports.", "")
	}
	if !slices.Contains(x.cfg.Loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		if standard {
			add(limitsGapMovingOff, 0, "Moving on at a limit is switched off.", "edit_config", "Add rate_limit to errors.failover_on in the loop's configuration.", "")
		} else {
			add(limitsGapMovingOff, 0, "Moving on at a limit is switched off.", "switch_on", "Switch it on.", "looptender fallbacks handoff on --loop "+name)
		}
	}
	if l.Caps != nil && l.Caps.NewConversations.Used >= l.Caps.NewConversations.Max {
		add(limitsGapCapSpent, 0, fmt.Sprintf("All %d new conversations this coordinator may start are used.", l.Caps.NewConversations.Max), "edit_config", "Raise limits.max_new_threads in the loop's configuration, or add a step that needs no new conversation.", "")
	}
	if x.next.Why == decide.AtLimitWhyTooFewReady && slices.ContainsFunc(l.Steps, func(s limitPlanStep) bool { return s.Reason.Code == limitsReasonPassed }) {
		add(limitsGapTooFewReady, 0, "A step passed its check, but these fallbacks ask for more ready steps than there are before anything moves.", "check_now", "Check the other steps, or lower redundancy.min_healthy.", limitsCheckCommand(name))
	}
	for _, s := range l.Steps {
		label := fmt.Sprintf("Step %d (%s): ", s.Rank, s.words())
		text := label + limitsLowerFirst(s.Reason.Text)
		switch s.Reason.Code {
		case limitsGapPayPerUse:
			_, a := limitsPayPerUse(s.blocked)
			add(s.Reason.Code, s.Rank, text, a.Code, a.Label, a.Command)
		case limitsGapAccountHeld:
			add(s.Reason.Code, s.Rank, text, "review_account", "Review the hold on the Accounts page.", "")
		case limitsGapCheckFailed:
			action := "Fix the cause, then check it again. A check is one small real request."
			if s.Check.Problem == limitsProblem("rate_limit") {
				action = "Wait for that limit to reset, then check it again. A check is one small real request."
			}
			add(s.Reason.Code, s.Rank, text, "check_now", action, limitsCheckCommand(name))
		case limitsGapNeverChecked, limitsGapCheckOld:
			add(s.Reason.Code, s.Rank, text, "check_now", "Check it now. A check is one small real request.", limitsCheckCommand(name))
		}
	}
	for _, k := range l.Skipped {
		text := k.words() + ": " + limitsLowerFirst(k.Text)
		if standard && len(l.Steps) > 0 && k.Code != limitsGapNotAllowed {
			continue
		}
		switch k.Code {
		case limitsGapPayPerUse:
			_, a := limitsPayPerUse(decide.MeteredNotAllowed)
			add(k.Code, 0, text, a.Code, a.Label, a.Command)
		case limitsGapNotAllowed:
			add(k.Code, 0, text, "allow_new_conversation", "Add new_conversation to loop.routes_allow in its configuration, if it may.", "")
		case limitsGapSameLimit:
			add(k.Code, 0, text, "edit_step", "Use a step with its own limit, or correct the limit label if it is wrong.", addCommand)
		case limitsGapNotUsable:
			add(k.Code, 0, text, "edit_step", "Change the step, or give this coordinator its own fallbacks.", "looptender routes own --loop "+name)
		}
	}
	if len(l.Steps) > 0 && !slices.ContainsFunc(l.Steps, func(s limitPlanStep) bool { return s.After != "model" }) {
		add(limitsGapOneAccount, 0, "As far as Looptender can tell, every step uses the account it is on now, so a limit on the whole account stops them all.", "add_step", "Add a step on another account or provider.", addCommand)
	}
	for _, s := range l.Steps {
		if s.Lanes.What != "replaced" || x.working == nil {
			continue
		}
		room := max(0, min(config.ChildSuccessorsPerRun, *s.Lanes.OverLife-*s.Lanes.Used))
		if *x.working > room {
			add(limitsGapLanes, s.Rank, fmt.Sprintf("Step %d can continue %d of the %s working now; the rest wait for their limit to reset.", s.Rank, room, dockPlural(*x.working, "lane", "lanes")),
				"edit_config", "Keep fewer lanes working, or raise limits.max_child_successors if the loop's life total is what is short.", "")
			break
		}
	}
	if len(l.Steps) > 0 && slices.Contains(x.cfg.Loop.Errors.FailoverOn, string(decide.ErrRateLimit)) && !limitsBackChosen(x.cfg.Loop, x.raw) {
		const text = "It moves at a limit but does not come back: it stays where it moved until a person moves it back, and nobody has chosen that."
		if why, fix := limitsBackStop(x.cfg.Loop); why != "" {
			add(limitsGapStaysAway, 0, text+" "+why, "edit_config", fix, "")
		} else if slices.Contains([]string{"bb", "claude", "codex"}, x.cfg.Loop.Adapter) {
			add(limitsGapStaysAway, 0, text, "set_going_back", "Let it go back by itself after the reset, or choose that it stays.", "looptender limits set --loop "+name+" --go-back automatic")
		} else {
			add(limitsGapStaysAway, 0, text, "edit_config", "Set loop.switch_back.enabled to true or false in its configuration.", "")
		}
	}
	slices.SortStableFunc(out, func(a, b limitPlanGap) int {
		return slices.Index(limitsGapCodes, a.Code) - slices.Index(limitsGapCodes, b.Code)
	})
	return out
}

func limitsHeldState(state string) bool {
	return slices.Contains([]string{limitsStateHeld, limitsStatePaused, limitsStateStopped, limitsStateOff, limitsStateDone}, state)
}

func limitsCheckCommand(name string) string { return "looptender fallbacks check --loop " + name }

func limitsLowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
