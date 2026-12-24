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

type meteredAmount struct {
	DailyCeilingUSD float64  `json:"dailyCeilingUsd"`
	SpentUSD        *float64 `json:"estimatedSpentUsd,omitempty"`
	TurnsUnknown    int      `json:"turnsUnknown,omitempty"`
	TurnsRunning    int      `json:"turnsRunning,omitempty"`
	TurnsCleared    int      `json:"turnsCleared,omitempty"`
	TurnsGuessed    int      `json:"turnsPriceGuessed,omitempty"`
	TurnsNoBasis    int      `json:"turnsPriceNotReported,omitempty"`
	TurnsNoVersion  int      `json:"turnsVersionNotChecked,omitempty"`
	TurnsNoTotal    int      `json:"turnsTotalNotConfirmed,omitempty"`
	TurnsFailed     int      `json:"-"`
	TurnsOnDevice   int      `json:"-"`
}

type meteredStatus struct {
	Day string `json:"utcDay"`
	meteredAmount
	SpendUnreadable bool               `json:"spendUnreadable,omitempty"`
	Routes          []meteredRouteView `json:"routes"`
	Turns           []meteredTurnRow   `json:"turnsToAnswer,omitempty"`
}

type meteredRouteView struct {
	ID       string `json:"id,omitempty"`
	Position int    `json:"position"`
	meteredAmount
	HoldCode string `json:"holdCode,omitempty"`
	Hold     string `json:"hold,omitempty"`
}

type meteredTurnRow struct {
	ID      string    `json:"id,omitempty"`
	Route   string    `json:"route,omitempty"`
	At      time.Time `json:"at"`
	Running bool      `json:"running,omitempty"`
	Unknown bool      `json:"spendUnknown,omitempty"`
	Ahead   bool      `json:"datedAheadOfClock,omitempty"`
	CostUSD *float64  `json:"estimatedCostUsd,omitempty"`
	Basis   string    `json:"priceBasis,omitempty"`
	Counted string    `json:"costCounted,omitempty"`
	NoUsage string    `json:"-"`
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
	LastTurn() (string, bool)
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

type meteredRecord struct {
	spendlog.File
	saved   map[string]bool
	running map[string]string
}

func readMeteredSpend(cfg *config.Config, now time.Time) (meteredRecord, error) {
	out := meteredRecord{saved: map[string]bool{}, running: map[string]string{}}
	f, err := spendlog.Load(cfg.Loop.StateDir)
	if err != nil {
		return out, err
	}
	asked := map[string]bool{}
	for _, u := range append([]spendlog.Turn{}, f.Turns...) {
		out.saved[u.ID] = true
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
			turn, _ := r.LastTurn()
			if id := f.RunningTurn(u.Route, turn); id != "" {
				out.running[u.Route] = id
			}
			continue
		}
		if s, ok := r.LatestTurnSpend(); ok {
			if err := f.Settle(u.Route, s, now); err != nil {
				return out, err
			}
		}
	}
	out.File = f
	return out, nil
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
	rec, readErr := readMeteredSpend(cfg, now)
	unanswered := rec.Unanswered(now)
	if len(routes)+len(notAllowed)+len(unanswered) == 0 && readErr == nil {
		return nil
	}
	path, err := config.MeteredApprovalsPath()
	if err != nil {
		path = ""
	}
	policy, refused := approvedMetered(cfg, path)
	st, _ := state.Load(cfg.Loop.StateDir)
	day := decide.SumSpend(rec.Records(rec.running[st.Target()]), now)
	amountOf := func(ceiling, spent float64, marks decide.SpendMarks, ours func(route string) bool) meteredAmount {
		a := meteredAmount{DailyCeilingUSD: ceiling}
		if readErr != nil {
			return a
		}
		a.SpentUSD = &spent
		a.TurnsGuessed, a.TurnsNoBasis, a.TurnsNoVersion, a.TurnsNoTotal = marks.PriceGuessed, marks.PriceNotReported, marks.VersionNotChecked+marks.VersionFailed, marks.TotalNotConfirmed
		a.TurnsFailed, a.TurnsOnDevice = marks.VersionFailed, marks.CheckedOnDevice
		for _, r := range rec.Turns {
			switch {
			case !ours(r.Route):
			case rec.running[r.Route] == r.ID:
				a.TurnsRunning++
			case r.Unknown():
				a.TurnsUnknown++
			case !r.ClearedAt.IsZero() && (r.CostUSD == nil || r.Open) && decide.UTCDay(r.At) == day.Day:
				a.TurnsCleared++
			}
		}
		return a
	}
	out := &meteredStatus{Day: day.Day, SpendUnreadable: readErr != nil, Routes: []meteredRouteView{},
		meteredAmount: amountOf(policy.LoopDailyCeilingUSD, day.Loop, day.LoopMarks(), func(string) bool { return true })}
	add := func(id string, ceiling float64, hold string) {
		out.Routes = append(out.Routes, meteredRouteView{ID: id, Hold: hold, HoldCode: reasonCode(hold),
			meteredAmount: amountOf(ceiling, day.Routes[id], day.Marks[id], func(route string) bool { return route == id })})
	}
	for _, r := range routes {
		ceiling, hold := r.DailyCeilingUSD, refused[r.ID]
		if hold == "" {
			ceiling, hold = policy.Routes[r.ID], decide.GateMeteredTurn(policy, r.ID, day).Reason
		}
		if readErr != nil {
			hold = decide.SpendUnknown + ": " + readErr.Error()
		}
		add(r.ID, ceiling, hold)
	}
	for _, id := range notAllowed {
		add(id, 0, config.MeteredNotAllowed)
	}
	positions := map[string]int{}
	for _, b := range routeBasesOf(cfg, cfg.FallbackSet) {
		positions[b.ID] = b.Position
	}
	for i := range out.Routes {
		out.Routes[i].Position = positions[out.Routes[i].ID]
	}
	for _, u := range unanswered {
		row := meteredTurnRow{Route: u.Route, At: u.At, Running: rec.running[u.Route] == u.ID, Ahead: u.At.After(now)}
		if rec.saved[u.ID] && !row.Running {
			row.ID = u.ID
		}
		if u.CostUSD != nil && !u.Open {
			row.CostUSD = u.CostUSD
			row.Basis, row.Counted = decide.SpendMarkNames(u.Basis, u.Counted)
		} else {
			row.Unknown = !row.Running && u.Unknown()
			if row.Unknown {
				row.NoUsage = u.NoUsage
			}
		}
		out.Turns = append(out.Turns, row)
	}
	return out
}

