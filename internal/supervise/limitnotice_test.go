package supervise

import (
	"context"
	"errors"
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
)

func startNotices(w *world) []report.Event {
	var out []report.Event
	for _, e := range w.reports {
		if e.Type == "limit_wait" && e.Data["start"] == true {
			out = append(out, e)
		}
	}
	return out
}

func TestAPersonIsToldAtOnceWhenNoRouteIsLeft(t *testing.T) {
	w, p := limitWaitWorld(t, 3*time.Hour)
	for i := range 12 {
		waitTick(t, w, t0.Add(time.Duration(i)*10*time.Minute))
	}
	got := startNotices(w)
	if len(got) != 1 || len(limitWaitReports(w)) != 0 || !got[0].At.Equal(t0) || len(p.sent) != 0 {
		t.Fatalf("%d notices, %s, %d sends", len(got), w.reportTypes(), len(p.sent))
	}
	reset := t0.Add(3 * time.Hour)
	for _, want := range []string{"at a usage limit and no other route can take over", "off for this error", "to reset in about 3 hours (" + reset.UTC().Format("2006-01-02 15:04") + " UTC) and tries again then"} {
		if !strings.Contains(got[0].Text, want) {
			t.Errorf("%q lacks %q", got[0].Text, want)
		}
	}
	d := got[0].Data
	if d["target"] != state.Primary || d["reason"] != "limit_failover_disabled" || !d["resetsAt"].(time.Time).Equal(reset) || !d["tryAgainAt"].(time.Time).Equal(reset) || len(d) != 5 {
		t.Fatalf("%+v", d)
	}
}

func TestALongWaitIsToldOnceAtItsStart(t *testing.T) {
	w, _ := limitWaitWorld(t, 72*time.Hour)
	for i := range 12 {
		waitTick(t, w, t0.Add(time.Duration(i)*10*time.Minute))
	}
	if len(limitWaitReports(w)) != 1 || len(startNotices(w)) != 0 {
		t.Fatalf("%s", w.reportTypes())
	}
}

func TestAWaitWithNoResetIsToldAtItsStartAndAgainAfterTheLongerWait(t *testing.T) {
	w, last := lastStepWorld(t)
	for i := range 48 {
		runTick(t, w, t0.Add(time.Duration(i)*30*time.Minute))
	}
	start, long := startNotices(w), limitWaitReports(w)
	if len(start) != 1 || len(long) != 1 || len(last.sent) < 3 {
		t.Fatalf("%d and %d notices, %d sends", len(start), len(long), len(last.sent))
	}
	since := long[0].Data["waitingSince"].(time.Time)
	next := start[0].Data["tryAgainAt"].(time.Time)
	if !start[0].At.Equal(since) || !next.Equal(since.Add(30*time.Minute)) || start[0].Data["resetsAt"] != nil ||
		!strings.Contains(start[0].Text, "reported no reset time") || !strings.Contains(start[0].Text, "in about 30 minutes (") || !strings.Contains(start[0].Text, "no other route is ready") {
		t.Fatalf("since %s: %+v", since, start[0])
	}
}

