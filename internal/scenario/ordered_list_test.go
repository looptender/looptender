package scenario

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	largeModel  = "example-large"
	mediumModel = "example-medium"
	smallModel  = "example-small"
	otherModel  = "example-other-provider"
	mediumStep  = "medium-step"
	smallStep   = "small-step"
	otherStep   = "other-provider"
)

func bbStep(id, model string) string {
	return fmt.Sprintf(`  - id: %s
    adapter: bb
    provider: claude-code
    group: %s
    bb: {thread: %s, cli: "%%[1]s/bb", switch_in_place: true, model: %s}
    probe: {model: %s, cli: "%%[1]s/claude"}
`, id, model, primaryThread, model, model)
}

const otherProviderStep = `  - id: other-provider
    adapter: bb
    provider: codex
    group: example-other-login
    bb: {new_thread: true, cli: "%[1]s/bb", model: example-other-provider}
    probe: {model: example-other-provider, cli: "%[1]s/codex"}
`

func headlessStep(w *World, id, agent, model string) string {
	provider, group := map[string]string{"claude": "claude-code", "codex": "codex"}[agent], model
	return fmt.Sprintf(`  - id: %s
    adapter: %s
    provider: %s
    group: %s
    %s: {workdir: %q, cli: "%%[1]s/%s", model: %s}
    probe: {model: %s, cli: "%%[1]s/%s"}
`, id, agent, provider, group, agent, w.Project, agent, model, model, agent)
}

func orderedList(l map[string]any) {
	l["group"], l["provider"] = largeModel, "claude-code"
	errs, _ := l["errors"].(map[string]any)
	if errs == nil {
		errs = map[string]any{}
		l["errors"] = errs
	}
	errs["failover_on"] = []string{"rate_limit"}
	l["switch_back"] = map[string]any{"enabled": true, "min_after": "1h", "retry_every": "30m", "min_on_route": "10m"}
}

func bbListLoop(w *World) *Thread {
	primary := w.Thread(primaryThread)
	primary.Provider = "claude-code"
	primary.Set("idle")
	primary.RunsModel(largeModel)
	w.Init("handoff", "switch_back", "await_user", "degraded")
	w.Fallbacks(fallbacksFile(bbStep(mediumStep, mediumModel), bbStep(smallStep, smallModel), otherProviderStep), func(l map[string]any) {
		orderedList(l)
		bb := l["bb"].(map[string]any)
		bb["model"] = largeModel
		l["probe"] = map[string]any{"cli": w.BinPath("claude"), "model": largeModel}
	})
	w.Control("enable")
	return primary
}

func (th *Thread) limitedOn(reset time.Time, models ...string) {
	for _, m := range models {
		th.w.ProbeLimited(m, true)
	}
	th.StartTurn()
	th.RateLimited(reset)
}

func sentOnce(s *Step, kind, thread string) error {
	n := 0
	for _, m := range s.Sent {
		if m.Kind == kind && m.Thread == thread {
			n++
		}
	}
	return check(n == 1 && len(s.Sent) == 1, "sent %+v, want one %s to %s", s.Sent, kind, thread)
}

func TestTheListIsWalkedStepByStepAndBackUpOnOneThread(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	primary := bbListLoop(w)
	lane := primary.Child("thr_example_lane")
	lane.Provider = "claude-code"
	lane.StartTurn()
	w.Advance(time.Minute)
	w.Tick()
	primary.StartTurn()

	for _, step := range []struct{ limited, id, model string }{
		{largeModel, mediumStep, mediumModel},
		{mediumModel, smallStep, smallModel},
	} {
		w.Advance(10 * time.Minute)
		primary.limitedOn(w.Now.Add(20*time.Hour), step.limited)
		s := w.Tick()
		w.Check(s, "one step down to "+step.id, all(action(s, "handoff"), targetIs(s, step.id, primaryThread), spawns(w, 0), sentOnce(s, "tell", primaryThread)))
		if primary.Model() != step.model {
			w.Failf(s, "the thread runs %s, want %s", primary.Model(), step.model)
		}
	}
	w.Advance(10 * time.Minute)
	primary.limitedOn(w.Now.Add(20*time.Hour), smallModel)
	s := w.Tick()
	w.Check(s, "on to the other provider with its lanes", all(action(s, "handoff"), spawns(w, 1), targetIs(s, otherStep, successor), childrenOf(w, successor, lane.ID)))

	created := w.Thread(successor)
	lane.FinishTurn()
	w.Advance(10 * time.Minute)
	created.FinishTurn()
	w.ProbeLimited(mediumModel, false)
	w.Advance(21 * time.Hour)
	s = w.Tick()
	for range 4 {
		if s.action() == "switch_back" {
			break
		}
		created.FinishTurn()
		w.Advance(time.Hour)
		s = w.Tick()
	}
	w.Check(s, "back up to the best step that is usable", all(action(s, "switch_back"), targetIs(s, mediumStep, primaryThread)))
	if primary.Model() != mediumModel {
		w.Failf(s, "the thread runs %s", primary.Model())
	}
	w.ProbeLimited(largeModel, false)
	for range 6 {
		primary.FinishTurn()
		w.Advance(4 * time.Hour)
		if s = w.Tick(); s.action() == "switch_back" {
			break
		}
	}
	w.Check(s, "back to the first step", all(action(s, "switch_back"), targetIs(s, "primary", primaryThread)))
	if primary.Model() != largeModel {
		w.Failf(s, "the thread runs %s", primary.Model())
	}
}

