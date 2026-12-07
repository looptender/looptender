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

func (w LimitWindow) Kind() string {
	k := w.Key
	if k == "" {
		k = w.Reason
	}
	switch {
	case k == "":
		return ""
	case k == "five_hour":
		return "five_hour"
	case k == "seven_day":
		return "weekly"
	case strings.HasPrefix(k, "seven_day_"):
		return "weekly_model"
	}
	return "other"
}

func (w LimitWindow) Model() string {
	k := w.Key
	if k == "" {
		k = w.Reason
	}
	if m, ok := strings.CutPrefix(k, "seven_day_"); ok {
		return m
	}
	return ""
}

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