func TestAShortWaitIsToldOnlyWithoutAnotherRoute(t *testing.T) {
	for name, fallbacks := range map[string]bool{"one route": false, "other routes": true} {
		w := newWorld(t, true, fallbacks)
		w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
		w.cfg.Loop.Errors.WaitIfResetWithin = config.Duration{Duration: 30 * time.Minute}
		w.cfg.Loop.Report = &config.Report{Events: []string{"limit_wait"}}
		obs := limited
		obs.ResetsAt = t0.Add(20 * time.Minute)
		w.primary(obs)
		if res := waitTick(t, w, t0); !strings.HasSuffix(res.Reason, "; waiting") {
			t.Fatalf("%s: %+v", name, res)
		}
		if got := startNotices(w); len(got) == 1 == fallbacks {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestANewWaitIsToldAtMostOnceAnHour(t *testing.T) {
	w, p := limitWaitWorld(t, 4*time.Hour)
	wait := p.obs
	at := func(minute int, obs decide.Observation, want int) {
		t.Helper()
		p.obs = obs
		runTick(t, w, t0.Add(time.Duration(minute)*time.Minute))
		if got := len(startNotices(w)); got != want {
			t.Fatalf("minute %d: %d notices, want %d", minute, got, want)
		}
	}
	at(0, wait, 1)
	at(10, decide.Observation{State: decide.Unknown}, 1)
	at(20, wait, 1)
	at(30, decide.Observation{State: decide.Active}, 1)
	at(40, wait, 1)
	at(50, wait, 1)
	at(60, wait, 2)
	at(130, wait, 2)
}

func TestAStartNoticeIsSavedBeforeItIsSentAndNeverRepeated(t *testing.T) {
	w, _ := limitWaitWorld(t, 3*time.Hour)
	calls := 0
	failing := reporterFunc(func(e report.Event) error {
		if e.Type != "limit_wait" {
			return nil
		}
		calls++
		if n, err := state.LoadLimitNotice(w.dir); err != nil || n == nil || n.Target != state.Primary || n.Ended {
			t.Errorf("sent before it was saved: %+v %v", n, err)
		}
		return errors.New("example: refused")
	})
	for i := range 3 {
		o := w.opts(t0.Add(time.Duration(i) * 10 * time.Minute))
		o.Reporter = failing
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d sends", calls)
	}
}

type reporterFunc func(report.Event) error

func (f reporterFunc) Report(_ context.Context, e report.Event) error { return f(e) }

func TestNoStartNoticeWhenItMayNotOrCannotBeTold(t *testing.T) {
	for name, edit := range map[string]func(*world){
		"not subscribed":    func(w *world) { w.cfg.Loop.Report.Events = []string{"await_user"} },
		"no report section": func(w *world) { w.cfg.Loop.Report = nil },
		"paused": func(w *world) {
			c, err := control.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			c.Paused = true
			if err := control.Save(w.dir, c); err != nil {
				t.Fatal(err)
			}
		},
		"a damaged record": func(w *world) {
			if err := os.WriteFile(filepath.Join(w.dir, state.LimitNoticeName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		w, _ := limitWaitWorld(t, 3*time.Hour)
		edit(w)
		runTick(t, w, t0)
		runTick(t, w, t0.Add(10*time.Minute))
		if got := startNotices(w); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
		if b, _ := os.ReadFile(filepath.Join(w.dir, state.LimitNoticeName)); name == "a damaged record" && string(b) != "{" {
			t.Errorf("the damaged record was changed: %q", b)
		}
	}
	w, _ := limitWaitWorld(t, 3*time.Hour)
	o := w.opts(t0)
	o.DryRun = true
	if _, err := Tick(context.Background(), w.cfg, o); err != nil || len(w.reports) != 0 {
		t.Fatalf("a dry run: %v %s", err, w.reportTypes())
	}
	if n, err := state.LoadLimitNotice(w.dir); n != nil || err != nil {
		t.Fatalf("a dry run saved %+v %v", n, err)
	}
}

func TestAWaitIsToldInHoursAndMinutes(t *testing.T) {
	for d, want := range map[time.Duration]string{
		3 * time.Hour:                   "3 hours",
		30 * time.Minute:                "30 minutes",
		2*time.Hour + 15*time.Minute:    "2 hours 15 minutes",
		time.Hour:                       "1 hour",
		time.Hour + time.Minute:         "1 hour 1 minute",
		time.Minute:                     "1 minute",
		10 * time.Second:                "1 minute",
		59*time.Minute + 40*time.Second: "1 hour",
		50 * time.Hour:                  "50 hours",
	} {
		if got := spanWords(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

func TestAWaitWithNoKnownTimeNamesNone(t *testing.T) {
	w, _ := limitWaitWorld(t, 3*time.Hour)
	tk := &tick{loop: w.cfg.Loop, now: t0}
	text, data := tk.limitWaitBegan(state.Primary, decide.WaitFailoverDisabled, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit})
	_, reset := data["resetsAt"]
	_, again := data["tryAgainAt"]
	if reset || again || strings.Contains(text, "0001") || strings.Contains(text, "in about") || !strings.Contains(text, "The provider reported no reset time. Looptender waits for the limit to end and tries again then.") {
		t.Fatalf("%q %+v", text, data)
	}
}
