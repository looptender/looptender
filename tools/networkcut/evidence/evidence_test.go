package evidence

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)

func at(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }

type run struct {
	leg       Leg
	cuts      []Cut
	checks    []Check
	snapshots []Snapshot
}

func waited(minute int) Check {
	return Check{At: at(minute), Action: "none", Cause: CauseNetworkDown, State: "error", Outcome: "succeeded"}
}

func quietCheck(minute int) Check {
	return Check{At: at(minute), Action: "none", Cause: CauseOther, State: "active", Outcome: "succeeded"}
}

func passing(name string) *run {
	r := &run{leg: Leg{Name: name}, cuts: []Cut{{From: at(1), To: at(20), By: "time_limit"}},
		checks: []Check{quietCheck(-5), waited(5), waited(10), waited(15), {At: at(21), Action: "reprompt", Cause: CauseOther, State: "error", Outcome: "succeeded", Restored: true}, quietCheck(26), quietCheck(31)},
		snapshots: []Snapshot{
			{Step: Before, At: at(0), Control: "enabled", SendsRecorded: 4},
			{Step: During, At: at(16), Control: "enabled", SendsRecorded: 4, NetworkDown: true},
			{Step: After, At: at(32), Control: "enabled", SendsRecorded: 5, Reprompts: 1},
		}}
	switch name {
	case Idle:
		r.checks[4].Action = "wake"
		r.snapshots[1].RepliesWaiting, r.snapshots[2].RepliesSent, r.snapshots[2].Reprompts = 1, 1, 0
	case Pause, Stop:
		control := map[string]string{Pause: "paused", Stop: "stop requested"}[name]
		r.checks[4] = quietCheck(21)
		r.snapshots[1].Control, r.snapshots[2].Control = control, control
		r.snapshots[2].SendsRecorded, r.snapshots[2].Reprompts, r.snapshots[2].NetworkDown = 4, 0, true
	}
	return r
}

