package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
)

type meteredStatus struct {
	Day             string             `json:"utcDay"`
	DailyCeilingUSD float64            `json:"dailyCeilingUsd"`
	SpentUSD        float64            `json:"estimatedSpentUsd"`
	SpendUnreadable bool               `json:"spendUnreadable,omitempty"`
	Routes          []meteredRouteView `json:"routes"`
	Turns           []meteredTurnRow   `json:"turnsToAnswer,omitempty"`
}

type meteredRouteView struct {
	ID              string  `json:"id,omitempty"`
	Position        int     `json:"position"`
	DailyCeilingUSD float64 `json:"dailyCeilingUsd"`
	SpentUSD        float64 `json:"estimatedSpentUsd"`
	HoldCode        string  `json:"holdCode,omitempty"`
	Hold            string  `json:"hold,omitempty"`
}

type meteredTurnRow struct {
	ID      string    `json:"id"`
	Route   string    `json:"route,omitempty"`
	At      time.Time `json:"at"`
	Running bool      `json:"running,omitempty"`
	Unknown bool      `json:"spendUnknown,omitempty"`
	Ahead   bool      `json:"datedAheadOfClock,omitempty"`
	CostUSD *float64  `json:"estimatedCostUsd,omitempty"`
}

type routeBasis struct {
	ID       string `json:"id,omitempty"`
	Position int    `json:"position"`
	Billing  string `json:"billing"`
}

func routeBasesOf(cfg *config.Config, fb *config.Fallbacks) []routeBasis {
	out := []routeBasis{{ID: state.Primary, Billing: string(cfg.Loop.Agent.BillingBasis())}}
	if fb != nil {
		for i, c := range fb.Candidates {
			out = append(out, routeBasis{ID: c.ID, Position: i + 1, Billing: string(c.BillingBasis())})
		}
	}
	return out
}

func printRouteBases(w io.Writer, bases []routeBasis) {
	shown := false
	for _, b := range bases {
		shown = shown || b.Billing != string(billing.Subscription)
	}
	if !shown {
		return
	}
	for i, b := range bases {
		sep := ", "
		if i == 0 {
			sep = "billing:   "
		}
		fmt.Fprintf(w, "%s%s %s", sep, b.ID, b.Billing)
	}
	fmt.Fprintln(w)
}

func approvedMetered(cfg *config.Config, path string) (decide.MeteredPolicy, map[string]string) {
	agents := map[string]config.Agent{}
	for _, r := range cfg.MeteredRoutes() {
		if c, ok := cfg.FallbackSet.Find(r.ID); ok {
			agents[r.ID] = c.Agent
		} else {
			agents[r.ID] = cfg.Loop.Agent
		}
	}
	approvals, err := config.LoadMeteredApprovals(path)
	return cfg.Loop.ApprovedMeteredPolicy(approvals, err, agents)
}

type meteredTurnReader interface {
	TurnRunning() (bool, error)
	LatestTurnSpend() (adapter.TurnSpend, bool)
}

func meteredReader(cfg *config.Config, route string) (meteredTurnReader, error) {
	agent := config.Agent{Adapter: "claude", Claude: &config.Claude{}}
	if route == state.Primary && cfg.Loop.Agent.Claude != nil {
		agent = cfg.Loop.Agent
	} else if cfg.FallbackSet != nil {
		if c, ok := cfg.FallbackSet.Find(route); ok && c.Claude != nil {
			agent = c.Agent
		}
	}
	a, err := factory.New(agent, cfg.Loop.StateDir, route)
	if err != nil {
		return nil, err
	}
	r, ok := a.(meteredTurnReader)
	if !ok {
		return nil, errors.New("this route's turns cannot be read")
	}
	return r, nil
}

