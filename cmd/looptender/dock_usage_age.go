package main

import "time"

const dockNearLimitPercent = 70

func dockMarkOldUsage(r *dockReport, staleAfter time.Duration) {
	limit := int64(staleAfter / time.Second)
	atLimit := map[string]bool{}
	for _, x := range r.Routes {
		if x.Attention == "limit" || dockNotesAtLimit(x.Notes) {
			atLimit[x.Key] = true
		}
	}
	live := map[string]bool{}
	for _, l := range r.Loops {
		if dockLoopInactive(l) {
			continue
		}
		for _, e := range l.Chain.Entries {
			live[e.Route] = true
		}
	}
	mark := func(u *dockUsageTarget, limited, counts bool) {
		if u.Availability == "unavailable" || u.AgeSeconds == nil || *u.AgeSeconds <= limit {
			return
		}
		u.Old = true
		if !limited && dockUsageNearLimit(*u) {
			u.NeedsPerson = true
			u.AgeNote = "This reading is " + dockSpan(time.Duration(*u.AgeSeconds)*time.Second) + " old and was near its limit; it may have changed."
		}
		if counts && (r.OldestUsageAgeSeconds == nil || *u.AgeSeconds > *r.OldestUsageAgeSeconds) {
			age := *u.AgeSeconds
			r.OldestUsageAgeSeconds = &age
		}
	}
	for i := range r.Loops {
		counts := !dockLoopInactive(r.Loops[i])
		for j := range r.Loops[i].Chain.Entries {
			e := &r.Loops[i].Chain.Entries[j]
			mark(&e.Usage, atLimit[e.Route] || dockNotesAtLimit(e.Notes), counts)
		}
	}
	for i := range r.Routes {
		mark(&r.Routes[i].Usage, atLimit[r.Routes[i].Key], live[r.Routes[i].Key])
	}
}

func dockUsageNearLimit(u dockUsageTarget) bool {
	near := false
	for _, w := range u.Windows {
		if w.Stale {
			continue
		}
		if w.UsedPercent >= 100 {
			return false
		}
		if w.UsedPercent >= dockNearLimitPercent {
			near = true
		}
	}
	return near
}

func dockNotesAtLimit(notes []dockNote) bool {
	for _, n := range notes {
		if n.Tone == "limit" {
			return true
		}
	}
	return false
}
