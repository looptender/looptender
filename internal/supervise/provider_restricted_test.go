package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestTOS1RestrictionHoldsAllRoutesOnSameProviderAcrossLoops(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}

	wA, pA := declinedWorld(t, decide.ErrRestricted)
	wA.cfg.Loop.Name = "loop-a"
	wA.cfg.Loop.Provider = "claude-code"
	pA.obs.Evidence = evidence.Detail{
		Source:     "claude_result",
		Category:   "restricted",
		Code:       "account_on_hold",
		HTTPStatus: evidence.Number(403),
	}
	optsA := wA.opts(t0)
	optsA.ProviderRestrictionsDir = storeDir
	resA, err := Tick(context.Background(), wA.cfg, optsA)
	if err != nil {
		t.Fatalf("loop A tick: %v", err)
	}
	if resA.Action != "await_user" || resA.Reason != decide.RestrictedReason || len(pA.sent) != 0 {
		t.Fatalf("loop A: got %+v sent=%v", resA, pA.sent)
	}

	f, err := accounts.LoadProviderRestrictions(storeDir)
	if err != nil {
		t.Fatalf("load store: %v", err)
	}
	rec, ok := accounts.ProviderRestrictionFor(f, "claude-code")
	if !ok || rec.Loop != "loop-a" || rec.Evidence == nil || rec.Evidence.Code != "account_on_hold" {
		t.Fatalf("recorded = %+v ok=%v", rec, ok)
	}

	wB := newWorld(t, true, true)
	wB.cfg.Loop.Name = "loop-b"
	wB.cfg.Loop.Provider = "claude"
	pB := wB.primary(decide.Observation{State: decide.Idle})
	optsB := wB.opts(t0.Add(time.Minute))
	optsB.ProviderRestrictionsDir = storeDir
	resB, err := Tick(context.Background(), wB.cfg, optsB)
	if err != nil {
		t.Fatalf("loop B tick: %v", err)
	}
	if resB.Action != "await_user" || resB.Reason != decide.ProviderRestrictedReason || len(pB.sent) != 0 || resB.Handoff != nil {
		t.Fatalf("loop B: got %+v sent=%v", resB, pB.sent)
	}
	touched(t, wB)
	if c, err := control.Load(wB.dir); err != nil || !c.AwaitingUser || c.Note != decide.ProviderRestrictedReason {
		t.Fatalf("loop B control: %+v %v", c, err)
	}

	if _, cleared, err := accounts.ClearProviderRestriction(storeDir, "claude-code"); err != nil || !cleared {
		t.Fatalf("clear: cleared=%v err=%v", cleared, err)
	}
	resume(t, wB)
	optsB2 := wB.opts(t0.Add(2 * time.Minute))
	optsB2.ProviderRestrictionsDir = storeDir
	resB2, err := Tick(context.Background(), wB.cfg, optsB2)
	if err != nil {
		t.Fatalf("loop B after clear: %v", err)
	}
	if resB2.Action != "wake" || len(pB.sent) != 1 {
		t.Fatalf("loop B after clear: got %+v sent=%v", resB2, pB.sent)
	}
}

