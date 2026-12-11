package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestAntigravityUsageLimit(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	spent := AntigravityUsageReading{ReadAt: now.Add(-time.Minute), Read: true, Family: "gemini", Spent: true, Resets: reset, Window: "five_hour"}
	with := func(f func(*AntigravityUsageReading)) AntigravityUsageReading {
		r := spent
		f(&r)
		return r
	}
	for name, tc := range map[string]struct {
		r       AntigravityUsageReading
		family  string
		limited bool
	}{
		"fresh spent window":         {spent, "gemini", true},
		"weekly window":              {with(func(r *AntigravityUsageReading) { r.Window = "seven_day" }), "gemini", true},
		"read at the freshness edge": {with(func(r *AntigravityUsageReading) { r.ReadAt = now.Add(-AntigravityUsageFresh) }), "gemini", true},
		"stale":                      {with(func(r *AntigravityUsageReading) { r.ReadAt = now.Add(-AntigravityUsageFresh - time.Second) }), "gemini", false},
		"read in the future":         {with(func(r *AntigravityUsageReading) { r.ReadAt = now.Add(time.Minute) }), "gemini", false},
		"failed reading":             {with(func(r *AntigravityUsageReading) { r.Read = false }), "gemini", false},
		"room left":                  {with(func(r *AntigravityUsageReading) { r.Spent = false }), "gemini", false},
		"reset passed":               {with(func(r *AntigravityUsageReading) { r.Resets = now.Add(-time.Second) }), "gemini", false},
		"no reset":                   {with(func(r *AntigravityUsageReading) { r.Resets = time.Time{} }), "gemini", false},
		"another family's reading":   {spent, "3p", false},
		"route model of no family":   {spent, "", false},
		"window of no known kind":    {with(func(r *AntigravityUsageReading) { r.Window = "daily" }), "gemini", false},
		"zero reading":               {AntigravityUsageReading{}, "gemini", false},
	} {
		t.Run(name, func(t *testing.T) {
			v := AntigravityUsageLimit(tc.r, tc.family, now, AntigravityUsageFresh)
			if v.Limited != tc.limited || (v.Limited && !v.Resets.Equal(reset)) {
				t.Fatalf("got %+v", v)
			}
		})
	}
}

func TestAntigravityLimitObservationOnlyChangesAnIdleSession(t *testing.T) {
	v := AntigravityUsageVerdict{Limited: true, Resets: time.Now().Add(time.Hour), Window: "five_hour"}
	for name, tc := range map[string]struct {
		obs  decide.Observation
		want decide.ErrorClass
	}{
		"idle":          {decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, decide.ErrRateLimit},
		"active":        {decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone}, decide.ErrNone},
		"unknown error": {decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, decide.ErrUnknown},
		"refused":       {decide.Observation{State: decide.Error, ErrorClass: decide.ErrRefused}, decide.ErrRefused},
		"restricted":    {decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted}, decide.ErrRestricted},
		"auth":          {decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}, decide.ErrAuth},
	} {
		t.Run(name, func(t *testing.T) {
			got := AntigravityLimitObservation(tc.obs, v, "gemini")
			if got.ErrorClass != tc.want {
				t.Fatalf("got %+v", got)
			}
			if tc.want == decide.ErrRateLimit && (got.State != decide.Error || !got.ResetsAt.Equal(v.Resets) || got.LimitWindow.Key != "five_hour" || got.Evidence.Source != "antigravity_usage") {
				t.Fatalf("limit not carried: %+v", got)
			}
		})
	}
	if got := AntigravityLimitObservation(decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, AntigravityUsageVerdict{}, "gemini"); got.State != decide.Idle {
		t.Fatalf("no verdict changed the observation: %+v", got)
	}
}

