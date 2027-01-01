package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestGrokBuildCandidateTakesOverInANewConversation(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "ok")
	candidate := config.Candidate{ID: "grok-example", Probe: config.Probe{Kind: "grok"}}
	candidate.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Group: "grok-b", Cursor: &config.Cursor{Transport: config.CursorTransportACP, CLI: "grok", Workdir: w.workDir, Env: map[string]string{"GROK_HOME": t.TempDir()}}}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.cfg.FallbackSet.Candidates = []config.Candidate{candidate}
	w.probeOK["grok-example"] = true
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true})
	candidateDir := filepath.Join(w.dir, "targets", "grok-example")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	grok := func() *runner.Antigravity {
		return grokStandIn(w, self, candidateDir, "")
	}
	opts := w.opts(t0)
	opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
		if target == "grok-example" {
			return grok(), nil
		}
		return w.world.opts(t0).NewAdapter(ag, stateDir, target)
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Action != string(decide.Handoff) || res.Target != "grok-example" {
		t.Fatalf("handoff: %+v %v", res, err)
	}
	t.Cleanup(func() { _ = grok().Stop(context.Background()) })
	waitGrokState(t, grok, decide.Idle)
	var ops []string
	for _, e := range w.readLog(t) {
		op, _ := e["op"].(string)
		ops = append(ops, op)
	}
	if got := strings.Join(ops, ","); got != "session/new,session/prompt" {
		t.Fatalf("ops=%q, want a new conversation with the brief", got)
	}
}

func grokStandIn(w *agySuperviseWorld, self, targetDir, home string) *runner.Antigravity {
	env := map[string]string{"KEEPGOING_SUPERVISE_AGY_HELPER": "1", "KEEPGOING_SUPERVISE_AGY_DIR": w.fixtureDir, "GORACE": "atexit_sleep_ms=0"}
	if home != "" {
		env["GROK_HOME"] = home
	}
	return runner.NewAntigravity(runner.AntigravityConfig{
		Command: []string{self}, Workdir: w.workDir, Profile: runner.ACPProfileGrok,
		HandshakeTimeout: 10 * time.Second, ExitTimeout: 5 * time.Second, CancelTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		Env: env,
	}, targetDir)
}

func waitGrokState(t *testing.T, a func() *runner.Antigravity, want decide.State) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		obs, err := a().Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("grok turn did not return: %+v", obs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (a *agySuperviseWorld) ops(t *testing.T) string {
	t.Helper()
	var ops []string
	for _, e := range a.readLog(t) {
		op, _ := e["op"].(string)
		ops = append(ops, op)
	}
	return strings.Join(ops, ",")
}

func TestGrokBuildCandidateThatNeedsASignInHoldsForAPerson(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "ok")
	if err := os.WriteFile(filepath.Join(w.fixtureDir, "auth-methods"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"fictional":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	candidate := config.Candidate{ID: "grok-example", Probe: config.Probe{Kind: "grok"}}
	candidate.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Group: "grok-b", Cursor: &config.Cursor{Transport: config.CursorTransportACP, CLI: "grok", Workdir: w.workDir, Authenticate: true, Env: map[string]string{"GROK_HOME": home}}}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.cfg.FallbackSet.Candidates = []config.Candidate{candidate}
	w.probeOK["grok-example"] = true
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true})
	candidateDir := filepath.Join(w.dir, "targets", "grok-example")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	grok := func() *runner.Antigravity { return grokStandIn(w, self, candidateDir, home) }
	opts := w.opts(t0)
	opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
		if target == "grok-example" {
			return grok(), nil
		}
		return w.world.opts(t0).NewAdapter(ag, stateDir, target)
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Action != string(decide.Handoff) || res.Target != "grok-example" {
		t.Fatalf("handoff: %+v %v", res, err)
	}
	t.Cleanup(func() { _ = grok().Stop(context.Background()) })
	waitGrokState(t, grok, decide.Error)
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit", "auth"}
	later := opts
	later.Now = t0.Add(time.Hour)
	res, err = Tick(context.Background(), w.cfg, later)
	if err != nil || res.Action != string(decide.AwaitUser) || res.Target != "grok-example" || res.Reason != decide.SignInReason("Grok Build") {
		t.Fatalf("sign-in needed: %+v %v", res, err)
	}
	if got := w.ops(t); got != "session/new refused" {
		t.Fatalf("ops=%q, want no sign-in, retry or prompt", got)
	}
	personResumes(t, w.world, later.Now.Add(time.Minute))
	later.Now = later.Now.Add(2 * time.Minute)
	res, err = Tick(context.Background(), w.cfg, later)
	if err != nil || res.Action != string(decide.Reprompt) || res.Target != "grok-example" {
		t.Fatalf("retry on the same route: %s %s %s %v", res.Action, res.Target, res.Reason, err)
	}
	waitGrokState(t, grok, decide.Error)
	later.Now = later.Now.Add(time.Hour)
	res, err = Tick(context.Background(), w.cfg, later)
	if err != nil || res.Action != string(decide.AwaitUser) || res.Reason != decide.SignInReason("Grok Build") {
		t.Fatalf("a new failure must hold: %s %s %v", res.Action, res.Reason, err)
	}
	if err := os.Remove(filepath.Join(w.fixtureDir, "auth-methods")); err != nil {
		t.Fatal(err)
	}
	personResumes(t, w.world, later.Now.Add(time.Minute))
	later.Now = later.Now.Add(2 * time.Minute)
	res, err = Tick(context.Background(), w.cfg, later)
	if err != nil || res.Action != string(decide.Reprompt) || res.Target != "grok-example" {
		t.Fatalf("repaired login: %s %s %s %v", res.Action, res.Target, res.Reason, err)
	}
	waitGrokState(t, grok, decide.Idle)
	if got := w.ops(t); got != "session/new refused,session/new refused,session/new,session/prompt" {
		t.Fatalf("unexpected requests: %s", got)
	}
}

