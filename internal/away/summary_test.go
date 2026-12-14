package away

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func summaryRecord(t *testing.T) Record {
	t.Helper()
	r, _, err := Begin(nil, start(Quiet, "project:example-app"), t0)
	if err != nil {
		t.Fatal(err)
	}
	r, _ = Finish(r, EndPerson, t0.Add(6*time.Hour))
	return r
}

func TestBuildAllClear(t *testing.T) {
	r := summaryRecord(t)
	s := Build(r, []Loop{{Key: "k-api", Name: "example-api", Project: "example-app", ProjectKey: keyOf("example-app"), EventsRead: true, SendsRead: true, SendsUsed: 4, SendsCap: 40,
		Events: []Event{{At: t0.Add(time.Hour), Event: "tick", Action: "wake", Outcome: "succeeded"}, {At: t0.Add(2 * time.Hour), Event: "tick", Action: "none", Outcome: "succeeded"}}}}, 0, t0.Add(7*time.Hour))
	if !s.AllClear || s.Counts.Checks != 2 || s.Counts.Sends != 1 || s.Counts.SendsCap != 40 || s.Loops != 1 || s.Ongoing {
		t.Fatalf("summary = %+v", s)
	}
}

func TestBuild(t *testing.T) {
	r := summaryRecord(t)
	loops := []Loop{
		{Key: "k-api", Name: "example-api", Project: "example-app", ProjectKey: keyOf("example-app"), Hold: HoldQuestion, HoldSince: t0.Add(3 * time.Hour), EventsRead: true, SendsRead: true, SendsUsed: 9, SendsCap: 40,
			Events: []Event{
				{At: t0.Add(-time.Hour), Event: "tick", Action: "wake", Outcome: "succeeded"},
				{At: t0.Add(time.Hour), Event: "tick", Action: "wake", Outcome: "succeeded"},
				{At: t0.Add(time.Hour + time.Minute), Event: "tick", Action: "nudge", Outcome: "failed", Failed: true, Reason: "adapter_error"},
				{At: t0.Add(2 * time.Hour), Event: "tick", Action: "await_user", Outcome: "succeeded"},
				{At: t0.Add(4 * time.Hour), Event: "control", Action: "pause"},
				{At: t0.Add(5 * time.Hour), Event: "control_resume"},
				{At: t0.Add(8 * time.Hour), Event: "tick", Action: "wake", Outcome: "succeeded"},
			},
			Lanes: []Lane{
				{ID: "lane-1", State: "settled", Outcome: "done", Finished: true, SpawnedAt: t0.Add(time.Hour), SettledAt: t0.Add(2 * time.Hour)},
				{ID: "lane-2", State: "error", Error: "unknown", Failed: true, Finished: true, SpawnedAt: t0.Add(-2 * time.Hour), SettledAt: t0.Add(3 * time.Hour)},
				{ID: "lane-3", State: "settled", Finished: true, SpawnedAt: t0.Add(-5 * time.Hour), SettledAt: t0.Add(-4 * time.Hour)},
			},
			Decisions: []Decision{{File: "decisions/merge-order.md", At: t0.Add(2 * time.Hour), By: "loop"}, {File: "decisions/old.md", At: t0.Add(-time.Hour), By: "loop"}},
		},
		{Key: "k-site", Name: "example-site", Project: "example-web", ProjectKey: keyOf("example-web"), Hold: HoldPaused, EventsRead: true, SendsRead: true,
			Events: []Event{{At: t0.Add(time.Hour), Event: "tick", Action: "wake", Outcome: "succeeded", Failed: true}}},
		{Key: "k-docs", Name: "example-docs", Project: "example-app", ProjectKey: keyOf("example-app"), EventsRead: false, SendsRead: false},
	}
	s := Build(r, loops, 1, t0.Add(9*time.Hour))
	if s.Loops != 2 {
		t.Fatalf("loops in scope = %d", s.Loops)
	}
	if s.AllClear {
		t.Fatal("all clear with a hold, a failure and unread records")
	}
	if s.Counts.NeedsYou != 2 || len(s.NeedsYou) != 1 || s.NeedsYou[0].Kind != HoldQuestion || s.NeedsYou[0].Key != "k-api" {
		t.Fatalf("needs you = %+v %+v", s.Counts, s.NeedsYou)
	}
	if s.Counts.Checks != 3 || s.Counts.Sends != 1 {
		t.Fatalf("checks and sends = %+v", s.Counts)
	}
	if s.Counts.Failed != 2 || s.Failures[0].Kind != FailLane || s.Failures[1].Kind != FailCheck || s.Failures[1].Detail != "adapter_error" {
		t.Fatalf("failures = %+v", s.Failures)
	}
	if len(s.Controls) != 3 || s.Controls[0].Action != "resume" || s.Controls[1].Action != "pause" || s.Controls[2].Action != "await_user" {
		t.Fatalf("controls = %+v", s.Controls)
	}
	if s.Counts.Lanes != 2 || s.Lanes[0].ID != "lane-1" || s.Lanes[1].ID != "lane-2" {
		t.Fatalf("lanes = %+v", s.Lanes)
	}
	if s.Counts.Decided != 1 || s.Decisions[0].File != "decisions/merge-order.md" {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
	if len(s.Unread) != 2 {
		t.Fatalf("unread = %v", s.Unread)
	}
	if s.Sends[0].Loop != "example-api" || s.Sends[0].Sent != 1 || s.Sends[0].Used != 9 {
		t.Fatalf("sends = %+v", s.Sends)
	}
}

func TestBuildOngoingUsesNow(t *testing.T) {
	r, _, _ := Begin(nil, start(Quiet, "loop:example-api"), t0)
	s := Build(r, []Loop{{Name: "example-api", EventsRead: true, SendsRead: true, Events: []Event{{At: t0.Add(30 * time.Minute), Event: "tick", Outcome: "succeeded"}, {At: t0.Add(2 * time.Hour), Event: "tick", Outcome: "succeeded"}}}}, 0, t0.Add(time.Hour))
	if !s.Ongoing || s.Counts.Checks != 1 {
		t.Fatalf("ongoing summary = %+v", s)
	}
}

func TestBuildClipsLongLists(t *testing.T) {
	r := summaryRecord(t)
	l := Loop{Name: "example-api", Project: "example-app", ProjectKey: keyOf("example-app"), EventsRead: true, SendsRead: true}
	for i := range 80 {
		l.Events = append(l.Events, Event{At: t0.Add(time.Duration(i) * time.Minute), Event: "control", Action: "pause"})
	}
	s := Build(r, []Loop{l}, 0, t0.Add(7*time.Hour))
	if len(s.Controls) != maxRows || !s.Truncated {
		t.Fatalf("controls = %d truncated = %v", len(s.Controls), s.Truncated)
	}
}

func TestRefusalAndRestrictionHoldsComeFirstAndAreNamed(t *testing.T) {
	for kind, want := range map[string]string{control.QuestionRefused: HoldRefused, control.QuestionRestricted: HoldRestricted, "decision": HoldQuestion} {
		if got, _ := HoldOf(control.File{Question: &control.Question{Kind: kind}}); got != want {
			t.Errorf("HoldOf(%s) = %s, want %s", kind, got, want)
		}
	}
	r, _, err := Begin(nil, start(Quiet, "project:example-app"), t0)
	if err != nil {
		t.Fatal(err)
	}
	loops := []Loop{
		{Name: "alpha-loop", ProjectKey: keyOf("example-app"), Hold: HoldPaused, EventsRead: true, SendsRead: true},
		{Name: "beta-loop", ProjectKey: keyOf("example-app"), Hold: HoldQuestion, EventsRead: true, SendsRead: true},
		{Name: "zeta-loop", ProjectKey: keyOf("example-app"), Hold: HoldRestricted, EventsRead: true, SendsRead: true},
		{Name: "omega-loop", ProjectKey: keyOf("example-app"), Hold: HoldRefused, EventsRead: true, SendsRead: true},
	}
	s := Build(r, loops, 0, t0.Add(time.Hour))
	var got []string
	for _, n := range s.NeedsYou {
		got = append(got, n.Kind)
	}
	if strings.Join(got, ",") != "refused,restricted,paused,question" {
		t.Fatalf("needs you order = %v", got)
	}
}

func TestAnUnreadLoopIsNeverAllClear(t *testing.T) {
	r := summaryRecord(t)
	base := Loop{Key: "k-api", Name: "example-api", ProjectKey: keyOf("example-app"), EventsRead: true, SendsRead: true}
	for name, set := range map[string]func(*Loop){
		"control": func(l *Loop) { l.ControlUnread = true },
		"state":   func(l *Loop) { l.StateUnread = true },
		"lanes":   func(l *Loop) { l.LanesUnread = true },
		"log":     func(l *Loop) { l.EventsRead = false },
		"config":  func(l *Loop) { l.ConfigUnread, l.ProjectKey = true, "" },
	} {
		l := base
		set(&l)
		s := Build(r, []Loop{l, base}, 0, t0.Add(7*time.Hour))
		if s.AllClear || s.UnreadLoops != 1 || len(s.Unread) != 1 {
			t.Errorf("%s: all clear %v, %d loops unread, %q", name, s.AllClear, s.UnreadLoops, s.Unread)
		}
	}
}
