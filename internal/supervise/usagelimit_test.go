package supervise

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestCheckRecordsTheUsageLimitWindow(t *testing.T) {
	w := newWorld(t, true, false)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	obs := limited
	obs.ResetsAt = t0.Add(50 * time.Hour)
	obs.LimitWindow = decide.CleanLimitWindow("seven_day", "Weekly limit", "seven_day")
	p := w.primary(obs)
	runTick(t, w, t0)
	u, err := state.LoadUsageLimit(w.dir)
	if err != nil || u == nil {
		t.Fatalf("%+v %v", u, err)
	}
	if u.Target != state.Primary || u.Provider != "claude-code" || u.Window.Kind() != "weekly" || !u.ResetsAt.Equal(obs.ResetsAt) || !u.ObservedAt.Equal(t0) || u.ConfigDir != dir {
		t.Fatalf("%+v", u)
	}
	p.obs = decide.Observation{State: decide.Idle}
	runTick(t, w, t0.Add(time.Hour))
	if u, err := state.LoadUsageLimit(w.dir); u != nil || err != nil {
		t.Fatalf("not cleared: %+v %v", u, err)
	}
}

func TestLaneLimitsAreCountedFromLaneRecovery(t *testing.T) {
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	tk := &tick{now: t0}
	for _, f := range []decide.LaneFacts{
		{Verified: true, Errored: true, ClassKnown: true, Class: decide.ErrRateLimit, ResetsAt: at(10), Window: decide.CleanLimitWindow("five_hour", "", "")},
		{Verified: true, Errored: true, ClassKnown: true, Class: decide.ErrRateLimit, ResetsAt: at(90), Window: decide.CleanLimitWindow("seven_day", "", "")},
		{Verified: true, Errored: true, ClassKnown: true, Class: decide.ErrNetwork},
		{Verified: true, Errored: true, ClassKnown: true, Class: decide.ErrRateLimit, ResetsAt: at(-1)},
		{Errored: true, ClassKnown: true, Class: decide.ErrRateLimit, ResetsAt: at(5)},
	} {
		tk.noteLaneLimit(f)
	}
	if tk.lanesAtLimit != 2 || !tk.lanesLimitUntil.Equal(at(90)) || tk.lanesLimitWindow.Kind() != "weekly" {
		t.Fatalf("%d %v %+v", tk.lanesAtLimit, tk.lanesLimitUntil, tk.lanesLimitWindow)
	}
}

func TestADamagedUsageLimitIsKeptAndDecidesNothing(t *testing.T) {
	spent := limited
	spent.ResetsAt = t0.Add(50 * time.Hour)
	for name, obs := range map[string]decide.Observation{"healthy": {State: decide.Idle}, "at a limit": spent} {
		for _, damaged := range []string{"", `{"target":"prim`, "not a record", "null", "{}", `{"target":"primary"}`} {
			t.Run(name+"/"+damaged, func(t *testing.T) {
				clean := newWorld(t, true, false)
				clean.primary(obs)
				want := runTick(t, clean, t0)
				w := newWorld(t, true, false)
				p := w.primary(obs)
				path := filepath.Join(w.dir, state.UsageLimitFileName)
				if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
					t.Fatal(err)
				}
				res := runTick(t, w, t0)
				if res.Action != want.Action || res.Target != want.Target || res.Reason != want.Reason || len(p.sent) != len(clean.adapters[state.Primary].sent) {
					t.Fatalf("damage changed the decision: %+v, want %+v", res, want)
				}
				if !strings.Contains(strings.Join(res.Warnings, "\n"), state.UsageLimitFileName) {
					t.Fatalf("the record is not named: %q", res.Warnings)
				}
				if b, err := os.ReadFile(path); err != nil || string(b) != damaged {
					t.Fatalf("the damaged record changed: %q %v", b, err)
				}
			})
		}
	}
}
