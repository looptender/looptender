package scenario

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/prompt"
)

type outage struct {
	name         string
	length       time.Duration
	checks       []time.Duration
	laneRecovery bool
}

const (
	expectNoSendOffline   = "nothing is sent to the agent while the network is down"
	expectNoHoldOffline   = "no hold is raised while the network is down"
	expectNetworkShown    = "each check while the network is down says so"
	expectNoReportOffline = "nothing is reported while the network is down"
	expectRecoveredOnce   = "the first check online re-prompts the saved session once"
	expectWaitsAtPortal   = "behind a captive portal the loop waits: nothing sent, no hold"
	expectNotHeldOnline   = "the loop is not held when the network returns"
	expectNoPerson        = "the loop recovers without a person"
	expectNoNudge         = "a turn working again after the outage is not nudged for the time the network was down"
	expectOnlyComplete    = "the only report in the whole journey is the completion"
)

var outages = []outage{
	{
		name:   "20m",
		length: 20 * time.Minute,
		checks: []time.Duration{3 * time.Minute},
	},
	{
		name:   "4h",
		length: 4 * time.Hour,
		checks: []time.Duration{3 * time.Minute, 50 * time.Minute, 51 * time.Minute, 2*time.Hour + 40*time.Minute, 3*time.Hour + 59*time.Minute},
	},
	{
		name:   "3d",
		length: 72 * time.Hour,
		checks: []time.Duration{3 * time.Minute, 9 * time.Hour, 9*time.Hour + time.Minute, 30 * time.Hour, 30*time.Hour + 2*time.Minute, 71 * time.Hour},
	},
	{
		name:   "3w",
		length: 21 * 24 * time.Hour,
		checks: []time.Duration{3 * time.Minute, 48 * time.Hour, 48*time.Hour + time.Minute, 9 * 24 * time.Hour, 15 * 24 * time.Hour, 15*24*time.Hour + 5*time.Minute, 20*24*time.Hour + 23*time.Hour},
	},
}

func TestScenarioOutage(t *testing.T) {
	t.Parallel()
	for _, o := range outages {
		on := o
		on.laneRecovery = true
		t.Run(o.name, func(t *testing.T) {
			t.Parallel()
			runOutage(t, on)
		})
		t.Run(o.name+"/lane-recovery-off", func(t *testing.T) {
			t.Parallel()
			runOutage(t, o)
		})
	}
}

