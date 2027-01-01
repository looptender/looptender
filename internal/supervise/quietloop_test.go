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

func quietWorld(t *testing.T, obs decide.Observation, events ...string) (*world, *fakeAdapter) {
	w, p := unreadWorld(t, events...)
	p.obs = obs
	return w, p
}

func quietReports(w *world) []map[string]any {
	var out []map[string]any
	for _, r := range w.reports {
		if r.Data["quietCause"] != nil {
			out = append(out, r.Data)
		}
	}
	return out
}

func TestALoopThatFinishesNoTurnIsReportedOnceAndAgainAfterADay(t *testing.T) {
	w, p := quietWorld(t, decide.Observation{State: decide.Idle, Queued: 1}, "error")
	for m := 0; m <= 72*60; m += 10 {
		tickAt(w, time.Duration(m)*time.Minute)
		want := 0
		if m >= 2*60 {
			want++
		}
		if m >= 26*60 {
			want++
		}
		if got := quietReports(w); len(got) != want {
			t.Fatalf("+%dm: %d reports, want %d", m, len(got), want)
		}
	}
	e := w.reports[0]
	if e.Type != "error" || e.Data["quietCause"] != "message_queued" || e.Data["target"] != "primary" || !strings.Contains(e.Text, "no turn has finished normally since 2026-11-09T12:00:00Z (2h") || !strings.Contains(e.Text, "delete the queued message") {
		t.Fatalf("%+v", e)
	}
	if ctl, _ := control.Load(w.dir); len(p.sent) != 0 || ctl.AwaitingUser || ctl.Paused || ctl.Stop || !ctl.Enabled {
		t.Fatalf("sent %d, control %+v", len(p.sent), ctl)
	}
	p.obs = decide.Observation{State: decide.Idle}
	tickAt(w, 73*time.Hour)
	if q, err := state.LoadQuietLoop(w.dir); q != nil || err != nil {
		t.Fatalf("%+v %v", q, err)
	}
}

func TestATurnThatFailsAndStartsAgainDoesNotHideThatNoneFinishes(t *testing.T) {
	for name, finished := range map[string]bool{"none finishes": false, "control: one finishes": true} {
		t.Run(name, func(t *testing.T) {
			w, p := quietWorld(t, decide.Observation{}, "error")
			w.cfg.Loop.Errors.MaxReprompts = 1000
			for m := 0; m <= 3*60; m += 5 {
				at := t0.Add(time.Duration(m) * time.Minute)
				p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
				if m%10 == 5 {
					p.obs = decide.Observation{State: decide.Active, Turn: &decide.TurnActivity{ID: "example-turn", LastActivityAt: at}}
				}
				if finished && m == 95 {
					p.obs.TurnCompletedAt = at
				}
				tickAt(w, time.Duration(m)*time.Minute)
			}
			if got := len(quietReports(w)); (got == 1) == finished {
				t.Fatalf("%d reports", got)
			}
		})
	}
}

func TestALimitWaitThatNobodyWasToldAboutIsReported(t *testing.T) {
	sliding := func(at time.Time) time.Time { return at.Add(5 * time.Hour) }
	for name, c := range map[string]struct {
		events []string
		reset  func(time.Time) time.Time
		first  time.Duration
	}{
		"a reset that keeps moving":            {[]string{"error", "limit_wait"}, sliding, 6 * time.Hour},
		"a long wait outside the subscription": {[]string{"error"}, func(time.Time) time.Time { return t0.Add(40 * time.Hour) }, 6 * time.Hour},
		"control: a long wait already told":    {[]string{"error", "limit_wait"}, func(time.Time) time.Time { return t0.Add(40 * time.Hour) }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := quietWorld(t, decide.Observation{}, c.events...)
			w.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: 6 * time.Hour}
			first := time.Duration(0)
			for m := 0; m <= 12*60 && first == 0; m += 10 {
				after := time.Duration(m) * time.Minute
				p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: c.reset(t0.Add(after))}
				tickAt(w, after)
				if len(quietReports(w)) > 0 {
					first = after
				}
			}
			if first != c.first {
				t.Fatalf("first report after %s, want %s: %s", first, c.first, w.reportTypes())
			}
		})
	}
}

