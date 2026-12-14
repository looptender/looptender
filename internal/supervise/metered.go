package supervise

import (
	"errors"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
)

const meteredNoCap = "metered_no_cap: this route's agent cannot cap a turn's spend and report it, so no turn is started on a metered route"

type meteredState struct {
	policy  decide.MeteredPolicy
	refused map[string]string
	spend   spendlog.File
	err     error
	running string
}

func metered(a config.Agent) bool { return a.BillingBasis() == billing.Metered }

func (t *tick) routeAgent(id string) (config.Agent, bool) {
	if id == state.Primary {
		return t.loop.Agent, true
	}
	c, ok := t.fb.Find(id)
	return c.Agent, ok
}

func (t *tick) loadMetered() {
	agents := map[string]config.Agent{}
	if metered(t.loop.Agent) {
		agents[state.Primary] = t.loop.Agent
	}
	if t.fb != nil {
		for _, c := range t.fb.Candidates {
			if metered(c.Agent) {
				agents[c.ID] = c.Agent
			}
		}
	}
	m := &meteredState{}
	t.metered = m
	m.spend, m.err = spendlog.Load(t.loop.StateDir)
	if len(agents) == 0 {
		return
	}
	path, err := config.MeteredApprovalsPath()
	var approvals config.MeteredApprovals
	if err == nil {
		approvals, err = config.LoadMeteredApprovals(path)
	}
	m.policy, m.refused = t.loop.ApprovedMeteredPolicy(approvals, err, agents)
	t.leaveOutUnapproved()
}

func (t *tick) leaveOutUnapproved() {
	if t.fb == nil || len(t.metered.refused) == 0 {
		return
	}
	kept := t.fb.Candidates[:0:0]
	for _, c := range t.fb.Candidates {
		if why := t.metered.refused[c.ID]; why != "" && c.ID != t.st.Target() {
			t.warn("route %s is left out of this check: %s", c.ID, why)
			continue
		}
		kept = append(kept, c)
	}
	trimmed := *t.fb
	trimmed.Candidates = kept
	t.fb = &trimmed
}

func (t *tick) meteredGate(id string) *decide.SpendGate {
	a, ok := t.routeAgent(id)
	if !ok || !metered(a) {
		return nil
	}
	if t.metered == nil {
		return &decide.SpendGate{Hold: true, Reason: decide.SpendUnknown + ": today's spend on metered route " + id + " was not read"}
	}
	if why := t.metered.refused[id]; why != "" {
		return &decide.SpendGate{Hold: true, Reason: why}
	}
	if t.metered.err != nil {
		return &decide.SpendGate{Hold: true, Reason: decide.SpendUnknown + ": " + t.metered.err.Error() + ", so today's spend on metered route " + id + " is unknown; a person repairs or removes the file, then resumes"}
	}
	g := decide.GateMeteredTurn(t.metered.policy, id, decide.SumSpend(t.metered.spend.Records(t.metered.running), t.now))
	return &g
}

func (t *tick) meteredMove(s health.Summary) *decide.SpendGate {
	var held *decide.SpendGate
	for _, id := range s.Healthy {
		g := t.meteredGate(id)
		if g == nil || !g.Hold {
			return nil
		}
		if held == nil {
			held = g
		}
	}
	return held
}

func (t *tick) changeSpend(change func(*spendlog.File) error) error {
	if t.opts.DryRun {
		return change(&t.metered.spend)
	}
	f, err := spendlog.Update(t.loop.StateDir, change)
	if err != nil {
		t.metered.err = err
		return err
	}
	t.metered.spend, t.metered.err = f, nil
	return nil
}

func (t *tick) settleSpend(a adapter.Adapter, target string, obs decide.Observation) {
	if t.metered.err != nil {
		return
	}
	if agent, ok := t.routeAgent(target); ok && metered(agent) {
		if obs.State == decide.Active {
			t.metered.running = t.metered.spend.RunningTurn(target, lastTurn(a))
		} else {
			t.settleTurn(a, target)
		}
	}
	settled := map[string]bool{target: true}
	for _, r := range t.metered.spend.Turns {
		if !r.Open || settled[r.Route] {
			continue
		}
		settled[r.Route] = true
		agent, ok := t.routeAgent(r.Route)
		if !ok || !metered(agent) {
			continue
		}
		if other, err := t.newAdapter(agent, t.loop.StateDir, r.Route); err == nil {
			t.settleTurn(other, r.Route)
		}
	}
}