func runOutage(t *testing.T, o outage) {
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "complete", "stop")
	if o.laneRecovery {
		w.EditConfig(func(loop map[string]any) {
			bb, _ := loop["bb"].(map[string]any)
			bb["children"] = map[string]any{"retry_errored": true}
		})
	}
	primary := w.Thread(primaryThread)
	child := primary.Child(childThread)

	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"})))
	child.StartTurn()
	w.Advance(4 * time.Minute)
	s = w.Tick()
	w.Check(s, "working", all(action(s, "none"), nothingSent(s)))

	w.Advance(2 * time.Minute)
	drop := w.Now
	w.Net.Offline()
	primary.NetworkError(true)
	child.NetworkError(true)
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "BB retrying", all(action(s, "none"), nothingSent(s), holds(s), noReports(s)))

	w.Advance(time.Minute)
	primary.NetworkError(false)
	child.NetworkError(false)

	var offline []*Step
	for _, at := range o.checks {
		w.At(drop.Add(at))
		offline = append(offline, w.Tick())
	}
	sentOffline, heldOffline, shownOffline, reportedOffline := []error{}, []error{}, []error{}, []error{}
	for _, s := range offline {
		sentOffline = append(sentOffline, stepErr(s, nothingSent(s)))
		heldOffline = append(heldOffline, stepErr(s, holds(s)))
		reportedOffline = append(reportedOffline, stepErr(s, noReports(s)))
		if s.Tick["network"] != "down" {
			shownOffline = append(shownOffline, fmt.Errorf("%s: tick line has network %v", s.At.Format(time.RFC3339), s.Tick["network"]))
		}
		w.Check(s, "child left alone while offline", nothingSentTo(s, childThread))
	}
	last := offline[len(offline)-1]
	w.Check(last, expectNoSendOffline, all(sentOffline...))
	w.Check(last, expectNoHoldOffline, all(heldOffline...))
	w.Check(last, expectNetworkShown, all(shownOffline...))
	w.Check(last, expectNoReportOffline, all(reportedOffline...))

	w.At(drop.Add(o.length))
	w.Net.Portal()
	var portal []error
	for _, d := range []time.Duration{time.Minute, 2 * time.Minute} {
		w.Advance(d)
		s = w.Tick()
		portal = append(portal, stepErr(s, all(nothingSent(s), holds(s))))
	}
	w.Check(s, expectWaitsAtPortal, all(portal...))

	w.Advance(3 * time.Minute)
	w.Net.Online()
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, expectNotHeldOnline, holds(s))
	parentRetry := Send{Kind: "retry", Thread: primaryThread}
	var recovery []Send
	if o.laneRecovery {
		recovery = []Send{{Kind: "retry", Thread: childThread}, parentRetry}
	} else {
		recovery = []Send{parentRetry, {Kind: "tell", Thread: primaryThread, Mode: "auto"}}
		w.Check(s, "with lane recovery off the child is left alone", nothingSentTo(s, childThread))
		w.Check(s, "one child-error notice without the task", outageNotice(s))
	}
	w.Check(s, "first check online", sentExactly(s, recovery...))
	for _, send := range s.Sent {
		if send.Kind == "retry" {
			w.Check(s, "retry by reference", check(send.Message == "", "retry to %s carries a message", send.Thread))
		}
	}
	w.Check(s, "child is never sent a message", noTellTo(s, childThread))

	for i := 0; i < 6 && primary.Status() == "error"; i++ {
		w.Advance(5 * time.Minute)
		s = w.Tick()
		w.Check(s, "child is never sent a message", noTellTo(s, childThread))
	}
	var intervened error
	if primary.Status() == "error" {
		intervened = fmt.Errorf("the session was still failed %s after the network returned; a person had to retry it in BB and resume the loop", w.Now.Sub(drop.Add(o.length)))
		w.Advance(time.Minute)
		primary.StartTurn()
		s = w.Control("resume")
		w.Check(s, "resume", all(exit(s, 0), holds(s), nothingSent(s)))
	}
	w.Check(s, expectNoPerson, intervened)
	if primary.Status() != "active" {
		w.Failf(s, "the session did not recover: %s", primary.Status())
	}

	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "working after recovery", all(holds(s), noTellTo(s, childThread)))
	w.Check(s, expectNoNudge, all(action(s, "none"), nothingSent(s)))

	w.Advance(10 * time.Minute)
	w.Commit("feat: fictional work after the outage")
	primary.FinishTurn()
	s = w.AgentRuns("complete", "--note", "Fictional task verified")
	w.Check(s, "complete", all(exit(s, 0), holds(s, "completed"), reported(s, "keepgoing.complete")))
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "completed", all(action(s, "none"), reasonIs(s, "completed"), nothingSent(s), noCalls(s)))

	var journey Step
	var reports []Report
	for _, st := range w.Journal {
		reports = append(reports, st.Reports...)
		journey.Sent = append(journey.Sent, st.Sent...)
	}
	want := append([]Send{{Kind: "tell", Thread: primaryThread, Mode: "auto"}}, recovery...)
	w.Check(s, "only the initial wake and the first online recovery sends", sentExactly(&journey, want...))
	var err error
	if got := reportTypes(reports); fmt.Sprint(got) != fmt.Sprint([]string{"keepgoing.complete"}) {
		err = fmt.Errorf("reported %v", got)
	}
	w.Check(s, expectOnlyComplete, err)
}

