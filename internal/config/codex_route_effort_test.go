package config

import (
	"slices"
	"testing"
)

func codexEffortLoop(args ...string) Loop {
	return Loop{Routes: RoutesStandard, Agent: Agent{Adapter: "codex", Provider: "codex", Group: "example-first",
		Codex: &Codex{CLI: "codex", Workdir: "/private/example/app", Model: "example-small", ExtraArgs: args}}}
}

func codexEffortRoute(effort string) Route {
	return Route{ID: "example-route", Provider: "codex", Model: "example-model", Effort: effort, Group: "example-second", Enter: EnterHeadless}
}

func TestCodexRouteEffortWinsOverTheLoops(t *testing.T) {
	const low = `model_reasoning_effort="low"`
	for _, tc := range []struct {
		name         string
		loop         []string
		effort, want string
		kept         []string
		readable     bool
	}{
		{"loop states none", nil, "high", "high", nil, true},
		{"two arguments", []string{"-c", low}, "high", "high", nil, true},
		{"long", []string{"--config", low, "-c", "example.enabled=true"}, "high", "high", []string{"-c", "example.enabled=true"}, true},
		{"joined", []string{"-c" + low, "--config=" + low, "-c=" + low}, "high", "high", nil, true},
		{"spaced and quoted key", []string{"-c", `"model_reasoning_effort" = "low"`}, "high", "high", nil, true},
		{"beside another flag", []string{"--search", "-c", low}, "high", "high", []string{"--search"}, false},
		{"similar key kept", []string{"-c", "example.model_reasoning_effort=low"}, "high", "high", []string{"-c", "example.model_reasoning_effort=low"}, true},
		{"after the separator kept", []string{"--", "-c", low}, "high", "high", []string{"--", "-c", low}, false},
		{"route states none", []string{"-c", low}, "", "low", []string{"-c", low}, true},
		{"level outside the scale", nil, "example", "example", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := codexEffortLoop(tc.loop...)
			before := slices.Clone(tc.loop)
			list := Routes{Version: 1, Routes: []Route{codexEffortRoute(tc.effort)}}
			fb, skipped := list.Resolve(l)
			if fb == nil {
				t.Fatalf("left out: %+v", skipped)
			}
			c := fb.Candidates[0]
			if c.Effort() != tc.want || c.Codex.RouteEffort != tc.effort || !slices.Equal(c.Codex.ExtraArgs, tc.kept) || c.EffortReadable() != tc.readable {
				t.Errorf("effort %q, route effort %q, extra args %q, readable %t", c.Effort(), c.Codex.RouteEffort, c.Codex.ExtraArgs, c.EffortReadable())
			}
			if !slices.Equal(l.Codex.ExtraArgs, before) {
				t.Errorf("the loop's own arguments changed: %q", l.Codex.ExtraArgs)
			}
			rt, ok := RouteOf(l, c)
			again, resolved := ResolveSaved(l, rt, fb)
			if !ok || !resolved || rt.Effort != tc.effort || again.Codex.RouteEffort != tc.effort || !slices.Equal(again.Codex.ExtraArgs, tc.kept) {
				t.Errorf("saved %+v, resolved again %+v", rt, again.Codex)
			}
		})
	}
}

func TestOwnCopyWritesTheCodexRouteEffort(t *testing.T) {
	copied := func(effort string, args ...string) (*Fallbacks, *Fallbacks, error) {
		list := Routes{Version: 1, Routes: []Route{codexEffortRoute(effort)}}
		fb, _ := list.Resolve(codexEffortLoop(args...))
		own, err := fb.OwnCopy()
		return fb, own, err
	}
	fb, own, err := copied("high", "-c", "example.enabled=true")
	if err != nil {
		t.Fatal(err)
	}
	c := own.Candidates[0]
	if c.Codex.RouteEffort != "" || c.Effort() != "high" || !slices.Equal(c.Codex.ExtraArgs, []string{"-c", `model_reasoning_effort="high"`, "-c", "example.enabled=true"}) {
		t.Errorf("copy: %+v", c.Codex)
	}
	if fb.Candidates[0].Codex.RouteEffort != "high" {
		t.Error("the copy changed the resolved route")
	}
	l := codexEffortLoop()
	l.Routes = ""
	if rt, ok := RouteOf(l, c); !ok || rt.Effort != "high" {
		t.Errorf("described as a standard route: %+v", rt)
	}
	if _, _, err := copied("high", "--search"); err == nil {
		t.Error("a copy that loses the stated effort was accepted")
	}
}
