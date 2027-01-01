package probe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

const (
	UsageSourceClaude = "claude_rate_limit_event"
	UsageSourceCodex  = "codex_rate_limits_read"
)

const (
	maxUsageWindows = 8
	maxUsageToken   = 64
)

type Usage struct {
	At       time.Time     `json:"at"`
	Source   string        `json:"source"`
	Identity string        `json:"identity"`
	Windows  []UsageWindow `json:"windows"`
}

func UsageIdentity(c config.Candidate) string {
	env := c.ProbeEnv()
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cli := c.ProbeCLI()
	if cli == "" {
		cli = c.Probe.Kind
	}
	parts := []string{c.Provider, c.Group, c.Probe.Kind, cli}
	for _, k := range keys {
		parts = append(parts, k, env[k])
	}
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (u *Usage) For(identity string) bool {
	return u.Available() && identity != "" && u.Identity == identity
}

type UsageWindow struct {
	Key      string     `json:"key"`
	Used     float64    `json:"used"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Status   string     `json:"status,omitempty"`
}

func (u *Usage) ForModel(model string) *Usage {
	if u == nil || u.Source != UsageSourceClaude {
		return u
	}
	filtered := *u
	filtered.Windows = nil
	for _, w := range u.Windows {
		if name := accounts.ClaudeWindowModel(w.Key); name == "" || accounts.ClaudeModelMatches(name, model) {
			filtered.Windows = append(filtered.Windows, w)
		}
	}
	return &filtered
}

func (u *Usage) Available() bool {
	return u != nil && !u.At.IsZero() && u.Identity != "" && len(u.Windows) > 0
}

func (u *Usage) UnmarshalJSON(b []byte) error {
	type plain Usage
	var p plain
	*u = Usage{}
	if json.Unmarshal(b, &p) != nil || p.At.IsZero() {
		return nil
	}
	source, ok := usageToken(p.Source)
	if !ok {
		return nil
	}
	identity, ok := usageToken(p.Identity)
	if !ok {
		return nil
	}
	windows := boundWindows(p.Windows)
	if len(windows) == 0 {
		return nil
	}
	*u = Usage{At: p.At.UTC(), Source: source, Identity: identity, Windows: windows}
	return nil
}

func newUsage(at time.Time, source, identity string, windows []UsageWindow) *Usage {
	windows = boundWindows(windows)
	if len(windows) == 0 || identity == "" {
		return nil
	}
	return &Usage{At: at.UTC(), Source: source, Identity: identity, Windows: windows}
}

func boundWindows(in []UsageWindow) []UsageWindow {
	byKey := map[string]UsageWindow{}
	for _, w := range in {
		key, ok := usageToken(w.Key)
		if !ok || math.IsNaN(w.Used) || w.Used < 0 || w.Used > 1 {
			continue
		}
		out := UsageWindow{Key: key, Used: w.Used}
		if w.ResetsAt != nil && !w.ResetsAt.IsZero() {
			t := w.ResetsAt.UTC()
			out.ResetsAt = &t
		}
		if status, ok := usageToken(w.Status); ok {
			out.Status = status
		}
		byKey[key] = out
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > maxUsageWindows {
		keys = keys[:maxUsageWindows]
	}
	out := make([]UsageWindow, 0, len(keys))
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out
}

func usageToken(s string) (string, bool) {
	if s == "" || len(s) > maxUsageToken {
		return "", false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return "", false
		}
	}
	return s, true
}

func ClaudeUsage(stdout []byte) []UsageWindow {
	return boundWindows(usageWindows(runner.ClaudeUsageReadings(stdout)))
}

func usageWindows(in []runner.UsageReading) []UsageWindow {
	out := make([]UsageWindow, 0, len(in))
	for _, w := range in {
		out = append(out, UsageWindow{Key: w.Key, Used: w.Used, ResetsAt: w.ResetsAt, Status: w.Status})
	}
	return out
}

func CodexUsage(l runner.CodexLimits) []UsageWindow {
	var windows []UsageWindow
	for _, w := range l.Windows {
		if w.UsedPercent < 0 || w.UsedPercent > 100 {
			continue
		}
		window := UsageWindow{Key: w.Name, Used: float64(w.UsedPercent) / 100}
		if !w.ResetsAt.IsZero() {
			t := w.ResetsAt
			window.ResetsAt = &t
		}
		windows = append(windows, window)
	}
	return boundWindows(windows)
}

func UsageToken(s string) (string, bool) { return usageToken(s) }
