package supervise

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func effortWorld(t *testing.T, list string) *world {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Agent = config.Agent{Adapter: "codex", Provider: "codex", Group: "example-first", Codex: &config.Codex{CLI: "codex", Workdir: "/private/example/app", Model: "example-small"}}
	w.cfg.Loop.Routes = config.RoutesStandard
	r, err := config.ParseRoutes([]byte("version: 1\nredundancy: {min_healthy: 0, span: none}\nprobe: {every: 4h, ttl: 6h, timeout: 1s}\nroutes:\n" + list))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(w.cfg.Loop)
	w.cfg.FallbackSet = fb
	w.cfg.RouteList = config.RouteStatus{Source: config.RoutesStandard, Skipped: skipped, Digest: "example-digest"}
	w.probeOK["with-effort"], w.probeOK["plain"] = true, true
	return w
}

const (
	effortRoute = "  - {id: with-effort, provider: codex, model: example-model, effort: high, group: example-second, enter: headless}\n"
	plainRoute  = "  - {id: plain, provider: codex, model: example-model, group: example-third, enter: headless}\n"
)

func TestCodexRouteWithAnEffortMovesNothingByItself(t *testing.T) {
	checks := func(t *testing.T, list, on string) []string {
		w := effortWorld(t, list)
		before := state.File{RoutesDigest: "example-digest", LastSendAttemptAt: t0.Add(-time.Minute)}
		if on != state.Primary {
			before.ActiveTarget, before.LastHandoffAt = on, t0.Add(-24*time.Hour)
		}
		if err := state.Save(w.dir, before); err != nil {
			t.Fatal(err)
		}
		current := &fakeAdapter{}
		w.adapters[on] = current
		var seen []string
		for i, obs := range []decide.State{decide.Active, decide.Idle, decide.Active, decide.Idle} {
			current.obs = decide.Observation{State: obs}
			res := runTick(t, w, t0.Add(time.Duration(i)*time.Minute))
			if res.Target != on || res.Handoff != nil {
				t.Fatalf("check %d left the route: %+v", i, res)
			}
			seen = append(seen, fmt.Sprintf("%s %s, %d sent", res.Action, res.Target, len(current.sent)))
		}
		if other := w.adapters["with-effort"]; other != nil && len(other.sent) != 0 {
			t.Fatal("the route was sent a message")
		}
		return seen
	}
	for _, on := range []string{state.Primary, "plain"} {
		t.Run(on, func(t *testing.T) {
			leftOut, usable := checks(t, plainRoute, on), checks(t, effortRoute+plainRoute, on)
			if !slices.Equal(leftOut, usable) {
				t.Errorf("checks with the route left out %q, with it usable %q", leftOut, usable)
			}
		})
	}
}

func TestCodexRouteWithAnEffortKeepsTheExistingRules(t *testing.T) {
	for _, tc := range []struct {
		name, list, target string
		prepare            func(*testing.T, *world)
	}{
		{"usable at a limit", effortRoute, "with-effort", nil},
		{"switched off", strings.Replace(effortRoute, "enter: headless", "enter: headless, disabled: true", 1), state.Primary, nil},
		{"same usage limit", strings.Replace(effortRoute, "example-second", "example-first", 1), state.Primary, nil},
		{"failed probe", effortRoute, state.Primary, func(_ *testing.T, w *world) { w.probeOK["with-effort"] = false }},
		{"handoff off", effortRoute, state.Primary, func(_ *testing.T, w *world) { w.cfg.Loop.Errors.FailoverOn = nil }},
		{"paused", effortRoute, state.Primary, func(t *testing.T, w *world) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := effortWorld(t, tc.list)
			reg := &health.Registry{Candidates: map[string]*health.Entry{}}
			reg.Record("with-effort", probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
			if err := reg.Save(w.dir); err != nil {
				t.Fatal(err)
			}
			w.primary(limited)
			if tc.prepare != nil {
				tc.prepare(t, w)
			}
			if res := runTick(t, w, t0); res.Target != tc.target || (res.Action == "handoff") != (tc.target != state.Primary) {
				t.Fatalf("%+v %+v", res, res.Handoff)
			}
		})
	}
}

func TestSwitchBackMayReturnToACodexRouteWithAnEffort(t *testing.T) {
	w := effortWorld(t, effortRoute+plainRoute)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	if err := state.Save(w.dir, state.File{RoutesDigest: "example-digest", ActiveTarget: "plain", TargetSetBy: state.SetByHandoff, LastHandoffAt: t0.Add(-24 * time.Hour), PrimaryResetsAt: t0.Add(24 * time.Hour), LastSendAttemptAt: t0.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	w.adapters["plain"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	res := runTick(t, w, t0)
	if res.Action != "switch_back" || res.Target != "with-effort" || probeCount(w.probes, "with-effort:exact") != 1 {
		t.Fatalf("%+v probes %v", res, w.probes)
	}
}