func (a meteredAmount) marks() decide.SpendMarks {
	return decide.SpendMarks{PriceGuessed: a.TurnsGuessed, PriceNotReported: a.TurnsNoBasis, VersionNotChecked: a.TurnsNoVersion - a.TurnsFailed, VersionFailed: a.TurnsFailed, TotalNotConfirmed: a.TurnsNoTotal, CheckedOnDevice: a.TurnsOnDevice}
}

func (a meteredAmount) notes() string {
	return decide.TurnsText(a.TurnsUnknown, "unknown") + decide.TurnsText(a.TurnsRunning, "running") + decide.TurnsText(a.TurnsCleared, "cleared without its cost") + a.marks().Text()
}

func (a meteredAmount) text(after string) string {
	of := ""
	if a.DailyCeilingUSD > 0 {
		of = fmt.Sprintf("$%.2f", a.DailyCeilingUSD)
	}
	if a.SpentUSD == nil {
		if of != "" {
			of = ", ceiling " + of
		}
		return "today's spend could not be read" + of
	}
	if of != "" {
		of = " of " + of
	}
	notes, least := a.notes(), ""
	if marks := a.marks(); !marks.MayBeOver() && (marks.MayBeUnder() || a.TurnsUnknown+a.TurnsRunning+a.TurnsCleared > 0) {
		least = "at least "
	}
	return fmt.Sprintf("%san estimated $%.2f%s%s%s", least, *a.SpentUSD, of, after, notes)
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
		fmt.Fprintf(w, "  %s: %s\n", r.ID, r.text(""))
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
			what = fmt.Sprintf("an estimated $%.2f", *u.CostUSD) + decide.MarkSpend(*u.CostUSD, u.Basis, u.Counted).TurnText()
		}
		if why := decide.NoUsageText(u.NoUsage); why != "" {
			what += ": " + why
		}
		if u.Ahead {
			what += ", dated ahead of this device's clock"
		}
		name := "turn " + u.ID
		if u.ID == "" {
			name = "a turn"
			if !u.Running {
				what += ", not in the record until the next check"
			}
		}
		fmt.Fprintf(w, "  %s on %s at %s: %s\n", name, u.Route, u.At.UTC().Format(time.RFC3339), what)
	}
}

func printMeteredStatus(w io.Writer, out *meteredStatus) {
	if out == nil {
		return
	}
	fmt.Fprintf(w, "metered:   UTC %s, %s\n", out.Day, out.text(" spent on this loop's metered routes"))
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
		spent := fmt.Sprintf("Metered route %s, UTC %s: %s; this loop's metered routes: %s.", v.ID, out.Day, v.text(""), out.text(""))
		if v.Hold != "" {
			r.add(check, "warning", "No turn starts on metered route "+v.ID+": "+v.Hold+". "+spent, "See looptender metered show. "+providerCapAdvice)
			continue
		}
		r.add(check, "ok", spent+" "+providerCapAdvice, "")
	}
	if len(out.Routes) > 0 {
		for _, p := range claudeVersionProblems() {
			r.add("routes.claude_versions", "warning", p.text, p.fix)
		}
		return
	}
	if out.SpendUnreadable {
		r.add("routes.metered", "warning", "This loop allows no metered route now, and its spend record could not be read, so whether an earlier turn still needs an answer is unknown.", "Repair or remove "+spendlog.FileName+" in the loop's state directory.")
		return
	}
	r.add("routes.metered", "warning", fmt.Sprintf("%d earlier turn(s) on a metered route still need an answer, although this loop allows none now.", len(out.Turns)), "Run looptender metered show, then metered clear --turn ID.")
}
