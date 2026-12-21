package supervise

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
)

func TestBusyQueueCountdown(t *testing.T) {
	for _, queued := range []bool{false, true} {
		name := "empty"
		if queued {
			name = "backlog"
		}
		t.Run(name, func(t *testing.T) {
			w, p, run := hungWorld(t)
			sends := 0
			for minute := 0; minute <= 240; minute += 10 {
				if minute >= 40 && queued {
					p.obs.Queued = 1
				}
				got := run(time.Duration(minute)*time.Minute, true, "same")
				if minute == 30 || (!queued && (minute == 90 || minute == 150)) {
					sends++
				}
				if len(p.sent) != sends {
					t.Fatalf("+%dm sent %d want %d", minute, len(p.sent), sends)
				}
				if minute%60 == 30 {
					st := queuedNudgeState(t, w)
					intervals := min(3, (minute+30)/60)
					last := t0.Add(time.Duration(sends*60-30) * time.Minute)
					if st.Nudges != intervals || st.QueueDeferrals != intervals-sends || st.HeldNudges != 0 || !st.LastSendAttemptAt.Equal(last) || !st.LastSentAt.Equal(last) || st.HungTurn != nil {
						t.Fatalf("+%dm intervals %d skipped %d held %d last attempt %v last sent %v", minute, st.Nudges, st.QueueDeferrals, st.HeldNudges, st.LastSendAttemptAt, st.LastSentAt)
					}
				}
				if got.Action == "await_user" {
					if minute != 210 || strings.Contains(got.Reason, "2 skipped because input was queued") != queued {
						t.Fatalf("unexpected hold at %d: %s", minute, got.Reason)
					}
					return
				}
			}
			t.Error("did not reach the usual hold by 210 minutes")
		})
	}
}

func TestBusyQueueSpacing(t *testing.T) {
	for _, change := range []bool{true, false} {
		name := "drain"
		if change {
			name = "progress"
		}
		t.Run(name, func(t *testing.T) {
			w, p, run := hungWorld(t)
			p.obs.Queued = 2
			run(0, true, "first")
			run(30*time.Minute, true, "first")
			st := queuedNudgeState(t, w)
			if st.QueueDeferrals != 1 || !st.LastQueueDeferral.Equal(t0.Add(30*time.Minute)) || len(p.sent) != 0 || st.Nudges != 1 || st.HeldNudges != 0 || !st.LastSendAttemptAt.IsZero() || !st.LastSentAt.IsZero() || st.HungTurn != nil {
				t.Fatal("deferral should only advance the stall countdown")
			}
			key := "first"
			if change {
				key = "second"
			}
			run(40*time.Minute, true, key)
			p.obs.Queued = 0
			due := 90
			if change {
				due = 70
			}
			for minute := 50; minute <= due; minute += 10 {
				r := run(time.Duration(minute)*time.Minute, true, key)
				if minute < due && (r.Action != "none" || len(p.sent) > 0) {
					t.Fatalf("early send at %d", minute)
				}
				if minute == due && (r.Action != "nudge" || len(p.sent) != 1) {
					t.Fatalf("no send on drain at %d: %s", minute, r.Reason)
				}
			}
		})
	}
}

func TestBusyQueueRemainsAcrossProgress(t *testing.T) {
	w, p, run := hungWorld(t)
	p.obs.Queued = 1
	for minute := 0; minute <= 70; minute += 10 {
		key := "first"
		if minute >= 40 {
			key = "second"
		}
		r := run(time.Duration(minute)*time.Minute, true, key)
		st := queuedNudgeState(t, w)
		want := 0
		if minute == 30 || minute == 70 {
			want = 1
		}
		if st.QueueDeferrals != want || st.Nudges != want || st.LastQueueDeferral.IsZero() != (want == 0) || r.Action != "none" || len(p.sent) > 0 {
			t.Fatalf("+%dm action %s, intervals %d, skipped %d, sent %d", minute, r.Action, st.Nudges, st.QueueDeferrals, len(p.sent))
		}
	}
}

func TestBusyQueueIncidentAndReset(t *testing.T) {
	for _, idle := range []bool{true, false} {
		w, p, run := hungWorld(t)
		w.cfg.Loop.Progress.MaxNudges = 1
		p.obs.Queued = 2
		run(0, true, "same")
		run(30*time.Minute, true, "same")
		if idle {
			p.obs.State = decide.Idle
			run(40*time.Minute, true, "same")
			st := queuedNudgeState(t, w)
			if st.Nudges != 0 || st.QueueDeferrals != 0 || !st.LastQueueDeferral.IsZero() || len(p.sent) != 0 {
				t.Fatal("idle with input did not reset cleanly")
			}
			continue
		}
		for minute := 40; minute <= 90; minute += 10 {
			run(time.Duration(minute)*time.Minute, true, "same")
		}
		j, err := incident.Load(w.dir)
		if err != nil || len(j.Records) < 3 {
			t.Fatalf("records %d error %v", len(j.Records), err)
		}
		skip, hold := j.Records[1], j.Records[len(j.Records)-1]
		if skip.Action != "none" || skip.Cause != incident.QueueDeferredCause || skip.Nudges != 1 || skip.Observation.Queued != 2 || len(skip.Decisions.Evaluations) != 1 || skip.Decisions.Evaluations[0].Cause != skip.Cause {
			t.Fatalf("skip %+v", skip)
		}
		if hold.Action != "await_user" || hold.Cause != incident.QueueStallCause || !hold.ControlAfter.AwaitingUser || len(p.sent) != 0 || queuedNudgeState(t, w).SendsRecorded != 0 {
			t.Fatalf("hold %+v", hold)
		}
	}
}
