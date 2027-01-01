package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type laneMovesStatus struct {
	On           bool              `json:"on"`
	Availability string            `json:"availability"`
	Models       []string          `json:"models"`
	OtherLogins  string            `json:"otherProviders"`
	Moved        []laneMovedCount  `json:"moved,omitempty"`
	WentBack     []laneMovedCount  `json:"wentBack,omitempty"`
	GoesOn       []laneOnCount     `json:"toldToGoOn,omitempty"`
	NotBack      []laneStayedCount `json:"notBackYet,omitempty"`
	GoingBack    []laneLeftCount   `json:"goingBack,omitempty"`
	RetryGone    int               `json:"retryCancelledNotMoved,omitempty"`
	LeftAlone    []laneStayedCount `json:"leftAlone,omitempty"`
	LeftOn       []laneLeftCount   `json:"leftOn,omitempty"`
	ForPerson    []laneForPerson   `json:"forPerson,omitempty"`
	LoginLimits  []laneLoginLimit  `json:"loginLimits,omitempty"`
	Failed       int               `json:"failed,omitempty"`
	Unsettled    int               `json:"unsettled,omitempty"`
	Today        int               `json:"movesInDay"`
	PerDay       int               `json:"maxMovesPerDay"`
	Retry        time.Duration     `json:"-"`
}

type laneMovedCount struct {
	From  string `json:"from"`
	On    string `json:"on"`
	Lanes int    `json:"lanes"`
}

type laneOnCount struct {
	On    string `json:"on"`
	Lanes int    `json:"lanes"`
}

type laneLeftCount struct {
	On       string `json:"on,omitempty"`
	Finishes bool   `json:"finishesLater"`
	Unread   bool   `json:"unread,omitempty"`
	Lanes    int    `json:"lanes"`
}

type laneLoginLimit struct {
	Provider   string    `json:"provider"`
	Limit      string    `json:"limit"`
	SeenAt     time.Time `json:"seenAt"`
	Until      time.Time `json:"until"`
	ResetKnown bool      `json:"resetKnown"`
}

type laneForPerson struct {
	Reason string `json:"reason"`
	On     string `json:"on,omitempty"`
	Text   string `json:"text"`
	Lanes  int    `json:"lanes"`
}

type laneStayedCount struct {
	Reason string `json:"reason"`
	Text   string `json:"text"`
	Lanes  int    `json:"lanes"`
}

const lanesNotToOtherProviders = "lanes do not yet move to another provider"

var laneStayWords = map[decide.LaneStay]string{
	decide.LaneStayUnread:        "it could not be read",
	decide.LaneStayNotAtLimit:    "it is not stopped at a usage limit",
	decide.LaneStayOwnRetry:      "BB has its own retry queued on it, and that comes soon or could not be cancelled",
	decide.LaneStayQueued:        "a message is queued on it",
	decide.LaneStayPerson:        "it is waiting for a person",
	decide.LaneStayRetrying:      "the provider is still retrying it",
	decide.LaneStayResetPassed:   "its limit has reset",
	decide.LaneStayResetSoon:     "its limit resets soon",
	decide.LaneStayAccountLimit:  "the whole login is at its limit, so another model on it would not help",
	decide.LaneStayBusy:          "something is running or queued on it",
	decide.LaneStayOtherProvider: "it runs on another provider",
	decide.LaneStayModelUnread:   "the model of its last turn could not be read",
	decide.LaneStayEffortUnread:  "its effort could not be read",
	decide.LaneStayTurnUnread:    "which turn failed could not be read, or something was asked of it since",
	decide.LaneStayProvider:      "its provider could not be read",
	decide.LaneStayMoved:         "it was already told to continue after its last failed turn, and no new turn has failed since",
	decide.LaneStayModelChanged:  "its model or effort was changed after its last turn",
	decide.LaneStayNotListed:     "its model is not on this loop's list",
	decide.LaneStayLastStep:      "no later step of the list moves lanes",
	decide.LaneStayStepsNotReady: "the later steps are not ready, or are on the same limit",
	decide.LaneStayTried:         "the later steps were tried in the last 24 hours",
	decide.LaneStayDayCap:        "the day's moves are used up",
	decide.LaneStaySendAllowance: "too few messages are left in loop.limits.max_sends, or messages are held back now",
	decide.LaneStayOtherLoop:     "another loop supervises it, or that could not be checked",
	decide.LaneStayReplaced:      "another lane replaced it",
	decide.LaneStayNotSeen:       "it was not seen working since this was turned on",
	decide.LaneStayUnknown:       "its model was changed, and it is not known whether it was told to continue; look at it in BB",
	decide.LaneStayStillLimited:  "its limit has reset, but something newer shows its model at a limit, or a check of it failed",
	decide.LaneStayNoCheck:       "no later reset was reported, and no check or turn of this loop has worked on its model since",
	decide.LaneStaySettling:      "its limit reset or its turn failed less than 2 minutes ago, and BB may still go on with it itself",
	decide.LaneStayNotTold:       "BB did not take the message to continue, 3 times for this failed turn; tell it to continue yourself",
	decide.LaneStayNotSetBack:    "something else changed on it while its model was being changed, so it was left as it was and not told to continue; look at it in BB",
}

