package runner

import (
	"context"
	"encoding/json"
	"os"
	"sync"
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
	ReadAt  time.Time
	Read    bool
	Family  string
	Spent   bool
	Resets  time.Time
	Window  string
	Binding string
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
	if !v.Limited || obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		return obs
	}
	label := map[string]string{"gemini": "Gemini", "3p": "Claude and GPT"}[family]
	words := map[string]string{"five_hour": " 5-hour limit", "seven_day": " weekly limit"}[v.Window]
	obs.State, obs.ErrorClass, obs.IdleUsageLimit = decide.Error, decide.ErrRateLimit, true
	obs.ResetsAt, obs.LimitWindow = v.Resets, decide.CleanLimitWindow(v.Window, label+words, "")
	obs.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_usage", Code: "usage_limit_reached"})
	return obs
}

func (a *Antigravity) usageLimit(ctx context.Context, obs decide.Observation) decide.Observation {
	family := config.AntigravityModelFamily(a.cfg.Model)
	if family == "" || a.cfg.ReadUsage == nil || obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		return obs
	}
	now := time.Now()
	binding := ""
	if a.cfg.UsageBinding != nil {
		binding = a.cfg.UsageBinding()
	}
	usable := func(r AntigravityUsageReading) bool {
		return r.Family == family && r.Binding == binding && !r.ReadAt.After(now) && now.Sub(r.ReadAt) <= AntigravityUsageFresh
	}
	fresh := func(at time.Time) bool { return !at.After(now) && now.Sub(at) <= AntigravityUsageFresh }
	r, ok := a.dir.antigravityUsageReading()
	ok = ok && usable(r)
	if held, kept := unsavedAntigravityReading(a.dir); kept && usable(held) && (!ok || held.ReadAt.After(r.ReadAt)) {
		r, ok = held, true
	}
	if a.cfg.PolledUsage != nil {
		if at, buckets, polled := a.cfg.PolledUsage(); polled && fresh(at) && (!ok || at.After(r.ReadAt)) {
			r, ok = antigravityReadingFrom(at, family, binding, buckets), true
			a.dir.keepAntigravityUsageReading(r)
		}
	}
	if !ok {
		r = AntigravityUsageReading{ReadAt: now, Family: family, Binding: binding}
		if buckets, err := a.cfg.ReadUsage(ctx); err == nil {
			r = antigravityReadingFrom(now, family, binding, buckets)
		}
		a.dir.keepAntigravityUsageReading(r)
	}
	return AntigravityLimitObservation(obs, AntigravityUsageLimit(r, family, time.Now(), AntigravityUsageFresh), family)
}

var unsavedAntigravityReadings = struct {
	sync.Mutex
	m map[Dir]AntigravityUsageReading
}{m: map[Dir]AntigravityUsageReading{}}

func unsavedAntigravityReading(d Dir) (AntigravityUsageReading, bool) {
	unsavedAntigravityReadings.Lock()
	defer unsavedAntigravityReadings.Unlock()
	r, ok := unsavedAntigravityReadings.m[d]
	return r, ok
}

func (d Dir) keepAntigravityUsageReading(r AntigravityUsageReading) {
	err := d.saveAntigravityUsageReading(r)
	unsavedAntigravityReadings.Lock()
	defer unsavedAntigravityReadings.Unlock()
	if err != nil {
		unsavedAntigravityReadings.m[d] = r
	} else {
		delete(unsavedAntigravityReadings.m, d)
	}
}

func antigravityReadingFrom(at time.Time, family, binding string, buckets []AntigravityUsageBucket) AntigravityUsageReading {
	room := AntigravityFamilyLimit(buckets, family, time.Now())
	return AntigravityUsageReading{ReadAt: at, Read: true, Family: family, Spent: room.Spent, Resets: room.Resets, Window: room.Window.Key, Binding: binding}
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
		Binding    string `json:"binding"`
	}{1, r.ReadAt.UnixMilli(), r.Read, r.Family, r.Spent, resets, r.Window, r.Binding})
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
	fields, err := d.readAntigravityObject(antigravityUsageReadingName, 8)
	if err != nil || fields == nil {
		return AntigravityUsageReading{}, false
	}
	var r AntigravityUsageReading
	var readAt, resets int64
	if !acpInt(fields, "readAtMs", &readAt) || readAt <= 0 || !acpFlag(fields, "read", &r.Read) ||
		!acpString(fields, "family", &r.Family) || (r.Family != "gemini" && r.Family != "3p") ||
		!acpFlag(fields, "spent", &r.Spent) || !acpInt(fields, "resetsAtMs", &resets) || resets < 0 ||
		!acpString(fields, "window", &r.Window) || (r.Window != "" && r.Window != "five_hour" && r.Window != "seven_day") ||
		!acpString(fields, "binding", &r.Binding) || !antigravityUsageBinding(r.Binding) ||
		(r.Spent && (!r.Read || resets == 0 || r.Window == "")) {
		return AntigravityUsageReading{}, false
	}
	r.ReadAt = time.UnixMilli(readAt)
	if resets > 0 {
		r.Resets = time.UnixMilli(resets)
	}
	return r, true
}

func antigravityUsageBinding(b string) bool {
	if b == "" {
		return true
	}
	if len(b) != 64 {
		return false
	}
	for _, c := range b {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
