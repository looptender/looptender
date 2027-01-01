package main

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/looptender/looptender/internal/state"
)

type laneNoticesStatus struct {
	Availability string   `json:"availability"`
	StillOff     []string `json:"stillOff,omitempty"`
	MovingBack   bool     `json:"returnUnfinished,omitempty"`
	Carried      int      `json:"stillToFollow,omitempty"`
	ToTell       int      `json:"finishedToTell,omitempty"`
	Loud         int      `json:"movedWithNotificationsOn,omitempty"`
}

func describeLaneNotices(dir string) *laneNoticesStatus {
	f, err := state.LoadLaneNotices(dir)
	if err != nil {
		return &laneNoticesStatus{Availability: "unavailable"}
	}
	if f == nil || len(f.Lanes) == 0 && f.Ahead == nil && len(f.Carried) == 0 && len(f.Finished) == 0 && f.Loud == 0 {
		return nil
	}
	carried := 0
	for _, m := range f.Carried {
		carried += max(len(m.Remaining), 1)
	}
	return &laneNoticesStatus{Availability: "available", Carried: carried, StillOff: slices.Sorted(maps.Keys(f.Lanes)), MovingBack: f.Ahead != nil, ToTell: len(f.Finished), Loud: f.Loud}
}

func printLaneNotices(w io.Writer, s *laneNoticesStatus) {
	if s == nil {
		return
	}
	if s.Availability == "unavailable" {
		fmt.Fprintf(w, "lane notifications: %s cannot be read or is not this build's, so no lane's notification setting is changed; a lane an earlier move silenced may still be silent: look at it in BB, and turn its notifications on with bb thread update <lane> --parent-notifications auto\n", state.LaneNoticesName)
		return
	}
	if len(s.StillOff) > 0 {
		fmt.Fprintf(w, "lane notifications: turned off for a move and not yet confirmed on again for %d lane(s); the next check does that first, also while the loop is stopped or paused. By hand:\n", len(s.StillOff))
		for _, id := range s.StillOff {
			fmt.Fprintf(w, "  bb thread update %s --parent-notifications auto\n", id)
		}
	}
	if s.MovingBack {
		fmt.Fprintln(w, "lane notifications: lanes were moved for a return that is not finished; if the loop is still on the conversation they left, the next check that may act brings them back")
	}
	if s.Carried > 0 {
		fmt.Fprintf(w, "lane notifications: at least %d lane(s) from an earlier, unfinished move are still to follow the loop to its current conversation; later checks move them\n", s.Carried)
	}
	if s.ToTell > 0 {
		fmt.Fprintf(w, "lane notifications: %d lane(s) finished or stopped while being moved; the coordinator is told with its next brief or ordinary wake\n", s.ToTell)
	}
	if s.Loud > 0 {
		fmt.Fprintf(w, "lane notifications: %d lane(s) of the last move were moved with their notifications on, because BB did not report or take the setting or it could not be recorded; the conversation they left may have run an extra turn for each\n", s.Loud)
	}
}
