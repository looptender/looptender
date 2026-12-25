package supervise

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testaccess"
)

func unreadWorld(t *testing.T, events ...string) (*world, *fakeAdapter) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Report = &config.Report{Events: events}
	return w, w.primary(decide.Observation{State: decide.Unknown})
}

func tickAt(w *world, after time.Duration) Result {
	res, _ := Tick(context.Background(), w.cfg, w.opts(t0.Add(after)))
	return res
}

func TestAnAgentThatCannotBeReadIsReportedOnceThenDailyThenWhenItWorks(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		read string
		text string
	}{
		"status fails":  {errors.New("fictional observation failure"), "read_failed", "example-loop: could not observe primary: fictional observation failure"},
		"state unknown": {nil, "state_unknown", "example-loop: could not observe primary: its state reads unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := unreadWorld(t, "all")
			p.obsErr = tc.err
			for m := 0; m < 24*60; m += 5 {
				res := tickAt(w, time.Duration(m)*time.Minute)
				if res.Action != "none" || len(p.sent) != 0 {
					t.Fatalf("+%dm: %+v", m, res)
				}
				want := 0
				if m >= 15 {
					want = 1
				}
				if len(w.reports) != want {
					t.Fatalf("+%dm: reports %q, want %d", m, w.reportTypes(), want)
				}
			}
			e := w.reports[0]
			if e.Type != "error" || !strings.HasPrefix(e.Text, tc.text) || e.Data["target"] != "primary" || e.Data["agentRead"] != tc.read || e.Data["unreadChecks"] != 4 {
				t.Fatalf("%+v", e)
			}
			if ctl, _ := control.Load(w.dir); ctl.AwaitingUser || ctl.Paused || ctl.Stop || !ctl.Enabled {
				t.Fatalf("an unread agent held the loop: %+v", ctl)
			}
			tickAt(w, 24*time.Hour)
			tickAt(w, 24*time.Hour+5*time.Minute)
			if got := w.reportTypes(); got != "error,error" {
				t.Fatalf("after a day: %q", got)
			}
			p.obs, p.obsErr = decide.Observation{State: decide.Active}, nil
			tickAt(w, 24*time.Hour+10*time.Minute)
			tickAt(w, 24*time.Hour+15*time.Minute)
			if got := w.reportTypes(); got != "error,error,recovered" {
				t.Fatalf("after recovery: %q", got)
			}
			if e := w.reports[2]; e.Data["agentRead"] != "ok" || !strings.Contains(e.Text, "can read primary again") {
				t.Fatalf("%+v", e)
			}
			u, err := state.LoadAgentUnread(w.dir)
			if st, _ := state.Load(w.dir); err != nil || u != nil || st.FailedChecks != 0 {
				t.Fatalf("%+v %v %d", u, err, st.FailedChecks)
			}
		})
	}
}

func TestAnUnknownStateIsCountedAsAFailedCheck(t *testing.T) {
	w, _ := unreadWorld(t, "error")
	for i := 1; i <= 3; i++ {
		res := tickAt(w, time.Duration(i)*time.Minute)
		st, err := state.Load(w.dir)
		if err != nil || st.FailedChecks != i || !st.FailedSince.Equal(t0.Add(time.Minute)) || res.Outcome != "succeeded" || res.Reason != "status unknown" {
			t.Fatalf("check %d: %d since %s, %+v %v", i, st.FailedChecks, st.FailedSince, res, err)
		}
	}
}

func TestAShortReadFailureIsNotReported(t *testing.T) {
	w, p := unreadWorld(t, "all")
	p.obsErr = errors.New("fictional observation failure")
	tickAt(w, 0)
	tickAt(w, 10*time.Minute)
	p.obs, p.obsErr = decide.Observation{State: decide.Active}, nil
	tickAt(w, 15*time.Minute)
	if len(w.reports) != 0 {
		t.Fatal(w.reportTypes())
	}
}

func TestANewCauseIsReportedOncePerOutage(t *testing.T) {
	w, p := unreadWorld(t, "error")
	for i := 0; i < 12; i++ {
		p.obsErr = nil
		if i >= 6 && i%2 == 0 {
			p.obsErr = errors.New("fictional observation failure")
		}
		tickAt(w, time.Duration(i)*5*time.Minute)
	}
	if len(w.reports) != 2 || w.reports[0].Data["agentRead"] != "state_unknown" || w.reports[1].Data["agentRead"] != "read_failed" {
		t.Fatalf("%+v", w.reports)
	}
}

func TestTimeWithoutChecksIsNotAnOutage(t *testing.T) {
	w, _ := unreadWorld(t, "error")
	tickAt(w, 0)
	tickAt(w, 8*time.Hour)
	if len(w.reports) != 0 {
		t.Fatalf("one check on each side of a long gap was reported: %+v", w.reports)
	}
	tickAt(w, 8*time.Hour+15*time.Minute)
	if len(w.reports) != 1 {
		t.Fatalf("%+v", w.reports)
	}
}

func TestALoopCheckedRarelyIsReportedAtTheThirdFailedCheck(t *testing.T) {
	for name, every := range map[string]time.Duration{"hourly": time.Hour, "daily": 24 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			w, _ := unreadWorld(t, "error")
			w.cfg.Loop.Daemon.Interval = config.Duration{Duration: 5 * time.Minute}
			for i := 0; i < 3; i++ {
				if len(w.reports) != 0 {
					t.Fatalf("reported after %d checks", i)
				}
				tickAt(w, time.Duration(i)*every)
			}
			if len(w.reports) != 1 || w.reports[0].Data["unreadChecks"] != 3 || !w.reports[0].Data["unreadSince"].(time.Time).Equal(t0) {
				t.Fatalf("%+v", w.reports)
			}
		})
	}
}

