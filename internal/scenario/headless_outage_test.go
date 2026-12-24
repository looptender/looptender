package scenario

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
)

const headlessSession = "00000000-0000-4000-8000-0000000000aa"

const (
	expectResumeRecovers = "after the hold, resume alone recovers the loop on the next check online"
	expectThreeTurns     = "the agent runs three turns in the whole journey: the first, the one the outage broke, and one re-prompt"
)

var headlessKnown = map[string][]Waiting{}

func TestScenarioHeadlessOutage(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex", "cursor"} {
		for _, o := range outages {
			t.Run(cli+"/"+o.name, func(t *testing.T) {
				t.Parallel()
				runHeadlessOutage(t, cli, o, headlessKnown)
			})
		}
	}
}

func runHeadlessOutage(t *testing.T, cli string, o outage, known map[string][]Waiting) {
	w := NewWorld(t, scenarioStart)
	w.InitHeadless(cli, "await_user", "complete", "stop")
	expect := func(s *Step, name string, err error) {
		t.Helper()
		if waiting, ok := known[name]; ok {
			w.Known(s, waiting, name, err)
		} else {
			w.Check(s, name, err)
		}
	}
	w.Control("enable")

	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))

	w.Net.Drops()
	w.Advance(10 * time.Minute)
	drop := w.Now
	s = w.Tick()
	w.Check(s, "the turn the outage breaks", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
	w.Net.Offline()

	var offline []*Step
	for _, at := range o.checks {
		w.At(drop.Add(at))
		offline = append(offline, w.Tick())
	}
	var sentOffline, heldOffline, shownOffline, reportedOffline []error
	for _, s := range offline {
		sentOffline = append(sentOffline, stepErr(s, nothingSent(s)))
		heldOffline = append(heldOffline, stepErr(s, holds(s)))
		reportedOffline = append(reportedOffline, stepErr(s, noReports(s)))
		if s.Tick["network"] != "down" {
			shownOffline = append(shownOffline, fmt.Errorf("%s: tick line has network %v", s.At.Format(time.RFC3339), s.Tick["network"]))
		}
	}
	last := offline[len(offline)-1]
	expect(last, expectNoSendOffline, all(sentOffline...))
	expect(last, expectNoHoldOffline, all(heldOffline...))
	expect(last, expectNetworkShown, all(shownOffline...))
	expect(last, expectNoReportOffline, all(reportedOffline...))

	w.At(drop.Add(o.length))
	w.Net.Portal()
	var portal []error
	for _, d := range []time.Duration{time.Minute, 2 * time.Minute} {
		w.Advance(d)
		s = w.Tick()
		portal = append(portal, stepErr(s, all(nothingSent(s), holds(s))))
	}
	expect(s, expectWaitsAtPortal, all(portal...))

	w.Advance(3 * time.Minute)
	w.Net.Online()
	w.Advance(time.Minute)
	s = w.Tick()
	expect(s, expectRecoveredOnce, all(action(s, "reprompt"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
	expect(s, expectNotHeldOnline, holds(s))

	for i := 0; i < 6 && s.action() != "reprompt" && !s.Status.Control.AwaitingUser; i++ {
		w.Advance(5 * time.Minute)
		s = w.Tick()
	}
	var intervened error
	if s.Status.Control.AwaitingUser {
		intervened = fmt.Errorf("held %s after the network returned; a person had to act", w.Now.Sub(drop.Add(o.length)))
		w.Advance(10 * time.Minute)
		w.Control("resume")
		w.Advance(time.Minute)
		s = w.Tick()
		expect(s, expectResumeRecovers, all(action(s, "reprompt"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
	}
	w.Check(s, "recovered by a re-prompt into the saved session", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession}), holds(s)))
	expect(s, expectNoPerson, intervened)

	w.Commit("feat: fictional work after the outage")
	w.Advance(10 * time.Minute)
	s = w.AgentRuns("complete", "--note", "Fictional task verified")
	w.Check(s, "complete", all(exit(s, 0), holds(s, "completed"), reported(s, "keepgoing.complete")))
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "completed", all(action(s, "none"), reasonIs(s, "completed"), nothingSent(s)))

	var turns []Send
	var reports []Report
	for _, st := range w.Journal {
		turns = append(turns, st.Sent...)
		reports = append(reports, st.Reports...)
	}
	for i, m := range turns {
		w.Check(s, fmt.Sprintf("turn %d", i+1), all(
			check(m.Kind == "turn" && m.Thread == cli, "sent %s to %s", m.Kind, m.Thread),
			check(i == 0 && m.Mode == "" || i > 0 && m.Mode == headlessSession, "resumed %q", m.Mode),
			check(strings.Contains(m.Message, scenarioTask), "the prompt does not carry the task"),
		))
	}
	expect(s, expectThreeTurns, check(len(turns) == 3, "the agent ran %d turns", len(turns)))
	expect(s, expectOnlyComplete, check(fmt.Sprint(reportTypes(reports)) == "[keepgoing.complete]", "reported %v", reportTypes(reports)))
}

func TestScenarioHeadlessFirstTurnFails(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex"} {
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.InitHeadless(cli, "await_user")
			w.HeadlessMode("silent")
			w.Control("enable")
			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first attempt", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "missing identity holds without replay", all(action(s, "await_user"), nothingSent(s), holds(s, "awaitingUser"), reported(s, "keepgoing.await_user")))
			for i := 0; i < 4; i++ {
				w.Advance(10 * time.Minute)
				s = w.Tick()
				w.Check(s, "hold persists", all(nothingSent(s), holds(s, "awaitingUser"), noReports(s)))
			}
			s = w.Control("resume")
			w.Check(s, "resume clears hold only", all(exit(s, 0), holds(s), nothingSent(s)))
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "resume cannot invent identity", all(action(s, "await_user"), nothingSent(s), holds(s, "awaitingUser")))
			reset := w.Run("session", "reset", "-c", w.Config)
			if reset.Code != 0 {
				t.Fatalf("reset: %+v", reset)
			}
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "reset preserves hold", all(nothingSent(s), holds(s, "awaitingUser")))
			w.Control("resume")
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "explicit reset permits one fresh attempt", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "turn", Thread: cli})))
			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "reset authority does not replay", all(action(s, "await_user"), nothingSent(s), holds(s, "awaitingUser")))
		})
	}
}

