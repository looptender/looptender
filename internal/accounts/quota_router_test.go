package accounts

import (
	"math"
	"testing"
	"time"
)

func TestOverlayRouterReading(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	polled := now.Add(-10 * time.Minute)
	reset := now.Add(2 * time.Hour)
	five, week := int64(300), int64(10080)
	poll := QuotaView{State: "reported", Source: ClaudeQuotaSource, Freshness: "provider_unknown", RetrievedAt: &polled, Windows: []QuotaWindow{}, Details: &QuotaDetails{Buckets: []QuotaBucket{
		{Key: "five_hour", Windows: []QuotaMeter{{Name: "primary", UsedPercent: 10, DurationMinutes: &five, ResetsAt: &reset}}},
		{Key: "seven_day", Windows: []QuotaMeter{{Name: "primary", UsedPercent: 30, DurationMinutes: &week}}},
	}}}
	opus := poll
	opus.Details = &QuotaDetails{Buckets: append(append([]QuotaBucket{}, poll.Details.Buckets...), QuotaBucket{Key: "seven_day_opus", Windows: []QuotaMeter{{Name: "primary", UsedPercent: 5, DurationMinutes: &week}}})}
	both := []RouterWindow{{Name: "five_hour", UsedPercent: 42, ResetsAt: reset}, {Name: "seven_day", UsedPercent: 250}}
	for _, c := range []struct {
		name    string
		view    QuotaView
		reading RouterReading
		applied bool
		partial bool
	}{
		{"newer than the poll", poll, reading(now.Add(-time.Minute), both), true, false},
		{"older than the poll", poll, reading(polled.Add(-time.Second), both), false, false},
		{"as old as the poll", poll, reading(polled, both), false, false},
		{"from the future", poll, reading(now.Add(time.Minute), both), false, false},
		{"no known window", poll, reading(now, []RouterWindow{{Name: "model_week", UsedPercent: 1}}), false, false},
		{"unreadable figure", poll, reading(now, []RouterWindow{{Name: "five_hour", UsedPercent: math.NaN()}}), false, false},
		{"poll had a window the headers lack", opus, reading(now, both), true, true},
		{"never read", QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), true, false},
		{"last read timed out", QuotaView{State: "unavailable", Reason: "timeout", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), true, false},
		{"last read cancelled", QuotaView{State: "unavailable", Reason: "cancelled", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), true, false},
		{"provider gave no status", QuotaView{State: "unavailable", Reason: "status_unavailable", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), true, false},
		{"program refused", QuotaView{State: "unavailable", Reason: "unverified_cli", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"isolation refused", QuotaView{State: "unavailable", Reason: "isolation_unavailable", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"reader unsupported", QuotaView{State: "unavailable", Reason: "unsupported", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"no subscription quota", QuotaView{State: "unavailable", Reason: "quota_unavailable", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"unknown bucket", QuotaView{State: "unavailable", Reason: "unknown_bucket", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"schema refused", QuotaView{State: "unavailable", Reason: "schema_unavailable", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"selection needs review", QuotaView{State: "unavailable", Reason: "selection_review_required", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"context changed", QuotaView{State: "unavailable", Reason: "context_changed", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now, both), false, false},
		{"unbound", QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}, unbound: true}, reading(now, both), false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := overlayRouterReading(c.view, c.reading, now)
			if ok != c.applied {
				t.Fatalf("applied=%v", ok)
			}
			if !ok {
				if got.Source != c.view.Source || got.State != c.view.State {
					t.Fatalf("changed a view it did not apply to: %+v", got)
				}
				return
			}
			if got.Source != RouterQuotaSource || got.ObservedAt == nil || !got.ObservedAt.Equal(c.reading.ReadAt) || got.RetrievedAt != nil || got.Freshness != "fresh" || got.Details.Partial != c.partial {
				t.Fatalf("view %+v", got)
			}
			if p := got.Polled(); p.Source != c.view.Source || p.State != c.view.State {
				t.Fatalf("the poll reading was not kept: %+v", p)
			}
			s := got.Summary
			if s == nil || s.State != "reported" || s.Source != RouterQuotaSource || s.Provenance == nil || !s.Provenance.RetrievedAt.Equal(c.reading.ReadAt) || len(s.Rows) < 2 || s.Rows[0].Name != "5-hour" || *s.Rows[0].UsedPercent != 42 || s.Rows[1].Name != "7-day" || *s.Rows[1].UsedPercent != 100 || s.Partial != c.partial {
				t.Fatalf("summary %+v", s)
			}
		})
	}
	refused := poll
	refused.FailedRefreshReason = "unverified_cli"
	refused.FailedRefreshAt = &now
	if _, ok := overlayRouterReading(refused, reading(now, both), now); ok {
		t.Fatal("a router reading hid a refused usage read")
	}
	refused.FailedRefreshReason = "timeout"
	if got, ok := overlayRouterReading(refused, reading(now, both), now); !ok || got.FailedRefreshReason != "timeout" {
		t.Fatal("a timed-out read after a success was not overlaid with its failure kept")
	}
	old, _ := overlayRouterReading(QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}, reading(now.Add(-time.Hour), both), now)
	if old.Freshness != "stale" || old.Summary.Freshness != "stale" {
		t.Fatalf("an hour-old reading is %q", old.Freshness)
	}
}

func TestOverlayRouterReadingsOnlyForClaudeEntries(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	catalog := File{Entries: []Entry{{ID: "claude-entry", Provider: "claude-code"}, {ID: "codex-entry", Provider: "codex"}}}
	views := map[string]QuotaView{}
	for _, e := range catalog.Entries {
		views[e.ID] = QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}
	}
	r := reading(now, []RouterWindow{{Name: "five_hour", UsedPercent: 1}})
	OverlayRouterReadings(views, catalog, map[string]RouterReading{"claude-entry": r, "codex-entry": r, "missing": r}, now)
	if views["claude-entry"].Source != RouterQuotaSource || views["codex-entry"].Source != "" || len(views) != 2 {
		t.Fatalf("%+v", views)
	}
}

func reading(at time.Time, windows []RouterWindow) RouterReading {
	out := RouterReading{ReadAt: at}
	for _, w := range windows {
		w.At = at
		out.Windows = append(out.Windows, w)
	}
	return out
}

func TestOverlayRouterReadingKeepsEachWindowsOwnTime(t *testing.T) {
	now := time.Date(2030, 1, 7, 13, 2, 0, 0, time.UTC)
	week := int64(10080)
	polled := now.Add(-32 * time.Minute)
	poll := QuotaView{State: "reported", Source: ClaudeQuotaSource, Freshness: "provider_unknown", RetrievedAt: &polled, Windows: []QuotaWindow{}, Details: &QuotaDetails{Buckets: []QuotaBucket{
		{Key: "seven_day", Windows: []QuotaMeter{{Name: "primary", UsedPercent: 30, DurationMinutes: &week}}},
	}}}
	mixed := RouterReading{ReadAt: now.Add(-2 * time.Minute), Windows: []RouterWindow{
		{Name: "five_hour", UsedPercent: 42, At: now.Add(-2 * time.Minute)},
		{Name: "seven_day", UsedPercent: 80, At: now.Add(-3 * time.Hour)},
	}}
	got, ok := overlayRouterReading(poll, mixed, now)
	if !ok || len(got.Details.Buckets) != 1 || got.Details.Buckets[0].Key != "five_hour" || !got.Details.Partial || !got.ObservedAt.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("an older router window replaced a newer poll of it, or the reading lost its partial mark: %+v", got.Details)
	}
	fresh, ok := overlayRouterReading(QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}, mixed, now)
	if !ok || len(fresh.Details.Buckets) != 2 || !fresh.ObservedAt.Equal(now.Add(-3*time.Hour)) || fresh.Freshness != "stale" {
		t.Fatalf("a three-hour-old window was stamped with the newest response time: %v %s", fresh.ObservedAt, fresh.Freshness)
	}
	if _, ok := overlayRouterReading(poll, RouterReading{ReadAt: now, Windows: []RouterWindow{{Name: "seven_day", UsedPercent: 80, At: now.Add(-time.Hour)}}}, now); ok {
		t.Fatal("a router window older than the poll was shown")
	}
	if _, ok := overlayRouterReading(poll, RouterReading{ReadAt: now, Windows: []RouterWindow{{Name: "five_hour", UsedPercent: 1}}}, now); ok {
		t.Fatal("a window with no time of its own was shown")
	}
}