func TestAntigravityRunnerReadsUsageBeforeASendOncePerFreshWindow(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}, {"gemini-weekly", 0.4, reset.Add(72 * time.Hour)}}
	room := []AntigravityUsageBucket{{"gemini-5h", 0.4, reset}, {"gemini-weekly", 0.4, reset}}
	for name, tc := range map[string]struct {
		model   string
		usage   []AntigravityUsageBucket
		readErr error
		limited bool
		reads   int
	}{
		"spent window":         {"gemini-4-carbon", spent, nil, true, 1},
		"room":                 {"gemini-4-carbon", room, nil, false, 1},
		"another family spent": {"claude-sonnet-5-5", spent, nil, false, 1},
		"reading fails":        {"gemini-4-carbon", nil, errors.New("fictional"), false, 1},
		"no model configured":  {"", spent, nil, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAntigravityWorld(t, "ok", false)
			w.a.cfg.Model = tc.model
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return tc.usage, tc.readErr
			}
			var obs decide.Observation
			for i := 0; i < 3; i++ {
				obs = w.observe(t)
			}
			if reads != tc.reads {
				t.Fatalf("reads %d", reads)
			}
			if tc.limited != (obs.ErrorClass == decide.ErrRateLimit) {
				t.Fatalf("observation %+v", obs)
			}
			if tc.limited && (!obs.ResetsAt.Equal(reset) || obs.LimitWindow.Key != "five_hour") {
				t.Fatalf("limit %+v", obs)
			}
			if !tc.limited && obs.State != decide.Idle {
				t.Fatalf("observation %+v", obs)
			}
		})
	}
	t.Run("a stale or unreadable saved reading is taken again", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.a.cfg.Model = "gemini-4-carbon"
		reads := 0
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
			reads++
			return room, nil
		}
		old := AntigravityUsageReading{ReadAt: time.Now().Add(-AntigravityUsageFresh - time.Minute), Read: true, Family: "gemini", Spent: true, Resets: reset, Window: "five_hour"}
		if err := w.a.dir.saveAntigravityUsageReading(old); err != nil {
			t.Fatal(err)
		}
		if obs := w.observe(t); obs.State != decide.Idle || reads != 1 {
			t.Fatalf("stale reading used: %+v reads %d", obs, reads)
		}
		if err := os.WriteFile(filepath.Join(string(w.a.dir), antigravityUsageReadingName), []byte(`{"version":1,"partial":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if obs := w.observe(t); obs.State != decide.Idle || reads != 2 {
			t.Fatalf("unreadable reading used: %+v reads %d", obs, reads)
		}
	})
	t.Run("a reading that cannot be saved still holds the send and is not read again", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.a.cfg.Model = "gemini-4-carbon"
		if err := os.MkdirAll(filepath.Join(string(w.a.dir), antigravityUsageReadingName), 0o700); err != nil {
			t.Fatal(err)
		}
		reads := 0
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
			reads++
			return spent, nil
		}
		for i := 0; i < 3; i++ {
			if obs := w.observe(t); obs.ErrorClass != decide.ErrRateLimit || !obs.ResetsAt.Equal(reset) {
				t.Fatalf("unsaved reading not acted on: %+v", obs)
			}
		}
		if reads != 1 {
			t.Fatalf("reads %d", reads)
		}
	})
	t.Run("a reading taken for another binding is taken again", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.a.cfg.Model = "gemini-4-carbon"
		binding := strings.Repeat("a", 64)
		w.a.cfg.UsageBinding = func() string { return binding }
		reads := 0
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
			reads++
			return room, nil
		}
		if obs := w.observe(t); obs.State != decide.Idle || reads != 1 {
			t.Fatalf("first reading: %+v reads %d", obs, reads)
		}
		if saved, ok := w.a.dir.antigravityUsageReading(); !ok || saved.Binding != binding {
			t.Fatalf("saved %+v %v", saved, ok)
		}
		w.observe(t)
		binding = strings.Repeat("b", 64)
		if obs := w.observe(t); obs.State != decide.Idle || reads != 2 {
			t.Fatalf("mismatched binding reused: %+v reads %d", obs, reads)
		}
	})
	t.Run("a failed turn is never turned into a limit", func(t *testing.T) {
		w := newAntigravityWorld(t, "prompt-error", false)
		w.a.cfg.Model = "gemini-4-carbon"
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) { return spent, nil }
		w.send(t, "fictional task")
		waitFor(t, w.a.dir, Finished)
		if obs := w.observe(t); obs.ErrorClass != decide.ErrUnknown || !obs.ResetsAt.IsZero() {
			t.Fatalf("failure read as a limit: %+v", obs)
		}
	})
}

func TestAntigravityRunnerReusesANewerPolledReading(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	room := []AntigravityUsageBucket{{"gemini-5h", 0.4, reset}}
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}}
	for name, tc := range map[string]struct {
		polledAge time.Duration
		polled    bool
		reads     int
	}{
		"fresh polled reading":  {time.Minute, true, 0},
		"stale polled reading":  {AntigravityUsageFresh + time.Minute, true, 1},
		"no polled reading":     {0, false, 1},
		"future polled reading": {-time.Minute, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAntigravityWorld(t, "ok", false)
			w.a.cfg.Model = "gemini-4-carbon"
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return spent, nil
			}
			polledAt := time.Now().Add(-tc.polledAge)
			w.a.cfg.PolledUsage = func() (time.Time, []AntigravityUsageBucket, bool) { return polledAt, room, tc.polled }
			obs := w.observe(t)
			if reads != tc.reads || (tc.reads == 0) != (obs.State == decide.Idle) {
				t.Fatalf("reads %d obs %+v", reads, obs)
			}
		})
	}
	t.Run("a polled reading newer than the saved one replaces it", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.a.cfg.Model = "gemini-4-carbon"
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) { t.Fatal("read again"); return nil, nil }
		saved := AntigravityUsageReading{ReadAt: time.Now().Add(-5 * time.Minute), Read: true, Family: "gemini", Spent: true, Resets: reset, Window: "five_hour"}
		if err := w.a.dir.saveAntigravityUsageReading(saved); err != nil {
			t.Fatal(err)
		}
		w.a.cfg.PolledUsage = func() (time.Time, []AntigravityUsageBucket, bool) { return time.Now().Add(-time.Minute), room, true }
		if obs := w.observe(t); obs.State != decide.Idle {
			t.Fatalf("older saved reading won: %+v", obs)
		}
		w.a.cfg.PolledUsage = func() (time.Time, []AntigravityUsageBucket, bool) {
			return time.Now().Add(-9 * time.Minute), room, true
		}
		if err := w.a.dir.saveAntigravityUsageReading(saved); err != nil {
			t.Fatal(err)
		}
		if obs := w.observe(t); obs.ErrorClass != decide.ErrRateLimit {
			t.Fatalf("older polled reading won: %+v", obs)
		}
	})
}
