package main

import (
	"net/http"
	"os"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testpath"
)

var meteredFirstStandardRoutes = testpath.InText(`version: 1
routes:
  - {id: std-metered, provider: claude-code, model: claude-sonnet-5-5, group: std-a, enter: headless, billing: metered, account_dir: /private/example/gateway}
  - {id: std-local, provider: claude-code, model: claude-sonnet-5-5, group: std-b, enter: headless, billing: local, account_dir: /private/example/local}
`, "/private/example")

func TestStudioLanesRefuseAMeteredStandardRoute(t *testing.T) {
	env, base := newSuccessorAskEnv(t, "claude-opus-5-5", "high")
	if err := os.WriteFile(env.routesPath, []byte(meteredFirstStandardRoutes), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(env.entry.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	lanes, _, err := nativelane.Load(env.entry.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := env.handler.changes.resolveStudioWorkRoute(cfg, lanes, "std-metered", env.repo); err == nil {
		t.Error("a new lane was accepted on a metered standard route")
	}
	route, _, agent, err := env.handler.changes.resolveStudioWorkRoute(cfg, lanes, "", env.repo)
	if err != nil || route != "std-local" || agent.Billing != "local" {
		t.Errorf("default lane route %q billed as %q: %v", route, agent.Billing, err)
	}
	for route, want := range map[string]int{"std-metered": http.StatusBadRequest, "std-local": http.StatusOK} {
		w := env.post(base+"prepare", map[string]any{"route": route, "spawnSuccessor": true}, env.formToken(), env.session)
		if w.Code != want {
			t.Errorf("checkpoint with a successor on %s: %d %s", route, w.Code, w.Body.String())
		}
	}
}
