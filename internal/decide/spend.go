package decide

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const ErrSpend ErrorClass = "spend"

const (
	MeteredNotAllowed = "metered_not_allowed"
	MeteredNoCeiling  = "metered_no_ceiling"
	SpendCeiling      = "spend_ceiling"
	SpendUnknown      = "spend_unknown"
)

const SpendClassReason = SpendCeiling + ": the provider reported this metered route out of money (HTTP 402); not a limit, so no handoff; add credit or raise the provider's cap, then resume"

const SpendAcknowledgedReason = "a person resumed after the provider reported this metered route out of money"

type MeteredPolicy struct {
	LoopDailyCeilingUSD float64
	Routes              map[string]float64
}

func validCeiling(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

func (p MeteredPolicy) Problems() []string {
	if len(p.Routes) == 0 {
		return nil
	}
	var out []string
	if !validCeiling(p.LoopDailyCeilingUSD) {
		out = append(out, "the loop's daily spend ceiling must be a positive amount when any metered route is allowed")
	}
	ids := make([]string, 0, len(p.Routes))
	for id := range p.Routes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !validCeiling(p.Routes[id]) {
			out = append(out, "metered route "+id+" needs a positive daily spend ceiling")
		}
	}
	return out
}

func (p MeteredPolicy) Admit(route string) (bool, string) {
	if _, ok := p.Routes[route]; !ok {
		return false, MeteredNotAllowed + ": this loop does not allow metered route " + route
	}
	if !validCeiling(p.LoopDailyCeilingUSD) || !validCeiling(p.Routes[route]) {
		return false, MeteredNoCeiling + ": metered route " + route + " is allowed without both daily spend ceilings"
	}
	return true, ""
}

type SpendRecord struct {
	ID      string
	Route   string
	At      time.Time
	CostUSD float64
	Known   bool
	NoUsage string
	Marks   SpendMarks
	Clears  string
}

type SpendDay struct {
	Day         string
	Routes      map[string]float64
	Marks       map[string]SpendMarks
	Loop        float64
	Unknown     map[string]bool
	NoUsage     map[string]string
	ClockBehind bool
	Latest      time.Time
}

func UTCDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

type spendKey struct{ route, id string }

func SumSpend(records []SpendRecord, now time.Time) SpendDay {
	var latest time.Time
	cleared := map[spendKey]bool{}
	for _, r := range records {
		if r.At.After(latest) {
			latest = r.At
		}
		if r.Clears != "" {
			cleared[spendKey{r.Route, r.Clears}] = true
		}
	}
	ref := now
	behind := latest.After(now)
	if behind {
		ref = latest
	}
	day := SpendDay{Day: UTCDay(ref), Routes: map[string]float64{}, Marks: map[string]SpendMarks{}, Unknown: map[string]bool{}, NoUsage: map[string]string{}, ClockBehind: behind, Latest: latest}
	sorted := make([]SpendRecord, 0, len(records))
	for _, r := range records {
		switch {
		case r.Clears != "":
		case !r.Known || !validSpend(r.CostUSD):
			if !cleared[spendKey{r.Route, r.ID}] {
				day.Unknown[r.Route] = true
				if r.NoUsage != "" {
					day.NoUsage[r.Route] = r.NoUsage
				}
			}
		case UTCDay(r.At) == day.Day:
			sorted = append(sorted, r)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].At.Equal(sorted[j].At) {
			return sorted[i].At.Before(sorted[j].At)
		}
		if sorted[i].Route != sorted[j].Route {
			return sorted[i].Route < sorted[j].Route
		}
		return sorted[i].ID < sorted[j].ID
	})
	for _, r := range sorted {
		route, loop := day.Routes[r.Route]+r.CostUSD, day.Loop+r.CostUSD
		if !validSpend(route) || !validSpend(loop) {
			day.Unknown[r.Route] = true
			continue
		}
		day.Routes[r.Route], day.Loop = route, loop
		day.Marks[r.Route] = day.Marks[r.Route].Add(r.Marks)
	}
	return day
}

func (d SpendDay) LoopMarks() SpendMarks {
	var all SpendMarks
	for _, m := range d.Marks {
		all = all.Add(m)
	}
	return all
}

