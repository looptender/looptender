package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"
)

func switchAgents() map[string]Agent {
	agents := map[string]Agent{
		"bb":           {Adapter: "bb", Provider: "claude-code", BB: &BB{Thread: "thr_example", Model: "example-medium", Reasoning: "medium"}},
		"claude":       {Adapter: "claude", Claude: &Claude{Workdir: "/srv/example", Model: "example-medium", Effort: "medium", ExtraArgs: []string{"--example"}}},
		"codex":        {Adapter: "codex", Codex: &Codex{Workdir: "/srv/example", Model: "example-medium", ExtraArgs: []string{"-c", `model_reasoning_effort="medium"`, "-c", "example=true"}}},
		"codex routed": {Adapter: "codex", Codex: &Codex{Workdir: "/srv/example", Model: "example-medium", RouteEffort: "medium"}},
		"cursor":       {Adapter: "cursor", Cursor: &Cursor{Workdir: "/srv/example", Model: "example-medium"}},
		"antigravity":  {Adapter: "antigravity", Antigravity: &Antigravity{Workdir: "/srv/example", Model: "example-medium", Effort: "medium"}},
		"sessionpipe":  {Adapter: "sessionpipe", Sessionpipe: &Sessionpipe{Session: "claude-code:example", EventsFile: "/srv/example/events"}},
		"process":      {Adapter: "process", Provider: "example", Process: &Process{StatusCommand: []string{"example"}, ResumeCommand: []string{"example"}}},
	}
	for name, a := range agents {
		a.applyDefaults()
		agents[name] = a
	}
	return agents
}

func agentBytes(t *testing.T, a Agent) string {
	t.Helper()
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEffectiveAgentReplacesOnlyTheNamedParts(t *testing.T) {
	from := time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	until := from.Add(12 * time.Hour)
	noEffort := []string{"cursor"}
	notOffered := []string{"sessionpipe", "process"}
	for name, agent := range switchAgents() {
		for _, part := range []struct {
			name, model, effort string
		}{{"model only", "example-large", ""}, {"effort only", "", "high"}, {"both", "example-large", "high"}} {
			t.Run(name+" "+part.name, func(t *testing.T) {
				original := agentBytes(t, agent)
				w := &SwitchWindow{Route: "primary", Provider: agent.Provider, Model: part.model, Effort: part.effort, From: from, Until: until}
				got, ok := EffectiveAgent("primary", agent, w, from)
				if agentBytes(t, agent) != original {
					t.Fatal("the route's own agent was changed")
				}
				if slices.Contains(notOffered, name) || part.effort != "" && slices.Contains(noEffort, name) {
					if ok || !reflect.DeepEqual(got, agent) {
						t.Fatalf("a part the route cannot take was accepted: %v %+v", ok, got)
					}
					return
				}
				wantModel, wantEffort := agent.Model(), agent.Effort()
				if part.model != "" {
					wantModel = part.model
				}
				if part.effort != "" {
					wantEffort = part.effort
				}
				if !ok || got.Model() != wantModel || got.Effort() != wantEffort {
					t.Fatalf("got %v %q %q, want %q %q", ok, got.Model(), got.Effort(), wantModel, wantEffort)
				}
				if part.model != "" {
					got = got.withModel(agent.Model())
				}
				if part.effort != "" && name != "codex" && name != "codex routed" {
					got = got.withSwitchEffort(agent.Effort())
				}
				if part.effort == "" || name != "codex" && name != "codex routed" {
					if agentBytes(t, got) != original {
						t.Fatalf("another part of the route changed:\n%s\n%s", agentBytes(t, got), original)
					}
				}
			})
		}
	}
}

func TestEffectiveAgentKeepsOtherCodexArguments(t *testing.T) {
	agent := switchAgents()["codex"]
	at := time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	got, ok := EffectiveAgent("primary", agent, &SwitchWindow{Route: "primary", Provider: "codex", Effort: "high", From: at, Until: at.Add(time.Hour)}, at)
	want := []string{"-c", `model_reasoning_effort="high"`, "-c", "example=true"}
	if !ok || !slices.Equal(got.Codex.ExtraArgs, want) || got.Codex.RouteEffort != "" {
		t.Fatalf("got %v %q", ok, got.Codex.ExtraArgs)
	}
}

func TestEffectiveAgentLeavesTheRouteUnchanged(t *testing.T) {
	from := time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	until := from.Add(12 * time.Hour)
	for name, agent := range switchAgents() {
		window := SwitchWindow{Route: "primary", Provider: agent.Provider, Model: "example-large", From: from, Until: until}
		other, empty := window, window
		other.Provider, empty.Model = "example-other", ""
		for _, c := range []struct {
			name  string
			route string
			w     *SwitchWindow
			at    time.Time
		}{
			{"no record", "primary", nil, from},
			{"another route", "example-fallback", &window, from},
			{"another provider", "primary", &other, from},
			{"no named part", "primary", &empty, from},
			{"before the window", "primary", &window, from.Add(-time.Second)},
			{"at the end time", "primary", &window, until},
			{"after the window", "primary", &window, until.Add(time.Hour)},
		} {
			t.Run(name+" "+c.name, func(t *testing.T) {
				original := agentBytes(t, agent)
				got, ok := EffectiveAgent(c.route, agent, c.w, c.at)
				if !ok || agentBytes(t, got) != original || !reflect.DeepEqual(got, agent) {
					t.Fatalf("the agent changed: %v %s", ok, agentBytes(t, got))
				}
			})
		}
	}
}

func TestEffectiveAgentKeepsTheRoutesOwnChecks(t *testing.T) {
	at := time.Date(2030, 1, 2, 15, 0, 0, 0, time.UTC)
	agents := switchAgents()
	for _, c := range []struct {
		name, agent, model, effort string
	}{
		{"an Opus model on Antigravity", "antigravity", "example-opus", ""},
		{"an Antigravity model that is no option", "antigravity", "Example Large", ""},
		{"an effort Claude Code does not have", "claude", "", "example"},
		{"an effort Codex does not have", "codex", "", "example"},
		{"a good model with a bad effort", "claude", "example-large", "example"},
	} {
		t.Run(c.name, func(t *testing.T) {
			agent := agents[c.agent]
			w := &SwitchWindow{Route: "primary", Provider: agent.Provider, Model: c.model, Effort: c.effort, From: at, Until: at.Add(time.Hour)}
			got, ok := EffectiveAgent("primary", agent, w, at)
			if ok || !reflect.DeepEqual(got, agent) {
				t.Fatalf("accepted: %v %q %q", ok, got.Model(), got.Effort())
			}
		})
	}
}
