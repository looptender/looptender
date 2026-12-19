package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

type probeHistoryStatus struct {
	Version            int                       `json:"version"`
	Since              time.Time                 `json:"since"`
	LastAt             time.Time                 `json:"lastAt,omitzero"`
	TotalProbes        int64                     `json:"totalProbes"`
	OKProbes           int64                     `json:"okProbes,omitempty"`
	FailedProbes       int64                     `json:"failedProbes,omitempty"`
	ByTier             map[string]int64          `json:"byTier,omitempty"`
	ByKind             map[string]int64          `json:"byKind,omitempty"`
	ProbesWithUsage    int64                     `json:"probesWithUsage,omitempty"`
	ProbesWithoutUsage int64                     `json:"probesWithoutUsage,omitempty"`
	ProbesWithCost     int64                     `json:"probesWithCost,omitempty"`
	Tokens             state.ProbeHistoryTokens  `json:"tokens"`
	TotalCostUSD       float64                   `json:"totalCostUsd,omitempty"`
	Recent             []state.ProbeHistoryEntry `json:"recent"`
	Text               string                    `json:"text"`
}

func recordManualProbeHistory(e env, stateDir string, c config.Candidate, tier probe.Tier, r probe.Result) {
	at := r.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	recTier := string(r.Tier)
	if recTier == "" {
		recTier = string(tier)
	}
	kind := r.Kind
	if kind == "" {
		kind = c.Probe.Kind
	}
	model := r.Model
	if model == "" {
		model = c.ProbeModel(tier == probe.Exact)
	}
	rec := state.ProbeHistoryRecord{
		At:         at,
		Candidate:  c.ID,
		Tier:       recTier,
		Kind:       kind,
		Model:      model,
		OK:         r.OK,
		LatencyMs:  r.LatencyMs,
		ErrorClass: r.ErrorClass,
		CostUSD:    r.CostUSD,
	}
	if r.Tokens != nil {
		rec.Input = r.Tokens.Input
		rec.Output = r.Tokens.Output
		rec.CacheRead = r.Tokens.CachedInput
		rec.CacheWrite = r.Tokens.CacheWriteInput
		rec.Reasoning = r.Tokens.ReasoningOutput
	}
	if err := state.RecordProbeHistory(stateDir, rec); err != nil {
		e.errf("warning: probe history could not be recorded for %s: %v", c.ID, err)
	}
}

func describeProbeHistory(h *state.ProbeHistory) *probeHistoryStatus {
	if h == nil || h.TotalProbes <= 0 {
		return nil
	}
	byTier := make(map[string]int64, len(h.ByTier))
	for k, v := range h.ByTier {
		byTier[k] = v
	}
	byKind := make(map[string]int64, len(h.ByKind))
	for k, v := range h.ByKind {
		byKind[k] = v
	}
	recent := make([]state.ProbeHistoryEntry, len(h.Recent))
	copy(recent, h.Recent)
	out := &probeHistoryStatus{
		Version:            h.Version,
		Since:              h.Since,
		LastAt:             h.LastAt,
		TotalProbes:        h.TotalProbes,
		OKProbes:           h.OKProbes,
		FailedProbes:       h.FailedProbes,
		ByTier:             byTier,
		ByKind:             byKind,
		ProbesWithUsage:    h.ProbesWithUsage,
		ProbesWithoutUsage: h.ProbesWithoutUsage,
		ProbesWithCost:     h.ProbesWithCost,
		Tokens:             h.Tokens,
		TotalCostUSD:       h.TotalCostUSD,
		Recent:             recent,
	}
	out.Text = probeHistorySummary(h)
	return out
}

func probeHistorySummary(h *state.ProbeHistory) string {
	unit := "probes"
	if h.TotalProbes == 1 {
		unit = "probe"
	}
	var tiers []string
	for _, tier := range []string{"scheduled", "exact", "manual"} {
		if n := h.ByTier[tier]; n > 0 {
			tiers = append(tiers, fmt.Sprintf("%s %s", groupDigits(n), tier))
		}
	}
	header := fmt.Sprintf("%s %s (%s ok, %s failed", groupDigits(h.TotalProbes), unit, groupDigits(h.OKProbes), groupDigits(h.FailedProbes))
	if len(tiers) > 0 {
		header += "; " + strings.Join(tiers, ", ")
	}
	header += ")"

	segments := []string{header}
	if h.ProbesWithUsage == 0 {
		segments = append(segments, "tokens unknown")
	} else {
		tok := groupDigits(h.Tokens.Total) + " tokens"
		if h.ProbesWithoutUsage > 0 {
			tok += fmt.Sprintf(" (%s/%s with usage)", groupDigits(h.ProbesWithUsage), groupDigits(h.TotalProbes))
		}
		segments = append(segments, tok)
	}
	if h.ProbesWithCost > 0 {
		cost := fmt.Sprintf("$%.4f est.", h.TotalCostUSD)
		if h.ProbesWithCost < h.TotalProbes {
			cost += fmt.Sprintf(" (%s/%s with cost)", groupDigits(h.ProbesWithCost), groupDigits(h.TotalProbes))
		}
		segments = append(segments, cost)
	}
	return strings.Join(segments, "; ")
}

func printProbeHistory(w io.Writer, p *probeHistoryStatus) {
	if p == nil || p.TotalProbes <= 0 {
		return
	}
	fmt.Fprintf(w, "probe history: %s (since %s)\n", p.Text, p.Since.UTC().Format(time.DateOnly))
}
