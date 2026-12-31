package nativelane

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
)

func turnLimit(st runner.Status, adapter, session string) *Limit {
	if st.Phase != runner.Finished || st.Incomplete || st.Record.Abandoned || !st.ExitCodeKnown || st.Record.StartedAt.IsZero() || !sessionIDPattern.MatchString(session) {
		return nil
	}
	limit := &Limit{Turn: st.Record.StartedAt.UTC()}
	switch adapter {
	case "claude":
		result, ok := runner.ParseClaudeResult(st.Stdout)
		if !ok || result.SessionID != session || result.Class() != decide.ErrRateLimit {
			return nil
		}
		for _, line := range bytes.Split(st.Stdout, []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var event struct {
				Type string `json:"type"`
				Info struct {
					Key     string `json:"rateLimitType"`
					Status  string `json:"status"`
					Windows map[string]struct {
						Status string `json:"status"`
					} `json:"unifiedWindows"`
				} `json:"rate_limit_info"`
			}
			if json.Unmarshal(line, &event) != nil {
				return nil
			}
			if event.Type != "rate_limit_event" {
				continue
			}
			if event.Info.Status == "rejected" {
				limit.block(event.Info.Key)
			}
			for key, w := range event.Info.Windows {
				if w.Status == "rejected" {
					limit.block(key)
				}
			}
		}
	case "codex":
		events := runner.ParseCodexEvents(st.Stdout)
		if events.ThreadID != session || !events.Failed || events.Completed || events.Class != decide.ErrRateLimit {
			return nil
		}
		failed := false
		for _, line := range bytes.Split(st.Stdout, []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var event struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &event) != nil {
				return nil
			}
			switch event.Type {
			case "turn.failed", "error":
				if failed || runner.ParseCodexEvents(line).Class != decide.ErrRateLimit {
					return nil
				}
				failed = event.Type == "turn.failed"
			case "turn.started":
				if failed {
					return nil
				}
			}
		}
		if !failed {
			return nil
		}
	default:
		return nil
	}
	return limit
}

func (l *Limit) block(key string) {
	w := decide.LimitWindow{Key: strings.TrimSpace(key)}
	l.AllModels = l.AllModels || w.AllModels()
	if family := w.Model(); family != "" && !slices.Contains(l.Families, family) {
		l.Families = append(l.Families, family)
		slices.Sort(l.Families)
	}
}

func validFamilies(names []string) bool {
	for i, name := range names {
		if !decide.KnownLimitFamily(name) || i > 0 && names[i-1] >= name {
			return false
		}
	}
	return true
}

func WindowLimit(w decide.LimitWindow) Limit {
	l := Limit{AllModels: w.AllModels()}
	if family := w.Model(); family != "" {
		l.Families = []string{family}
	}
	return l
}

func (l Limit) Covers(model string) bool {
	model = strings.ToLower(model)
	return l.AllModels || slices.ContainsFunc(l.Families, func(name string) bool { return strings.Contains(model, name) })
}

func (l Lane) freshTurn(at time.Time) bool {
	return !at.IsZero() && !at.Before(l.lastStart()) && (len(l.Moves) == 0 || at.After(l.Moves[len(l.Moves)-1].Turn))
}
