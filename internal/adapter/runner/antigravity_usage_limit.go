package runner

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	antigravityUsageReadingName = "acp-usage-reading.json"
	AntigravityUsageFresh       = 10 * time.Minute
)

type AntigravityUsageReading struct {
	ReadAt time.Time
	Read   bool
	Family string
	Spent  bool
	Resets time.Time
	Window string
}

type AntigravityUsageVerdict struct {
	Limited bool
	Resets  time.Time
	Window  string
}

func AntigravityUsageLimit(r AntigravityUsageReading, family string, now time.Time, fresh time.Duration) AntigravityUsageVerdict {
	switch {
	case family == "" || !r.Read || r.Family != family:
	case r.ReadAt.After(now) || now.Sub(r.ReadAt) > fresh:
	case !r.Spent || !r.Resets.After(now):
	case r.Window != "five_hour" && r.Window != "seven_day":
	default:
		return AntigravityUsageVerdict{Limited: true, Resets: r.Resets, Window: r.Window}
	}
	return AntigravityUsageVerdict{}
}

func AntigravityLimitObservation(obs decide.Observation, v AntigravityUsageVerdict, family string) decide.Observation {
	return antigravityLimit(obs, v, family, false)
}

func AntigravityLimitAfterFailure(obs decide.Observation, v AntigravityUsageVerdict, family string) decide.Observation {
	return antigravityLimit(obs, v, family, true)
}

func antigravityLimit(obs decide.Observation, v AntigravityUsageVerdict, family string, afterFailure bool) decide.Observation {
	idle := obs.State == decide.Idle && obs.ErrorClass == decide.ErrNone
	failed := afterFailure && obs.State == decide.Error && obs.ErrorClass == decide.ErrUnknown && !obs.DeferredInteraction && !obs.AwaitingInput
	if !v.Limited || (!idle && !failed) {
		return obs
	}
	label := map[string]string{"gemini": "Gemini", "3p": "Claude and GPT"}[family]
	words := map[string]string{"five_hour": " 5-hour limit", "seven_day": " weekly limit"}[v.Window]
	obs.State, obs.ErrorClass = decide.Error, decide.ErrRateLimit
	obs.ResetsAt, obs.LimitWindow = v.Resets, decide.CleanLimitWindow(v.Window, label+words, "")
	obs.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_usage", Code: "usage_limit_reached"})
	return obs
}

func (a *Antigravity) usageLimit(ctx context.Context, obs decide.Observation) decide.Observation {
	if obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		return obs
	}
	return a.readUsageLimit(ctx, obs, AntigravityLimitObservation)
}

func (a *Antigravity) usageLimitAfter(ctx context.Context, obs decide.Observation) decide.Observation {
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.DeferredInteraction || obs.AwaitingInput || obs.Evidence.Code == "model_not_allowed" {
		return obs
	}
	return a.readUsageLimit(ctx, obs, AntigravityLimitAfterFailure)
}

func (a *Antigravity) readUsageLimit(ctx context.Context, obs decide.Observation, apply func(decide.Observation, AntigravityUsageVerdict, string) decide.Observation) decide.Observation {
	family := config.AntigravityModelFamily(a.cfg.Model)
	if family == "" || a.cfg.ReadUsage == nil {
		return obs
	}
	now := time.Now()
	r, ok := a.dir.antigravityUsageReading()
	if !ok || r.Family != family || r.ReadAt.After(now) || now.Sub(r.ReadAt) > AntigravityUsageFresh {
		r = AntigravityUsageReading{ReadAt: now, Family: family}
		if buckets, err := a.cfg.ReadUsage(ctx); err == nil {
			room := AntigravityFamilyLimit(buckets, family, time.Now())
			r.Read, r.Spent, r.Resets, r.Window = true, room.Spent, room.Resets, room.Window.Key
		}
		if err := a.dir.saveAntigravityUsageReading(r); err != nil {
			return obs
		}
	}
	return apply(obs, AntigravityUsageLimit(r, family, time.Now(), AntigravityUsageFresh), family)
}

func (d Dir) saveAntigravityUsageReading(r AntigravityUsageReading) error {
	var resets int64
	if !r.Resets.IsZero() {
		resets = r.Resets.UnixMilli()
	}
	b, err := json.Marshal(struct {
		Version    int    `json:"version"`
		ReadAtMs   int64  `json:"readAtMs"`
		Read       bool   `json:"read"`
		Family     string `json:"family"`
		Spent      bool   `json:"spent"`
		ResetsAtMs int64  `json:"resetsAtMs"`
		Window     string `json:"window"`
	}{1, r.ReadAt.UnixMilli(), r.Read, r.Family, r.Spent, resets, r.Window})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(string(d), ".acp-usage-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), d.path(antigravityUsageReadingName))
}

func (d Dir) antigravityUsageReading() (AntigravityUsageReading, bool) {
	fields, err := d.readAntigravityObject(antigravityUsageReadingName, 7)
	if err != nil || fields == nil {
		return AntigravityUsageReading{}, false
	}
	var r AntigravityUsageReading
	var readAt, resets int64
	if !acpInt(fields, "readAtMs", &readAt) || readAt <= 0 || !acpFlag(fields, "read", &r.Read) ||
		!acpString(fields, "family", &r.Family) || (r.Family != "gemini" && r.Family != "3p") ||
		!acpFlag(fields, "spent", &r.Spent) || !acpInt(fields, "resetsAtMs", &resets) || resets < 0 ||
		!acpString(fields, "window", &r.Window) || (r.Window != "" && r.Window != "five_hour" && r.Window != "seven_day") ||
		(r.Spent && (!r.Read || resets == 0 || r.Window == "")) {
		return AntigravityUsageReading{}, false
	}
	r.ReadAt = time.UnixMilli(readAt)
	if resets > 0 {
		r.Resets = time.UnixMilli(resets)
	}
	return r, true
}
