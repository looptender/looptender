package main

import (
	"context"
	"fmt"
	"net/http"

	"github.com/looptender/looptender/internal/control"
)

type studioReviewKey struct{}

func withStudioReview(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), studioReviewKey{}, true))
}

func wantsStudioReview(r *http.Request) bool {
	want, _ := r.Context().Value(studioReviewKey{}).(bool)
	return want
}

func studioHoldReview(p panelPreview, l panelLoop, ctl control.File) panelPreview {
	if p.Action != "stop" && p.Action != "pause" {
		return p
	}
	details := []dockText{p.Lines[0]}
	label := panelActions[p.Action]
	switch {
	case p.Action == "stop":
		p.Lines = []dockText{
			txt("The loop's next check carries out the stop. This review cannot confirm that the session stopped."),
			txt("Nothing is sent until you resume it. " + studioStopLanes(p.Stop)),
		}
		if p.Stop != nil && p.Stop.Queued != nil && *p.Stop.Queued > 0 {
			n := *p.Stop.Queued
			details = append(details, txt(fmt.Sprintf("%d %s queued in lanes that have not started. BB may run %s.", n, plural(n, "message is", "messages are"), plural(n, "it", "them"))))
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
		when := "Each stop is carried out when you confirm, or by a check already running."
		switch {
		case now == 0:
			when = "Each loop's next check carries out its stop."
		case now < fits:
			when = fmt.Sprintf("%d %s when you confirm, the other %d at %s next check.", now, plural(now, "stops", "stop"), fits-now, plural(fits-now, "its", "their"))
		}
		p.Lines = []dockText{
			txt(when + " This review cannot confirm that the sessions stopped."),
			txt("Nothing is sent to a stopped loop until you resume it. Lanes keep running."),
		}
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
