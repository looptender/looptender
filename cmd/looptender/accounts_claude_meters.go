package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func claudeQuotaMeter(row map[string]json.RawMessage, field string) (accounts.QuotaMeter, bool) {
	var percent *float64
	var reset *time.Time
	if !accountClaudeCanonical(row, field, "resets_at") || json.Unmarshal(row[field], &percent) != nil || percent == nil || *percent < 0 || *percent > 100 {
		return accounts.QuotaMeter{}, false
	}
	if raw, ok := row["resets_at"]; ok && string(raw) != "null" {
		var t time.Time
		if json.Unmarshal(raw, &t) != nil || t.UTC().Year() < 2000 || t.UTC().Year() > 9999 {
			return accounts.QuotaMeter{}, false
		}
		t = t.UTC()
		reset = &t
	}
	return accounts.QuotaMeter{Name: "primary", UsedPercent: *percent, ResetsAt: reset}, true
}

func claudeScopedKey(row map[string]json.RawMessage) string {
	if !accountClaudeCanonical(row, "kind", "scope", "group") || string(row["group"]) != `"weekly"` {
		return ""
	}
	switch string(row["kind"]) {
	case `"weekly_all"`:
		if len(row["scope"]) == 0 || string(row["scope"]) == "null" {
			return "seven_day"
		}
	case `"weekly_scoped"`:
		scope, ok := accountClaudeObject(row["scope"])
		if !ok || !accountClaudeCanonical(scope, "model", "surface") {
			return ""
		}
		for k, v := range scope {
			if k != "model" && string(v) != "null" {
				return ""
			}
		}
		model, ok := accountClaudeObject(scope["model"])
		if !ok {
			return ""
		}
		return claudeDisplayKey(model)
	}
	return ""
}

func claudeDisplayKey(model map[string]json.RawMessage) string {
	var name string
	if !accountClaudeCanonical(model, "display_name") || json.Unmarshal(model["display_name"], &name) != nil {
		return ""
	}
	return accounts.ClaudeModelKey(name)
}

func claudeQuotaWindows(limits map[string]json.RawMessage) (*accounts.QuotaDetails, string) {
	d := &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{}}
	add := func(key string, w accounts.QuotaMeter, existingOnly bool) {
		model := accounts.ClaudeWindowModel(key)
		for i, b := range d.Buckets {
			if b.Key != key && (model == "" || !strings.EqualFold(model, accounts.ClaudeWindowModel(b.Key))) {
				continue
			}
			prior := b.Windows[0]
			if prior.UsedPercent != w.UsedPercent || (prior.ResetsAt == nil) != (w.ResetsAt == nil) || prior.ResetsAt != nil && !prior.ResetsAt.Equal(*w.ResetsAt) {
				d.Partial = true
			}
			if !existingOnly {
				d.Buckets[i].Key = key
			}
			return
		}
		if existingOnly || len(d.Buckets) >= accounts.MaxQuotaBuckets {
			d.Partial = true
			return
		}
		minutes := int64(10080)
		if key == "five_hour" {
			minutes = 300
		}
		w.DurationMinutes = &minutes
		d.Buckets = append(d.Buckets, accounts.QuotaBucket{Key: key, Windows: []accounts.QuotaMeter{w}})
	}
	legacy := []string{"five_hour", "seven_day", "seven_day_oauth_apps", "seven_day_opus", "seven_day_sonnet"}
	if !accountClaudeCanonical(limits, append(legacy, "limits", "model_scoped")...) {
		return nil, "schema_unavailable"
	}
	for _, key := range legacy {
		raw := limits[key]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		row, ok := accountClaudeObject(raw)
		w, valid := claudeQuotaMeter(row, "utilization")
		if !ok || !valid {
			d.Partial = true
			continue
		}
		add(key, w, false)
	}
	for _, list := range []string{"limits", "model_scoped"} {
		raw := limits[list]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			d.Partial = true
			continue
		}
		for _, item := range items {
			row, ok := accountClaudeObject(item)
			key, field := claudeScopedKey(row), "percent"
			if list == "model_scoped" {
				key, field = claudeDisplayKey(row), "utilization"
			}
			w, valid := claudeQuotaMeter(row, field)
			if !ok || !valid || key == "" {
				d.Partial = true
				continue
			}
			add(key, w, list == "model_scoped")
		}
	}
	if len(d.Buckets) == 0 {
		if d.Partial {
			return nil, "schema_unavailable"
		}
		return nil, "no_windows"
	}
	return d, ""
}