func outageNotice(s *Step) error {
	if len(s.Sent) != 2 {
		return fmt.Errorf("expected a retry and a notice, got %d sends", len(s.Sent))
	}
	body := s.Sent[1].Message
	want := prompt.WithWakeHeader("example-loop", prompt.ChildErrorsOnly(1, 0)).Text
	return all(
		check(body == want, "unexpected notice body (%d bytes, want %d)", len(body), len(want)),
		check(strings.Count(body, "[keepgoing:child-errors") == 1 && strings.Contains(body, "[keepgoing:child-errors count=1 running=0]"), "expected one failed child and none running"),
		check(!strings.Contains(body, scenarioTask), "notice includes the task"),
	)
}

func stepErr(s *Step, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %v", s.At.Format(time.RFC3339), err)
}

func sentTo(s *Step, thread string, want ...Send) error {
	only := &Step{}
	for _, m := range s.Sent {
		if m.Thread == thread {
			only.Sent = append(only.Sent, m)
		}
	}
	return sentExactly(only, want...)
}

func nothingSentTo(s *Step, thread string) error { return sentTo(s, thread) }

func noTellTo(s *Step, thread string) error {
	for _, m := range s.Sent {
		if m.Thread == thread && m.Kind == "tell" {
			return fmt.Errorf("told %s something", thread)
		}
	}
	return nil
}

func TestScenarioOutageHungTurn(t *testing.T) {
	t.Parallel()
	for _, o := range outages {
		t.Run(o.name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.Init("await_user", "complete", "stop")
			primary := w.Thread(primaryThread)

			w.Control("enable")
			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"})))
			w.Advance(4 * time.Minute)
			s = w.Tick()
			w.Check(s, "working", all(action(s, "none"), nothingSent(s)))

			w.Advance(2 * time.Minute)
			drop := w.Now
			w.Net.Offline()
			noticed := false
			for _, at := range o.checks {
				w.At(drop.Add(at))
				s = w.Tick()
				w.Check(s, "offline with a hung turn: nothing sent, no hold, no report", all(action(s, "none"), nothingSent(s), holds(s), noReports(s)))
				if s.Tick["network"] == "down" {
					noticed = true
				} else if noticed {
					w.Failf(s, "the outage was noticed and then forgotten while it lasted: network %v", s.Tick["network"])
				}
			}
			if o.length >= 4*time.Hour && !noticed {
				w.Failf(s, "the outage was never shown in %s offline", o.length)
			}

			w.At(drop.Add(o.length))
			w.Net.Portal()
			for _, d := range []time.Duration{time.Minute, 2 * time.Minute} {
				w.Advance(d)
				s = w.Tick()
				w.Check(s, "behind the portal: nothing sent, no hold", all(action(s, "none"), nothingSent(s), holds(s)))
			}

			w.Advance(3 * time.Minute)
			w.Net.Online()
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "not nudged for the time the network was down", all(action(s, "none"), nothingSent(s), holds(s)))
			w.Advance(10 * time.Minute)
			s = w.Tick()
			w.Check(s, "still not nudged ten minutes on", all(action(s, "none"), nothingSent(s), holds(s)))

			w.Advance(5 * time.Minute)
			w.Commit("feat: fictional work after the outage")
			primary.FinishTurn()
			s = w.AgentRuns("complete", "--note", "Fictional task verified")
			w.Check(s, "complete", all(exit(s, 0), holds(s, "completed"), reported(s, "keepgoing.complete")))

			var toPrimary []Send
			var reports []Report
			for _, st := range w.Journal {
				reports = append(reports, st.Reports...)
				for _, m := range st.Sent {
					toPrimary = append(toPrimary, Send{Kind: m.Kind, Thread: m.Thread, Mode: m.Mode})
				}
			}
			var err error
			if fmt.Sprint(toPrimary) != fmt.Sprint([]Send{{Kind: "tell", Thread: primaryThread, Mode: "auto"}}) {
				err = fmt.Errorf("the agent received %s", describeSends(toPrimary))
			}
			w.Check(s, "the agent receives one thing in the whole journey: the wake", err)
			err = nil
			if got := reportTypes(reports); fmt.Sprint(got) != fmt.Sprint([]string{"keepgoing.complete"}) {
				err = fmt.Errorf("reported %v", got)
			}
			w.Check(s, "the only report in the whole journey is the completion", err)
		})
	}
}
