package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type laneMovesStatus struct {
	Availability string            `json:"availability"`
	Models       []string          `json:"models"`
	OtherLogins  string            `json:"otherProviders"`
	Moved        []laneMovedCount  `json:"moved,omitempty"`
	LeftAlone    []laneStayedCount `json:"leftAlone,omitempty"`
	Failed       int               `json:"failed,omitempty"`
	Unsettled    int               `json:"unsettled,omitempty"`
	Today        int               `json:"movesInDay"`
	PerDay       int               `json:"maxMovesPerDay"`
}

type laneMovedCount struct {
	From  string    `json:"from"`
	To    string    `json:"to"`
	Lanes int       `json:"lanes"`
	At    time.Time `json:"lastAt"`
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
	decide.LaneStayOwnRetry:      "BB has its own retry queued on it",
	decide.LaneStayQueued:        "a message is queued on it",
	decide.LaneStayPerson:        "it is waiting for a person",
	decide.LaneStayRetrying:      "the provider is still retrying it",
	decide.LaneStayResetPassed:   "its limit has reset",
	decide.LaneStayResetSoon:     "its limit resets soon",
	decide.LaneStayAccountLimit:  "the whole login is at its limit, so another model on it would not help",
	decide.LaneStayBusy:          "something is running or queued on it",
	decide.LaneStayOtherProvider: "it runs on another provider",
	decide.LaneStayModelUnread:   "the model of its last turn could not be read",
	decide.LaneStayModelChanged:  "its model was changed after its last turn",
	decide.LaneStayNotListed:     "its model is not on this loop's list",
	decide.LaneStayLastStep:      "no later step of the list moves lanes",
	decide.LaneStayStepsNotReady: "the later steps are not ready",
	decide.LaneStayTried:         "the later steps were tried in the last 24 hours",
	decide.LaneStayDayCap:        "the day's moves are used up",
	decide.LaneStaySendAllowance: "too few messages are left in loop.limits.max_sends, or messages are held back now",
	decide.LaneStayOtherLoop:     "another loop supervises it, or that could not be checked",
	decide.LaneStayReplaced:      "another lane replaced it",
	decide.LaneStayNotSeen:       "it was not seen working since this was turned on",
	decide.LaneStayUnknown:       "its model was changed, and it is not known whether it was told to continue; look at it in BB",
	decide.LaneStayNotSetBack:    "its model was changed and it was not told to continue; look at it in BB",
}

func describeLaneMoves(l config.Loop, fb *config.Fallbacks, rec *state.LaneMoves, err error, now time.Time) *laneMovesStatus {
	if !supervise.MovesLanes(l, fb) {
		return nil
	}
	out := &laneMovesStatus{Availability: "recorded", Models: []string{}, OtherLogins: lanesNotToOtherProviders, PerDay: l.BB.LanesPerEpisode()}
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
	moved, stays := map[[2]string]laneMovedCount{}, map[decide.LaneStay]int{}
	for _, m := range rec.Lanes {
		switch {
		case m.Stays != "":
			stays[m.Stays]++
		case m.Phase == state.LaneMoveUnknown:
			stays[decide.LaneStayUnknown]++
		case m.Phase == state.LaneMoveNotSetBack:
			stays[decide.LaneStayNotSetBack]++
		case m.Phase == state.LaneMoveFailed:
			out.Failed++
		case m.Unsettled():
			out.Unsettled++
		}
		if m.Phase == state.LaneMoveMoved {
			k := [2]string{m.From, m.To}
			c := moved[k]
			c.From, c.To, c.Lanes = m.From, m.To, c.Lanes+1
			if m.At.After(c.At) {
				c.At = m.At
			}
			moved[k] = c
		}
	}
	for _, c := range moved {
		out.Moved = append(out.Moved, c)
	}
	sort.Slice(out.Moved, func(i, j int) bool {
		return out.Moved[i].From+"\x00"+out.Moved[i].To < out.Moved[j].From+"\x00"+out.Moved[j].To
	})
	for why, n := range stays {
		text, known := laneStayWords[why]
		if !known {
			text = "for a reason this build does not know"
		}
		out.LeftAlone = append(out.LeftAlone, laneStayedCount{Reason: string(why), Text: text, Lanes: n})
	}
	sort.Slice(out.LeftAlone, func(i, j int) bool { return out.LeftAlone[i].Reason < out.LeftAlone[j].Reason })
	return out
}

func printLaneMoves(w io.Writer, s *laneMovesStatus) {
	if s == nil {
		return
	}
	fmt.Fprintf(w, "lanes at a limit: a lane that stops at a usage limit moves down this loop's list to %s, in its own conversation on the same provider and login, and is told to continue; %s\n", strings.Join(s.Models, ", then "), s.OtherLogins)
	switch s.Availability {
	case "unavailable":
		fmt.Fprintf(w, "  no lane is moved: the record (%s) cannot be read or is not this build's; remove it to start a new one\n", state.LaneMovesName)
		return
	case "none_yet":
		fmt.Fprintln(w, "  no lane has been looked at yet")
		return
	}
	for _, m := range s.Moved {
		fmt.Fprintf(w, "  moved: %d from %s to %s, last at %s\n", m.Lanes, m.From, m.To, when(m.At))
	}
	if s.Failed > 0 {
		fmt.Fprintf(w, "  not moved: %d, because the model could not be changed or the lane could not be told to continue; its model is as it was\n", s.Failed)
	}
	if s.Unsettled > 0 {
		fmt.Fprintf(w, "  not finished: %d; the next check settles it\n", s.Unsettled)
	}
	for _, l := range s.LeftAlone {
		fmt.Fprintf(w, "  left alone: %d (%s)\n", l.Lanes, l.Text)
	}
	fmt.Fprintf(w, "  %d of at most %d moves used in the current day\n", s.Today, s.PerDay)
}
