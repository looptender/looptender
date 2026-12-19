package supervise

import (
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestStopReachFollowsEachAdapter(t *testing.T) {
	stoppable := config.Agent{Adapter: config.CustomAdapter, Custom: &config.Custom{}}
	stoppable.Custom.Definition.Capabilities.CanBeStopped = true
	for name, tc := range map[string]struct {
		agent config.Agent
		want  StopReach
	}{
		"bb":                        {config.Agent{Adapter: "bb"}, StopCutsTurn},
		"claude":                    {config.Agent{Adapter: "claude"}, StopCutsTurn},
		"codex":                     {config.Agent{Adapter: "codex"}, StopCutsTurn},
		"cursor":                    {config.Agent{Adapter: "cursor"}, StopCutsTurn},
		"antigravity":               {config.Agent{Adapter: "antigravity"}, StopCutsTurn},
		"acp":                       {config.Agent{Adapter: "acp"}, StopCutsTurn},
		"process":                   {config.Agent{Adapter: "process", Process: &config.Process{}}, StopOnlyNextSend},
		"process with stop command": {config.Agent{Adapter: "process", Process: &config.Process{StopCommand: []string{"example-stop"}}}, StopCutsTurn},
		"defined":                   {config.Agent{Adapter: config.CustomAdapter, Custom: &config.Custom{}}, StopOnlyNextSend},
		"defined and stoppable":     {stoppable, StopCutsTurn},
		"sessionpipe":               {config.Agent{Adapter: config.SessionpipeAdapter}, StopOnlyChecks},
		"unknown":                   {config.Agent{Adapter: "example"}, StopReachUnknown},
	} {
		if got := StopReachOf(tc.agent); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestStopReachReadsTheRouteTheLoopIsOnNow(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Loop:        config.Loop{Name: "example-loop", StateDir: dir, Agent: config.Agent{Adapter: "claude"}},
		FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{{ID: "backup", Agent: config.Agent{Adapter: "process", Process: &config.Process{}}}}},
	}
	if got := CurrentStopReach(cfg); got != StopCutsTurn {
		t.Fatalf("on the first route: %s", got)
	}
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.ActiveTarget = "backup"
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	if got := CurrentStopReach(cfg); got != StopOnlyNextSend {
		t.Fatalf("on the fallback: %s", got)
	}
}