func validSpend(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

const MinTurnBudgetUSD = 0.01

const SpendClockBehind = "spend_clock_behind"

type SpendGate struct {
	Hold         bool
	Reason       string
	RemainingUSD float64
}

func GateMeteredTurn(p MeteredPolicy, route string, day SpendDay) SpendGate {
	if ok, why := p.Admit(route); !ok {
		return SpendGate{Hold: true, Reason: why}
	}
	if day.ClockBehind {
		return SpendGate{Hold: true, Reason: SpendClockBehind + ": the clock of the computer running Looptender reads earlier than the latest spend record (UTC " + day.Latest.UTC().Format(time.RFC3339) + "), so no fresh day's ceiling is granted to metered route " + route + "; check the clock first: if it is right, a person runs looptender metered show and metered clear --turn ID for each turn dated ahead of it, and resumes"}
	}
	if unknown := sortedRoutes(day.Unknown); len(unknown) > 0 {
		for i, id := range unknown {
			if why := NoUsageText(day.NoUsage[id]); why != "" {
				unknown[i] += " (" + why + ")"
			}
		}
		return SpendGate{Hold: true, Reason: SpendUnknown + ": a turn on metered route " + strings.Join(unknown, ", ") + " has no spend reading, so this loop's spend is unknown and no turn starts on metered route " + route + "; check the provider's usage, then a person runs looptender metered show and metered clear --turn ID, and resumes"}
	}
	routeCeiling := p.Routes[route]
	spent := day.Routes[route]
	if centsFloor(routeCeiling-spent) < MinTurnBudgetUSD {
		return SpendGate{Hold: true, Reason: fmt.Sprintf("%s: metered route %s has spent an estimated %s of its %s daily ceiling (UTC %s)%s%s", SpendCeiling, route, usdUp(spent), usd(routeCeiling), day.Day, underACent(spent, routeCeiling), day.Marks[route].Text())}
	}
	if centsFloor(p.LoopDailyCeilingUSD-day.Loop) < MinTurnBudgetUSD {
		return SpendGate{Hold: true, Reason: fmt.Sprintf("%s: this loop's metered routes have spent an estimated %s of its %s daily ceiling (UTC %s)%s%s; next route %s", SpendCeiling, usdUp(day.Loop), usd(p.LoopDailyCeilingUSD), day.Day, underACent(day.Loop, p.LoopDailyCeilingUSD), day.LoopMarks().Text(), route)}
	}
	return SpendGate{RemainingUSD: centsFloor(math.Min(routeCeiling-spent, p.LoopDailyCeilingUSD-day.Loop))}
}

func sortedRoutes(set map[string]bool) []string {
	var out []string
	for r, in := range set {
		if in {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

func GateMove(p MeteredPolicy, route string, metered bool, day SpendDay) SpendGate {
	if !metered {
		return SpendGate{}
	}
	return GateMeteredTurn(p, route, day)
}

func centsFloor(v float64) float64 { return math.Floor(v*100+1e-6) / 100 }

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func usdUp(v float64) string { return usd(math.Ceil(v*100-1e-6) / 100) }

func underACent(spent, ceiling float64) string {
	if spent < ceiling {
		return ", leaving less than " + usd(MinTurnBudgetUSD) + " for a turn"
	}
	return ""
}

func spends(a Action) bool { return a == Wake || a == Nudge || a == Reprompt }

const MoveHeldSuffix = "; the move onto it is held"

const SwitchBackHeldSuffix = "; the loop stays on its current route"

func gateSpend(in Input, d Decision) Decision {
	if g := in.MeteredTurn; g != nil && g.Hold && spends(d.Action) {
		return Decision{Action: AwaitUser, Reason: g.Reason, SpendHold: true}
	}
	if g := in.MeteredMove; g != nil && g.Hold {
		switch d.Action {
		case Handoff:
			return Decision{Action: AwaitUser, Reason: g.Reason + MoveHeldSuffix, SpendHold: true}
		case SwitchBack:
			return none(g.Reason + SwitchBackHeldSuffix)
		}
	}
	return d
}

func SpendClass(c ErrorClass, httpStatus int, apiRoute bool) ErrorClass {
	if apiRoute && httpStatus == 402 && !Declined(c) {
		return ErrSpend
	}
	return c
}
