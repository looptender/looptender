package decide

import (
	"fmt"
	"math"
	"sort"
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
	Route         string
	At            time.Time
	CostUSD       float64
	Known         bool
	PersonCleared bool
}

type SpendDay struct {
	Day     string
	Routes  map[string]float64
	Loop    float64
	Unknown map[string]bool
}

func UTCDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

func SumSpend(records []SpendRecord, now time.Time) SpendDay {
	day := SpendDay{Day: UTCDay(now), Routes: map[string]float64{}, Unknown: map[string]bool{}}
	sorted := append([]SpendRecord(nil), records...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	for _, r := range sorted {
		if UTCDay(r.At) != day.Day || r.At.After(now) {
			continue
		}
		if r.PersonCleared {
			delete(day.Unknown, r.Route)
			continue
		}
		if !r.Known || !validSpend(r.CostUSD) {
			day.Unknown[r.Route] = true
			continue
		}
		day.Routes[r.Route] += r.CostUSD
		day.Loop += r.CostUSD
	}
	return day
}

func validSpend(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

type SpendGate struct {
	Hold         bool
	Reason       string
	RemainingUSD float64
}

func GateMeteredTurn(p MeteredPolicy, route string, day SpendDay) SpendGate {
	if ok, why := p.Admit(route); !ok {
		return SpendGate{Hold: true, Reason: why}
	}
	if day.Unknown[route] {
		return SpendGate{Hold: true, Reason: SpendUnknown + ": a turn on metered route " + route + " finished today (UTC " + day.Day + ") with no spend reading, so its spend is unknown; check the provider's usage, then resume"}
	}
	routeCeiling := p.Routes[route]
	spent := day.Routes[route]
	if spent >= routeCeiling {
		return SpendGate{Hold: true, Reason: fmt.Sprintf("%s: metered route %s has spent an estimated %s of its %s daily ceiling (UTC %s)", SpendCeiling, route, usd(spent), usd(routeCeiling), day.Day)}
	}
	if day.Loop >= p.LoopDailyCeilingUSD {
		return SpendGate{Hold: true, Reason: fmt.Sprintf("%s: this loop's metered routes have spent an estimated %s of its %s daily ceiling (UTC %s); next route %s", SpendCeiling, usd(day.Loop), usd(p.LoopDailyCeilingUSD), day.Day, route)}
	}
	return SpendGate{RemainingUSD: math.Min(routeCeiling-spent, p.LoopDailyCeilingUSD-day.Loop)}
}

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func spends(a Action) bool { return a == Wake || a == Nudge || a == Reprompt }

func gateSpend(in Input, d Decision) Decision {
	g := in.MeteredTurn
	if g == nil || !g.Hold || !spends(d.Action) {
		return d
	}
	return Decision{Action: AwaitUser, Reason: g.Reason}
}

func SpendClass(c ErrorClass, httpStatus int, apiRoute bool) ErrorClass {
	if apiRoute && httpStatus == 402 && !Declined(c) {
		return ErrSpend
	}
	return c
}