func (t *tick) settleTurn(a adapter.Adapter, route string) {
	r, ok := a.(adapter.TurnSpendReader)
	if !ok {
		return
	}
	s, ok := r.LatestTurnSpend()
	if !ok {
		return
	}
	if err := t.changeSpend(func(f *spendlog.File) error { return f.Settle(route, s.ID, s.EndedAt, t.now, s.CostUSD, s.Guessed) }); err != nil {
		t.warn("the spend of the last turn on %s was not recorded: %v", route, err)
	}
}

func (t *tick) beginSpend(a adapter.Adapter, target string) (finish func(error), err error) {
	gate := t.meteredGate(target)
	if gate == nil {
		return func(error) {}, nil
	}
	if gate.Hold {
		return nil, adapter.ErrNotStarted{Reason: gate.Reason}
	}
	capper, canCap := a.(adapter.TurnCapper)
	reader, canRead := a.(adapter.TurnSpendReader)
	if !canCap || !canRead {
		return nil, adapter.ErrNotStarted{Reason: meteredNoCap}
	}
	var id string
	if err := t.changeSpend(func(f *spendlog.File) (err error) {
		id, err = f.Begin(target, t.now)
		return err
	}); err != nil {
		return nil, adapter.ErrNotStarted{Reason: err.Error()}
	}
	capper.CapTurn(gate.RemainingUSD)
	before, beforeOK := reader.LastTurn()
	return func(sendErr error) {
		after, afterOK := reader.LastTurn()
		same := beforeOK && afterOK && before == after
		var notStarted adapter.ErrNotStarted
		if err := t.changeSpend(func(f *spendlog.File) error {
			switch {
			case errors.As(sendErr, &notStarted), sendErr != nil && same:
				f.Drop(id)
			case afterOK && !same && after != "":
				f.Tag(id, after)
			}
			return nil
		}); err != nil {
			t.warn("the turn started on metered route %s could not be marked in the spend record, so its spend may read as unknown: %v", target, err)
		}
	}, nil
}

func (t *tick) spendClass(target string, obs decide.Observation) decide.Observation {
	a, ok := t.routeAgent(target)
	if ok && obs.State == decide.Error && obs.Evidence.HTTPStatus != nil {
		obs.ErrorClass = decide.SpendClass(obs.ErrorClass, *obs.Evidence.HTTPStatus, a.BillingBasis().API())
	}
	return obs
}

func lastTurn(a adapter.Adapter) string {
	r, ok := a.(adapter.TurnRecorder)
	if !ok {
		return ""
	}
	id, ok := r.LastTurn()
	if !ok {
		return ""
	}
	return id
}

func (t *tick) spendAcknowledged(a adapter.Adapter, obs decide.Observation) bool {
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrSpend || t.metered.err != nil {
		return false
	}
	id := lastTurn(a)
	return id != "" && t.metered.spend.HeldTurn == id
}

func (t *tick) noteSpendHold(a adapter.Adapter) {
	id := lastTurn(a)
	if id == "" {
		return
	}
	if err := t.changeSpend(func(f *spendlog.File) error { f.HeldTurn = id; return nil }); err != nil {
		t.warn("the hold for a route out of money could not be recorded, so a resume will hold again: %v", err)
	}
}

func (t *tick) noteMeteredFailure(route string, obs decide.Observation, at time.Time) {
	a, ok := t.routeAgent(route)
	if !ok || !metered(a) || t.reg == nil || route == state.Primary || obs.State != decide.Error {
		return
	}
	t.reg.Record(route, probe.Result{At: at, Tier: probe.Exact, ErrorClass: string(obs.ErrorClass), Detail: "a turn on this metered route failed; metered routes are not probed"})
}
