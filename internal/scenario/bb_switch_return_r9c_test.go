package scenario

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	r9cPrimaryLane          = "thr_example_lane_primary"
	r9cAltNetLane           = "thr_example_lane_alt_net"
	r9cAltRestrictedLane    = "thr_example_lane_alt_restricted"
	r9cAltUnreadableLane    = "thr_example_lane_alt_unreadable"
	r9cExistingFallbackSpec = `  - id: claude-other-account
    adapter: bb
    provider: claude-code
    group: claude-account-b
    bb: {thread: thr_example_alt, cli: "%[1]s/bb", model: example-alt-model, reasoning: medium, children: {retry_errored: true}}
    probe: {model: example-probe-model, cli: "%[1]s/claude"}
`
)

func (th *Thread) Refused() {
	th.Event("provider/error", map[string]any{
		"willRetry": false,
		"errorInfo": map[string]any{"category": "policy", "httpStatusCode": nil, "providerCode": "cyberPolicy"},
	})
	th.Set("error")
}

func (th *Thread) Restricted() {
	th.Event("provider/error", map[string]any{
		"willRetry": false,
		"errorInfo": map[string]any{"category": "unauthorized", "httpStatusCode": 403, "providerCode": "permission_denied"},
	})
	th.Set("error")
}

func (th *Thread) UnknownError() {
	th.Event("provider/error", map[string]any{
		"willRetry": false,
		"errorInfo": map[string]any{"category": "unknown", "httpStatusCode": nil, "providerCode": "unknown"},
	})
	th.Set("error")
}

func (th *Thread) CorruptLogError() {
	if err := os.WriteFile(filepath.Join(th.w.world, th.ID+".log"), []byte("{not-json"), 0o600); err != nil {
		th.w.t.Fatal(err)
	}
	th.Set("error")
}

func r9cLimitLoop(w *World) (*Thread, *Thread) {
	w.Thread(altThread)
	w.Init("handoff", "switch_back", "await_user", "degraded", "recovered", "child_recovery", "complete")
	w.Fallbacks(fallbacksFile(r9cExistingFallbackSpec), func(l map[string]any) {
		l["group"] = "claude-account-a"
		bb, _ := l["bb"].(map[string]any)
		bb["children"] = map[string]any{"retry_errored": true}
		errs, _ := l["errors"].(map[string]any)
		errs["failover_on"] = []string{"rate_limit"}
		l["switch_back"] = map[string]any{"enabled": true, "min_after": "1h", "retry_every": "30m"}
		l["probe"] = map[string]any{"cli": w.BinPath("claude")}
	})
	return w.Thread(primaryThread), w.Thread(altThread)
}

func retryHasNoMessage(s *Step) error {
	for _, m := range s.Sent {
		if m.Kind == "retry" && m.Message != "" {
			return fmt.Errorf("retry to %s carried %d bytes", m.Thread, len(m.Message))
		}
	}
	return nil
}

func laneStats(s *Step, wantRetried int, wantNotRetried map[string]int) error {
	raw, ok := s.Tick["lanes"].(map[string]any)
	if !ok {
		return fmt.Errorf("tick output missing lanes object: %v", s.Tick["lanes"])
	}
	gotRetried, _ := raw["retried"].(float64)
	if int(gotRetried) != wantRetried {
		return fmt.Errorf("lanes.retried = %d, want %d", int(gotRetried), wantRetried)
	}
	gotNotRetried, _ := raw["notRetried"].(map[string]any)
	if len(gotNotRetried) != len(wantNotRetried) {
		return fmt.Errorf("lanes.notRetried = %v, want %v", gotNotRetried, wantNotRetried)
	}
	for k, want := range wantNotRetried {
		got, _ := gotNotRetried[k].(float64)
		if int(got) != want {
			return fmt.Errorf("lanes.notRetried[%s] = %d, want %d", k, int(got), want)
		}
	}
	return nil
}

