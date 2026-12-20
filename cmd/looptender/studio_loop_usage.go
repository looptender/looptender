package main

import (
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/textfile"
)

type studioLoopUsage struct {
	Period   string `json:"period"`
	Silent   string `json:"silent"`
	Withheld string `json:"withheld"`
	Sent     string `json:"sent"`
	Context  string `json:"context"`
	History  string `json:"history"`
}

func studioLoopUsageOf(cfg *config.Config, now time.Time) studioLoopUsage {
	now = now.UTC()
	from := now.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays)
	out := studioLoopUsage{
		Period: from.Format(time.DateOnly) + " – " + now.Format(time.DateOnly) + " UTC",
		Silent: "Unavailable", Withheld: "Unavailable", Sent: "Unavailable",
		Context: "Unavailable", History: "Check history unavailable.",
	}
	if cfg == nil || cfg.Loop.StateDir == "" {
		return out
	}
	dir := cfg.Loop.StateDir
	var st state.File
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, state.FileName), 1<<20)
	if err == nil && json.Unmarshal(raw, &st) == nil && st.Context != nil {
		target := st.Target()
		isBB := cfg.Loop.Agent.BB != nil
		if target != state.Primary {
			candidate, ok := supervise.DiagnosticRoutes(cfg, st).Find(target)
			isBB = ok && candidate.Agent.BB != nil
		}
		ctx := describeContext(st.Context, target, isBB, now)
		if ctx.Availability == "recorded" && *ctx.UsedTokens >= 0 {
			out.Context = savingsContextOf(ctx).Text
		}
	}

	journal, err := incident.LoadRecorded(dir)
	if err != nil {
		return out
	}
	var rollup *state.ActivityRollup
	if journal.Dropped > 0 || journal.Collapsed > 0 {
		rollup, _ = state.LoadRecordedActivityRollup(dir)
	}
	history := savingsHistory{Availability: "recorded"}
	withheld, silent, sends, _, _, _, counts := savingsTallyWithRollup(journal, rollup, from, now, &history)
	format := func(total *int) string {
		if total == nil || *total < 0 {
			return "Unavailable"
		}
		return dockUsageAtLeast(counts.Partial, true) + groupDigits(int64(*total))
	}
	out.Silent = format(savingsCountsOf(silent, counts, "").Total)
	out.Withheld = format(savingsCountsOf(withheld, counts, "").Total)
	out.Sent = format(savingsSendsOf(sends, counts).Total)
	out.History = ""
	if history.Partial {
		out.History = "Some check history is missing."
	}
	return out
}
