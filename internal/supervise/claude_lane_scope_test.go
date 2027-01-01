package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

type laneUsageFixture struct {
	calls int
	usage ClaudeLaneUsage
}

func (r *laneUsageFixture) ReadClaudeLaneUsage(context.Context, config.Agent) ClaudeLaneUsage {
	r.calls++
	return r.usage
}

func familyUsage(now time.Time) ClaudeLaneUsage {
	reset := now.Add(time.Hour)
	return ClaudeLaneUsage{Current: func(config.Agent) bool { return true }, Windows: []accounts.ClaudeWindow{
		{Key: "five_hour", UsedPercent: 5, ResetsAt: &reset},
		{Key: "seven_day", UsedPercent: 50, ResetsAt: &reset},
		{Key: "seven_day_opus", Model: "Opus", UsedPercent: 100, ResetsAt: &reset},
		{Key: "seven_day_sonnet", Model: "Sonnet", UsedPercent: 10, ResetsAt: &reset},
	}}
}

func TestClaudeLaneUsageNeedsClearFamilyEvidence(t *testing.T) {
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"family", "shared", "oauth", "free", "another family", "unknown", "missing", "duplicate", "expired", "no reset", "changed", "both"} {
		t.Run(name, func(t *testing.T) {
			u := familyUsage(now)
			w := u.Windows
			switch name {
			case "shared":
				w[0].UsedPercent = 100
			case "oauth":
				u.Windows = append(w, accounts.ClaudeWindow{Key: "seven_day_oauth_apps", UsedPercent: 100, ResetsAt: w[0].ResetsAt})
			case "free":
				w[2].UsedPercent = 20
			case "another family":
				w[2].UsedPercent, w[3].UsedPercent = 20, 100
			case "unknown":
				w[3].Key = "seven_day_other"
			case "missing":
				u.Windows = w[2:]
			case "duplicate":
				u.Windows = append(w, w[0])
			case "expired":
				w[1].ResetsAt = &now
			case "no reset":
				w[0].ResetsAt = nil
			case "changed":
				u.Current = func(config.Agent) bool { return false }
			case "both":
				w[3].UsedPercent = 100
			}
			families, _, blocked := u.scope(config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "claude-opus-4"}}, now)
			if blocked != (name == "shared" || name == "oauth") || (len(families) > 0) != (name == "family" || name == "both") || name == "both" && len(families) != 2 {
				t.Fatalf("families %v blocked %v", families, blocked)
			}
		})
	}
}

func TestClaudeLaneScopeAcrossChecks(t *testing.T) {
	for _, scenario := range []string{"shared reading", "another exhausted model", "retry", "unclear", "off", "dry", "short", "turn wins", "network", "revoked", "new failure"} {
		t.Run(scenario, func(t *testing.T) { checkNativeRecovery(t, "usage "+scenario) })
	}
}

func checkUsageRecovery(t *testing.T, x *tick, scenario string) {
	t.Helper()
	read := &laneUsageFixture{usage: familyUsage(x.now)}
	x.opts.ClaudeLaneUsage = read
	starts := 0
	run := func() {
		obs := x.observeNativeLanes(x.ctx, decide.Observation{State: decide.Idle})
		x.moveNativeLanes(obs, state.Primary, decide.Decision{Action: decide.Wake}, true, func(_ context.Context, p nativelane.MovePlan, dir string, allowed func() bool) error {
			if scenario == "usage revoked" {
				read.usage.Windows = nil
			}
			if !allowed() {
				return nativelane.ErrMoveHeld
			}
			if scenario == "usage another exhausted model" && p.Lane.Route != "third" {
				t.Fatal("chose an exhausted step", p.Lane.Route)
			}
			starts++
			if scenario == "usage new failure" && starts == 1 {
				writeLaterClaudeFailure(t, dir, p.Lane.ID)
			}
			return nil
		})
	}
	switch scenario {
	case "usage another exhausted model":
		w := read.usage.Windows
		read.usage.Windows = append(w[1:], accounts.ClaudeWindow{Key: accounts.ClaudeModelKey("Second"), Model: "Second", UsedPercent: 100, ResetsAt: w[1].ResetsAt})
	case "usage retry", "usage unclear":
		read.usage = ClaudeLaneUsage{}
	case "usage off":
		read.usage = ClaudeLaneUsage{Disabled: true}
	case "usage dry":
		x.opts.DryRun = true
	case "usage short":
		x.deadline = x.opts.Clock().Add(2 * time.Second)
	case "usage revoked":
		read.usage.Current = func(config.Agent) bool { return read.usage.Windows != nil }
	}
	run()
	if scenario == "usage retry" || scenario == "usage unclear" {
		if starts != 0 || read.calls != 1 || len(x.nativeLanes.Unannounced) != 0 || len(x.res.Warnings) == 0 {
			t.Fatal("first failure did not defer visibly")
		}
		if scenario == "usage retry" {
			read.usage = familyUsage(x.now)
		}
		run()
		if read.calls != 2 {
			t.Fatal("missing retry")
		}
		if scenario == "usage unclear" {
			run()
			if read.calls != 2 || starts != 0 || len(x.nativeLanes.Unannounced) != 2 {
				t.Fatal("retried after final hold")
			}
			for _, l := range x.nativeLanes.Unannounced {
				if !l.Limit.Final || !nativelane.RecordStatus(x.loop.StateDir, l.ID).Written {
					t.Fatal("missing final result")
				}
			}
			return
		}
	}
	wantCalls, wantStarts := 1, 0
	switch scenario {
	case "usage dry", "usage short", "usage turn wins", "usage network":
		wantCalls = 0
	case "usage shared reading", "usage another exhausted model":
		wantStarts = 2
	case "usage retry":
		wantCalls, wantStarts = 2, 2
	case "usage new failure":
		wantStarts = 1
	}
	if starts != wantStarts || read.calls != wantCalls {
		t.Fatalf("got %d starts and %d readings", starts, read.calls)
	}
}

func writeLaterClaudeFailure(t *testing.T, dir, id string) {
	path := nativelane.TurnDir(dir, id)
	if err := os.WriteFile(filepath.Join(path, "run.json"), []byte(`{"startedAt":"2030-01-03T12:00:10Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	addNativeWindow(t, dir, id)
}

func TestClaudeLaneScopeMatchesEveryExhaustedModel(t *testing.T) {
	now := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	model := func(name string, used float64, at *time.Time) accounts.ClaudeWindow {
		return accounts.ClaudeWindow{Key: accounts.ClaudeModelKey(name), Model: name, UsedPercent: used, ResetsAt: at}
	}
	for _, tc := range []struct {
		failed string
		unused float64
		want   bool
	}{
		{"claude-fable-4", 0, true}, {"claude-fablet-4", 0, false}, {"claude-fable-4", 1, false}, {"claude-example-next-3-5", 0, true},
	} {
		u := familyUsage(now)
		u.Windows = []accounts.ClaudeWindow{u.Windows[1], model("Fable", 100, &reset), model("Example Next 3.5", 100, &reset), model("Other", tc.unused, nil)}
		families, until, blocked := u.scope(config.Agent{Adapter: "claude", Claude: &config.Claude{Model: tc.failed}}, now)
		if blocked || (len(families) > 0) != tc.want {
			t.Fatal(tc, families)
		}
		if tc.want {
			limit := nativelane.Limit{Families: families}
			if !until.Equal(reset) || !limit.Covers("claude-fable-4") || !limit.Covers("example-next-3.5") || limit.Covers("claude-fablet") || limit.Covers("claude-other") {
				t.Fatal(tc, limit)
			}
		}
	}
}
