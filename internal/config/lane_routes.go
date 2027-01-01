package config

import "fmt"

const MaxLaneRoutes = 8

type LaneRoute struct {
	ID    string `yaml:"id"`
	Agent `yaml:",inline"`
}

func (c *Config) LaneRoute(id string) (Agent, bool) {
	if c == nil {
		return Agent{}, false
	}
	for _, r := range c.Loop.LaneRoutes {
		if r.ID == id {
			return r.Agent, true
		}
	}
	return Agent{}, false
}

func (l Loop) laneRouteProblems() []error {
	if len(l.LaneRoutes) == 0 {
		return nil
	}
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !ObservedOnly(l.Adapter) {
		add("loop.lane_routes is for an observed sessionpipe loop, which has no route a lane can run on; any other loop runs lanes on its own routes")
		return errs
	}
	if len(l.LaneRoutes) > MaxLaneRoutes {
		add("loop.lane_routes lists %d routes; at most %d", len(l.LaneRoutes), MaxLaneRoutes)
	}
	seen := map[string]bool{}
	for i, r := range l.LaneRoutes {
		where := fmt.Sprintf("loop.lane_routes[%d].", i)
		switch {
		case !nameRE.MatchString(r.ID):
			add("%sid must be lowercase letters, digits, and hyphens", where)
		case r.ID == "primary":
			add("%sid \"primary\" is reserved", where)
		case seen[r.ID]:
			add("%sid %q is repeated", where, r.ID)
		}
		seen[r.ID] = true
		if r.Adapter != "claude" && r.Adapter != "codex" {
			add("%sadapter must be claude or codex: a lane route is a headless Claude Code or Codex route", where)
			continue
		}
		errs = append(errs, r.Agent.validate(where)...)
	}
	return errs
}
