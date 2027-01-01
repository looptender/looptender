package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestLaneRoutes(t *testing.T) {
	observed := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe: {session: \"claude-code:example\", events_file: /example/events.jsonl}\n"
	headless := "version: 1\nloop:\n  name: example-headless\n  state_dir: state\n  prompt: Continue the fictional task.\n  adapter: claude\n  claude: {workdir: /example/app}\n"
	claudeRoute := "    - id: lane-docs\n      adapter: claude\n      claude: {workdir: /example/app, model: example-model}\n"
	codexRoute := "    - id: lane-codex\n      adapter: codex\n      codex: {workdir: /example/app, sandbox: workspace-write}\n"
	many := ""
	for i := range MaxLaneRoutes + 1 {
		many += fmt.Sprintf("    - id: lane-%d\n      adapter: claude\n      claude: {workdir: /example/app}\n", i)
	}
	for name, tc := range map[string]struct {
		body, want string
	}{
		"a Claude Code and a Codex lane route": {observed + "  lane_routes:\n" + claudeRoute + codexRoute, ""},
		"no lane routes":                       {observed, ""},
		"a loop that is not observed":          {headless + "  lane_routes:\n" + claudeRoute, "loop.lane_routes is for an observed sessionpipe loop"},
		"more than the cap":                    {observed + "  lane_routes:\n" + many, "at most 8"},
		"the reserved ID":                      {observed + "  lane_routes:\n" + strings.Replace(claudeRoute, "lane-docs", "primary", 1), `id "primary" is reserved`},
		"a repeated ID":                        {observed + "  lane_routes:\n" + claudeRoute + claudeRoute, `id "lane-docs" is repeated`},
		"an ID that is not a name":             {observed + "  lane_routes:\n" + strings.Replace(claudeRoute, "lane-docs", "Lane_Docs", 1), "loop.lane_routes[0].id must be lowercase"},
		"a BB thread":                          {observed + "  lane_routes:\n    - id: lane-bb\n      adapter: bb\n      bb: {thread: thr_example1}\n", "adapter must be claude or codex"},
		"another observed session":             {observed + "  lane_routes:\n    - id: lane-observed\n      adapter: sessionpipe\n      sessionpipe: {session: \"claude-code:other\", events_file: /example/other.jsonl}\n", "adapter must be claude or codex"},
		"a route missing its settings":         {observed + "  lane_routes:\n    - id: lane-docs\n      adapter: claude\n", "loop.lane_routes[0].claude is required"},
		"a key-shaped variable":                {observed + "  lane_routes:\n    - id: lane-docs\n      adapter: claude\n      claude: {workdir: /example/app, env: {ANTHROPIC_API_KEY: fictional}}\n", "ANTHROPIC_API_KEY"},
	} {
		cfg, err := Parse([]byte(tc.body))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		case tc.want == "" && strings.Contains(tc.body, "lane_routes"):
			if a, ok := cfg.LaneRoute("lane-docs"); !ok || a.Adapter != "claude" || a.Claude.Model != "example-model" {
				t.Errorf("%s: lane-docs resolves to %+v %v", name, a, ok)
			}
			if _, ok := cfg.LaneRoute("primary"); ok {
				t.Errorf("%s: primary resolves as a lane route", name)
			}
			if cfg.FallbackSet != nil || cfg.Loop.HasRouteList() {
				t.Errorf("%s: lane routes became routes of the loop", name)
			}
		}
	}
}
