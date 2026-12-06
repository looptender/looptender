package supervise

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func stopHungTurn(l *config.Loop) { l.Progress.StopHungTurn = true }

// stopJourney is hungJourney with progress.stop_hung_turn on, after an
// outage of four hours.
func stopJourney(t *testing.T) (*world, *fakeAdapter, func(time.Duration, bool, string) Result, time.Duration) {
	t.Helper()
	return hungJourney(t, 4*time.Hour, stopHungTurn)
}

// A hung turn is stopped once, at the check where the stall rule would send
// its first nudge, and nothing is sent into it. The record names the turn.
// When the stop has ended the turn, the ordinary rules recover it: an idle
// thread is woken, an errored one re-prompted. Neither is held.
func TestHungTurnStoppedOnceThenRecovered(t *testing.T) {
	for _, after := range []struct {
		name   string
		obs    decide.Observation
		action string
	}{
		{"idle", decide.Observation{State: decide.Idle}, "wake"},
		{"error", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, "reprompt"},
	} {
		t.Run(after.name, func(t *testing.T) {
			w, p, run, back := stopJourney(t)
			for at := time.Duration(0); at < 30*time.Minute; at += 10 * time.Minute {
				if r := run(back+at, true, "same"); r.Reason != "active" || p.stopped != 0 {
					t.Fatalf("+%s: %s (%s), stopped %d", at, r.Action, r.Reason, p.stopped)
				}
			}
			r := run(back+30*time.Minute, true, "same")
			if r.Action != "none" || r.Reason != decide.HungTurnStopReason || p.stopped != 1 || len(p.sent) != 0 {
				t.Fatalf("stop check: %s (%s), stopped %d, sent %d", r.Action, r.Reason, p.stopped, len(p.sent))
			}
			rec, err := state.LoadHungStop(w.dir)
			if err != nil || rec == nil || rec.Turn != "turn-example-1" || !rec.At.Equal(t0.Add(back+30*time.Minute)) {
				t.Fatalf("record %+v, %v", rec, err)
			}
			if got := strings.Count(w.reportTypes(), "hung_turn"); got != 2 {
				t.Fatalf("hung_turn reports %d: %s", got, w.reportTypes())
			}
			if last := w.reports[len(w.reports)-1]; !strings.Contains(last.Text, "stopped the turn on") {
				t.Fatalf("stop report: %q", last.Text)
			}
			p.obs = after.obs
			if r := run(back+40*time.Minute, true, "same"); r.Action != after.action || len(p.sent) != 1 || p.modes[0] == "queue" {
				t.Fatalf("after the stop: %s (%s), sent %d", r.Action, r.Reason, len(p.sent))
			}
			if p.stopped != 1 {
				t.Fatalf("stopped %d", p.stopped)
			}
			if st, _ := state.Load(w.dir); st.HungTurn != nil {
				t.Fatalf("the watch outlived the turn: %+v", st.HungTurn)
			}
			if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
				t.Fatalf("held: %s", ctl.Note)
			}
		})
	}
}

// A slow turn that is still doing something is never stopped: one that logs
// after the outage, and one waiting on a tool. The stall rule handles them as
// it would without the opt-in.
func TestHungTurnStopLeavesASlowTurnAlone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		slow  func(p *fakeAdapter, now time.Time)
		nudge bool
	}{
		{"logs after the outage", func(p *fakeAdapter, now time.Time) {
			p.obs.Turn = &decide.TurnActivity{ID: "turn-example-1", LastActivityAt: now.Add(-time.Minute)}
		}, false},
		{"waits on a tool", func(p *fakeAdapter, now time.Time) {
			p.obs.Turn = &decide.TurnActivity{ID: "turn-example-1", LastActivityAt: t0.Add(-5 * time.Minute), ToolsRunning: true}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, run, back := stopJourney(t)
			for at := time.Duration(0); at <= 3*time.Hour+30*time.Minute; at += 10 * time.Minute {
				tc.slow(p, t0.Add(back+at))
				r := run(back+at, true, "same")
				if r.Reason == decide.HungTurnStopReason || strings.Contains(r.Reason, "may be hung") {
					t.Fatalf("+%s: %s", at, r.Reason)
				}
			}
			if p.stopped != 0 {
				t.Fatalf("a slow turn was stopped %d times", p.stopped)
			}
			if tc.nudge && len(p.sent) == 0 {
				t.Fatal("the stall rule sent no nudge to a silent turn waiting on a tool")
			}
			if rec, err := state.LoadHungStop(w.dir); rec != nil || err != nil {
				t.Fatalf("record %+v, %v", rec, err)
			}
		})
	}
}

