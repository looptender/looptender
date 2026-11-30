package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestDescribeWakeCache(t *testing.T) {
	hour := int64(time.Hour)
	dur := func(d time.Duration) config.Duration { return config.Duration{Duration: d} }
	days := []state.WakeCacheDay{{Day: "2026-11-15", Warm: 3, Cold: 1}, {Day: "2026-11-16", Warm: 2, Cold: 4, Unknown: 2, FromTokens: 0}}
	spacing := func(max time.Duration) *config.IdleSpacing {
		return &config.IdleSpacing{First: dur(10 * time.Minute), Max: dur(max)}
	}
	const head = "idle wakes and the prompt cache: of 12 idle wake(s) counted on UTC days since 2026-11-15, 5 warm (inside 1h0m0s of the previous turn's end), 5 cold (past it), 2 unknown "
	for _, c := range []struct {
		name string
		file *state.WakeCache
		err  error
		p    config.Progress
		want string
		past bool
	}{
		{"no record: nothing shown", nil, nil, config.Progress{}, "", false},
		{"no wake counted: nothing shown", &state.WakeCache{LifetimeNs: hour, Days: []state.WakeCacheDay{}}, nil, config.Progress{}, "", false},
		{"a record that cannot be read", nil, errors.New("example"), config.Progress{},
			"idle wakes and the prompt cache: unavailable; the record (wake-cache.json) cannot be read or is not this build's; remove it and counting starts again\n", false},
		{"the default lifetime, spacing off", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{},
			head + "(labelled from turn times, an estimate; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved\n", false},
		{"a configured lifetime", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{PromptCacheLifetime: dur(time.Hour)},
			head + "(labelled from turn times, an estimate; lifetime: loop.progress.prompt_cache_lifetime); none was withheld or moved\n", false},
		{"spacing max under the lifetime: nothing more said", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{IdleSpacing: spacing(50 * time.Minute)},
			head + "(labelled from turn times, an estimate; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved\n", false},
		{"spacing max at the lifetime", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{IdleSpacing: spacing(time.Hour)},
			head + "(labelled from turn times, an estimate; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved; idle_spacing.max 1h0m0s is not under that lifetime, so its longest waits wake cold\n", true},
		{"spacing max past the lifetime", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{IdleSpacing: spacing(2 * time.Hour)},
			head + "(labelled from turn times, an estimate; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved; idle_spacing.max 2h0m0s is not under that lifetime, so its longest waits wake cold\n", true},
		{"the lifetime changed since these were counted", &state.WakeCache{LifetimeNs: hour, Days: days}, nil, config.Progress{PromptCacheLifetime: dur(5 * time.Minute)},
			head + "(labelled from turn times, an estimate; lifetime: the lifetime in force when these wakes were counted; the next idle wake starts a new record); none was withheld or moved\n", false},
		{"some labels from token counts", &state.WakeCache{LifetimeNs: hour, Days: []state.WakeCacheDay{{Day: "2026-11-15", Warm: 5, Cold: 5, Unknown: 2, FromTokens: 4}}}, nil, config.Progress{},
			head + "(4 labelled from token counts, the rest from turn times, an estimate; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved\n", false},
		{"every label from token counts", &state.WakeCache{LifetimeNs: hour, Days: []state.WakeCacheDay{{Day: "2026-11-15", Warm: 5, Cold: 5, Unknown: 2, FromTokens: 10}}}, nil, config.Progress{},
			head + "(labelled from token counts; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved\n", false},
		{"nothing could be labelled", &state.WakeCache{LifetimeNs: hour, Days: []state.WakeCacheDay{{Day: "2026-11-15", Unknown: 3}}}, nil, config.Progress{},
			"idle wakes and the prompt cache: of 3 idle wake(s) counted on UTC days since 2026-11-15, 0 warm (inside 1h0m0s of the previous turn's end), 0 cold (past it), 3 unknown (no turn end time or token count was on record for them; lifetime: default; an assumption, not a provider guarantee); none was withheld or moved\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := describeWakeCache(c.file, c.err, c.p)
			var b strings.Builder
			printWakeCache(&b, s)
			if b.String() != c.want {
				t.Fatalf("line %q", b.String())
			}
			if (s == nil) != (c.want == "") {
				t.Fatalf("status %+v", s)
			}
			if s != nil && c.err != nil && (s.Availability != "unavailable" || s.Reason != "record_unreadable" || s.Warm != nil || s.SpacingPastLifetime) {
				t.Fatalf("status %+v", s)
			}
			if s != nil && c.err == nil && (s.Availability != "recorded" || s.SpacingPastLifetime != c.past || (c.past && s.SpacingMax == "")) {
				t.Fatalf("status %+v", s)
			}
		})
	}
}
