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

type studioUsageRow struct {
	Kind  string `json:"kind"`
	Count string `json:"count"`
}

type studioUsageBreakdown struct {
	Withheld []studioUsageRow `json:"withheld"`
	Sent     []studioUsageRow `json:"sent"`
}

type studioLoopUsage struct {
	Breakdown *studioUsageBreakdown `json:"breakdown,omitempty"`
	Days      []dockUsageDay        `json:"days,omitempty"`
	Period    string                `json:"period"`
	Silent    string                `json:"silent"`
	Withheld  string                `json:"withheld"`
	Sent      string                `json:"sent"`
	Context   string                `json:"context"`
	History   string                `json:"history"`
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
	var st struct {
		state.File
		Context *struct {
			state.ContextRecord
			Latest struct {
				state.ContextReading
				UsedTokens *int64 `json:"usedTokens"`
				Estimated  *bool  `json:"estimated"`
			} `json:"latest"`
			Days []studioContextDay `json:"days"`
		} `json:"context"`
	}
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, state.FileName), 1<<20)
	if err == nil && json.Unmarshal(raw, &st) == nil && st.Context != nil &&
		st.Context.Latest.UsedTokens != nil && st.Context.Latest.Estimated != nil {
		latest := st.Context.Latest
		record := &st.Context.ContextRecord
		record.Latest = latest.ContextReading
		record.Latest.UsedTokens = *latest.UsedTokens
		record.Latest.Estimated = *latest.Estimated
		target := st.Target()
		isBB := cfg.Loop.Agent.BB != nil
		if target != state.Primary {
			candidate, ok := supervise.DiagnosticRoutes(cfg, st.File).Find(target)
			isBB = ok && candidate.Agent.BB != nil
		}
		ctx := describeContext(record, target, isBB, now)
		if ctx.Availability == "recorded" && *ctx.UsedTokens >= 0 {
			out.Context = savingsContextOf(ctx).Text
			out.Days = studioContextDays(st.Context.Days, from)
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
	if counts.Reason == savingsRangeReason {
		out.History = savingsRangeText
		return out
	}
	format := func(total *int) string {
		if total == nil || *total < 0 {
			return "Unavailable"
		}
		return dockUsageAtLeast(counts.Partial, true) + groupDigits(int64(*total))
	}
	out.Silent = format(savingsCountsOf(silent, counts, "").Total)
	reasons := savingsCountsOf(withheld, counts, "")
	messages := savingsSendsOf(sends, counts)
	out.Withheld = format(reasons.Total)
	out.Sent = format(messages.Total)
	out.Breakdown = studioUsageBreakdownOf(reasons, messages)
	out.History = ""
	if history.Partial {
		out.History = "Some check history is missing."
	}
	return out
}

func studioUsageBreakdownOf(reasons savingsCounts, messages savingsSends) *studioUsageBreakdown {
	if reasons.Total == nil || messages.Total == nil || (*reasons.Total == 0 && *messages.Total == 0) {
		return nil
	}
	out := &studioUsageBreakdown{Withheld: []studioUsageRow{}, Sent: []studioUsageRow{}}
	other := *reasons.Total
	for _, r := range reasons.ByReason {
		if len(out.Withheld) == dockUsageMaxReasons || r.Count <= 0 {
			break
		}
		switch r.Reason {
		case "idle_unchanged", "idle", "child_busy", "child_input", "child_error", "child_unverified",
			"limit_wait", "limit_no_fallback", "network_down", "nudge_held", "retrying", "input":
			out.Withheld = append(out.Withheld, studioUsageRow{Kind: r.Reason, Count: groupDigits(int64(r.Count))})
			other -= r.Count
		}
	}
	if other > 0 {
		out.Withheld = append(out.Withheld, studioUsageRow{Kind: "other", Count: groupDigits(int64(other))})
	}
	for _, m := range messages.ByKind {
		out.Sent = append(out.Sent, studioUsageRow{Kind: m.Kind, Count: groupDigits(int64(m.Count))})
	}
	return out
}

type studioContextDay struct {
	Day          string `json:"day"`
	Lowest       *int64 `json:"lowest"`
	Highest      *int64 `json:"highest"`
	Last         *int64 `json:"last"`
	WindowTokens int64  `json:"windowTokens"`
	Count        int    `json:"count"`
	Estimated    *bool  `json:"estimated"`
}

func studioContextDays(days []studioContextDay, from time.Time) []dockUsageDay {
	var rows []dockUsageDay
	for i := range savingsDays {
		key := from.AddDate(0, 0, i).Format(time.DateOnly)
		var day studioContextDay
		matches := 0
		for _, d := range days {
			if d.Day == key {
				day = d
				matches++
			}
		}
		if matches != 1 || day.Count <= 0 || day.WindowTokens <= 0 {
			continue
		}
		if day.Lowest == nil || day.Highest == nil || day.Last == nil || day.Estimated == nil {
			continue
		}
		if *day.Lowest < 0 || *day.Last < *day.Lowest || *day.Last > *day.Highest {
			continue
		}
		rows = append(rows, dockUsageDayOf(state.ContextDay{
			Day: day.Day, Lowest: *day.Lowest, Highest: *day.Highest, Last: *day.Last,
			WindowTokens: day.WindowTokens, Count: day.Count, Estimated: *day.Estimated,
		}))
	}
	return rows
}
