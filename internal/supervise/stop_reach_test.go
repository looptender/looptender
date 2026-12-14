package supervise

import (
	"testing"

	"github.com/looptender/looptender/internal/config"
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