func (r *run) judge(t *testing.T) Report {
	t.Helper()
	report, err := Judge(r.leg, r.cuts, r.checks, r.snapshots)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestJudgePassesEachLeg(t *testing.T) {
	for _, name := range Legs {
		if report := passing(name).judge(t); !report.Pass {
			t.Errorf("%s:\n%s", name, report.Text())
		}
	}
	lanes := passing(FailedTurn)
	lanes.leg.Lanes, lanes.leg.RetryLanes, lanes.snapshots[2].SendsRecorded = 3, true, 8
	notice := passing(FailedTurn)
	notice.leg.Lanes, notice.snapshots[2].SendsRecorded = 3, 6
	for _, r := range []*run{lanes, notice} {
		if report := r.judge(t); !report.Pass {
			t.Errorf("%+v:\n%s", r.leg, report.Text())
		}
	}
}

func TestJudgeFailsWhatTheRunMustNotShow(t *testing.T) {
	for _, tc := range []struct {
		name, leg, expect string
		change            func(*run)
	}{
		{"a send into the outage", Idle, "no check acted during the cut", func(r *run) { r.checks[2].Action = "wake" }},
		{"an action this tool does not know", Idle, "no check acted during the cut", func(r *run) { r.checks[2].Action = CauseOther }},
		{"a counted send", Idle, "no send was counted during the cut", func(r *run) { r.snapshots[1].SendsRecorded++ }},
		{"a counted re-prompt", FailedTurn, "no send was counted during the cut", func(r *run) { r.snapshots[1].Reprompts++ }},
		{"an outage no check noticed", FailedTurn, "at least 2 checks waited for the network", func(r *run) { r.checks[1].Cause, r.checks[2].Cause = CauseOther, CauseOther }},
		{"an outage not shown", FailedTurn, "the outage is shown as such", func(r *run) { r.snapshots[1].NetworkDown = false }},
		{"an outage shown too long", FailedTurn, "the outage is no longer shown", func(r *run) { r.snapshots[2].NetworkDown = true }},
		{"a hold", FailedTurn, "the loop was never held", func(r *run) { r.snapshots[1].Control = "awaiting user" }},
		{"no wake after the return", Idle, "the first check after the return acted", func(r *run) { r.checks[4].Action = "none" }},
		{"a late wake", Idle, "it came within 3m0s", func(r *run) { r.checks[4].At = at(25) }},
		{"a second wake", Idle, "the loop acted once", func(r *run) { r.checks[5].Action = "wake" }},
		{"one send too many", FailedTurn, "the recovery counted 1 send(s), and each later wake one", func(r *run) { r.snapshots[2].SendsRecorded++ }},
		{"one send too many", Idle, "the recovery counted 1 send(s)", func(r *run) { r.snapshots[2].SendsRecorded++ }},
		{"a lost reply", Idle, "the reply was kept during the cut", func(r *run) { r.snapshots[1].RepliesWaiting = 0 }},
		{"a reply sent twice", Idle, "the reply went once", func(r *run) { r.snapshots[2].RepliesSent = 2 }},
		{"a pause that lost", Pause, "nothing was sent after the network returned", func(r *run) { r.checks[5].Action = "reprompt" }},
		{"a stop that lost", Stop, "nothing was sent after the network returned", func(r *run) { r.snapshots[2].SendsRecorded++ }},
		{"a pause set too late", Pause, "the control was in force before the network returned", func(r *run) { r.snapshots[1].Control = "enabled" }},
		{"a pause that ended", Pause, "the control still holds", func(r *run) { r.snapshots[2].Control = "enabled" }},
		{"no check after the return", Stop, "at least two checks ran after the network returned", func(r *run) { r.checks = r.checks[:5] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := passing(tc.leg)
			tc.change(r)
			report := r.judge(t)
			for _, f := range report.Findings {
				if f.Expect == tc.expect && !f.Pass && !report.Pass {
					return
				}
			}
			t.Fatalf("%q did not fail:\n%s", tc.expect, report.Text())
		})
	}
}

func since(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }

func shortRetriedTurn() *run {
	r := &run{leg: Leg{Name: FailedTurn, Lanes: 2}, cuts: []Cut{{From: since(0), To: since(1113), By: "stop"}},
		snapshots: []Snapshot{
			{Step: Before, At: since(-2), Control: "enabled"},
			{Step: During, At: since(1112), Control: "enabled", NetworkDown: true},
			{Step: After, At: since(1423), Control: "enabled", SendsRecorded: 4},
		}}
	for _, seconds := range []int{117, 239, 361, 483, 605, 727, 849} {
		r.checks = append(r.checks, Check{At: since(seconds), Action: "none", Cause: CauseOther, State: "active", Outcome: "succeeded"})
	}
	for _, seconds := range []int{971, 1101} {
		r.checks = append(r.checks, Check{At: since(seconds), Action: "none", Cause: CauseNetworkDown, State: "error", Outcome: "succeeded"})
	}
	r.checks = append(r.checks,
		Check{At: since(1172), Action: "reprompt", Cause: CauseOther, State: "error", Outcome: "succeeded", Restored: true},
		Check{At: since(1295), Action: "wake", Cause: CauseOther, State: "idle", Outcome: "succeeded"},
		Check{At: since(1418), Action: "wake", Cause: CauseOther, State: "idle", Outcome: "succeeded"})
	return r
}

func TestJudgeAllowsWakesOfAnIdleThreadAfterTheRetry(t *testing.T) {
	const (
		once  = "the turn was retried once"
		later = "any later action was a wake of an idle thread"
		sends = "the recovery counted 2 send(s), and each later wake one"
	)
	for _, tc := range []struct {
		name   string
		change func(*run)
		fails  []string
	}{
		{"the retried turn ended early and the idle thread was woken twice", func(*run) {}, nil},
		{"a wake that was not counted as a send", func(r *run) { r.snapshots[2].SendsRecorded = 3 }, []string{sends}},
		{"a send no check accounts for", func(r *run) { r.snapshots[2].SendsRecorded = 5 }, []string{sends}},
		{"a second re-prompt", func(r *run) { r.checks[10].Action, r.checks[10].State = "reprompt", "error" }, []string{once, sends}},
		{"no re-prompt", func(r *run) { r.checks[9].Action, r.checks[9].State = "wake", "idle" }, []string{"the first check after the return acted", once, sends}},
		{"a wake of a thread that was working", func(r *run) { r.checks[11].State = "active" }, []string{later, sends}},
		{"a wake of a thread in error", func(r *run) { r.checks[10].State = "error" }, []string{later, sends}},
		{"a wake that failed", func(r *run) { r.checks[11].Outcome = "failed" }, []string{later, sends}},
		{"a nudge", func(r *run) { r.checks[11].Action, r.checks[11].State = "nudge", "active" }, []string{later, sends}},
		{"a handoff", func(r *run) { r.checks[10].Action = "handoff" }, []string{later, sends}},
		{"a hold", func(r *run) { r.checks[11].Action = "await_user" }, []string{later, sends}},
		{"a wake during the cut", func(r *run) { r.checks[8].Action, r.checks[8].State = "wake", "idle" }, []string{"no check acted during the cut"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := shortRetriedTurn()
			tc.change(r)
			report := r.judge(t)
			var failed []string
			for _, f := range report.Findings {
				if !f.Pass {
					failed = append(failed, f.Expect)
				}
			}
			if report.Pass != (len(tc.fails) == 0) || strings.Join(failed, "\n") != strings.Join(tc.fails, "\n") {
				t.Fatalf("failed %q, want %q:\n%s", failed, tc.fails, report.Text())
			}
		})
	}
}

func TestJudgeKeepsTheIdleLegToOneWake(t *testing.T) {
	r := passing(Idle)
	r.checks[5].Action, r.checks[5].State = "wake", "idle"
	r.snapshots[2].SendsRecorded++
	if report := r.judge(t); report.Pass {
		t.Fatalf("a second wake passed the idle leg:\n%s", report.Text())
	}
}

func TestJudgeRefusesIncompleteEvidence(t *testing.T) {
	for name, change := range map[string]func(*run){
		"no cut":                     func(r *run) { r.cuts = nil },
		"a cut still active":         func(r *run) { r.cuts[0].To = time.Time{} },
		"two cuts":                   func(r *run) { r.cuts = append(r.cuts, Cut{From: at(22), To: at(23), By: "stop"}) },
		"a missing snapshot":         func(r *run) { r.snapshots = r.snapshots[:2] },
		"a snapshot in wrong order":  func(r *run) { r.snapshots[0], r.snapshots[1] = r.snapshots[1], r.snapshots[0] },
		"during taken after the cut": func(r *run) { r.snapshots[1].At = at(21) },
		"an unknown leg":             func(r *run) { r.leg.Name = "example" },
	} {
		t.Run(name, func(t *testing.T) {
			r := passing(FailedTurn)
			change(r)
			if _, err := Judge(r.leg, r.cuts, r.checks, r.snapshots); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestOnlyAllowedFieldsAreKept(t *testing.T) {
	const secret = "fictional private text"
	checks, err := ReadChecks([]byte(`{"at":"2030-03-04T09:00:00Z","loop":"` + secret + `","event":"tick","action":"` + secret + `","reason":"` + secret + `","state":"` + secret + `","target":"` + secret + `","error":"` + secret + `","outcome":"` + secret + `","extra":{"warnings":["` + secret + `"]}}
{"at":"2030-03-04T09:00:00Z","event":"reply","extra":{"id":"` + secret + `"}}
`))
	if err != nil || len(checks) != 1 {
		t.Fatalf("%d checks: %v", len(checks), err)
	}
	s, err := ReadStatus(Before, []byte(`{"loop":"`+secret+`","primary":"`+secret+`","controlState":"`+secret+`","state":{"sendsRecorded":3},"replies":{"pending":1,"text":"`+secret+`"}}`), start)
	if err != nil || s.SendsRecorded != 3 || s.RepliesWaiting != 1 {
		t.Fatalf("%+v: %v", s, err)
	}
	b, err := json.Marshal([]any{checks, s})
	if err != nil || strings.Contains(string(b), secret) {
		t.Fatalf("kept private text: %s %v", b, err)
	}
}

func TestStatusWithoutLoopStateIsRefused(t *testing.T) {
	for _, raw := range []string{`{}`, `{"controlState":"enabled"}`, `[`} {
		if _, err := ReadStatus(Before, []byte(raw), start); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}
