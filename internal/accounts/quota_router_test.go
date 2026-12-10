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
		{"newer than the poll", poll, RouterReading{ReadAt: now.Add(-time.Minute), Windows: both}, true, false},
		{"older than the poll", poll, RouterReading{ReadAt: polled.Add(-time.Second), Windows: both}, false, false},
		{"as old as the poll", poll, RouterReading{ReadAt: polled, Windows: both}, false, false},
		{"from the future", poll, RouterReading{ReadAt: now.Add(time.Minute), Windows: both}, false, false},
		{"no known window", poll, RouterReading{ReadAt: now, Windows: []RouterWindow{{Name: "model_week", UsedPercent: 1}}}, false, false},
		{"unreadable figure", poll, RouterReading{ReadAt: now, Windows: []RouterWindow{{Name: "five_hour", UsedPercent: math.NaN()}}}, false, false},
		{"poll had a window the headers lack", opus, RouterReading{ReadAt: now, Windows: both}, true, true},
		{"never read", QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}, RouterReading{ReadAt: now, Windows: both}, true, false},
		{"last read timed out", QuotaView{State: "unavailable", Reason: "timeout", Freshness: "unavailable", Windows: []QuotaWindow{}}, RouterReading{ReadAt: now, Windows: both}, true, false},
		{"selection needs review", QuotaView{State: "unavailable", Reason: "selection_review_required", Freshness: "unavailable", Windows: []QuotaWindow{}}, RouterReading{ReadAt: now, Windows: both}, false, false},
		{"context changed", QuotaView{State: "unavailable", Reason: "context_changed", Freshness: "unavailable", Windows: []QuotaWindow{}}, RouterReading{ReadAt: now, Windows: both}, false, false},
		{"unbound", QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}, unbound: true}, RouterReading{ReadAt: now, Windows: both}, false, false},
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
	old, _ := overlayRouterReading(QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []QuotaWindow{}}, RouterReading{ReadAt: now.Add(-time.Hour), Windows: both}, now)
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
	r := RouterReading{ReadAt: now, Windows: []RouterWindow{{Name: "five_hour", UsedPercent: 1}}}
	OverlayRouterReadings(views, catalog, map[string]RouterReading{"claude-entry": r, "codex-entry": r, "missing": r}, now)
	if views["claude-entry"].Source != RouterQuotaSource || views["codex-entry"].Source != "" || len(views) != 2 {
		t.Fatalf("%+v", views)
	}
}
