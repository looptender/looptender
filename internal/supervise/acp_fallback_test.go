package supervise

import (
	"bufio"
	"context"
	"encoding/json"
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

const superviseACPSession = "example-acp-supervise-session-1"

func runSuperviseACPStandIn() {
	fixtureDir := os.Getenv("KEEPGOING_SUPERVISE_ACP_DIR")
	readFile := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(fixtureDir, name))
		return strings.TrimSpace(string(b))
	}
	mode := readFile("mode")
	quotaMode := readFile("quota-mode")
	quotaCap := readFile("quota-cap") != "0"

	appendLog := func(name string, entry map[string]any) {
		b, _ := json.Marshal(entry)
		f, err := os.OpenFile(filepath.Join(fixtureDir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}
	send := func(v map[string]any) {
		v["jsonrpc"] = "2.0"
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 2<<20)
	session := superviseACPSession
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage            `json:"id"`
			Method string                     `json:"method"`
			Params map[string]json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			if mode == "auth-init" {
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "authentication required"}})
				return
			}
			caps := map[string]any{
				"sessionCapabilities": map[string]any{"resume": map[string]any{}},
			}
			if quotaCap {
				caps["quota"] = map[string]any{}
			}
			send(map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": caps,
				},
			})
		case "quota/status":
			appendLog("probe.jsonl", map[string]any{"op": "quota/status", "quotaMode": quotaMode})
			switch quotaMode {
			case "exhausted":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{
										"id":        "five_hour",
										"remaining": 0,
										"resetsAt":  time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
									},
								},
							},
						},
					},
				})
			case "auth":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "authentication required"}})
			default:
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{"id": "five_hour", "remaining": 0.6, "status": "ok"},
								},
							},
						},
					},
				})
			}
		case "session/new":
			appendLog("log.jsonl", map[string]any{"op": "session/new"})
			send(map[string]any{"id": req.ID, "result": map[string]any{"sessionId": session}})
		case "session/resume":
			var sid string
			_ = json.Unmarshal(req.Params["sessionId"], &sid)
			appendLog("log.jsonl", map[string]any{"op": "session/resume", "sessionId": sid})
			session = sid
			send(map[string]any{"id": req.ID, "result": map[string]any{}})
		case "session/prompt":
			appendLog("log.jsonl", map[string]any{"op": "session/prompt", "mode": mode})
			switch mode {
			case "quota_exceeded":
				send(map[string]any{
					"id": req.ID,
					"error": map[string]any{
						"code":    -32003,
						"message": "fictional quota exceeded",
						"data": map[string]any{
							"poolId":   "plan",
							"meterId":  "five_hour",
							"resetsAt": time.Now().UTC().Add(3 * time.Hour).Format(time.RFC3339),
						},
					},
				})
				os.Exit(1)
			case "auth":
				send(map[string]any{
					"id":    req.ID,
					"error": map[string]any{"code": -32000, "message": "authentication required"},
				})
				os.Exit(1)
			default:
				send(map[string]any{"id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
				os.Exit(0)
			}
		}
	}
}

type acpSuperviseFixture struct {
	self       string
	fixtureDir string
	workDir    string
}

