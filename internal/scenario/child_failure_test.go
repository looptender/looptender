package scenario

import (
	"encoding/json"
	"fmt"
	"github.com/looptender/looptender/internal/prompt"
	"strings"
	"testing"
	"time"
)

const (
	childA = "thr_example_child_a"
	childB = "thr_example_child_b"
	childC = "thr_example_child_c"
)

func TestScenarioChildFailureNoticeAndReport(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init("child_error", "await_user", "complete")
	primary := w.Thread(primaryThread)
	untouched := func(s *Step) {
		t.Helper()
		for _, id := range []string{childA, childB, childC} {
			w.Check(s, "children are never sent anything", nothingSentTo(s, id))
		}
	}
	tick := func() *Step {
		t.Helper()
		s := w.Tick()
		untouched(s)
		return s
	}

	w.Control("enable")
	w.Advance(time.Minute)
	s := tick()
	w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}), childErrors(s, 0)))

	a, b := primary.Child(childA), primary.Child(childB)
	a.StartTurn()
	b.StartTurn()
	primary.FinishTurn()
	w.Advance(10 * time.Minute)
	s = tick()
	w.Check(s, "waiting on children", all(action(s, "none"), reasonIs(s, "child work running"), nothingSent(s), noReports(s), childErrors(s, 0)))

	w.Advance(10 * time.Minute)
	a.NetworkError(false)
	w.Advance(time.Minute)
	s = tick()
	w.Check(s, "first failure is reported at once", all(
		action(s, "none"), nothingSent(s), reported(s, "keepgoing.child_error"), holds(s), childErrors(s, 1),
		childReport(s, "reported", 1),
	))
	if len(s.Reports) == 1 {
		w.Check(s, "the report carries counts and no child identity", reportIsCountOnly(s.Reports[0], 1, 1))
	}
	w.Advance(10 * time.Minute)
	s = tick()
	w.Check(s, "nothing is repeated", all(action(s, "none"), nothingSent(s), noReports(s), childErrors(s, 1)))

	w.At(scenarioStart.Add(time.Minute + time.Hour + time.Minute))
	s = tick()
	w.Check(s, "notice-only wake", all(
		action(s, "wake"), reasonIs(s, "children in error while other children run"),
		sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}), noReports(s), holds(s),
	))
	if len(s.Sent) == 1 {
		m := s.Sent[0].Message
		w.Check(s, "the notice is a count and nothing else", all(
			check(strings.HasPrefix(m, prompt.WakeHeader("example-loop")+"\n\n[keepgoing:child-errors count=1 running=1]"), "the message starts %q", firstLine(m)),
			check(!strings.Contains(m, scenarioTask), "the notice carries the task prompt"),
			check(!strings.Contains(m, childA) && !strings.Contains(m, childB), "the notice names a child"),
		))
	}
	a.StartTurn()
	primary.FinishTurn()
	w.Advance(30 * time.Minute)
	s = tick()
	w.Check(s, "left alone again", all(action(s, "none"), reasonIs(s, "child work running"), nothingSent(s), noReports(s), childErrors(s, 0)))

	w.Advance(8 * time.Minute)
	a.NetworkError(false)
	w.Advance(2 * time.Minute)
	s = tick()
	w.Check(s, "a quick re-failure says nothing new", all(action(s, "none"), nothingSent(s), noReports(s), childErrors(s, 1), childReport(s, "reported", 1)))
	w.At(scenarioStart.Add(2*time.Hour + 10*time.Minute))
	s = tick()
	w.Check(s, "and causes no second notice", all(action(s, "none"), nothingSent(s), noReports(s)))

	a.StartTurn()
	recovered := w.Now
	w.Advance(10 * time.Minute)
	a.FinishTurn()
	b.FinishTurn()
	w.Commit("feat: fictional work from the children")
	w.Advance(5 * time.Minute)
	s = tick()
	w.Check(s, "ordinary wake after the children finish", all(
		action(s, "wake"), reasonIs(s, "idle"), sentContains(s, scenarioTask), noNotice(s), noReports(s), childErrors(s, 0),
	))

	primary.FinishTurn()
	w.At(recovered.Add(80 * time.Minute))
	a.NetworkError(false)
	w.Advance(time.Minute)
	s = tick()
	w.Check(s, "a failure after a long recovery is reported again", all(
		action(s, "wake"), reported(s, "keepgoing.child_error"), childErrors(s, 1), holds(s),
		sentContains(s, scenarioTask), sentContains(s, "[keepgoing:child-errors count=1]"),
	))
	w.Check(s, "a failure after a long recovery starts a new episode: report 1", childReport(s, "reported", 1))

	primary.FinishTurn()
	s = w.Control("pause")
	untouched(s)
	c := primary.Child(childC)
	c.NetworkError(false)
	for i := 0; i < 2; i++ {
		w.Advance(30 * time.Minute)
		s = tick()
		w.Check(s, "paused", all(action(s, "none"), nothingSent(s), noCalls(s), noReports(s), holds(s, "paused")))
	}

	s = w.Control("resume")
	untouched(s)
	w.Advance(time.Minute)
	s = tick()
	w.Check(s, "failure during the pause is reported on resume", all(
		action(s, "wake"), reported(s, "keepgoing.child_error"), childErrors(s, 2), holds(s),
		sentContains(s, scenarioTask), sentContains(s, "[keepgoing:child-errors count=2]"),
	))
	w.Check(s, "the failure during the pause is the new episode's second report", childReport(s, "reported", 2))
	if len(s.Sent) == 1 {
		m := s.Sent[0].Message
		w.Check(s, "the notice follows the task and names no child", all(
			check(strings.Index(m, scenarioTask) < strings.Index(m, "[keepgoing:child-errors"), "the notice comes before the task"),
			check(!strings.Contains(m, childA) && !strings.Contains(m, childC), "the notice names a child"),
		))
	}

	primary.FinishTurn()
	w.Advance(10 * time.Minute)
	s = tick()
	w.Check(s, "announced once", all(action(s, "wake"), noNotice(s), noReports(s), childErrors(s, 2)))
	w.Check(s, "children left as they were", all(
		check(a.Status() == "error" && c.Status() == "error", "a child's status changed: %s %s", a.Status(), c.Status()),
		noChildCommands(w),
	))

	var reports []string
	for _, st := range w.Journal {
		reports = append(reports, reportTypes(st.Reports)...)
	}
	w.Check(s, "three reports in the whole journey", check(fmt.Sprint(reports) == "[keepgoing.child_error keepgoing.child_error keepgoing.child_error]", "reported %v", reports))
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func childErrors(s *Step, want int) error {
	got, _ := s.Tick["erroredChildren"].(float64)
	var st struct {
		State struct {
			LastCheck struct {
				ErroredChildren int `json:"erroredChildren"`
			} `json:"lastCheck"`
		} `json:"state"`
	}
	if err := json.Unmarshal([]byte(s.Status.Raw), &st); err != nil {
		return err
	}
	return check(int(got) == want && st.State.LastCheck.ErroredChildren == want,
		"children in error: tick %d, status %d, want %d", int(got), st.State.LastCheck.ErroredChildren, want)
}