var laneNotBackWords = map[decide.LaneStay]string{
	decide.LaneStayBeforeReset:  "the limit that moved it has not reset",
	decide.LaneStayStillLimited: "something newer shows its earlier model at a limit, or a check of it failed",
	decide.LaneStayNoCheck:      "no reset was reported, and no check or turn of this loop has worked on its earlier model since",
	decide.LaneStayPersonChose:  "its model, effort or permission was changed by something else, so it is never put back",
	decide.LaneStayReturnOff:    "the step that moved it says that lanes stay, or moves none now",
	decide.LaneStayNotTaken:     "BB did not take the earlier model and effort; it is tried 3 times, and again a day later",
	decide.LaneStayNotIdle:      "it is working or stopped in an error; only an idle lane, or one whose last turn failed at a usage limit, goes back",
	decide.LaneStayNotListed:    "its earlier model is not on this loop's list, or may not be used now",
	decide.LaneStayDayCap:       "it went back as often as switch_back.max_probes_per_day allows in a day without a reported reset",
	decide.LaneStayNotSetBack:   "it was left on its earlier model at a higher effort than it had; look at it in BB",
}

const laneForPersonUntil = "; shown until a day after the lane works again or is gone"

var laneForPersonWords = map[decide.LaneStay]string{
	decide.LaneStayUnknown:    "it is not known whether it was told to continue, and it is never told twice; open it in BB, and if it has not gone on, tell it to continue yourself",
	decide.LaneStayNotSetBack: "something else changed on it while its model was being changed, so it was not told to continue; open it in BB, check its model, and tell it to continue yourself if it should",
}