// A turn is stopped once, whatever the stop did: a stop that did not end it,
// one that failed, and one whose record says it may have been made are never
// made again. The stall rule's hold then comes when it would have without the
// opt-in, and says the turn was stopped once.
func TestHungTurnNeverStoppedTwice(t *testing.T) {
	hold := 3*time.Hour + 30*time.Minute
	for _, tc := range []struct {
		name    string
		prepare func(w *world, p *fakeAdapter)
		stopped int
		note    string
	}{
		{"stop did not end it", func(*world, *fakeAdapter) {}, 1, decide.HungTurnStoppedHoldReason},
		{"stop failed", func(_ *world, p *fakeAdapter) { p.stopFails = errors.New("bb: thread stop failed") }, 1, decide.HungTurnStoppedHoldReason},
		{"recorded before", func(w *world, _ *fakeAdapter) {
			if err := state.SaveHungStop(w.dir, "turn-example-1", t0); err != nil {
				t.Fatal(err)
			}
		}, 0, decide.HungTurnStoppedHoldReason},
		{"record unreadable", func(w *world, _ *fakeAdapter) {
			if err := os.WriteFile(filepath.Join(w.dir, state.HungStopFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 0, decide.HungTurnStoppedHoldReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, run, back := stopJourney(t)
			tc.prepare(w, p)
			for at := time.Duration(0); at <= hold; at += 10 * time.Minute {
				r := run(back+at, true, "same")
				want := ""
				switch {
				case at < 30*time.Minute:
					want = "active"
				case at == 30*time.Minute && tc.stopped == 1:
					want = decide.HungTurnStopReason
				case at == hold:
					want = "no progress after 3 nudges (3" + decide.HeldNudgesClause + "); " + tc.note
				case (at-30*time.Minute)%time.Hour == 0:
					want = decide.HungTurnNudgeReason
				case at > 30*time.Minute || tc.stopped == 0:
					want = decide.HungTurnStoppedReason
				}
				if r.Reason != want {
					t.Fatalf("+%s: %s, want %s", at, r.Reason, want)
				}
			}
			if p.stopped != tc.stopped || len(p.sent) != 0 {
				t.Fatalf("stopped %d, want %d; sent %d", p.stopped, tc.stopped, len(p.sent))
			}
			if ctl, _ := control.Load(w.dir); !ctl.AwaitingUser || !strings.HasSuffix(ctl.Note, tc.note) {
				t.Fatalf("%+v", ctl)
			}
		})
	}
}

// Without the opt-in nothing changes: no stop, no record, and the wait and
// hold read as before.
func TestHungTurnNotStoppedWithoutTheOptIn(t *testing.T) {
	w, p, run, back := hungJourney(t, 4*time.Hour)
	hold := 3*time.Hour + 30*time.Minute
	var reasons []string
	for at := time.Duration(0); at <= hold; at += 10 * time.Minute {
		reasons = append(reasons, run(back+at, true, "same").Reason)
	}
	if p.stopped != 0 || len(p.sent) != 0 {
		t.Fatalf("stopped %d, sent %d", p.stopped, len(p.sent))
	}
	for _, r := range reasons {
		if r == decide.HungTurnStopReason || r == decide.HungTurnStoppedReason || strings.Contains(r, decide.HungTurnStoppedHoldReason) {
			t.Fatalf("opt-in wording without the opt-in: %s", r)
		}
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.HungStopFileName)); !os.IsNotExist(err) {
		t.Fatalf("record written without the opt-in: %v", err)
	}
	if ctl, _ := control.Load(w.dir); ctl.Note != "no progress after 3 nudges (3"+decide.HeldNudgesClause+"); "+decide.HungTurnHoldReason {
		t.Fatalf("%+v", ctl)
	}
	for _, rep := range w.reports {
		if strings.Contains(rep.Text, "may be hung") && !strings.Contains(rep.Text, "has not stopped it") {
			t.Fatalf("report %q", rep.Text)
		}
	}
}
