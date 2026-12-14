package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/supervise"
)

type studioReviewKey struct{}

func withStudioReview(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), studioReviewKey{}, true))
}

func wantsStudioReview(r *http.Request) bool {
	want, _ := r.Context().Value(studioReviewKey{}).(bool)
	return want
}

func studioHoldReview(p panelPreview, l panelLoop, ctl control.File, reach supervise.StopReach, stopNow bool) panelPreview {
	if p.Action != "stop" && p.Action != "pause" {
		return p
	}
	details := []dockText{p.Lines[0]}
	label := panelActions[p.Action]
	switch {
	case p.Action == "stop":
		p.Lines = []dockText{
			txt(studioStopEffect(reach, stopNow)),
			txt("Nothing is sent until you resume it. " + studioStopLanes(p.Stop)),
		}
		if p.Stop != nil && p.Stop.Queued != nil && *p.Stop.Queued > 0 {
			n := *p.Stop.Queued
			details = append(details, txt(fmt.Sprintf("%d %s queued in lanes that have not started. BB may run %s.", n, plural(n, "message is", "messages are"), plural(n, "it", "them"))))
		}
		if stopNow {
			details = append(details, txt("If a check of this loop is running when you confirm, that check or the next one carries out the stop, and the result says so."))
		}
		if ctl.Ownership != nil {
			details = append(details, txt("This loop is supervised for a conversation. Stopping here holds it for that conversation too; it does not tell the conversation why."))
		}
	default:
		first := "Nothing is sent until you resume it."
		if l.Observed {
			label += " checking"
			first = "looptender stops checking this session until you resume checking."
			if l.ObservedWakes {
				first = "looptender stops checking and idle wakes until you resume checking."
			}
		}
		p.Lines = []dockText{
			txt(first),
			txt("The session is not stopped: a running turn, a running check and its lanes keep going."),
		}
		details = append(details, txt("Its route, note, other holds and ownership do not change."))
	}
	p.Confirm = label
	p.Details = append(details,
		txt("If the loop's control record changes before you confirm, nothing is changed and you are asked to review again."),
		txt("This review expires at ", tm(p.ExpiresAt, "clock"), "."))
	return p
}

func studioStopEffect(reach supervise.StopReach, stopNow bool) string {
	switch reach {
	case supervise.StopCutsTurn:
		when := "The loop's next check"
		if stopNow {
			when = "Confirming"
		}
		return when + " cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped."
	case supervise.StopOnlyNextSend:
		return "A running turn is not cut off: this agent cannot be stopped mid-turn. Stop only prevents the next send."
	case supervise.StopOnlyChecks:
		return "looptender stops checking this session. It never stops the session itself, so a running turn finishes."
	}
	return "The loop's next check cuts off a running turn if its agent allows that. This review cannot confirm that the session stopped."
}

func studioStopLanes(c *stopChoices) string {
	if c == nil || c.Lanes == nil {
		return "Its lanes, if it has any, keep running."
	}
	n := *c.Lanes
	switch {
	case n == 0 && !c.LanesAtLeast:
		return "None of its lanes is running now."
	case c.LanesAtLeast:
		return fmt.Sprintf("At least %d of its lanes %s running now and will keep running.", n, plural(n, "is", "are"))
	}
	return fmt.Sprintf("%d of its lanes %s running now and will keep running.", n, plural(n, "is", "are"))
}

func studioGroupHoldReview(p panelPreview, items []panelGroupItem, itemLines int) panelPreview {
	fits, now, queued := 0, 0, 0
	for _, it := range items {
		if !it.Fits {
			continue
		}
		fits++
		if it.now() {
			now++
		}
		if it.stop != nil && it.stop.Queued != nil {
			queued += *it.stop.Queued
		}
	}
	all := p.Lines
	details := append([]dockText{}, all[:itemLines+1]...)
	if p.Action == "stop" {
		when := "Running turns are cut off when you confirm, or by a check already running."
		switch {
		case now == 0:
			when = "Each loop's next check cuts off a running turn where its agent allows that."
		case now < fits:
			when = fmt.Sprintf("Running turns are cut off where the agent allows: %d %s when you confirm, the other %d at %s next check.", now, plural(now, "loop", "loops"), fits-now, plural(fits-now, "its", "their"))
		}
		p.Lines = []dockText{
			txt(when + " This review cannot confirm that the sessions stopped."),
			txt("Nothing is sent to a stopped loop until you resume it. Lanes keep running."),
		}
		details = append(details, txt("An edit in progress in a turn that is cut off may be left half done."))
		if queued > 0 {
			details = append(details, txt(fmt.Sprintf("%d %s queued in lanes that have not started. BB may run %s.", queued, plural(queued, "message is", "messages are"), plural(queued, "it", "them"))))
		}
	} else {
		p.Lines = []dockText{
			txt("Nothing is sent to a paused loop until you resume it."),
			txt("Sessions are not stopped: running turns, running checks and lanes keep going."),
		}
		details = append(details, txt("Routes, notes, other holds and ownership do not change."))
	}
	p.Details = append(details, all[len(all)-2:]...)
	return p
}

func studioHoldOutcome(action string, r clientHoldReport, stopNow bool) panelResult {
	if action != "stop" || !stopNow || r.ControlSave != "confirmed" || r.CarriedOut != "now" {
		return panelOutcome(action, r)
	}
	res := panelResult{Outcome: "done"}
	switch {
	case r.stopErr != nil:
		res.Outcome = "uncertain"
		res.Text = "Stop saved, so nothing more is sent. looptender could not confirm that a running turn was cut off; the next check tries again."
	case r.stop.Action == string(decide.Stop):
		res.Text = "Stopped now: the running turn was cut off."
	case strings.HasPrefix(r.stop.Reason, "stop no longer requested"):
		res.Text = "A resume lifted this stop before it was carried out. Nothing was stopped."
	default:
		res.Text = "Stopped now: no running turn was seen, so none was cut off."
	}
	if slices.Contains(r.Issues, "incident_history_unavailable") || slices.Contains(r.Issues, "run_history_unavailable") {
		res.Text += " Its history could not record this change."
	}
	return res
}
