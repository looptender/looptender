package supervise

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

type credSourceAdapter struct {
	*fakeAdapter
	source string
}

func (c *credSourceAdapter) LastCredentialSource() string { return c.source }

func newClaudeSubWorld(t *testing.T, billingBasis string, obs decide.Observation, credSource string) (*world, *credSourceAdapter) {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.Loop.Agent = config.Agent{
		Adapter:  "claude",
		Provider: "claude-code",
		Group:    "claude-account-a",
		Billing:  billingBasis,
		Claude:   &config.Claude{CLI: "claude", Workdir: t.TempDir()},
	}
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"same-account", "claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	if err := reg.Save(w.dir); err != nil {
		t.Fatal(err)
	}
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	fa := &fakeAdapter{name: "claude", obs: obs}
	ca := &credSourceAdapter{fakeAdapter: fa, source: credSource}
	w.adapters[state.Primary] = fa
	return w, ca
}

func runClaudeCredTick(t *testing.T, w *world, ca *credSourceAdapter, now time.Time, dryRun bool) Result {
	t.Helper()
	opts := w.opts(now)
	opts.DryRun = dryRun
	opts.NewAdapter = func(a config.Agent, stateDir, target string) (adapter.Adapter, error) {
		if target == state.Primary {
			return ca, nil
		}
		if f, ok := w.adapters[target]; ok {
			return f, nil
		}
		f := &fakeAdapter{name: a.Adapter}
		w.adapters[target] = f
		return f, nil
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	return res
}

func TestClaudeCredentialAuthFailureEnrichesHoldReason(t *testing.T) {
	for _, tc := range []struct {
		name         string
		source       string
		wantContains []string
	}{
		{
			name:   "bare apiKeySource none auth error",
			source: "none",
			wantContains: []string{
				"headless claude -p failed authentication on a subscription route",
				"apiKeySource: none",
				"--bare",
				"claude auth status --json",
				"looptender doctor",
			},
		},
		{
			name:   "auth error without init source",
			source: "",
			wantContains: []string{
				"headless claude -p failed authentication on a subscription route",
				"--bare",
				"claude auth status --json",
				"looptender doctor",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}, tc.source)
			res := runClaudeCredTick(t, w, ca, t0, false)
			if res.Action != "await_user" || res.Handoff != nil || len(ca.sent) != 0 {
				t.Fatalf("got %+v sent=%v, want await_user without send or handoff", res, ca.sent)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(res.Reason, sub) {
					t.Fatalf("reason %q missing %q", res.Reason, sub)
				}
			}
			ctl, err := control.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			if !ctl.AwaitingUser || ctl.Note != res.Reason {
				t.Fatalf("control = %+v, want AwaitingUser with note %q", ctl, res.Reason)
			}
		})
	}
}

func TestClaudeCredentialMeteredSourceOnSubscriptionHoldsAndNeverFailsOver(t *testing.T) {
	for _, source := range []string{"ANTHROPIC_API_KEY", "apiKeyHelper", "env", "bedrock", "vertex", "foundry"} {
		t.Run("idle/"+source, func(t *testing.T) {
			w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, source)
			res := runClaudeCredTick(t, w, ca, t0, false)
			if res.Action != "await_user" || res.Handoff != nil || len(ca.sent) != 0 {
				t.Fatalf("got %+v sent=%v, want await_user without send or handoff", res, ca.sent)
			}
			if !strings.Contains(res.Reason, source) || !strings.Contains(res.Reason, "subscription route") {
				t.Fatalf("unexpected reason: %q", res.Reason)
			}
		})
	}

	t.Run("rate limit error with metered source holds instead of failing over", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, "ANTHROPIC_API_KEY")
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "await_user" || res.Handoff != nil || res.Target != state.Primary || len(ca.sent) != 0 {
			t.Fatalf("got %+v sent=%v, want await_user on primary without failover", res, ca.sent)
		}
		if !strings.Contains(res.Reason, "ANTHROPIC_API_KEY") {
			t.Fatalf("unexpected reason: %q", res.Reason)
		}
	})

	t.Run("healthy subscription turn with apiKeySource none still wakes", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "none")
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "wake" || len(ca.sent) != 1 {
			t.Fatalf("got %+v sent=%v, want wake", res, ca.sent)
		}
	})

	t.Run("metered route with ANTHROPIC_API_KEY does not trigger subscription mismatch hold", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "metered", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		res := runClaudeCredTick(t, w, ca, t0, false)
		if strings.Contains(res.Reason, "subscription route") {
			t.Fatalf("metered route unexpectedly triggered subscription hold: %+v", res)
		}
	})

	t.Run("restricted error preserves P8 reason over metered source", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted}, "ANTHROPIC_API_KEY")
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "await_user" || res.Reason != decide.RestrictedReason {
			t.Fatalf("got %+v, want await_user (%q)", res, decide.RestrictedReason)
		}
	})
}