func TestScenarioHeadlessOutageBudget(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex", "cursor"} {
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.InitHeadless(cli, "await_user", "complete", "stop")
			w.EditConfig(func(loop map[string]any) {
				loop["errors"] = map[string]any{"max_reprompts": 2, "backoff": "10m", "failover_on": []string{}}
				loop["limits"] = map[string]any{"max_sends": 3}
			})
			targetDir := runner.Dir(filepath.Join(filepath.Dir(w.Config), "state", "targets", "primary"))
			w.Control("enable")

			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))

			w.Net.Drops()
			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "broken turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
			w.Net.Offline()

			for i := 1; i <= 12; i++ {
				w.Advance(30 * time.Minute)
				s = w.Tick()
				w.Check(s, fmt.Sprintf("offline check %d waits without burning budgets", i), all(
					action(s, "none"),
					reasonIs(s, "network down; waiting for connectivity"),
					nothingSent(s),
					holds(s),
					noReports(s),
				))
				if s.Tick["network"] != "down" {
					w.Failf(s, "offline check %d: network=%v, want down", i, s.Tick["network"])
				}
				if got, err := targetDir.InspectSession(); err != nil || got != headlessSession {
					w.Failf(s, "offline check %d: saved session = %q (%v), want %q", i, got, err, headlessSession)
				}
			}

			w.Net.Portal()
			w.Advance(15 * time.Minute)
			s = w.Tick()
			w.Check(s, "captive portal waits", all(action(s, "none"), nothingSent(s), holds(s), noReports(s)))

			w.Net.Online()
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "first online check reprompts exact session", all(
				action(s, "reprompt"),
				sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession}),
				holds(s),
			))
			if got, err := targetDir.InspectSession(); err != nil || got != headlessSession {
				w.Failf(s, "post-recovery saved session = %q (%v), want %q", got, err, headlessSession)
			}

			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "send limit reached only after real recovery turn", all(
				action(s, "await_user"),
				nothingSent(s),
				holds(s, "awaitingUser"),
			))
		})
	}
}

func TestScenarioHeadlessOutageHoldPrecedence(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex", "cursor"} {
		t.Run(cli+"/pause", func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.InitHeadless(cli, "await_user", "complete", "stop")
			w.Control("enable")

			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))

			w.Net.Drops()
			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "broken turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
			w.Net.Offline()

			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "offline waits before pause", all(action(s, "none"), nothingSent(s), holds(s)))

			w.Control("pause")
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "pause wins while offline", all(action(s, "none"), reasonIs(s, "paused"), nothingSent(s), holds(s, "paused"), noReports(s)))

			w.Net.Online()
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "pause remains in force after connectivity returns", all(action(s, "none"), reasonIs(s, "paused"), nothingSent(s), holds(s, "paused")))

			w.Control("resume")
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "resume recovers saved session", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession}), holds(s)))
		})

		t.Run(cli+"/stop", func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.InitHeadless(cli, "await_user", "complete", "stop")
			w.Control("enable")

			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))

			w.Net.Drops()
			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "broken turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession})))
			w.Net.Offline()

			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "offline waits before stop", all(action(s, "none"), nothingSent(s), holds(s)))

			s = w.Control("stop")
			w.Check(s, "stop sets hold during outage", all(exit(s, 0), holds(s, "stop"), nothingSent(s)))
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "stop wins while offline", all(action(s, "none"), reasonIs(s, "stop requested; session not running"), nothingSent(s), holds(s, "stop"), noReports(s)))

			w.Net.Online()
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "stop remains held after connectivity returns", all(action(s, "none"), reasonIs(s, "stop requested; session not running"), nothingSent(s), holds(s, "stop"), noReports(s)))
		})
	}
}

func TestScenarioHeadlessIdleOutage(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex", "cursor"} {
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.InitHeadless(cli, "await_user", "complete", "stop")
			w.EditConfig(func(loop map[string]any) { loop["limits"] = map[string]any{"max_sends": 2} })
			w.Control("enable")
			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first turn", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli})))

			w.Net.Offline()
			for i := 1; i <= 5; i++ {
				w.Advance(10 * time.Minute)
				s = w.Tick()
				w.Check(s, fmt.Sprintf("offline check %d withholds the idle wake", i), all(
					action(s, "none"), reasonIs(s, "network down; waiting for connectivity"), nothingSent(s), holds(s), noReports(s)))
			}

			w.Net.Online()
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "the withheld wake is sent once", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession}), holds(s)))
		})
	}
}