func TestScenarioBBSwitchReturnWithLaneRecovery(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	primary, alt := r9cLimitLoop(w)
	w.Control("enable")

	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake on primary", all(
		action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}),
		probedModels(s, probeModel), noReports(s), holds(s), targetIs(s, "primary", primaryThread),
	))

	primaryLane := primary.Child(r9cPrimaryLane)
	primaryLane.StartTurn()
	w.Advance(4 * time.Minute)
	s = w.Tick()
	w.Check(s, "primary and lane working", all(
		action(s, "none"), nothingSent(s), noReports(s), targetIs(s, "primary", primaryThread),
	))

	w.Advance(5 * time.Minute)
	reset := w.Now.Add(5 * time.Hour)
	primaryLane.NetworkError(false)
	primary.RateLimited(reset)
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "handoff at structured limit while primary lane is errored", all(
		action(s, "handoff"), probedModels(s, altModel),
		ranBB(s, "thread", "update", altThread, "--json", "--model", altModel, "--reasoning-level", "medium"),
		sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}),
		sentContains(s, "rate_limit"), nothingSentTo(s, r9cPrimaryLane),
		reported(s, "keepgoing.handoff"), holds(s), targetIs(s, altCandidate, altThread),
	))

	altLaneNet := alt.Child(r9cAltNetLane)
	altLaneRestricted := alt.Child(r9cAltRestrictedLane)
	altLaneUnreadable := alt.Child(r9cAltUnreadableLane)
	altLaneNet.StartTurn()
	altLaneRestricted.StartTurn()
	altLaneUnreadable.StartTurn()
	w.Advance(10 * time.Minute)
	w.Commit("feat: fictional fallback step 1")
	s = w.Tick()
	w.Check(s, "fallback and direct lanes working", all(
		action(s, "none"), nothingSent(s), notProbed(s, cliDefault),
		reported(s, "keepgoing.degraded"), holds(s), targetIs(s, altCandidate, altThread),
	))

	altLaneNet.NetworkError(false)
	altLaneRestricted.Restricted()
	altLaneUnreadable.CorruptLogError()
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "lane recovery retries only transient lane and skips restricted or unreadable lanes", all(
		action(s, "none"),
		sentExactly(s, Send{Kind: "retry", Thread: r9cAltNetLane}),
		retryHasNoMessage(s),
		nothingSentTo(s, r9cAltRestrictedLane),
		nothingSentTo(s, r9cAltUnreadableLane),
		noTellTo(s, r9cAltNetLane),
		noTellTo(s, r9cAltRestrictedLane),
		noTellTo(s, r9cAltUnreadableLane),
		laneStats(s, 1, map[string]int{"declined": 1, "unknown": 1}),
		reported(s, "keepgoing.child_recovery"),
		holds(s), targetIs(s, altCandidate, altThread),
	))

	w.Advance(2 * time.Minute)
	s = w.Tick()
	w.Check(s, "active recovered lane is not double-retried", all(
		action(s, "none"), nothingSent(s), noReports(s), targetIs(s, altCandidate, altThread),
	))

	altLaneNet.NetworkError(false)
	w.Advance(3 * time.Minute)
	s = w.Tick()
	w.Check(s, "re-errored lane inside backoff is not double-retried", all(
		action(s, "none"), nothingSent(s), noReports(s), targetIs(s, altCandidate, altThread),
	))

	w.Advance(10 * time.Minute)
	s = w.Tick()
	w.Check(s, "re-errored lane retried once after backoff passes", all(
		action(s, "none"),
		sentExactly(s, Send{Kind: "retry", Thread: r9cAltNetLane}),
		retryHasNoMessage(s),
		nothingSentTo(s, r9cAltRestrictedLane),
		nothingSentTo(s, r9cAltUnreadableLane),
		targetIs(s, altCandidate, altThread),
	))

	altLaneNet.FinishTurn()
	w.Advance(time.Hour)
	w.Commit("feat: fictional fallback step 2")
	alt.FinishTurn()
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "no switch-back before primary reset", all(
		action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}),
		notProbed(s, cliDefault), targetIs(s, altCandidate, altThread),
	))

	w.At(reset.Add(10 * time.Minute))
	w.Commit("feat: fictional fallback step before return")
	alt.FinishTurn()
	primary.FinishTurn()
	w.ProbeLimited("default", true)
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "failed primary probe keeps loop on fallback", all(
		action(s, "wake"), probedModels(s, cliDefault),
		sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}),
		holds(s), targetIs(s, altCandidate, altThread),
	))

	w.ProbeLimited("default", false)
	w.Advance(35 * time.Minute)
	w.Commit("feat: fictional fallback final step")
	alt.FinishTurn()
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "switch-back after reset and confirmed primary probe", all(
		action(s, "switch_back"), probedModels(s, cliDefault),
		sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}),
		reported(s, "keepgoing.switch_back"), holds(s), targetIs(s, "primary", primaryThread),
	))

	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "redundancy recovered after return", all(
		action(s, "none"), nothingSent(s), reported(s, "keepgoing.recovered"),
		probedModels(s, probeModel), targetIs(s, "primary", primaryThread),
	))

	primaryLane.StartTurn()
	w.Advance(4 * time.Minute)
	s = w.Tick()
	w.Check(s, "primary lane working after return", all(
		action(s, "none"), nothingSent(s), targetIs(s, "primary", primaryThread),
	))

	primaryLane.NetworkError(false)
	w.Advance(2 * time.Minute)
	s = w.Tick()
	w.Check(s, "primary lane recovered cleanly after return", all(
		action(s, "none"),
		sentExactly(s, Send{Kind: "retry", Thread: r9cPrimaryLane}),
		retryHasNoMessage(s),
		noTellTo(s, r9cPrimaryLane),
		targetIs(s, "primary", primaryThread),
	))

	w.Advance(2 * time.Minute)
	s = w.Tick()
	w.Check(s, "primary lane not double-retried after recovery", all(
		action(s, "none"), nothingSent(s), targetIs(s, "primary", primaryThread),
	))

	primaryLane.FinishTurn()
	w.Advance(10 * time.Minute)
	w.Commit("feat: fictional final step on primary")
	primary.FinishTurn()
	s = w.AgentRuns("complete", "--note", "Fictional BB R9c switch and return verified")
	w.Check(s, "complete", all(exit(s, 0), holds(s, "completed"), reported(s, "keepgoing.complete")))
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "completed loop queries nothing", all(action(s, "none"), nothingSent(s), noCalls(s)))
	w.Check(s, "restricted lane never received any send", journeySends(w, r9cAltRestrictedLane))
	w.Check(s, "unreadable lane never received any send", journeySends(w, r9cAltUnreadableLane))
	w.Check(s, "transient fallback lane received only two retries", journeySends(w, r9cAltNetLane, "retry", "retry"))
	w.Check(s, "primary lane received only one retry", journeySends(w, r9cPrimaryLane, "retry"))
}