func TestAQuietObservedSessionIsNotAnOutage(t *testing.T) {
	w, _ := unreadWorld(t, "all")
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter}
	for i := 0; i < 6; i++ {
		tickAt(w, time.Duration(i)*5*time.Minute)
	}
	if st, _ := state.Load(w.dir); len(w.reports) != 0 || st.FailedChecks != 0 {
		t.Fatalf("%q, %d failed checks", w.reportTypes(), st.FailedChecks)
	}
}

type undeliveredReporter struct {
	calls int
	types []string
	down  bool
}

func (r *undeliveredReporter) Report(_ context.Context, e report.Event) error {
	r.calls++
	r.types = append(r.types, e.Type+": "+e.Text)
	if r.down {
		return errors.Join(errors.New("fictional transport failure"), report.ErrNoRetry)
	}
	return nil
}

func TestAnOfflineNoticeIsTriedAgainAndAnUndeliveredOneIsNot(t *testing.T) {
	for name, tc := range map[string]struct {
		online bool
		calls  int
	}{"offline": {false, 4}, "online": {true, 1}} {
		t.Run(name, func(t *testing.T) {
			w, _ := unreadWorld(t, "error")
			r := &undeliveredReporter{down: true}
			for i := 0; i < 8; i++ {
				if i == 6 {
					r.down = false
				}
				o := w.opts(t0.Add(time.Duration(i) * 5 * time.Minute))
				o.Reporter, o.Online = r, func(context.Context) bool { return tc.online || !r.down }
				if _, err := Tick(context.Background(), w.cfg, o); err != nil {
					t.Fatal(err)
				}
			}
			if r.calls != tc.calls {
				t.Fatalf("%d attempts, want %d", r.calls, tc.calls)
			}
		})
	}
}

func TestADryRunReportsAndRecordsNoOutage(t *testing.T) {
	w, _ := unreadWorld(t, "all")
	for i := 0; i < 6; i++ {
		o := w.opts(t0.Add(time.Duration(i) * 5 * time.Minute))
		o.DryRun = true
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}
	u, err := state.LoadAgentUnread(w.dir)
	if st, _ := state.Load(w.dir); len(w.reports) != 0 || err != nil || u != nil || st.FailedChecks != 0 {
		t.Fatalf("%q %+v %v %d", w.reportTypes(), u, err, st.FailedChecks)
	}
}

func TestAnUnusableOutageRecordStartsAgain(t *testing.T) {
	w, _ := unreadWorld(t, "error")
	if err := os.WriteFile(filepath.Join(w.dir, state.AgentUnreadName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if res := tickAt(w, time.Duration(i)*5*time.Minute); i == 0 && len(res.Warnings) == 0 {
			t.Fatal("no warning about the unusable record")
		}
	}
	if len(w.reports) != 1 {
		t.Fatalf("%+v", w.reports)
	}
}

func TestANoticeThatCannotBeRecordedIsNotSent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	w, _ := unreadWorld(t, "all")
	tickAt(w, 0)
	tickAt(w, 10*time.Minute)
	testaccess.ReadOnlyFolder(t, w.dir)
	tickAt(w, 15*time.Minute)
	tickAt(w, 20*time.Minute)
	if len(w.reports) != 0 {
		t.Fatal(w.reportTypes())
	}
}

func TestAnOfflineNoticeUsesTheDefaultCheckOnce(t *testing.T) {
	for name, offline := range map[string]bool{"offline": true, "online": false} {
		t.Run(name, func(t *testing.T) {
			w, _ := unreadWorld(t, "error")
			asked := 0
			srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				asked++
				if offline {
					http.Redirect(rw, r, "/portal", http.StatusFound)
				}
			}))
			defer srv.Close()
			w.cfg.Loop.TickTimeout = config.Duration{Duration: config.DefaultTickTimeout}
			w.cfg.Loop.Network = config.Network{Check: "on", URL: srv.URL + "/zen", Timeout: config.Duration{Duration: 5 * time.Second}}
			r := &undeliveredReporter{down: true}
			for i := 0; i < 8; i++ {
				o := w.opts(t0.Add(time.Duration(i) * 5 * time.Minute))
				o.Reporter, o.Online, o.CheckNetwork = r, nil, nil
				before, calls := asked, r.calls
				if _, err := Tick(context.Background(), w.cfg, o); err != nil {
					t.Fatal(err)
				}
				if asked-before != r.calls-calls {
					t.Fatalf("check %d asked the network %d times for %d attempts", i, asked-before, r.calls-calls)
				}
			}
			if want := map[bool]int{true: 5, false: 1}[offline]; r.calls != want {
				t.Fatalf("%d attempts, want %d", r.calls, want)
			}
		})
	}
}

func TestAnUnreadNoticeSharesTheCheckOfTheSameRun(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Report = &config.Report{Events: []string{"error"}}
	w.primary(decide.Observation{State: decide.Unknown})
	r := &undeliveredReporter{down: true}
	for i := 0; i < 5; i++ {
		asked := 0
		o := w.opts(t0.Add(time.Duration(i) * 5 * time.Minute))
		o.Reporter, o.Online = r, func(context.Context) bool { asked++; return false }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil || asked != 1 || len(res.Probes) == 0 || res.Probes[0].Skipped != "network_down" {
			t.Fatalf("check %d asked %d times: %+v %v", i, asked, res, err)
		}
	}
	if n := strings.Count(strings.Join(r.types, "\n"), "error: "); n != 2 {
		t.Fatalf("%d attempts, want 2: %q", n, r.types)
	}
}
