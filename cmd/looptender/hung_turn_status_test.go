//go:build unix

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestHeldNudgesAreToldFromSentOnes(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	sent := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
	held := time.Date(2030, 1, 1, 11, 0, 0, 0, time.UTC)
	if err := state.Save(cfg.Loop.StateDir, state.File{CheckedAt: held, LastSendAttemptAt: held, LastSentAt: sent, LastHeldNudgeAt: held, Nudges: 3, HeldNudges: 2}); err != nil {
		t.Fatal(err)
	}
	_, out, _ := f.run("status")
	if !strings.Contains(out, "last send attempt: "+sent.Format(time.RFC3339)) || !strings.Contains(out, "last nudge held back: "+held.Format(time.RFC3339)+" (the turn looked hung; 2 of 3 nudges held back, not sent)") {
		t.Fatalf("%s", out)
	}
	st := &statusOut{}
	st.State.Nudges, st.State.HeldNudges = 3, 3
	n := dockHoldNeed(st, &dockHold{Cause: "stall_limit_held"}, false)
	if n.Reason != "No progress after 3 nudges, all held back because the turn looked hung." {
		t.Fatalf("%+v", n)
	}
	st.State.HeldNudges = 1
	if n = dockHoldNeed(st, &dockHold{Cause: incident.Cause("no progress after 3 nudges (1 held back, not sent, because the turn looked hung)")}, false); n.Reason != "No progress after 3 nudges, 1 of them held back because the turn looked hung." {
		t.Fatalf("%+v", n)
	}
}

func TestDockHoldAdviceFollowsNote(t *testing.T) {
	noted := &statusOut{}
	noted.Control.Note = "waiting for example-team to free a slot"
	for _, c := range []struct {
		name  string
		st    *statusOut
		cause string
		want  string
	}{
		{"no note", &statusOut{}, "", dockHoldAdvice},
		{"note, shown", noted, "", dockHoldAdviceNote},
		{"cause keeps its advice", noted, "input", "Answer it in the conversation, then resume the loop."},
	} {
		for _, ids := range []bool{true, false} {
			if n := dockHoldNeed(c.st, &dockHold{Cause: c.cause}, ids); n.Action != c.want {
				t.Errorf("%s (identifiers %v): %q", c.name, ids, n.Action)
			}
		}
	}
}

func TestQueuedNudgeStatus(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	sent := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
	skipped := sent.Add(time.Hour)
	held := skipped.Add(time.Hour)
	st := state.File{CheckedAt: held, LastSendAttemptAt: held, LastSentAt: sent, LastHeldNudgeAt: held, LastQueueDeferral: skipped, Nudges: 3, HeldNudges: 1, QueueDeferrals: 1}
	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		t.Fatal(err)
	}
	_, out, _ := f.run("status")
	for _, want := range []string{"last send attempt: " + sent.Format(time.RFC3339), "last nudge skipped: " + skipped.Format(time.RFC3339) + " (input was queued, 1 of 3 nudge intervals skipped)", "last nudge held back: " + held.Format(time.RFC3339)} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
	view := &statusOut{}
	view.State.Nudges, view.State.HeldNudges, view.State.QueueDeferrals = 3, 1, 1
	n := dockHoldNeed(view, &dockHold{Cause: incident.QueueStallCause}, false)
	if n.Reason != "No progress after 3 nudge intervals. Skipped 1 because input was queued. Held back 1 because the turn looked hung." || !strings.Contains(n.Action, "queue") {
		t.Fatalf("%+v", n)
	}
	st.NewEpisode(held.Add(time.Minute))
	if st.Nudges != 0 || st.HeldNudges != 0 || st.QueueDeferrals != 0 || !st.LastQueueDeferral.IsZero() {
		t.Fatal("a new episode carried over the stall countdown")
	}
}
