package decide

import "testing"

func TestLimitWindowWords(t *testing.T) {
	for _, c := range []struct {
		key, label, reason, kind, model, words string
	}{
		{"five_hour", "Session limit", "five_hour", "five_hour", "", "5-hour limit"},
		{"seven_day", "Weekly limit", "seven_day", "weekly", "", "weekly limit (all models)"},
		{"seven_day_opus", "Weekly limit (Opus)", "", "weekly_model", "opus", "weekly limit for opus"},
		{"", "", "seven_day", "weekly", "", "weekly limit (all models)"},
		{"seven_day_fable", "", "", "weekly_model", "fable", "weekly limit for fable"},
		{"seven_day_sonnet", "", "", "weekly_model", "sonnet", "weekly limit for sonnet"},
		{"seven_day_overage_included", "Weekly included overage", "seven_day_overage_included", "other", "", "Weekly included overage"},
		{"seven_day_example_plan", "", "", "other", "", "usage limit"},
		{"seven_day_oauth_apps", "", "", "other", "", "usage limit"},
		{"seven_day_example_plan", "Example plan", "five_hour", "five_hour", "", "5-hour limit"},
		{"example_monthly", "Monthly requests", "", "other", "", "Monthly requests"},
		{"overage", "Extra usage", "", "other", "", "Extra usage"},
		{"", "", "", "", "", "usage limit"},
	} {
		w := CleanLimitWindow(c.key, c.label, c.reason)
		if w.Kind() != c.kind || w.Model() != c.model || w.Words() != c.words {
			t.Errorf("%+v: kind %q model %q words %q", c, w.Kind(), w.Model(), w.Words())
		}
	}
	if w := CleanLimitWindow("Seven Day!", "see https://example.com/x", "a b"); w.Known() {
		t.Errorf("kept %+v", w)
	}
}

func TestLimitWindowAllModels(t *testing.T) {
	for _, c := range []struct {
		key, reason string
		all         bool
	}{
		{"five_hour", "", true}, {"seven_day", "", true}, {"primary", "", true}, {"secondary", "rate_limit_reached", true}, {"seven_day_example_plan", "seven_day", true},
		{"seven_day_opus", "", false}, {"seven_day_overage_included", "seven_day_overage_included", false}, {"example_monthly", "", false}, {"", "", false},
	} {
		if got := CleanLimitWindow(c.key, "", c.reason).AllModels(); got != c.all {
			t.Errorf("%q %q: %v", c.key, c.reason, got)
		}
	}
}