func describeLaneMoves(l config.Loop, fb *config.Fallbacks, rec *state.LaneMoves, err error, now time.Time) *laneMovesStatus {
	on := supervise.MovesLanes(l, fb)
	owed := func(m state.LaneMove) bool { return m.Unsettled() || m.Return.Open || m.ShownToPerson(now) }
	if !on && err == nil && (rec == nil || !slices.ContainsFunc(slices.Collect(maps.Values(rec.Lanes)), owed)) {
		return nil
	}
	if !on {
		fb = &config.Fallbacks{}
	}
	out := &laneMovesStatus{On: on, Retry: l.Errors.Backoff.Duration, Availability: "recorded", Models: []string{}, OtherLogins: lanesNotToOtherProviders, PerDay: l.BB.LanesPerEpisode()}
	for _, c := range fb.Candidates {
		if !c.Disabled && c.SwitchesInPlace() && c.BB.MovesLanes() {
			out.Models = append(out.Models, c.BB.Model)
		}
	}
	if err != nil {
		out.Availability = "unavailable"
		return out
	}
	if rec == nil {
		out.Availability = "none_yet"
		return out
	}
	if now.Sub(rec.DayStart) < 24*time.Hour {
		out.Today = rec.DayMoves
	}
	if on {
		for _, w := range rec.LoginLimits(l.Provider, now, l.SwitchBack.RetryEvery.Duration) {
			out.LoginLimits = append(out.LoginLimits, laneLoginLimit{w.Provider, w.Window.Words(), w.SeenAt.UTC(), w.Until(l.SwitchBack.RetryEvery.Duration).UTC(), !w.ResetsAt.IsZero()})
		}
	}
	left, person := map[laneLeftCount]int{}, map[laneForPerson]int{}
	moved, stays := map[laneMovedCount]int{}, map[decide.LaneStay]int{}
	goesOn := map[string]int{}
	back, notBack, going := map[laneMovedCount]int{}, map[decide.LaneStay]int{}, map[laneLeftCount]int{}
	for _, m := range rec.Lanes {
		waits, model := decide.LaneStayUnknown, m.To
		if m.Phase == state.LaneMoveNotSetBack {
			waits, model = decide.LaneStayNotSetBack, m.Left
		}
		shown := m.ShownToPerson(now)
		if shown {
			person[laneForPerson{Reason: string(waits), On: model}]++
		}
		switch {
		case m.Phase == state.LaneMoveSending:
		case m.Unsettled():
			out.Unsettled++
			model := m.Left
			if model == "" && !m.Updating {
				model = m.Shown.Model
			}
			left[laneLeftCount{On: model, Finishes: l.BB != nil && l.BB.Model != "", Unread: m.Stays == decide.LaneStayUnread}]++
		case !on || shown && m.Stays == waits:
		case m.Stays != "":
			stays[m.Stays]++
		case m.Phase == state.LaneMoveFailed:
			out.Failed++
		}
		switch r := m.Return; {
		case r.Open:
			c := laneLeftCount{Finishes: l.BB != nil && l.BB.Model != "", Unread: r.Stays == decide.LaneStayUnread}
			if !r.Updating {
				c.On = m.Shown.Model
			}
			going[c]++
		case !on:
		case r.Stays != "":
			notBack[r.Stays]++
		}
		if r := m.Return; on && !r.At.IsZero() && now.Sub(r.At) < state.LaneShownFor {
			back[laneMovedCount{From: r.From, On: r.To}]++
		}
		if on && m.Phase == state.LaneMoveContinued && now.Sub(m.At) < state.LaneShownFor {
			goesOn[m.To]++
		}
		if on && m.Released && m.Phase == state.LaneMoveFailed {
			out.RetryGone++
		}
		if on && m.On != "" && !m.ForPerson() {
			moved[laneMovedCount{From: m.Was, On: m.On}]++
		}
	}
	for p, n := range person {
		p.Text, p.Lanes = laneForPersonWords[decide.LaneStay(p.Reason)]+laneForPersonUntil, n
		out.ForPerson = append(out.ForPerson, p)
	}
	sort.Slice(out.ForPerson, func(i, j int) bool {
		a, b := out.ForPerson[i], out.ForPerson[j]
		return a.Reason+"\x00"+a.On < b.Reason+"\x00"+b.On
	})
	out.Moved, out.WentBack = laneMovedCounts(moved), laneMovedCounts(back)
	for _, model := range slices.Sorted(maps.Keys(goesOn)) {
		out.GoesOn = append(out.GoesOn, laneOnCount{model, goesOn[model]})
	}
	out.LeftOn, out.GoingBack = laneLeftCounts(left), laneLeftCounts(going)
	out.LeftAlone = laneStayedCounts(stays, func(why decide.LaneStay) string { return laneStayWords[why] })
	out.NotBack = laneStayedCounts(notBack, func(why decide.LaneStay) string {
		return firstNonEmptyText(laneNotBackWords[why], laneStayWords[why])
	})
	return out
}

func laneMovedCounts(counts map[laneMovedCount]int) (out []laneMovedCount) {
	for c, n := range counts {
		c.Lanes = n
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].On+"\x00"+out[i].From < out[j].On+"\x00"+out[j].From })
	return out
}

func laneLeftCounts(counts map[laneLeftCount]int) (out []laneLeftCount) {
	for c, n := range counts {
		c.Lanes = n
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.On < b.On || a.On == b.On && !a.Unread && b.Unread
	})
	return out
}

