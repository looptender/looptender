package limits

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/router/route"
)

const claudePrefix = "anthropic-ratelimit-unified-"

var claudeWindows = map[string]string{"5h": "five_hour", "7d": "seven_day"}

type Reading struct {
	Windows []route.Window
	Status  string
	Reset   time.Time
}

const (
	resetPast   = 24 * time.Hour
	resetAhead  = 35 * 24 * time.Hour
	fractionMax = 2
)

func For(provider string, headers map[string]string, now time.Time) Reading {
	if provider == "codex" {
		return Codex(headers, now)
	}
	return Claude(headers, now)
}

func Claude(headers map[string]string, now time.Time) Reading {
	r := Reading{Reset: seconds(headers[claudePrefix+"reset"], now)}
	switch status := headers[claudePrefix+"status"]; status {
	case "allowed", "allowed_warning", "rejected":
		r.Status = status
	}
	for short, name := range claudeWindows {
		used, ok := fraction(headers[claudePrefix+short+"-utilization"])
		if !ok {
			continue
		}
		r.Windows = append(r.Windows, route.Window{Name: name, UsedPercent: used * 100, ResetsAt: seconds(headers[claudePrefix+short+"-reset"], now), At: now})
	}
	sort.Slice(r.Windows, func(i, j int) bool { return r.Windows[i].Name < r.Windows[j].Name })
	return r
}

func fraction(v string) (float64, bool) {
	if v == "" || len(v) > 12 || strings.Trim(v, "0123456789.") != "" || strings.Count(v, ".") > 1 || v == "." {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || f > fractionMax {
		return 0, false
	}
	return f, true
}

func seconds(v string, now time.Time) time.Time {
	if v == "" || len(v) > 11 || strings.Trim(v, "0123456789") != "" {
		return time.Time{}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}
	}
	t := time.Unix(n, 0).UTC()
	if t.Before(now.Add(-resetPast)) || t.After(now.Add(resetAhead)) {
		return time.Time{}
	}
	return t
}

const codexPrefix = "x-codex-"

var codexWindows = map[string]string{"300": "five_hour", "10080": "seven_day"}

func Codex(headers map[string]string, now time.Time) Reading {
	var r Reading
	for _, slot := range []string{"primary", "secondary"} {
		used, ok := percent(headers[codexPrefix+slot+"-used-percent"])
		name, known := codexWindows[headers[codexPrefix+slot+"-window-minutes"]]
		if !ok || !known {
			continue
		}
		r.Windows = append(r.Windows, route.Window{Name: name, UsedPercent: used, ResetsAt: seconds(headers[codexPrefix+slot+"-reset-at"], now), At: now})
	}
	sort.Slice(r.Windows, func(i, j int) bool { return r.Windows[i].Name < r.Windows[j].Name })
	if len(r.Windows) == 2 && r.Windows[0].Name == r.Windows[1].Name {
		return Reading{}
	}
	return r
}

func percent(v string) (float64, bool) {
	if v == "" || len(v) > 12 || strings.Trim(v, "0123456789.") != "" || strings.Count(v, ".") > 1 || v == "." {
		return 0, false
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < 0 || n > 100*fractionMax {
		return 0, false
	}
	return n, true
}