func readMeteredSpend(cfg *config.Config, now time.Time) (f spendlog.File, running string, err error) {
	f, err = spendlog.Load(cfg.Loop.StateDir)
	if err != nil {
		return f, "", err
	}
	asked := map[string]bool{}
	for _, u := range append([]spendlog.Turn{}, f.Turns...) {
		if !u.Open || asked[u.Route] {
			continue
		}
		asked[u.Route] = true
		r, err := meteredReader(cfg, u.Route)
		if err != nil {
			continue
		}
		if on, err := r.TurnRunning(); err != nil {
			continue
		} else if on {
			running = u.Route
			continue
		}
		if s, ok := r.LatestTurnSpend(); ok {
			if err := f.Settle(u.Route, s.ID, s.EndedAt, now, s.CostUSD); err != nil {
				return f, running, err
			}
		}
	}
	return f, running, nil
}

func meteredHere(cfg *config.Config) (here *config.Config, notAllowed []string) {
	c := *cfg
	c.FallbackSet = currentRoutes(cfg)
	listed := map[string]bool{}
	for _, r := range c.MeteredRoutes() {
		listed[r.ID] = true
	}
	for _, b := range routeBasesOf(&c, c.FallbackSet) {
		if b.Billing == string(billing.Metered) && !listed[b.ID] {
			notAllowed = append(notAllowed, b.ID)
		}
	}
	return &c, notAllowed
}

func meteredStatusOf(loaded *config.Config, now time.Time) *meteredStatus {
	cfg, notAllowed := meteredHere(loaded)
	routes := cfg.MeteredRoutes()
	f, running, readErr := readMeteredSpend(cfg, now)
	if len(routes)+len(notAllowed)+len(f.Unanswered(now)) == 0 {
		return nil
	}
	path, err := config.MeteredApprovalsPath()
	if err != nil {
		path = ""
	}
	policy, refused := approvedMetered(cfg, path)
	day := decide.SumSpend(f.Records(running), now)
	out := &meteredStatus{Day: day.Day, DailyCeilingUSD: policy.LoopDailyCeilingUSD, SpentUSD: day.Loop, SpendUnreadable: readErr != nil, Routes: []meteredRouteView{}}
	for _, r := range routes {
		v := meteredRouteView{ID: r.ID, DailyCeilingUSD: r.DailyCeilingUSD, SpentUSD: day.Routes[r.ID], Hold: refused[r.ID]}
		if v.Hold == "" {
			v.DailyCeilingUSD = policy.Routes[r.ID]
			v.Hold = decide.GateMeteredTurn(policy, r.ID, day).Reason
		}
		if readErr != nil {
			v.Hold = decide.SpendUnknown + ": " + readErr.Error()
		}
		out.Routes = append(out.Routes, v)
	}
	for _, id := range notAllowed {
		out.Routes = append(out.Routes, meteredRouteView{ID: id, SpentUSD: day.Routes[id], Hold: config.MeteredNotAllowed})
	}
	positions := map[string]int{}
	for _, b := range routeBasesOf(cfg, cfg.FallbackSet) {
		positions[b.ID] = b.Position
	}
	for i := range out.Routes {
		v := &out.Routes[i]
		v.Position, v.HoldCode = positions[v.ID], reasonCode(v.Hold)
	}
	for _, u := range f.Unanswered(now) {
		row := meteredTurnRow{ID: u.ID, Route: u.Route, At: u.At, Running: u.Open && u.Route == running, Ahead: u.At.After(now)}
		if u.CostUSD != nil && !u.Open {
			row.CostUSD = u.CostUSD
		} else {
			row.Unknown = !row.Running && u.ClearedAt.IsZero()
		}
		out.Turns = append(out.Turns, row)
	}
	return out
}

func reasonCode(reason string) string {
	code, _, _ := strings.Cut(reason, ":")
	return code
}

func spendHoldNeed(reason string) (string, string) {
	switch reasonCode(reason) {
	case decide.SpendCeiling:
		return "Its metered route has no money left to spend.", "Check today's spend against the ceilings with looptender metered show, then raise a ceiling or wait for the next UTC day, add credit at the provider if it ran out, and resume."
	case decide.SpendUnknown:
		return "What a metered turn cost is unknown, so no further metered turn starts.", "looptender metered show names each turn, or says the record cannot be read. Look up each cost on the provider's usage page, record it with looptender metered clear, or repair the record, and resume."
	case decide.SpendClockBehind:
		return "This device's clock reads earlier than its latest spend record.", "Check the clock first. If it is right, run looptender metered show, clear each turn dated ahead of it, and resume."
	case config.MeteredNotApproved, decide.MeteredNotAllowed, decide.MeteredNoCeiling:
		return "It is on a metered route nobody has approved for this loop.", "Approve it with looptender metered approve from a terminal, or take the route out of the loop's order, and resume."
	}
	return "", ""
}