func TestALimitOnTheWholeLoginSkipsEveryStepOnIt(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	primary := bbListLoop(w)
	w.Advance(time.Minute)
	w.Tick()
	w.Advance(10 * time.Minute)
	primary.limitedOn(w.Now.Add(20*time.Hour), largeModel, mediumModel, smallModel)
	s := w.Tick()
	w.Check(s, "straight to the other provider", all(action(s, "handoff"), spawns(w, 1), targetIs(s, otherStep, successor), probedModels(s, mediumModel, smallModel, otherModel)))
	if primary.Model() != largeModel {
		w.Failf(s, "the thread was switched to %s", primary.Model())
	}
}

func headlessListLoop(w *World) {
	w.InitHeadless("claude", "handoff", "switch_back", "await_user", "degraded")
	w.Fallbacks(fallbacksFile(headlessStep(w, smallStep, "claude", smallModel), headlessStep(w, otherStep, "codex", otherModel)), func(l map[string]any) {
		orderedList(l)
		l["claude"].(map[string]any)["model"] = largeModel
		l["probe"] = map[string]any{"cli": w.BinPath("claude"), "model": largeModel}
	})
	w.Control("enable")
}

func ranModels(w *World) string {
	var got []string
	for _, st := range w.Journal {
		for _, m := range st.Sent {
			if m.Kind == "turn" {
				got = append(got, m.Thread+":"+m.Model+":"+map[bool]string{true: "resumed", false: "fresh"}[m.Mode != ""])
			}
		}
	}
	return strings.Join(got, " ")
}

func (w *World) until(target string, every time.Duration, checks int) *Step {
	w.t.Helper()
	var s *Step
	for range checks {
		w.Advance(every)
		if s = w.Tick(); s.Status.Target == target {
			return s
		}
	}
	w.Failf(s, "the loop stayed on %s, want %s", s.Status.Target, target)
	return s
}

func TestAHeadlessListGoesDownAndBackUpWithoutBB(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	headlessListLoop(w)
	w.Advance(time.Minute)
	w.Tick()
	w.ProbeLimited(largeModel, true)
	w.until(smallStep, 10*time.Minute, 4)
	w.ProbeLimited(smallModel, true)
	w.until(otherStep, 10*time.Minute, 4)
	w.ProbeLimited(smallModel, false)
	w.until(smallStep, time.Hour, 8)
	w.ProbeLimited(largeModel, false)
	w.until("primary", time.Hour, 12)
	t.Log(ranModels(w))
	if len(w.Journal[len(w.Journal)-1].Calls) != 0 {
		t.Fatal("a headless loop called bb")
	}
}

func TestAHeadlessLimitOnTheWholeLoginSkipsEveryStepOnIt(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	headlessListLoop(w)
	w.Advance(time.Minute)
	w.Tick()
	w.ProbeLimited(largeModel, true)
	w.ProbeLimited(smallModel, true)
	w.until(otherStep, 10*time.Minute, 4)
	if got := ranModels(w); strings.Contains(got, smallModel) {
		t.Fatalf("a turn ran on a spent step: %s", got)
	}
}

func TestALoopOnItsLastStepGoesBackUpWhenThatOneRunsOut(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	headlessListLoop(w)
	w.Advance(time.Minute)
	w.Tick()
	w.ProbeLimited(largeModel, true)
	w.ProbeLimited(smallModel, true)
	w.until(otherStep, 10*time.Minute, 4)
	w.ProbeLimited(otherModel, true)
	w.ProbeLimited(largeModel, false)
	w.until("primary", 10*time.Minute, 6)
}