func TestTOS1DifferentProviderRunsAndNeverFailsOverToRestrictedProvider(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := accounts.RecordProviderRestriction(storeDir, accounts.ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0,
		Loop:       "loop-a",
	}); err != nil {
		t.Fatal(err)
	}

	w := newWorld(t, true, true)
	w.cfg.Loop.Provider = "codex"
	w.cfg.Loop.Group = "codex-a"
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	w.cfg.FallbackSet.Redundancy = config.Redundancy{MinHealthy: 1, Span: "candidate"}
	w.cfg.FallbackSet.Candidates = []config.Candidate{
		{ID: "claude-spare", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", Group: "claude-b", BB: &config.BB{Thread: "thr_example_c"}}},
		{ID: "antigravity-spare", Agent: config.Agent{Adapter: "bb", Provider: "antigravity", Group: "agy-a", BB: &config.BB{Thread: "thr_example_a"}}},
	}
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	reg.Record("claude-spare", probe.Result{At: t0, Tier: probe.Scheduled, OK: true})
	reg.Record("antigravity-spare", probe.Result{At: t0, Tier: probe.Scheduled, OK: true})
	if err := reg.Save(w.dir); err != nil {
		t.Fatal(err)
	}
	w.probeOK = map[string]bool{"claude-spare": true, "antigravity-spare": true}
	w.adapters["claude-spare"] = &fakeAdapter{name: "claude-spare"}
	w.adapters["antigravity-spare"] = &fakeAdapter{name: "antigravity-spare"}

	p := w.primary(decide.Observation{State: decide.Idle})
	opts := w.opts(t0.Add(time.Minute))
	opts.ProviderRestrictionsDir = storeDir
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "wake" || len(p.sent) != 1 {
		t.Fatalf("codex idle should wake normally: %+v", res)
	}

	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
	opts2 := w.opts(t0.Add(2 * time.Minute))
	opts2.ProviderRestrictionsDir = storeDir
	res2, err := Tick(context.Background(), w.cfg, opts2)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Action != "handoff" || res2.Handoff == nil || res2.Handoff.To != "antigravity-spare" {
		t.Fatalf("expected handoff to antigravity-spare, skipping restricted claude-spare: %+v", res2)
	}
	if len(w.adapters["claude-spare"].sent) != 0 {
		t.Fatalf("restricted claude-spare was sent to: %v", w.adapters["claude-spare"].sent)
	}
}

func TestTOS1SwitchBackSkipsRestrictedPrimary(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := accounts.RecordProviderRestriction(storeDir, accounts.ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0,
		Loop:       "loop-a",
	}); err != nil {
		t.Fatal(err)
	}

	w, _, _ := switchBackWorld(t)
	w.cfg.Loop.Provider = "claude-code"
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.ActiveTarget = "codex-main"
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	w.adapters["codex-main"] = &fakeAdapter{name: "codex-main", obs: decide.Observation{State: decide.Idle}}
	opts := w.opts(t0.Add(2*time.Hour + time.Minute))
	opts.ProviderRestrictionsDir = storeDir
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action == "switch_back" || res.Target != "codex-main" {
		t.Fatalf("switch-back must skip restricted primary: %+v", res)
	}
	for _, pr := range w.probes {
		if pr == "primary:exact" {
			t.Fatalf("restricted primary was probed for switch-back: %v", w.probes)
		}
	}
}

func TestTOS1DryRunNeverWritesAndCorruptStoreFailsClosed(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}

	w, _ := declinedWorld(t, decide.ErrRestricted)
	w.cfg.Loop.Provider = "claude-code"
	opts := w.opts(t0)
	opts.DryRun = true
	opts.ProviderRestrictionsDir = storeDir
	if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(storeDir, accounts.ProviderRestrictionsFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry run must not write provider-restrictions.json: %v", err)
	}

	if err := os.WriteFile(filepath.Join(storeDir, accounts.ProviderRestrictionsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	w2 := newWorld(t, true, false)
	w2.cfg.Loop.Provider = "codex"
	p2 := w2.primary(decide.Observation{State: decide.Idle})
	opts2 := w2.opts(t0.Add(time.Minute))
	opts2.ProviderRestrictionsDir = storeDir
	res2, err := Tick(context.Background(), w2.cfg, opts2)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Action != "await_user" || res2.Reason != decide.ProviderRestrictionUnreadableReason || len(p2.sent) != 0 {
		t.Fatalf("corrupt store must fail closed: %+v sent=%v", res2, p2.sent)
	}

	if _, err := control.Update(w2.dir, func(f *control.File) { f.AwaitingUser = false; f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	opts3 := w2.opts(t0.Add(2 * time.Minute))
	opts3.ProviderRestrictionsDir = storeDir
	res3, err := Tick(context.Background(), w2.cfg, opts3)
	if err != nil {
		t.Fatal(err)
	}
	if res3.Action != "none" || res3.Reason != "stop requested; session not running" {
		t.Fatalf("stop must win over unreadable store: %+v", res3)
	}
}