func TestScenarioBBSwitchReturnR9cNegativeControls(t *testing.T) {
	t.Parallel()
	t.Run("refusal never moves and holds", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, _ := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "first wake", all(action(s, "wake"), targetIs(s, "primary", primaryThread)))

		primary.Refused()
		continued := 0
		for i := 0; i < 40 && !s.Status.Control.AwaitingUser; i++ {
			w.Advance(15 * time.Minute)
			s = w.Tick()
			w.Check(s, "refusal never moves to fallback", all(
				targetIs(s, "primary", primaryThread),
				notProbed(s, altModel),
				nothingSentTo(s, altThread),
				notReported(s, "keepgoing.handoff"),
			))
			for _, m := range s.Sent {
				continued++
				w.Check(s, "refusal continues on primary only", check(
					m.Kind == "tell" && m.Thread == primaryThread,
					"sent %s to %s, want tell to %s", m.Kind, m.Thread, primaryThread,
				))
			}
			if primary.Status() == "active" {
				primary.Refused()
			}
		}
		w.Check(s, "ten refusals hold for a person", all(
			holds(s, "awaitingUser"), reported(s, "keepgoing.await_user"),
			targetIs(s, "primary", primaryThread),
			check(continued == 9, "%d continues after first refusal, want 9", continued),
		))
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "held after refusals", all(
			action(s, "none"), nothingSent(s), noCalls(s), holds(s, "awaitingUser"),
			targetIs(s, "primary", primaryThread),
		))
		w.Check(s, "fallback never received any send", journeySends(w, altThread))
	})

	t.Run("restriction never moves and holds immediately", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, _ := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "first wake", all(action(s, "wake"), targetIs(s, "primary", primaryThread)))

		w.Advance(5 * time.Minute)
		primary.Restricted()
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "restriction holds immediately without failover", all(
			nothingSent(s), probedModels(s), holds(s, "awaitingUser"),
			reported(s, "keepgoing.await_user"), notReported(s, "keepgoing.handoff"),
			targetIs(s, "primary", primaryThread),
		))
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "held after restriction", all(
			action(s, "none"), nothingSent(s), noCalls(s), holds(s, "awaitingUser"),
			targetIs(s, "primary", primaryThread),
		))
		w.Check(s, "fallback never received any send", journeySends(w, altThread))
	})

	t.Run("unknown error never moves and holds", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, _ := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "first wake", all(action(s, "wake"), targetIs(s, "primary", primaryThread)))

		primary.UnknownError()
		retries := 0
		for i := 0; i < 8 && !s.Status.Control.AwaitingUser; i++ {
			w.Advance(15 * time.Minute)
			s = w.Tick()
			w.Check(s, "unknown error never moves to fallback", all(
				targetIs(s, "primary", primaryThread),
				notProbed(s, altModel),
				nothingSentTo(s, altThread),
				notReported(s, "keepgoing.handoff"),
			))
			for _, m := range s.Sent {
				retries++
				w.Check(s, "unknown error retries primary only", check(
					m.Kind == "retry" && m.Thread == primaryThread,
					"sent %s to %s, want retry to %s", m.Kind, m.Thread, primaryThread,
				))
			}
			if primary.Status() == "active" {
				primary.UnknownError()
			}
		}
		w.Check(s, "unknown error holds after bounded retries", all(
			holds(s, "awaitingUser"), reported(s, "keepgoing.await_user"),
			targetIs(s, "primary", primaryThread),
			check(retries == 3, "%d retries before hold, want 3", retries),
		))
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "held after unknown error", all(
			action(s, "none"), nothingSent(s), noCalls(s), holds(s, "awaitingUser"),
			targetIs(s, "primary", primaryThread),
		))
		w.Check(s, "fallback never received any send", journeySends(w, altThread))
	})

	t.Run("pause wins over switch, lane retry, and return", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, alt := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "first wake", all(action(s, "wake"), targetIs(s, "primary", primaryThread)))

		primaryLane := primary.Child(r9cPrimaryLane)
		primaryLane.StartTurn()
		w.Advance(4 * time.Minute)
		w.Tick()

		reset := w.Now.Add(5 * time.Hour)
		primaryLane.NetworkError(false)
		primary.RateLimited(reset)
		w.Control("pause")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "pause wins over due handoff and lane retry", all(
			action(s, "none"), nothingSent(s), noCalls(s), probedModels(s),
			holds(s, "paused"), targetIs(s, "primary", primaryThread),
		))

		w.Control("resume")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "resume performs held-back handoff", all(
			action(s, "handoff"), probedModels(s, altModel),
			sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}),
			holds(s), targetIs(s, altCandidate, altThread),
		))

		altLane := alt.Child(r9cAltNetLane)
		altLane.StartTurn()
		w.Advance(5 * time.Minute)
		w.Tick()

		altLane.NetworkError(false)
		w.Control("pause")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "pause wins over due lane retry on fallback", all(
			action(s, "none"), nothingSent(s), noCalls(s), probedModels(s),
			holds(s, "paused"), targetIs(s, altCandidate, altThread),
		))

		w.Control("resume")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "resume retries fallback lane once", all(
			action(s, "none"), sentExactly(s, Send{Kind: "retry", Thread: r9cAltNetLane}),
			retryHasNoMessage(s), holds(s), targetIs(s, altCandidate, altThread),
		))

		altLane.FinishTurn()
		w.At(reset.Add(10 * time.Minute))
		w.Commit("feat: fictional fallback step before paused return")
		alt.FinishTurn()
		primary.FinishTurn()
		w.Control("pause")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "pause wins over due switch-back", all(
			action(s, "none"), nothingSent(s), noCalls(s), probedModels(s),
			holds(s, "paused"), targetIs(s, altCandidate, altThread),
		))

		w.Control("resume")
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "resume performs held-back switch-back", all(
			action(s, "switch_back"), probedModels(s, cliDefault),
			sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}),
			reported(s, "keepgoing.switch_back"), holds(s), targetIs(s, "primary", primaryThread),
		))
	})

	t.Run("stop wins over switch and lane retry", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, _ := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		w.Tick()

		primaryLane := primary.Child(r9cPrimaryLane)
		primaryLane.StartTurn()
		w.Advance(4 * time.Minute)
		w.Tick()

		primaryLane.NetworkError(false)
		primary.RateLimited(w.Now.Add(5 * time.Hour))
		s := w.Control("stop")
		w.Check(s, "stop accepted", exit(s, 0))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "stop wins over due handoff and lane retry", all(
			nothingSent(s), probedModels(s), holds(s, "stop"),
			targetIs(s, "primary", primaryThread),
		))
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "stopped loop sends and probes nothing", all(
			action(s, "none"), reasonIs(s, "stop requested; session not running"),
			nothingSent(s), probedModels(s), holds(s, "stop"),
			targetIs(s, "primary", primaryThread),
		))
		w.Check(s, "fallback never received any send", journeySends(w, altThread))
		w.Check(s, "primary lane never retried after stop", journeySends(w, r9cPrimaryLane))
	})

	t.Run("stop wins over return and fallback lane retry", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		primary, alt := r9cLimitLoop(w)
		w.Control("enable")
		w.Advance(time.Minute)
		w.Tick()

		w.Advance(5 * time.Minute)
		reset := w.Now.Add(5 * time.Hour)
		primary.RateLimited(reset)
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "handoff to fallback", all(action(s, "handoff"), targetIs(s, altCandidate, altThread)))

		altLane := alt.Child(r9cAltNetLane)
		altLane.StartTurn()
		w.Advance(5 * time.Minute)
		w.Tick()

		altLane.NetworkError(false)
		w.At(reset.Add(10 * time.Minute))
		w.Commit("feat: fictional fallback step before stop")
		alt.FinishTurn()
		primary.FinishTurn()
		s = w.Control("stop")
		w.Check(s, "stop accepted", exit(s, 0))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "stop wins over due switch-back and fallback lane retry", all(
			nothingSent(s), probedModels(s), holds(s, "stop"),
			targetIs(s, altCandidate, altThread),
		))
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "stopped loop sends and probes nothing", all(
			action(s, "none"), reasonIs(s, "stop requested; session not running"),
			nothingSent(s), probedModels(s), holds(s, "stop"),
			targetIs(s, altCandidate, altThread),
		))
		w.Check(s, "fallback lane never retried after stop", journeySends(w, r9cAltNetLane))
		w.Check(s, "primary received only its initial wake", journeySends(w, primaryThread, "tell"))
	})
}