func newACPSuperviseFixture(t *testing.T) *acpSuperviseFixture {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	f := &acpSuperviseFixture{
		self:       self,
		fixtureDir: filepath.Join(root, "fixture"),
		workDir:    filepath.Join(root, "work"),
	}
	for _, d := range []string{f.fixtureDir, f.workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *acpSuperviseFixture) set(t *testing.T, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.fixtureDir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *acpSuperviseFixture) agentConfig() *config.ACPConfig {
	return &config.ACPConfig{
		Command: []string{f.self},
		Workdir: f.workDir,
		Env: map[string]string{
			"KEEPGOING_SUPERVISE_ACP_HELPER": "1",
			"KEEPGOING_SUPERVISE_ACP_DIR":    f.fixtureDir,
			"GORACE":                         "atexit_sleep_ms=0",
		},
	}
}

func (f *acpSuperviseFixture) runnerAt(targetDir string) *runner.Antigravity {
	cfg := f.agentConfig()
	return runner.NewGenericACP(runner.AntigravityConfig{
		Command:          cfg.Command,
		Workdir:          cfg.Workdir,
		Env:              cfg.Env,
		HandshakeTimeout: 10 * time.Second,
		ExitTimeout:      5 * time.Second,
		CancelTimeout:    5 * time.Second,
		WriteTimeout:     5 * time.Second,
	}, targetDir)
}

func (f *acpSuperviseFixture) waitSettled(t *testing.T, targetDir string) decide.Observation {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		obs, err := f.runnerAt(targetDir).Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State != decide.Active {
			return obs
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("ACP worker did not exit in time")
	return decide.Observation{}
}

func (f *acpSuperviseFixture) ops(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.fixtureDir, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if op, ok := m["op"].(string); ok {
			out = append(out, op)
		}
	}
	return out
}

func TestACPPrimaryQuotaExceededHandoffAndModelFreeSwitchBack(t *testing.T) {
	w := newWorld(t, true, true)
	fx := newACPSuperviseFixture(t)
	fx.set(t, "mode", "quota_exceeded")
	fx.set(t, "quota-mode", "exhausted")
	fx.set(t, "quota-cap", "1")

	w.cfg.Loop.Agent = config.Agent{Adapter: "acp", Provider: "acp", Group: "acp", ACP: fx.agentConfig()}
	w.cfg.Loop.Probe = config.Probe{Kind: probe.KindACP}
	w.cfg.Loop.SwitchBack = config.SwitchBack{
		Enabled:    true,
		MinAfter:   config.Duration{Duration: time.Hour},
		RetryEvery: config.Duration{Duration: 30 * time.Minute},
		RetryMax:   config.Duration{Duration: 4 * time.Hour},
	}

	primaryDir := filepath.Join(w.dir, "targets", state.Primary)
	t.Cleanup(func() { _ = fx.runnerAt(primaryDir).Stop(context.Background()) })

	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	tick := func(at time.Time) Result {
		t.Helper()
		opts := w.opts(at)
		fakeProbe := opts.Probe
		opts.Probe = func(ctx context.Context, c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result {
			if c.Probe.Kind == probe.KindACP {
				return probe.Run(ctx, c, tier, timeout)
			}
			return fakeProbe(ctx, c, tier, timeout)
		}
		opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
			if target == state.Primary {
				return fx.runnerAt(primaryDir), nil
			}
			return w.opts(at).NewAdapter(ag, stateDir, target)
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("tick at %v: %v", at, err)
		}
		return res
	}

	now := time.Now().UTC().Truncate(time.Second)
	res1 := tick(now)
	if res1.Action != string(decide.Wake) || res1.Target != state.Primary {
		t.Fatalf("tick 1 = %+v", res1)
	}
	obs1 := fx.waitSettled(t, primaryDir)
	if obs1.ErrorClass != decide.ErrRateLimit || obs1.ResetUnknown || !obs1.ResetsAt.After(now.Add(2*time.Hour)) {
		t.Fatalf("after -32003 turn: obs = %+v", obs1)
	}

	res2 := tick(now.Add(time.Minute))
	if res2.Action != string(decide.Handoff) || res2.Target != "claude-other" {
		t.Fatalf("tick 2 handoff = %+v", res2)
	}
	w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}

	logsBeforeProbe := len(fx.ops(t, "log.jsonl"))
	res3 := tick(now.Add(4 * time.Hour))
	if res3.Action == string(decide.SwitchBack) || res3.Target != "claude-other" {
		t.Fatalf("tick 3 while quota exhausted should stay on fallback: %+v", res3)
	}
	if len(fx.ops(t, "log.jsonl")) != logsBeforeProbe {
		t.Fatal("model-free probe started a session on primary while checking exhausted quota")
	}

	fx.set(t, "mode", "ok")
	fx.set(t, "quota-mode", "ok")
	res4 := tick(now.Add(5 * time.Hour))
	if res4.Action != string(decide.SwitchBack) || res4.Target != state.Primary {
		t.Fatalf("tick 4 switch-back = %+v", res4)
	}
	obs4 := fx.waitSettled(t, primaryDir)
	if obs4.State != decide.Idle || obs4.ErrorClass != decide.ErrNone {
		t.Fatalf("after switch-back turn: obs = %+v", obs4)
	}
	st, _ := state.Load(w.dir)
	if st.Target() != state.Primary {
		t.Fatalf("final state target = %q, want primary", st.Target())
	}
	if probeOps := fx.ops(t, "probe.jsonl"); len(probeOps) < 2 {
		t.Fatalf("expected at least 2 model-free quota/status probes, got %v", probeOps)
	}
}

