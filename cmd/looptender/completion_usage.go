package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type completionUsageReporter struct {
	inner    report.Reporter
	stateDir string
}

func withCompletionUsage(inner report.Reporter, stateDir string) report.Reporter {
	if inner == nil || stateDir == "" {
		return inner
	}
	return completionUsageReporter{inner: inner, stateDir: stateDir}
}

func (r completionUsageReporter) Report(ctx context.Context, e report.Event) error {
	if e.Type == "complete" {
		e = enrichCompletionEventWithUsage(e, r.stateDir)
	}
	return r.inner.Report(ctx, e)
}

func (r completionUsageReporter) Dropped(e report.Event) error {
	if d, ok := r.inner.(report.Dropper); ok {
		return d.Dropped(e)
	}
	return nil
}

func hasRecordedUsageTurns(s state.UsageLedgerSums) bool {
	return s.TurnsWithTokens > 0 || s.TurnsWithoutTokens > 0 || s.TurnsWithCost > 0 || s.TurnsWithoutCost > 0
}

func completionUsageData(s state.UsageLedgerSums) map[string]any {
	usage := map[string]any{
		"totalTokens":           s.TotalTokens(),
		"inputTokens":           s.Input,
		"cachedInputTokens":     s.CachedInput,
		"cacheWriteInputTokens": s.CacheWriteInput,
		"outputTokens":          s.Output,
		"reasoningOutputTokens": s.ReasoningOutput,
		"turnsWithTokens":       s.TurnsWithTokens,
		"turnsWithoutTokens":    s.TurnsWithoutTokens,
		"turnsWithCost":         s.TurnsWithCost,
		"turnsWithoutCost":      s.TurnsWithoutCost,
		"partialCoverage":       s.TurnsWithoutTokens > 0 || s.TurnsWithoutCost > 0,
	}
	if s.TurnsWithCost > 0 {
		usage["costUsd"] = s.CostUSD
	}
	return usage
}

func completionUsageText(s state.UsageLedgerSums) string {
	var parts []string
	if s.TurnsWithTokens > 0 {
		parts = append(parts, groupDigits(s.TotalTokens())+" tokens (incl. cache)")
	} else {
		parts = append(parts, "no token counts reported")
	}
	if s.TurnsWithCost > 0 {
		parts = append(parts, fmt.Sprintf("runner-reported cost $%.4f", s.CostUSD))
	}
	if s.TurnsWithoutTokens > 0 || s.TurnsWithoutCost > 0 {
		parts = append(parts, "partial coverage")
	}
	return "usage: " + strings.Join(parts, "; ")
}

func loadCompletionUsage(stateDir string) (state.UsageLedgerSums, bool) {
	if stateDir == "" {
		return state.UsageLedgerSums{}, false
	}
	ledger, ok := state.LoadUsageLedger(stateDir)
	if !ok || ledger == nil || !hasRecordedUsageTurns(ledger.Totals) {
		return state.UsageLedgerSums{}, false
	}
	return ledger.Totals, true
}

func enrichCompletionEventWithUsage(e report.Event, stateDir string) report.Event {
	if e.Type != "complete" {
		return e
	}
	totals, ok := loadCompletionUsage(stateDir)
	if !ok {
		return e
	}
	data := make(map[string]any, len(e.Data)+1)
	for k, v := range e.Data {
		data[k] = v
	}
	data["usage"] = completionUsageData(totals)
	e.Data = data
	clause := completionUsageText(totals)
	if e.Text == "" {
		e.Text = clause
	} else {
		e.Text = e.Text + " " + clause
	}
	return e
}

func printCompletionUsage(w io.Writer, stateDir string) {
	totals, ok := loadCompletionUsage(stateDir)
	if !ok {
		return
	}
	fmt.Fprintln(w, completionUsageText(totals))
}
