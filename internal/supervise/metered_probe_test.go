package supervise

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func meter(w *world, id string) {
	for i := range w.cfg.FallbackSet.Candidates {
		if w.cfg.FallbackSet.Candidates[i].ID == id {
			w.cfg.FallbackSet.Candidates[i].Billing = "metered"
		}
	}
}

func TestScheduledProbesSkipAMeteredRoute(t *testing.T) {
	w := newWorld(t, true, true)
	meter(w, "claude-other")
	w.primary(decide.Observation{State: decide.Active})
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	runTick(t, w, t0)
	runTick(t, w, t0.Add(5*time.Hour))
	for _, p := range w.probes {
		if strings.HasPrefix(p, "claude-other:") {
			t.Fatalf("a metered route was probed: %v", w.probes)
		}
	}
	if probeCount(w.probes, "codex-main:scheduled") == 0 {
		t.Fatalf("the subscription route was not probed: %v", w.probes)
	}
}

func TestSwitchBackDoesNotProbeAMeteredRoute(t *testing.T) {
	w, _ := thirdRouteWorld(t)
	meter(w, "claude-other")
	setup := len(w.probes)
	w.probeOK["claude-other"] = true
	var res Result
	for at := t0.Add(time.Hour); at.Before(t0.Add(3 * time.Hour)); at = at.Add(5 * time.Minute) {
		if res = runTick(t, w, at); res.Action == "switch_back" {
			break
		}
	}
	if res.Action == "switch_back" && res.Target == "claude-other" {
		t.Fatalf("returned to a metered route: %+v", res)
	}
	for _, p := range w.probes[setup:] {
		if strings.HasPrefix(p, "claude-other:") {
			t.Fatalf("a metered route was probed: %v", w.probes[setup:])
		}
	}
}

func TestTimingProbeSkipsAMeteredFirstRoute(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Billing = "metered"
	if probeSpends(w.cfg.Loop.PrimaryCandidate()) != true {
		t.Fatal("a metered first route is not recognised")
	}
	w.cfg.Loop.Billing = "local"
	if probeSpends(w.cfg.Loop.PrimaryCandidate()) {
		t.Fatal("a local route was treated as spending")
	}
}

func TestCurrentRouteRecordKeepsItsFormatAndDerivesBilling(t *testing.T) {
	dir := t.TempDir()
	account := filepath.Join(t.TempDir(), "accounts", "example-local")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:11434"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := config.Route{ID: "example-local", Provider: "claude-code", Model: "example-open-model", Group: "example-local", Enter: config.EnterHeadless, Billing: "local", AccountDir: account}
	if err := saveCurrentRoute(dir, rt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, CurrentRouteName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "billing") {
		t.Fatalf("the record gained a field an older build cannot read: %s", raw)
	}
	got, ok := LoadCurrentRoute(dir)
	if !ok || got.Billing != "local" {
		t.Fatalf("billing not derived on load: %+v %t", got, ok)
	}
}

func TestAFirstRouteWhoseAccountDirectoryIsMeteredIsNotProbed(t *testing.T) {
	account := filepath.Join(t.TempDir(), "accounts", "example-gateway")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(`{"apiKeyHelper":"/private/example/print-key","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := config.Candidate{ID: "primary", Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: "/private/example/app", Env: map[string]string{"CLAUDE_CONFIG_DIR": account}}}}
	if !probeSpends(c) {
		t.Fatal("an undeclared first route on a metered account directory would be probed")
	}
	if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if probeSpends(c) {
		t.Fatal("a plain login was treated as spending")
	}
}

func TestSwitchBackNeverReturnsToAFirstRouteReadAsMetered(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings string
		back     bool
	}{
		{"keyed gateway, billing left out", `{"apiKeyHelper":"/private/example/print-key","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net"}}`, false},
		{"plain login", `{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, _ := switchBackWorld(t)
			account := filepath.Join(t.TempDir(), "accounts", "example")
			if err := os.MkdirAll(account, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(tc.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			w.cfg.Loop.Agent.Claude = &config.Claude{Workdir: "/private/example/app", Env: map[string]string{"CLAUDE_CONFIG_DIR": account}}
			setup := len(w.probes)
			w.probeOK["primary"] = true
			p.obs = decide.Observation{State: decide.Idle}
			res := runTick(t, w, t0.Add(2*time.Hour+time.Minute))
			back := res.Action == "switch_back" && res.Target == "primary"
			if back != tc.back {
				t.Fatalf("switch back %t, want %t: %+v", back, tc.back, res)
			}
			probed := false
			for _, pr := range w.probes[setup:] {
				probed = probed || strings.HasPrefix(pr, "primary:")
			}
			if probed != tc.back {
				t.Fatalf("primary probed %t: %v", probed, w.probes[setup:])
			}
		})
	}
}
