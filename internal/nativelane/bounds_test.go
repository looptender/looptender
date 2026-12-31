package nativelane

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func boundedRoute(model, effort string) config.Agent {
	a := codexRoute("workspace-write")
	a.Codex.Model, a.Codex.ExtraArgs = model, config.CodexEffortArgs(effort)
	return a
}

func TestEveryLaneStartChecksTheBoundsBeforeCreatingAnything(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	bounds := config.LaneBounds{Ceiling: "high", Policy: &config.ModelPolicy{Lanes: []config.ModelAllow{{Provider: "codex", Model: "example-model", Effort: []string{"medium", "xhigh"}}}}}
	for _, tc := range []struct {
		name, model, effort, rule string
	}{
		{"inside both", "example-model", "medium", ""},
		{"a model outside the policy", "example-model-other", "medium", "loop.model_policy.lanes"},
		{"an effort outside the policy", "example-model", "high", "loop.model_policy.lanes"},
		{"an effort above the ceiling", "example-model", "xhigh", "owner effort ceiling"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := boundedRoute(tc.model, tc.effort)
			refused := tc.rule != ""

			dir := t.TempDir()
			enableCodex(t, dir, 2, 3)
			r := codexRequest(t, dir, "docs")
			r.Agent, r.Bounds = agent, bounds
			direct := &fakeSpawn{}
			_, err := Spawn(context.Background(), r, direct.deps(now))
			_, statErr := os.Stat(LaneDir(dir, "docs"))
			if errors.Is(err, config.ErrLaneOutsideBounds) != refused || (err != nil) != refused || (len(direct.started) == 0) != refused || (len(direct.gitCalls) == 0) != refused || os.IsNotExist(statErr) != refused {
				t.Fatalf("spawn: %v, %d started, git %v, lane folder %v", err, len(direct.started), direct.gitCalls, statErr)
			}
			if refused && !strings.Contains(err.Error(), tc.rule) {
				t.Errorf("%q does not name %q", err, tc.rule)
			}

			dir = t.TempDir()
			enableCodex(t, dir, 2, 3)
			r.StateDir = dir
			if _, err := RequestSpawn(r, now); errors.Is(err, config.ErrLaneOutsideBounds) != refused || (err != nil) != refused || (checkedPendingCount(t, dir) == 0) != refused {
				t.Fatalf("request: %v, %d pending", err, checkedPendingCount(t, dir))
			}

			dir = t.TempDir()
			enableCodex(t, dir, 2, 3)
			r.StateDir, r.Bounds = dir, config.LaneBounds{}
			if _, err := RequestSpawn(r, now); err != nil {
				t.Fatal(err)
			}
			supervisor := &fakeSpawn{}
			deps := startDeps(supervisor, now, true)
			deps.Bounds = func() config.LaneBounds { return bounds }
			out, err := StartRequested(context.Background(), dir, "example-loop", func(string) (config.Agent, bool) { return agent, true }, deps)
			if err != nil || len(out) != 1 || (out[0].Refused != "") != refused || !strings.Contains(out[0].Refused, tc.rule) || (len(supervisor.started) == 0) != refused || checkedPendingCount(t, dir) != 0 || (len(Refusals(dir)) == 1) != refused {
				t.Fatalf("supervisor: %v, %+v, %d started, refusals %+v", err, out, len(supervisor.started), Refusals(dir))
			}
		})
	}
}

func TestLaneBoundsCompareTheProviderTheRouteNames(t *testing.T) {
	allow := func(provider string) config.LaneBounds {
		return config.LaneBounds{Policy: &config.ModelPolicy{Lanes: []config.ModelAllow{{Provider: provider, Model: "example-model"}}}}
	}
	for _, tc := range []struct {
		named, allowed string
		refused        bool
	}{
		{"", "claude-code", false},
		{"", "codex", true},
		{"example-provider", "example-provider", false},
		{"example-provider", "claude-code", true},
	} {
		r := Request{Route: "primary", Bounds: allow(tc.allowed), Agent: config.Agent{Adapter: "claude", Provider: tc.named, Claude: &config.Claude{Model: "example-model"}}}
		if err := checkBounds(r); (err != nil) != tc.refused {
			t.Errorf("route naming %q against %q: %v", tc.named, tc.allowed, err)
		}
	}
}