func childReport(s *Step, state string, reports int) error {
	var st struct {
		ChildErrorReport struct {
			State   string `json:"state"`
			Reports int    `json:"reports"`
		} `json:"childErrorReport"`
	}
	if err := json.Unmarshal([]byte(s.Status.Raw), &st); err != nil {
		return err
	}
	r := st.ChildErrorReport
	return check(r.State == state && r.Reports == reports, "status child report %s (%d), want %s (%d)", r.State, r.Reports, state, reports)
}

func reportIsCountOnly(r Report, errored, running int) error {
	data, _ := r.Body["data"].(map[string]any)
	raw := fmt.Sprint(r.Body)
	return all(
		check(data["erroredChildren"] == float64(errored), "erroredChildren %v, want %d", data["erroredChildren"], errored),
		check(data["runningChildren"] == float64(running), "runningChildren %v, want %d", data["runningChildren"], running),
		check(!strings.Contains(raw, "thr_example_child"), "the report names a child"),
	)
}

func noNotice(s *Step) error {
	for _, m := range s.Sent {
		if strings.Contains(m.Message, "[keepgoing:child-errors") {
			return fmt.Errorf("the message to %s carries a child-error notice", m.Thread)
		}
	}
	return nil
}

func noChildCommands(w *World) error {
	for _, st := range w.Journal {
		for _, c := range st.Calls {
			line := strings.Join(c, " ")
			if !strings.Contains(line, "thr_example_child") {
				continue
			}
			if len(c) > 1 && (c[1] == "show" || c[1] == "interactions") {
				continue
			}
			return fmt.Errorf("ran bb %s", line)
		}
	}
	return nil
}