func withoutRouteNames(bases []routeBasis, left []skippedRoute, m *meteredStatus) ([]routeBasis, []skippedRoute, *meteredStatus) {
	plain := append([]routeBasis(nil), bases...)
	for i := range plain {
		plain[i].ID = ""
	}
	out := append([]skippedRoute(nil), left...)
	for i := range out {
		out[i] = skippedRoute{Reason: reasonCode(out[i].Reason)}
	}
	if m == nil {
		return plain, out, nil
	}
	c := *m
	c.Routes, c.Turns = append([]meteredRouteView{}, m.Routes...), append([]meteredTurnRow(nil), m.Turns...)
	for i := range c.Routes {
		c.Routes[i].ID, c.Routes[i].Hold = "", ""
	}
	for i := range c.Turns {
		c.Turns[i].Route = ""
	}
	return plain, out, &c
}

func printMeteredRoutes(w io.Writer, out *meteredStatus) {
	for _, r := range out.Routes {
		if out.SpendUnreadable {
			fmt.Fprintf(w, "  %s: today's spend could not be read, ceiling $%.2f\n", r.ID, r.DailyCeilingUSD)
		} else {
			fmt.Fprintf(w, "  %s: an estimated $%.2f of $%.2f\n", r.ID, r.SpentUSD, r.DailyCeilingUSD)
		}
		if r.Hold != "" {
			fmt.Fprintf(w, "    no turn starts: %s\n", r.Hold)
		}
	}
	for _, u := range out.Turns {
		what := "unknown spend"
		switch {
		case u.Running:
			what = "still running"
		case u.CostUSD != nil:
			what = fmt.Sprintf("an estimated $%.2f", *u.CostUSD)
		}
		if u.Ahead {
			what += ", dated ahead of this device's clock"
		}
		fmt.Fprintf(w, "  turn %s on %s at %s: %s\n", u.ID, u.Route, u.At.UTC().Format(time.RFC3339), what)
	}
}

func printMeteredStatus(w io.Writer, out *meteredStatus) {
	if out == nil {
		return
	}
	if out.SpendUnreadable {
		fmt.Fprintf(w, "metered:   UTC %s, today's spend could not be read (loop ceiling $%.2f)\n", out.Day, out.DailyCeilingUSD)
	} else {
		fmt.Fprintf(w, "metered:   UTC %s, an estimated $%.2f of $%.2f spent on this loop's metered routes\n", out.Day, out.SpentUSD, out.DailyCeilingUSD)
	}
	printMeteredRoutes(w, out)
}

const providerCapAdvice = "Set a spend cap with the provider too: these amounts are estimates, and Looptender cannot stop a bill."

func doctorMetered(r *doctorReport, cfg *config.Config, now time.Time) {
	out := meteredStatusOf(cfg, now)
	if out == nil {
		return
	}
	for _, v := range out.Routes {
		check := "routes." + v.ID + ".metered"
		if v.Hold != "" {
			r.add(check, "warning", "No turn starts on metered route "+v.ID+": "+v.Hold+".", "See looptender metered show. "+providerCapAdvice)
			continue
		}
		r.add(check, "ok", fmt.Sprintf("Metered route %s has spent an estimated $%.2f of its $%.2f for UTC %s; this loop's metered routes, $%.2f of $%.2f. %s", v.ID, v.SpentUSD, v.DailyCeilingUSD, out.Day, out.SpentUSD, out.DailyCeilingUSD, providerCapAdvice), "")
	}
	if len(out.Routes) == 0 {
		r.add("routes.metered", "warning", fmt.Sprintf("%d earlier turn(s) on a metered route still need an answer, although this loop allows none now.", len(out.Turns)), "Run looptender metered show, then metered clear --turn ID.")
	}
}
