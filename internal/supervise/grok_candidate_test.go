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
		return runner.NewAntigravity(runner.AntigravityConfig{
			Command: []string{self}, Workdir: w.workDir, Profile: runner.ACPProfileGrok,
			HandshakeTimeout: 10 * time.Second, ExitTimeout: 5 * time.Second, CancelTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
			Env: map[string]string{"KEEPGOING_SUPERVISE_AGY_HELPER": "1", "KEEPGOING_SUPERVISE_AGY_DIR": w.fixtureDir, "GORACE": "atexit_sleep_ms=0"},
		}, candidateDir)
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
	deadline := time.Now().Add(20 * time.Second)
	for {
		obs, err := grok().Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State == decide.Idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("candidate turn did not return: %+v", obs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var ops []string
	for _, e := range w.readLog(t) {
		op, _ := e["op"].(string)
		ops = append(ops, op)
	}
	if got := strings.Join(ops, ","); got != "session/new,session/prompt" {
		t.Fatalf("ops=%q, want a new conversation with the brief", got)
	}
}
