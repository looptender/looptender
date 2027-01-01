package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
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

func studioHoldReview(p panelPreview, l panelLoop, ctl control.File, reach supervise.StopReach, stopNow bool, now time.Time) panelPreview {
	if p.Action != "stop" && p.Action != "pause" {
		return p
	}
	details := []dockText{p.Lines[0]}
	label := panelActions[p.Action]
	switch {
	case p.Action == "stop" && p.configChanged:
		p.Lines = []dockText{
			txt(stopChangedLine + " " + stopChangedEndIt),
			txt("Nothing is sent until you resume it. " + studioStopLanes(p.Stop, l.dockLoop)),
		}
		if p.endsTurn {
			p.Lines[0] = txt(stopTurnEnds)
		}
		details = append(details, txt(stopChangedMove), txt(stopChangedEarlier))
	case p.Action == "stop" && p.targetChanged:
		p.Lines = []dockText{txt(stopTargetLine), txt(stopTargetEndIt)}
	case p.Action == "stop":
		p.Lines = []dockText{
			txt(studioStopEffect(reach, l.dockLoop, stopNow, now)),
			txt("Nothing is sent until you resume it. " + studioStopLanes(p.Stop, l.dockLoop)),
		}
		if stopNow {
			fallback := "If a check of this loop is running when you confirm, that check or the next one carries out the stop, and the result says so."
			if studioNoSupervisor(l.dockLoop) {
				fallback += " No supervisor is answering for this loop, so a next check may not come."
			}
			details = append(details, txt(fallback))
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

func studioStopsNow(cfg *config.Config, reach supervise.StopReach) bool {
	return reach == supervise.StopCutsTurn && supervise.StopReachable(cfg)
}

func studioNoSupervisor(l dockLoop) bool {
	switch l.Supervisor {
	case "not_answering":
		return true
	case "none_recorded":
		return l.CheckedBy.Kind != "ticks"
	}
	return false
}

func studioStopEffect(reach supervise.StopReach, l dockLoop, stopNow bool, now time.Time) string {
	unsure := " This review cannot confirm that the session stopped."
	cuts := "cuts off a running turn; an edit in progress may be left half done"
	switch reach {
	case supervise.StopOnlyNextSend:
		return "A running turn is not cut off: this agent cannot be stopped mid-turn. Stop only prevents the next send."
	case supervise.StopOnlyChecks:
		return "looptender stops checking this session. It never stops the session itself, so a running turn finishes."
	case supervise.StopReachUnknown:
		cuts = "cuts off a running turn if its agent allows that"
	}
	if stopNow {
		return "Confirming " + cuts + "." + unsure
	}
	if l.Supervisor == "none_recorded" && l.CheckedBy.Kind == "ticks" && l.LastCheck.At != nil {
		return "Its scheduler last checked it " + dockAgo(now, *l.LastCheck.At) + "; its next check " + cuts + "." + unsure
	}
	if studioNoSupervisor(l) {
		return "No supervisor is answering for this loop, so its next check may not come. If it does, it " + cuts + "." + unsure
	}
	return "The loop's next check " + cuts + "." + unsure
}

func studioQueued(n int, lead string) string {
	if n == 0 {
		return "."
	}
	return fmt.Sprintf("%s %d queued %s may run.", lead, n, plural(n, "message", "messages"))
}

func studioStopLanes(c *stopChoices, l dockLoop) string {
	native := l.nativeLanes
	queued := 0
	if c != nil && c.Queued != nil {
		queued = *c.Queued
	}
	if l.nativeUnsure {
		if c != nil && c.Lanes != nil {
			native += *c.Lanes
		}
		if native > 0 {
			return fmt.Sprintf("At least %d of its lanes will keep running; others could not be read", native) + studioQueued(queued, ", and")
		}
		return "Its lanes could not all be read; any running keep running" + studioQueued(queued, ", and")
	}
	if c == nil || c.Lanes == nil {
		if native > 0 {
			return fmt.Sprintf("At least %d of its lanes will keep running", native) + studioQueued(queued, ", and")
		}
		return "Its lanes, if it has any, keep running" + studioQueued(queued, ", and")
	}
	n := *c.Lanes + native
	switch {
	case n == 0 && !c.LanesAtLeast:
		return "None of its lanes is running now" + studioQueued(queued, ", but")
	case c.LanesAtLeast:
		return fmt.Sprintf("At least %d of its lanes will keep running", n) + studioQueued(queued, ", and")
	}
	return fmt.Sprintf("%d of its lanes will keep running", n) + studioQueued(queued, ", and")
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
	if r.Lanes != nil && r.Lanes.Result != nil {
		lanes := describeLaneStop(*r.Lanes.Result)
		res.Text += " " + strings.ToUpper(lanes[:1]) + lanes[1:] + "."
		if res.Outcome == "done" && laneStopShort(*r.Lanes.Result) {
			res.Outcome = "partial"
		}
	}
	if slices.Contains(r.Issues, "incident_history_unavailable") || slices.Contains(r.Issues, "run_history_unavailable") {
		res.Text += " Its history could not record this change."
	}
	res.Text += alsoOutside(r)
	return res
}
