package accounts

import (
	"math"
	"time"
)

const RouterQuotaSource = "router:response_headers"

type RouterReading struct {
	ReadAt  time.Time
	Windows []RouterWindow
}

type RouterWindow struct {
	Name        string
	UsedPercent float64
	ResetsAt    time.Time
	At          time.Time
}

var routerQuotaWindows = []struct {
	key     string
	minutes int64
}{{"five_hour", 300}, {"seven_day", 10080}}

func OverlayRouterReadings(views map[string]QuotaView, catalog File, readings map[string]RouterReading, now time.Time) {
	for _, e := range catalog.Entries {
		r, ok := readings[e.ID]
		if !ok || e.Provider != "claude-code" {
			continue
		}
		if v, ok := views[e.ID]; ok {
			if next, ok := overlayRouterReading(v, r, now); ok {
				views[e.ID] = next
			}
		}
	}
}

func overlayRouterReading(v QuotaView, r RouterReading, now time.Time) (QuotaView, bool) {
	if v.unbound || (v.FailedRefreshReason != "" && !routerOverlayAfter(v.FailedRefreshReason)) {
		return v, false
	}
	var polledAt *time.Time
	switch {
	case v.State == "reported":
		polledAt = v.RetrievedAt
		if polledAt == nil {
			polledAt = v.ObservedAt
		}
	case v.Reason == "not_checked" || routerOverlayAfter(v.Reason):
	default:
		return v, false
	}
	byName := map[string]RouterWindow{}
	for _, w := range r.Windows {
		if _, dup := byName[w.Name]; !dup {
			byName[w.Name] = w
		}
	}
	d := &QuotaDetails{Buckets: []QuotaBucket{}}
	seen := map[string]bool{}
	var oldest time.Time
	for _, k := range routerQuotaWindows {
		w, ok := byName[k.key]
		if !ok || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) || w.UsedPercent < 0 || !quotaTime(w.At) || w.At.After(now) || (polledAt != nil && !w.At.After(*polledAt)) {
			continue
		}
		if oldest.IsZero() || w.At.Before(oldest) {
			oldest = w.At
		}
		used := math.Min(w.UsedPercent, 100)
		minutes := k.minutes
		var reset *time.Time
		if quotaTime(w.ResetsAt) {
			t := w.ResetsAt.UTC()
			reset = &t
		}
		seen[k.key] = true
		d.Buckets = append(d.Buckets, QuotaBucket{Key: k.key, Windows: []QuotaMeter{{Name: "primary", UsedPercent: used, DurationMinutes: &minutes, ResetsAt: reset}}})
	}
	if len(d.Buckets) == 0 {
		return v, false
	}
	if v.Details != nil {
		for _, b := range v.Details.Buckets {
			if !seen[b.Key] && len(b.Windows) > 0 {
				d.Partial = true
			}
		}
	}
	at := oldest.UTC()
	age := int64(now.Sub(at) / time.Second)
	polled := v.Polled()
	out := QuotaView{State: "reported", Source: RouterQuotaSource, ObservedAt: &at, AgeSeconds: &age, Freshness: "fresh", Windows: []QuotaWindow{}, Details: d, FailedRefreshAt: v.FailedRefreshAt, FailedRefreshReason: v.FailedRefreshReason, polled: &polled}
	if age > 1800 {
		out.Freshness = "stale"
	}
	summary := SummarizeQuota(out, now)
	out.Summary = &summary
	return out, true
}

func routerOverlayAfter(reason string) bool {
	return reason == "timeout" || reason == "cancelled" || reason == "status_unavailable"
}
