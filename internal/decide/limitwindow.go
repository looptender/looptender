package decide

import (
	"regexp"
	"strings"
)

type LimitWindow struct {
	Key    string `json:"key,omitempty"`
	Label  string `json:"label,omitempty"`
	Reason string `json:"reason,omitempty"`
}

var (
	limitKey   = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	limitLabel = regexp.MustCompile(`^[A-Za-z0-9 ,.()'/-]{1,60}$`)
)

func CleanLimitWindow(key, label, reason string) LimitWindow {
	w := LimitWindow{}
	if limitKey.MatchString(key) {
		w.Key = key
	}
	if label = strings.TrimSpace(label); limitLabel.MatchString(label) {
		w.Label = label
	}
	if limitKey.MatchString(reason) {
		w.Reason = reason
	}
	return w
}

func (w LimitWindow) Known() bool { return w.Key != "" || w.Label != "" || w.Reason != "" }

var modelWindows = map[string]string{
	"seven_day_opus":   "opus",
	"seven_day_sonnet": "sonnet",
	"seven_day_fable":  "fable",
}

func KnownLimitFamily(name string) bool {
	for _, family := range modelWindows {
		if name == family {
			return true
		}
	}
	return false
}

var accountWindows = map[string]bool{"five_hour": true, "seven_day": true, "primary": true, "secondary": true}

func (w LimitWindow) listed() string {
	for _, k := range []string{w.Key, w.Reason} {
		if modelWindows[k] != "" || accountWindows[k] {
			return k
		}
	}
	return ""
}

func (w LimitWindow) Kind() string {
	k := w.listed()
	switch {
	case k == "five_hour":
		return "five_hour"
	case k == "seven_day":
		return "weekly"
	case modelWindows[k] != "":
		return "weekly_model"
	case w.Key == "" && w.Reason == "":
		return ""
	}
	return "other"
}

func (w LimitWindow) Model() string { return modelWindows[w.listed()] }

func (w LimitWindow) AllModels() bool { return accountWindows[w.listed()] }

func (w LimitWindow) Words() string {
	switch w.Kind() {
	case "five_hour":
		return "5-hour limit"
	case "weekly":
		return "weekly limit (all models)"
	case "weekly_model":
		return "weekly limit for " + w.Model()
	}
	if w.Label != "" {
		return w.Label
	}
	return "usage limit"
}