func TestSwitchBackToAGrokBuildPrimaryProbesItWithGrok(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "ok")
	home := t.TempDir()
	w.cfg.Loop.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Group: "grok-a", Cursor: &config.Cursor{Transport: config.CursorTransportACP, CLI: "grok", Workdir: w.workDir, Env: map[string]string{"GROK_HOME": home}}}
	w.cfg.Loop.Probe = config.Probe{Kind: "grok"}
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	obs := limited
	obs.ResetsAt = t0.Add(2 * time.Hour)
	w.primary(obs)
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	primaryDir := filepath.Join(w.dir, "targets", "primary")
	grok := func() *runner.Antigravity { return grokStandIn(w, self, primaryDir, home) }
	useRunner := false
	var probed []config.Candidate
	tick := func(at time.Time) Result {
		t.Helper()
		opts := w.opts(at)
		fake := opts.Probe
		opts.Probe = func(ctx context.Context, c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result {
			probed = append(probed, c)
			return fake(ctx, c, tier, timeout)
		}
		opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
			if target == state.Primary && useRunner {
				return grok(), nil
			}
			return w.world.opts(at).NewAdapter(ag, stateDir, target)
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
		return res
	}
	if res := tick(t0); res.Target != "claude-other" {
		t.Fatalf("setup handoff: %+v", res)
	}
	w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}
	w.probeOK[state.Primary] = true
	useRunner = true
	t.Cleanup(func() { _ = grok().Stop(context.Background()) })
	res := tick(t0.Add(2*time.Hour + time.Minute))
	if res.Action != "switch_back" || res.Target != state.Primary {
		t.Fatalf("switch back: %+v", res)
	}
	var primaryProbe *config.Candidate
	for i := range probed {
		if probed[i].ID == state.Primary {
			primaryProbe = &probed[i]
		}
	}
	if primaryProbe == nil || primaryProbe.Probe.Kind != "grok" || !primaryProbe.Agent.Cursor.ACP() || primaryProbe.Agent.Cursor.Env["GROK_HOME"] != home {
		t.Fatalf("primary probe: %+v", primaryProbe)
	}
	waitGrokState(t, grok, decide.Idle)
	if got := w.ops(t); got != "session/new,session/prompt" {
		t.Fatalf("ops=%q, want the switch-back brief in the Grok Build primary", got)
	}
	st, _ := state.Load(w.dir)
	if st.Target() != state.Primary {
		t.Fatalf("state target %q", st.Target())
	}
}
