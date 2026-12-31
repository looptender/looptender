package bb

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const maxProviderUsageOutput = 64 << 10

var errProviderUsageUnavailable = errors.New("usage_unavailable")

var usageProviders = map[string]string{"claude-code": "claude-code", "codex": "codex", "cursor": "acp-grok"}

func (a *Adapter) ProviderUsage(ctx context.Context, provider, model string) ([]decide.UsageWindow, error) {
	name := usageProviders[provider]
	if name == "" {
		return nil, errors.New("unsupported_provider")
	}
	if a.hostID == "" {
		return nil, errors.New("machine_unknown")
	}
	out, err := a.run(ctx, "", "settings", "usage", "--refresh", "--json", "--machine", a.hostID)
	if err != nil || len(out) > maxProviderUsageOutput {
		return nil, errProviderUsageUnavailable
	}
	return parseProviderUsage(out, name, model)
}

func parseProviderUsage(out []byte, name, model string) ([]decide.UsageWindow, error) {
	var body map[string]json.RawMessage
	var usage struct {
		Windows []struct {
			Label       string    `json:"label"`
			Model       string    `json:"model"`
			UsedPercent *float64  `json:"usedPercent"`
			ResetsAt    time.Time `json:"resetsAt"`
		} `json:"windows"`
	}
	if json.Unmarshal(out, &body) != nil || json.Unmarshal(body[name], &usage) != nil {
		return nil, errProviderUsageUnavailable
	}
	var windows []decide.UsageWindow
	for _, w := range usage.Windows {
		label := decide.CleanLimitWindow("", w.Label, "").Label
		if label == "" || w.UsedPercent == nil || math.IsNaN(*w.UsedPercent) || *w.UsedPercent < 0 || *w.UsedPercent > 100 || w.ResetsAt.IsZero() {
			continue
		}
		applies, all := decide.WindowCovers(label, model)
		if w.Model != "" {
			applies, all = decide.WindowCovers(w.Model, model)
		}
		if !applies {
			continue
		}
		windows = append(windows, decide.UsageWindow{Name: label, AllModels: all, UsedPercent: *w.UsedPercent, ResetsAt: w.ResetsAt.UTC()})
	}
	if len(windows) == 0 {
		return nil, errors.New("no_windows")
	}
	return windows, nil
}
