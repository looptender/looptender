package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

type usageLedgerStatus struct {
	Version int                    `json:"version"`
	Since   time.Time              `json:"since"`
	LastAt  time.Time              `json:"lastAt,omitzero"`
	Totals  state.UsageLedgerSums  `json:"totals"`
	Days    []state.UsageLedgerDay `json:"days"`
	Text    string                 `json:"text"`
	limits  config.Limits
}

func describeUsageLedger(l *state.UsageLedger) *usageLedgerStatus {
	if l == nil {
		return nil
	}
	days := make([]state.UsageLedgerDay, len(l.Days))
	copy(days, l.Days)
	out := &usageLedgerStatus{
		Version: l.Version,
		Since:   l.Since,
		LastAt:  l.LastAt,
		Totals:  l.Totals,
		Days:    days,
	}
	out.Text = usageLedgerSummary(l.Totals)
	return out
}

func usageLedgerSummary(s state.UsageLedgerSums) string {
	var parts []string
	for _, f := range []struct {
		name string
		n    int64
	}{
		{"input", s.Input},
		{"cached input", s.CachedInput},
		{"cache write input", s.CacheWriteInput},
		{"output", s.Output},
		{"reasoning output", s.ReasoningOutput},
	} {
		if f.n > 0 {
			parts = append(parts, f.name+" "+groupDigits(f.n))
		}
	}
	var segments []string
	if len(parts) > 0 {
		segments = append(segments, strings.Join(parts, ", ")+" tokens")
	} else if s.TurnsWithTokens > 0 {
		segments = append(segments, "0 tokens")
	} else {
		segments = append(segments, "no token counts reported")
	}
	if s.TurnsWithCost > 0 {
		segments = append(segments, fmt.Sprintf("cost $%.4f (runner-reported)", s.CostUSD))
	}
	var gaps []string
	if s.TurnsWithoutTokens > 0 {
		gaps = append(gaps, dockPlural(s.TurnsWithoutTokens, "turn", "turns")+" without tokens")
	}
	if s.TurnsWithoutCost > 0 {
		gaps = append(gaps, dockPlural(s.TurnsWithoutCost, "turn", "turns")+" without cost")
	}
	if len(gaps) > 0 {
		segments = append(segments, "partial coverage: "+strings.Join(gaps, ", "))
	}
	return strings.Join(segments, "; ")
}

func printUsageLedger(w io.Writer, u *usageLedgerStatus) {
	if u == nil {
		return
	}
	fmt.Fprintf(w, "usage ledger: %s (since %s); %s\n", u.Text, u.Since.UTC().Format(time.DateOnly), usageLedgerUse(u.limits))
}

func usageLedgerUse(l config.Limits) string {
	switch {
	case l.MaxTokens > 0 && l.MaxCostEstimate > 0:
		return "the limits max_tokens and max_cost_estimate use it"
	case l.MaxTokens > 0:
		return "the limit max_tokens uses it"
	case l.MaxCostEstimate > 0:
		return "the limit max_cost_estimate uses it"
	}
	return "diagnostic only, no decision uses it"
}
