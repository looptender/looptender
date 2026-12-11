package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

func TestAntigravityLimitAfterFailureIsOptIn(t *testing.T) {
	v := AntigravityUsageVerdict{Limited: true, Resets: time.Now().Add(time.Hour), Window: "seven_day"}
	for name, tc := range map[string]struct {
		obs  decide.Observation
		want decide.ErrorClass
	}{
		"unknown failure":     {decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, decide.ErrRateLimit},
		"deferred permission": {decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, DeferredInteraction: true}, decide.ErrUnknown},
		"awaiting input":      {decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, AwaitingInput: true}, decide.ErrUnknown},
		"refused":             {decide.Observation{State: decide.Error, ErrorClass: decide.ErrRefused}, decide.ErrRefused},
		"restricted":          {decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted}, decide.ErrRestricted},
		"auth":                {decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}, decide.ErrAuth},
		"idle":                {decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, decide.ErrRateLimit},
	} {
		t.Run(name, func(t *testing.T) {
			if got := AntigravityLimitAfterFailure(tc.obs, v, "gemini"); got.ErrorClass != tc.want {
				t.Fatalf("got %+v", got)
			}
		})
	}
	if got := AntigravityLimitAfterFailure(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, AntigravityUsageVerdict{}, "gemini"); got.ErrorClass != decide.ErrUnknown {
		t.Fatalf("no verdict: %+v", got)
	}
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}}
	for _, on := range []bool{false, true} {
		w := newAntigravityWorld(t, "prompt-error", false)
		w.a.cfg.Model, w.a.cfg.LimitAfterFailure = "gemini-4-carbon", on
		w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) { return spent, nil }
		w.send(t, "fictional task")
		waitFor(t, w.a.dir, Finished)
		obs := w.observe(t)
		if want := map[bool]decide.ErrorClass{false: decide.ErrUnknown, true: decide.ErrRateLimit}[on]; obs.ErrorClass != want {
			t.Fatalf("limit_after_failure %v: %+v", on, obs)
		}
	}
	w := newAntigravityWorld(t, "opus-default", false)
	w.a.cfg.LimitAfterFailure = true
	w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
		return []AntigravityUsageBucket{{"3p-5h", 0, reset}}, nil
	}
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.ErrorClass != decide.ErrUnknown {
		t.Fatalf("an Opus block became a limit: %+v", obs)
	}
}
