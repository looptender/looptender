package runner

import (
	"encoding/json"

	"github.com/looptender/looptender/internal/snapshot"
)

const sessionCostFile = "session-cost.json"

type sessionCost struct {
	Turn    string  `json:"turn"`
	Session string  `json:"session"`
	USD     float64 `json:"estimatedUsd"`
	Tokens  float64 `json:"tokens"`
}

func (c sessionCost) turnCost(r Reading) *float64 {
	if r.CostUSD == nil || c.Session == "" || c.Session != r.Session || c.Tokens <= 0 || *r.CostUSD < c.USD || r.SessionTokens < c.Tokens+r.TurnTokens {
		return r.CostUSD
	}
	own := *r.CostUSD - c.USD
	return &own
}

func (d Dir) sessionCosts() []sessionCost {
	b, err := snapshot.ReadRecord(d.path(sessionCostFile))
	var kept []sessionCost
	if err != nil || json.Unmarshal(b, &kept) != nil {
		return nil
	}
	return kept
}

func (d Dir) sessionCostBefore(st Status) sessionCost {
	for _, c := range d.sessionCosts() {
		if c.Turn != "" && c.Turn == st.Record.StopKey && c.USD >= 0 {
			return c
		}
	}
	return sessionCost{}
}

func (h *Headless) sessionCostAfter(st Status) sessionCost {
	if st.Phase == Finished {
		if r := h.spec.Read(st); r.CostUSD != nil {
			return sessionCost{Session: r.Session, USD: *r.CostUSD, Tokens: r.SessionTokens}
		}
	}
	return h.dir.sessionCostBefore(st)
}

func (d Dir) keepSessionCost(st Status, after sessionCost, next string) {
	var kept []sessionCost
	if before := d.sessionCostBefore(st); before.Turn != "" {
		kept = append(kept, before)
	}
	after.Turn = next
	if b, err := json.Marshal(append(kept, after)); err == nil {
		_ = snapshot.WriteFileAtomic(d.path(sessionCostFile), append(b, '\n'), 0o600, false)
	}
}
