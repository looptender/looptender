package decide

import "time"

const LaneSettles = 2 * time.Minute

type LaneWayBack struct {
	At       time.Time
	ResetsAt time.Time
	WorkedAt time.Time
	GoesBack bool
	Listed   bool
	Limited  bool
}

func ChooseLaneReturn(ways []LaneWayBack, p ReturnPolicy, inDay int, now time.Time) (at int, why LaneStay) {
	at = -1
	for i := len(ways) - 1; i >= 0; i-- {
		if !ways[i].GoesBack {
			if why == "" {
				why = LaneStayReturnOff
			}
			break
		}
		stays := laneWayClosed(ways[i], p, inDay, now)
		if stays == "" {
			at = i
		} else if why == "" {
			why = stays
		}
	}
	if at >= 0 {
		return at, ""
	}
	return at, why
}

func laneWayClosed(w LaneWayBack, p ReturnPolicy, inDay int, now time.Time) LaneStay {
	switch {
	case !w.Listed:
		return LaneStayNotListed
	case w.ResetsAt.After(now):
		return LaneStayBeforeReset
	case w.Limited:
		return LaneStayStillLimited
	case !w.ResetsAt.IsZero():
		return ""
	case p.MaxProbesPerDay > 0 && inDay >= p.MaxProbesPerDay:
		return LaneStayDayCap
	}
	due := w.At.Add(max(p.MinAfter, ReturnBackoff(p, inDay)))
	if now.Before(due) || w.WorkedAt.Before(due) {
		return LaneStayNoCheck
	}
	return ""
}

func LaneLimitReset(resetsAt, failedAt time.Time) time.Time {
	if !resetsAt.After(failedAt) {
		return time.Time{}
	}
	return resetsAt
}

func LaneGoesOn(w LaneWayBack, p ReturnPolicy, inDay int, now time.Time) LaneStay {
	if w.At.IsZero() || w.At.After(now) {
		return LaneStayTurnUnread
	}
	w.ResetsAt = LaneLimitReset(w.ResetsAt, w.At)
	if why := laneWayClosed(w, p, inDay, now); why != "" {
		return why
	}
	since := w.At
	if w.ResetsAt.After(since) {
		since = w.ResetsAt
	}
	if now.Sub(since) < LaneSettles {
		return LaneStaySettling
	}
	return ""
}

func LaneIdle(p ParkedLane, provider string) LaneStay {
	f, o := p.Facts, p.Options
	switch {
	case !f.Verified:
		return LaneStayUnread
	case f.Queued > 0:
		return LaneStayQueued
	case f.WaitingOnPerson:
		return LaneStayPerson
	case f.Errored, o.Read && o.State != Idle:
		return LaneStayNotIdle
	case !f.InputKnown, !f.ClassKnown, !p.Counted, !o.Read, !o.OptionsKnown:
		return LaneStayUnread
	case f.Retrying:
		return LaneStayRetrying
	case o.Queued != 0, o.Background != 0:
		return LaneStayBusy
	case provider == "" || o.Provider == "":
		return LaneStayProvider
	case o.Provider != provider:
		return LaneStayOtherProvider
	}
	return ""
}

func FreshLimits(blocked []BlockedLimit, retry time.Duration, now time.Time) SpentModels {
	var fresh []BlockedLimit
	for _, b := range blocked {
		if !b.ResetsAt.IsZero() || b.At.IsZero() || b.At.Add(retry).After(now) {
			fresh = append(fresh, b)
		}
	}
	return SpentModels{}.With(fresh, now)
}