func TestClaudeCredentialPrecedenceStopPauseAndDryRun(t *testing.T) {
	t.Run("stop wins over credential mismatch", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
			t.Fatal(err)
		}
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "none" || !strings.Contains(res.Reason, "stop requested") {
			t.Fatalf("got %+v, want none with stop requested", res)
		}
	})

	t.Run("pause wins over credential mismatch", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
			t.Fatal(err)
		}
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "none" || res.Reason != "paused" {
			t.Fatalf("got %+v, want none/paused", res)
		}
	})

	t.Run("completed wins over credential mismatch", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		if _, err := control.Update(w.dir, func(f *control.File) { f.Completed = true }); err != nil {
			t.Fatal(err)
		}
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "none" || res.Reason != "completed" {
			t.Fatalf("got %+v, want none/completed", res)
		}
	})

	t.Run("awaiting user wins over credential mismatch", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		if _, err := control.Update(w.dir, func(f *control.File) { f.AwaitingUser = true; f.Note = "earlier hold" }); err != nil {
			t.Fatal(err)
		}
		res := runClaudeCredTick(t, w, ca, t0, false)
		if res.Action != "none" || res.Reason != "awaiting user" {
			t.Fatalf("got %+v, want none/awaiting user", res)
		}
	})

	t.Run("direct guard preserves control gates stop and higher-priority holds", func(t *testing.T) {
		agent := config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: "claude"}}
		obs := decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}
		ca := &credSourceAdapter{fakeAdapter: &fakeAdapter{name: "claude", obs: obs}, source: "ANTHROPIC_API_KEY"}
		tk := &tick{}

		for _, tc := range []struct {
			name string
			ctrl decide.Control
			in   decide.Decision
		}{
			{"stop control", decide.Control{Enabled: true, Stop: true}, decide.Decision{Action: decide.Stop, Reason: "stop requested"}},
			{"paused control", decide.Control{Enabled: true, Paused: true}, decide.Decision{Action: decide.None, Reason: "paused"}},
			{"disabled control", decide.Control{Enabled: false}, decide.Decision{Action: decide.None, Reason: "disabled"}},
			{"completed control", decide.Control{Enabled: true, Completed: true}, decide.Decision{Action: decide.None, Reason: "completed"}},
			{"awaiting_user control", decide.Control{Enabled: true, AwaitingUser: true}, decide.Decision{Action: decide.None, Reason: "awaiting user"}},
			{"stop decision", decide.Control{Enabled: true}, decide.Decision{Action: decide.Stop, Reason: "hung turn"}},
			{"existing await_user hold", decide.Control{Enabled: true}, decide.Decision{Action: decide.AwaitUser, Reason: "token budget reached"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := tk.claudeCredentialDecision(ca, agent, obs, tc.ctrl, tc.in)
				if got != tc.in {
					t.Fatalf("claudeCredentialDecision() = %+v, want unchanged %+v", got, tc.in)
				}
			})
		}
	})

	t.Run("dry run reports hold without mutating control", func(t *testing.T) {
		w, ca := newClaudeSubWorld(t, "", decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, "ANTHROPIC_API_KEY")
		res := runClaudeCredTick(t, w, ca, t0, true)
		if res.Action != "await_user" || !strings.Contains(res.Reason, "ANTHROPIC_API_KEY") || len(ca.sent) != 0 {
			t.Fatalf("got %+v sent=%v, want dry-run await_user", res, ca.sent)
		}
		ctl, err := control.Load(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		if ctl.AwaitingUser {
			t.Fatalf("dry run mutated control.AwaitingUser: %+v", ctl)
		}
	})
}