func TestACPCandidateTakesOverAndResumesOnSubsequentHandoff(t *testing.T) {
	w := newWorld(t, true, true)
	fx := newACPSuperviseFixture(t)
	fx.set(t, "mode", "ok")
	fx.set(t, "quota-mode", "ok")
	fx.set(t, "quota-cap", "1")

	candidate := config.Candidate{
		ID:    "acp-backup",
		Probe: config.Probe{Kind: probe.KindACP},
		Agent: config.Agent{Adapter: "acp", Provider: "example-acp", Group: "example-acp", ACP: fx.agentConfig()},
	}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.cfg.FallbackSet.Candidates = []config.Candidate{candidate}
	w.cfg.Loop.SwitchBack = config.SwitchBack{
		Enabled:    true,
		MinAfter:   config.Duration{Duration: time.Hour},
		RetryEvery: config.Duration{Duration: 30 * time.Minute},
		RetryMax:   config.Duration{Duration: 4 * time.Hour},
	}

	candidateDir := filepath.Join(w.dir, "targets", "acp-backup")
	t.Cleanup(func() { _ = fx.runnerAt(candidateDir).Stop(context.Background()) })

	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	reg.Record("acp-backup", probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	_ = reg.Save(w.dir)

	tick := func(at time.Time) Result {
		t.Helper()
		opts := w.opts(at)
		fakeProbe := opts.Probe
		opts.Probe = func(ctx context.Context, c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result {
			if c.Probe.Kind == probe.KindACP {
				return probe.Run(ctx, c, tier, timeout)
			}
			return fakeProbe(ctx, c, tier, timeout)
		}
		opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
			if target == "acp-backup" {
				return fx.runnerAt(candidateDir), nil
			}
			return w.opts(at).NewAdapter(ag, stateDir, target)
		}
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("tick at %v: %v", at, err)
		}
		return res
	}

	w.primary(limited)
	res1 := tick(t0)
	if res1.Action != string(decide.Handoff) || res1.Target != "acp-backup" {
		t.Fatalf("first handoff = %+v", res1)
	}
	if obs := fx.waitSettled(t, candidateDir); obs.State != decide.Idle {
		t.Fatalf("first candidate turn obs = %+v", obs)
	}

	w.probeOK[state.Primary] = true
	res2 := tick(t0.Add(3 * time.Hour))
	if res2.Action != string(decide.SwitchBack) || res2.Target != state.Primary {
		t.Fatalf("switch-back to primary = %+v", res2)
	}

	w.primary(limited)
	res3 := tick(t0.Add(4 * time.Hour))
	if res3.Action != string(decide.Handoff) || res3.Target != "acp-backup" {
		t.Fatalf("second handoff = %+v", res3)
	}
	if obs := fx.waitSettled(t, candidateDir); obs.State != decide.Idle {
		t.Fatalf("second candidate turn obs = %+v", obs)
	}

	gotOps := strings.Join(fx.ops(t, "log.jsonl"), ",")
	wantOps := "session/new,session/prompt,session/resume,session/prompt"
	if gotOps != wantOps {
		t.Fatalf("acp-backup ops = %q, want %q", gotOps, wantOps)
	}
}

func TestACPUnadvertisedQuotaAndAuthErrorsNeverHandOffOrProbeHealthy(t *testing.T) {
	for name, tc := range map[string]struct {
		mode           string
		quotaCap       string
		quotaMode      string
		wantObsClass   decide.ErrorClass
		wantProbeClass string
	}{
		"unadvertised -32003 stays unknown and fails closed": {
			mode:           "quota_exceeded",
			quotaCap:       "0",
			quotaMode:      "ok",
			wantObsClass:   decide.ErrUnknown,
			wantProbeClass: "unknown",
		},
		"-32000 auth error never hands off or probes healthy": {
			mode:           "auth",
			quotaCap:       "1",
			quotaMode:      "auth",
			wantObsClass:   decide.ErrAuth,
			wantProbeClass: "auth",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, true)
			fx := newACPSuperviseFixture(t)
			fx.set(t, "mode", tc.mode)
			fx.set(t, "quota-cap", tc.quotaCap)
			fx.set(t, "quota-mode", tc.quotaMode)

			w.cfg.Loop.Agent = config.Agent{Adapter: "acp", Provider: "acp", Group: "acp", ACP: fx.agentConfig()}
			w.cfg.Loop.Probe = config.Probe{Kind: probe.KindACP}
			w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true

			primaryDir := filepath.Join(w.dir, "targets", state.Primary)
			t.Cleanup(func() { _ = fx.runnerAt(primaryDir).Stop(context.Background()) })

			probeRes := probe.Run(context.Background(), w.cfg.Loop.PrimaryCandidate(), probe.Exact, 10*time.Second)
			if probeRes.OK || probeRes.ErrorClass != tc.wantProbeClass {
				t.Fatalf("probe = %+v, want OK=false ErrorClass=%q", probeRes, tc.wantProbeClass)
			}

			tick := func(at time.Time) Result {
				t.Helper()
				opts := w.opts(at)
				opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
					if target == state.Primary {
						return fx.runnerAt(primaryDir), nil
					}
					return w.opts(at).NewAdapter(ag, stateDir, target)
				}
				res, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatalf("tick: %v", err)
				}
				return res
			}

			now := time.Now().UTC().Truncate(time.Second)
			if res := tick(now); res.Action != string(decide.Wake) {
				t.Fatalf("tick 1 = %+v", res)
			}
			obs := fx.waitSettled(t, primaryDir)
			if obs.ErrorClass != tc.wantObsClass {
				t.Fatalf("obs = %+v, want ErrorClass=%s", obs, tc.wantObsClass)
			}
			res2 := tick(now.Add(10 * time.Minute))
			if res2.Action == string(decide.Handoff) || res2.Target != state.Primary {
				t.Fatalf("tick 2 handed off on %s: %+v", tc.wantObsClass, res2)
			}
			for id, fb := range w.adapters {
				if id != state.Primary && fb != nil && len(fb.sent) != 0 {
					t.Fatalf("fallback %s received sends", id)
				}
			}
		})
	}
}