func laneStayedCounts(counts map[decide.LaneStay]int, words func(decide.LaneStay) string) (out []laneStayedCount) {
	for why, n := range counts {
		out = append(out, laneStayedCount{Reason: string(why), Text: firstNonEmptyText(words(why), "for a reason this build does not know"), Lanes: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Reason < out[j].Reason })
	return out
}

func printLaneMoves(w io.Writer, s *laneMovesStatus) {
	if s == nil {
		return
	}
	if !s.On {
		printLaneMovesOff(w, s)
		return
	}
	fmt.Fprintf(w, "lanes at a limit: a lane that stops at a usage limit moves down this loop's list to %s, in its own conversation on the same provider and login, and is told to continue; once that limit has passed, an idle lane goes back to the model and effort it had, unless the step says lanes_return: stay; a lane that stopped at a limit is told once to continue, on its earlier model when that is free again, or where it is when its limit has reset and no step is left; %s\n", strings.Join(s.Models, ", then "), s.OtherLogins)
	switch s.Availability {
	case "unavailable":
		fmt.Fprintf(w, "  no lane is moved: the record (%s) cannot be read, contradicts itself or is not this build's; it is kept, because it holds what was sent and today's count\n", state.LaneMovesName)
		return
	case "none_yet":
		fmt.Fprintln(w, "  no lane has been looked at yet")
		return
	}
	fmt.Fprintln(w, "  as last recorded, not read from BB now:")
	for _, l := range s.LoginLimits {
		why := "its reset"
		if !l.ResetKnown {
			why = "no reset was reported, so lanes are tried again then"
		}
		fmt.Fprintf(w, "  lanes wait until %s (%s), because the whole %s login is at its %s, as a lane's log showed at %s; sooner if a newer turn on it finishes\n", l.Until.Format(time.RFC3339), why, l.Provider, l.Limit, l.SeenAt.Format(time.RFC3339))
	}
	for _, m := range s.Moved {
		fmt.Fprintf(w, "  moved: %d put on %s, from %s\n", m.Lanes, m.On, m.From)
	}
	for _, l := range s.NotBack {
		fmt.Fprintf(w, "  not put back: %d (%s)\n", l.Lanes, l.Text)
	}
	for _, m := range s.WentBack {
		fmt.Fprintf(w, "  put back in the last 24 hours: %d on %s, from %s\n", m.Lanes, m.On, m.From)
	}
	for _, l := range s.GoesOn {
		fmt.Fprintf(w, "  told to continue in the last 24 hours, after a limit passed: %d on %s\n", l.Lanes, l.On)
	}
	if s.Failed > 0 {
		fmt.Fprintf(w, "  not moved: %d, because the model could not be changed or the lane could not be told to continue; its model is as it was\n", s.Failed)
	}
	if s.RetryGone > 0 {
		fmt.Fprintf(w, "  not moved, and BB's own retry was cancelled for it: %d; it does not go on by itself unless a later check moves it, so tell it to continue if it should\n", s.RetryGone)
	}
	printLanesWaiting(w, s)
	for _, l := range s.LeftAlone {
		fmt.Fprintf(w, "  left alone: %d (%s)\n", l.Lanes, l.Text)
	}
	fmt.Fprintf(w, "  %d of at most %d moves used in the current day\n", s.Today, s.PerDay)
}

func printLaneMovesOff(w io.Writer, s *laneMovesStatus) {
	if s.Availability == "unavailable" {
		fmt.Fprintf(w, "lanes at a limit: moving lanes is off, and the record of earlier moves (%s) cannot be read, contradicts itself or is not this build's; it is kept, and it may name lanes to look at in BB\n", state.LaneMovesName)
		return
	}
	fmt.Fprintln(w, "lanes at a limit: moving lanes is off; from earlier moves, as last recorded, not read from BB now:")
	printLanesWaiting(w, s)
}

func printLanesWaiting(w io.Writer, s *laneMovesStatus) {
	leftOn := func(model string) string {
		if model == "" {
			return "left on a model that could not be read"
		}
		return "left on " + model
	}
	for _, p := range s.ForPerson {
		fmt.Fprintf(w, "  look at it in BB: %d %s; %s\n", p.Lanes, leftOn(p.On), p.Text)
	}
	for _, l := range s.LeftOn {
		then := "the next check that may act finishes the move or sets the lane back"
		switch {
		case !l.Finishes:
			then = "no check finishes it, because the model this loop's thread runs first is not recorded; look at it in BB"
		case l.Unread:
			then = fmt.Sprintf("the last check could not read it, so it is tried again no sooner than %s later and other lanes go first; if this line is still here after two more tries, look at it in BB", s.Retry)
		}
		fmt.Fprintf(w, "  %s: %d, not told to continue; %s\n", leftOn(l.On), l.Lanes, then)
	}
	for _, l := range s.GoingBack {
		then := "the next check that may act finishes it; nothing is sent to the lane"
		switch {
		case !l.Finishes:
			then = "no check finishes it, because the model this loop's thread runs first is not recorded; look at it in BB"
		case l.Unread:
			then = "the last check could not read the lane; if this line is still here after two more checks, look at it in BB"
		}
		fmt.Fprintf(w, "  going back to an earlier model, not finished: %d %s; %s\n", l.Lanes, leftOn(l.On), then)
	}
}