func TestAHeldLoopAndADryRunAreNotReported(t *testing.T) {
	w, _ := quietWorld(t, decide.Observation{State: decide.Pending}, "error")
	tickAt(w, 0)
	if q, _ := state.LoadQuietLoop(w.dir); q == nil || q.Cause != "agent_pending" {
		t.Fatalf("%+v", q)
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	tickAt(w, 3*time.Hour)
	if q, _ := state.LoadQuietLoop(w.dir); q != nil || len(w.reports) != 0 {
		t.Fatalf("%+v %s", q, w.reportTypes())
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = false }); err != nil {
		t.Fatal(err)
	}
	o := w.opts(t0.Add(4 * time.Hour))
	o.DryRun = true
	if _, err := Tick(t.Context(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	if q, _ := state.LoadQuietLoop(w.dir); q != nil {
		t.Fatalf("a dry run recorded %+v", q)
	}
}

func TestQuietTimeWithoutChecksDoesNotCountUnlessChecksAreRare(t *testing.T) {
	w, _ := quietWorld(t, decide.Observation{State: decide.Pending}, "error")
	for m := 0; m <= 30; m += 5 {
		tickAt(w, time.Duration(m)*time.Minute)
	}
	tickAt(w, 10*time.Hour)
	if got := len(quietReports(w)); got != 0 {
		t.Fatalf("%d reports right after the gap", got)
	}
	rare, _ := quietWorld(t, decide.Observation{State: decide.Pending}, "error")
	for d := range 4 {
		tickAt(rare, time.Duration(d)*24*time.Hour)
	}
	if got := len(quietReports(rare)); got == 0 {
		t.Fatal("a loop checked once a day was never reported")
	}
}

func TestAnAgentReportedAsUnreadIsNotReportedTwice(t *testing.T) {
	w, p := unreadWorld(t, "all")
	p.obsErr = errors.New("fictional observation failure")
	for m := 0; m <= 5*60; m += 5 {
		tickAt(w, time.Duration(m)*time.Minute)
	}
	if got := w.reportTypes(); got != "error" || len(quietReports(w)) != 0 {
		t.Fatalf("%s", got)
	}
}

func TestADamagedQuietRecordStartsAgainAndHoldsNothing(t *testing.T) {
	w, _ := quietWorld(t, decide.Observation{State: decide.Pending}, "error")
	if err := os.WriteFile(filepath.Join(w.dir, state.QuietLoopName), []byte(`{"version":1`), 0o600); err != nil {
		t.Fatal(err)
	}
	res := tickAt(w, 0)
	q, err := state.LoadQuietLoop(w.dir)
	if err != nil || q == nil || !q.Since.Equal(t0) || res.Outcome != "succeeded" || !strings.Contains(strings.Join(res.Warnings, " "), "starts again") {
		t.Fatalf("%+v %v %+v", q, err, res)
	}
}

func TestAnErrorAfterALimitWaitGetsItsOwnTwoHours(t *testing.T) {
	w, p := quietWorld(t, decide.Observation{}, "error")
	w.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: 6 * time.Hour}
	w.cfg.Loop.Errors.MaxReprompts = 1000
	for m := 0; m <= 7*60; m += 10 {
		p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(5 * time.Hour)}
		if m >= 5*60 {
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrOverloaded}
		}
		tickAt(w, time.Duration(m)*time.Minute)
		if got := len(quietReports(w)); got != 0 && m < 6*60+50 || got == 0 && m == 7*60 {
			t.Fatalf("+%dm: %d reports, last %s", m, got, w.reportTypes())
		}
	}
}

func TestALimitWithNoWindowResetOrModelIsReported(t *testing.T) {
	w, p := quietWorld(t, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, Queued: 1}, "error")
	for m := 0; m <= 2*60; m += 10 {
		tickAt(w, time.Duration(m)*time.Minute)
	}
	if got := quietReports(w); len(got) != 1 || got[0]["quietCause"] != "usage_limit" || len(p.sent) != 0 {
		t.Fatalf("%+v, sent %d", got, len(p.sent))
	}
}

func TestOnlyAPendingAgentGetsThreeHours(t *testing.T) {
	for name, c := range map[string]struct {
		state decide.State
		first time.Duration
	}{
		"pending":           {decide.Pending, 3 * time.Hour},
		"control: stopping": {decide.Stopping, 2 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := quietWorld(t, decide.Observation{State: c.state}, "error")
			for m := 0; m <= 4*60; m += 5 {
				at := time.Duration(m) * time.Minute
				tickAt(w, at)
				if got := len(quietReports(w)); (got == 1) != (at >= c.first) {
					t.Fatalf("+%s: %d reports", at, got)
				}
			}
		})
	}
}
