package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func TestNativeLaneUsesCoordinatorOrderAndSkipsLimitedModels(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	x := tick{now: now, fb: &config.Fallbacks{}, reg: &health.Registry{Candidates: map[string]*health.Entry{}}}
	x.cfg = &config.Config{FallbackSet: x.fb}
	x.ctl.Enabled = true
	x.loop.Errors.FailoverOn = []string{"rate_limit"}
	x.loop.Errors.MaxReprompts = 3
	x.loop.SwitchBack.RetryEvery.Duration = time.Hour
	agent := func(model string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Model: model}}
	}
	x.loop.Agent = agent("first")
	for _, id := range []string{"second", "third", "fourth"} {
		x.fb.Candidates = append(x.fb.Candidates, config.Candidate{ID: id, Agent: agent(id)})
		x.reg.Record(id, probe.Result{OK: true, At: now})
	}
	x.st.ExactCut = map[string]int{"second": 1}
	lane := nativelane.Lane{Route: state.Primary}
	check := func(want string, limited []string) {
		t.Helper()
		got, ok := x.nativeLaneStep(lane, state.Primary, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, LimitWindow: decide.LimitWindow{Key: "seven_day_first"}}, limited)
		if got.ID != want || ok != (want != "") {
			t.Fatalf("got %q %t, want %q", got.ID, ok, want)
		}
	}
	summary := health.Evaluate(x.fb, x.reg, now, state.Primary, "")
	if id := x.firstUnskipped(state.Primary, summary, string(decide.ErrRateLimit)); id != "third" {
		t.Fatalf("coordinator picked %q", id)
	}
	check("third", nil)
	if _, ok := x.nativeLaneStep(lane, state.Primary, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, nil); ok {
		t.Error("Claude coordinator with no window allowed a move")
	}
	if step, ok := x.nativeLaneStep(lane, "third", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, LimitWindow: decide.LimitWindow{Key: "seven_day_first"}}, nil); !ok || step.ID != "fourth" {
		t.Errorf("coordinator limit: %q", step.ID)
	}
	f := nativelane.File{Lanes: []nativelane.Lane{{Route: "third", Limit: &nativelane.Limit{}, SettledAt: &now}}}
	limited, ok := x.limitedLaneModels(f, []state.UsageLimit{{Target: "fourth", MoveModel: "fourth", Window: decide.LimitWindow{Key: "seven_day_fourth"}, ResetsAt: now.Add(time.Hour)}})
	if !ok {
		t.Fatal("model limit held whole login")
	}
	check("second", limited)
	f.Lanes[0].Moves = []nativelane.Move{{FromModel: "second", At: now}}
	limited, _ = x.limitedLaneModels(f, nil)
	check("fourth", limited)
	f.Lanes[0].Limit.AllModels = true
	if _, ok := x.limitedLaneModels(f, nil); ok {
		t.Fatal("login limit ignored")
	}
	lane.Route = "third"
	check("fourth", nil)
	lane.Route = "unlisted"
	check("", nil)
	lane.Route = state.Primary
	listed := *x.fb
	listed.Candidates = x.fb.Candidates[:1]
	x.cfg.FallbackSet = &listed
	check("second", nil)
	lane.Route = "third"
	check("", nil)
	lane.Route = state.Primary
	x.cfg.FallbackSet = x.fb
	x.ctl.Paused = true
	check("", nil)
}

func TestNativeLaneLimitDoesNotCrossLogins(t *testing.T) {
	now := time.Now()
	agent := func(folder string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "first", Env: map[string]string{"CLAUDE_CONFIG_DIR": folder}}}
	}
	source := agent("/example/left")
	x := tick{now: now, fb: &config.Fallbacks{Candidates: []config.Candidate{{ID: "same", Agent: source}, {ID: "other", Agent: agent("/example/right")}}}}
	x.cfg = &config.Config{FallbackSet: x.fb}
	x.loop.Agent = source
	for _, target := range []string{"other", "removed"} {
		u := state.UsageLimit{Provider: "claude-code", Target: target, ResetsAt: now.Add(time.Hour), Window: decide.LimitWindow{Key: "five_hour"}}
		for _, a := range []config.Agent{source, agent("/example/right"), {Adapter: "codex", Codex: &config.Codex{}}} {
			x.loop.Agent = a
			_, ok := x.limitedLaneModels(nativelane.File{}, []state.UsageLimit{u})
			if ok != (a.Adapter == "codex") {
				t.Errorf("old limit on %s misapplied to %s", target, a.Adapter)
			}
		}
	}
	x.loop.Agent = source
	for _, id := range []string{"same", "other"} {
		_, ok := x.limitedLaneModels(nativelane.File{}, []state.UsageLimit{{Target: id, MoveLogin: nativelane.MoveLogin(map[string]config.Agent{"same": source, "other": agent("/example/right")}[id]), ResetsAt: now.Add(time.Hour), Window: decide.LimitWindow{Key: "five_hour"}}})
		if ok != (id == "other") {
			t.Errorf("scope for %s", id)
		}
	}
}
