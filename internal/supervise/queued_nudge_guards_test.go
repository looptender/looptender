package supervise

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func queuedNudgeState(t *testing.T, w *world) state.File {
	t.Helper()
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestQueuedNudgeDryRunPreservesDueSend(t *testing.T) {
	w, p, run := hungWorld(t)
	p.obs.Queued = 2
	for at := time.Duration(0); at < 30*time.Minute; at += 10 * time.Minute {
		run(at, true, "same")
	}
	before := queuedNudgeState(t, w)
	opts := w.opts(t0.Add(30 * time.Minute))
	opts.DryRun = true
	opts.Fingerprint = func([]string) (string, error) { return "same", nil }
	opts.Online = func(context.Context) bool { t.Error("dry run checked connectivity"); return true }
	r, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || !r.DryRun || r.Action != "none" || len(p.sent) != 0 || p.stopped != 0 {
		t.Fatalf("dry run action %s, sent %d, stopped %d, error %v", r.Action, len(p.sent), p.stopped, err)
	}
	after := queuedNudgeState(t, w)
	if before.QueueDeferrals != after.QueueDeferrals || !before.LastQueueDeferral.Equal(after.LastQueueDeferral) ||
		before.Nudges != after.Nudges || before.HeldNudges != after.HeldNudges || before.SendsRecorded != after.SendsRecorded ||
		!after.LastSendAttemptAt.Equal(before.LastSendAttemptAt) || !after.LastSentAt.Equal(before.LastSentAt) {
		t.Fatal("dry run changed the nudge countdown or recorded a send")
	}
	p.obs.Queued = 0
	r = run(30*time.Minute, true, "same")
	if r.Action != "nudge" || len(p.sent) != 1 || len(p.modes) != 1 || p.modes[0] != adapter.ModeQueue {
		t.Fatalf("after dry run action %s, sent %d, modes %v", r.Action, len(p.sent), p.modes)
	}
}

func TestQueuedNudgeOutagePreservesStallWindow(t *testing.T) {
	w, p, run := hungWorld(t)
	p.obs.Queued = 1
	for minute := 0; minute <= 80; minute += 10 {
		offline := minute == 30 || minute == 40
		r := run(time.Duration(minute)*time.Minute, !offline, "same")
		st := queuedNudgeState(t, w)
		if (r.Network == "down") != offline || (!st.NetworkDownSince.IsZero()) != offline {
			t.Fatalf("+%dm network %q, down since %v", minute, r.Network, st.NetworkDownSince)
		}
		want := 0
		if minute == 80 {
			want = 1
		}
		if r.Action != "none" || st.Nudges != want || st.QueueDeferrals != want || st.HeldNudges != 0 || len(p.sent) != 0 || p.stopped != 0 || st.SendsRecorded != 0 || !st.LastSendAttemptAt.IsZero() || !st.LastSentAt.IsZero() {
			t.Fatalf("+%dm action %s, nudges %d want %d, held %d, sent %d, stopped %d, recorded %d", minute, r.Action, st.Nudges, want, st.HeldNudges, len(p.sent), p.stopped, st.SendsRecorded)
		}
	}
}

func TestQueuedNudgeStopHungTurnAfterDrain(t *testing.T) {
	w, p, run, back := stopJourney(t)
	p.obs.Queued = 1
	for minute := 0; minute <= 210; minute += 10 {
		if minute == 40 {
			p.obs.Queued = 0
		}
		if minute == 160 {
			p.obs.Queued = 1
		}
		at := back + time.Duration(minute)*time.Minute
		r := run(at, true, "same")
		ctl, err := control.Load(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		wantAction := "none"
		if minute == 210 {
			wantAction = "await_user"
		}
		wantStops := 0
		if minute >= 90 {
			wantStops = 1
		}
		if r.Action != wantAction || ctl.AwaitingUser != (minute == 210) || len(p.sent) != 0 || p.stopped != wantStops {
			t.Fatalf("+%dm action %s, awaiting user %t, sent %d, stopped %d want %d", minute, r.Action, ctl.AwaitingUser, len(p.sent), p.stopped, wantStops)
		}
		rec, err := state.LoadHungStop(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		if minute < 90 {
			if rec != nil {
				t.Fatalf("+%dm premature stop record %+v", minute, rec)
			}
		} else if rec == nil || rec.Turn != p.obs.Turn.ID || !rec.At.Equal(t0.Add(back+90*time.Minute)) {
			t.Fatalf("+%dm stop record %+v", minute, rec)
		}
		if minute == 30 && strings.Contains(w.reportTypes(), "hung_turn") {
			t.Fatal("queued input qualified as a hung turn")
		}
		if minute == 30 || minute == 90 || minute == 150 {
			st := queuedNudgeState(t, w)
			wantHeld := (minute - 30) / 60
			if st.Nudges != 1+wantHeld || st.QueueDeferrals != 1 || st.HeldNudges != wantHeld {
				t.Fatalf("+%dm nudges %d, held %d, want one skipped and %d held", minute, st.Nudges, st.HeldNudges, wantHeld)
			}
		}
	}
}
