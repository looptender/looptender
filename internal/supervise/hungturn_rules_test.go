package supervise

import (
	"context"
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

func holdOffset(t *testing.T, run func(time.Duration, bool, string) Result, from time.Duration) time.Duration {
	t.Helper()
	for after := time.Duration(0); after <= 12*time.Hour; after += 10 * time.Minute {
		if r := run(from+after, true, "same"); r.Action == "await_user" {
			return after
		}
	}
	t.Fatal("never held")
	return 0
}

func TestHungTurnWatchSurvivesAFailedLogRead(t *testing.T) {
	w, p, run, back := hungJourney(t, 4*time.Hour)
	waitFrom(t, run, back)
	turn := p.obs.Turn
	p.obs.Turn, p.obs.TurnUnknown, p.obs.RetryUnverified = nil, true, true
	if r := run(back+50*time.Minute, true, "same"); r.Action != "none" || len(p.sent) != 0 {
		t.Fatalf("log unreadable: %s (%s)", r.Action, r.Reason)
	}
	if st, _ := state.Load(w.dir); st.HungTurn == nil || st.HungTurn.Since.IsZero() {
		t.Fatalf("the watch was dropped: %+v", st.HungTurn)
	}
	p.obs.Turn, p.obs.TurnUnknown, p.obs.RetryUnverified = turn, false, false
	if r := run(back+60*time.Minute, true, "same"); !watched(r) || len(p.sent) != 0 {
		t.Fatalf("log readable again: %s (%s)", r.Action, r.Reason)
	}
	if n := strings.Count(w.reportTypes(), "hung_turn"); n != 1 {
		t.Fatalf("%d hung_turn reports", n)
	}
}

func TestHungTurnNeedsGitTracking(t *testing.T) {
	for _, tracked := range []bool{false, true} {
		untrack := func(l *config.Loop) {
			if !tracked {
				l.Progress.Repositories = nil
			}
		}
		w, p, run, back := hungJourney(t, 4*time.Hour, untrack)
		var last Result
		for after := time.Duration(0); after <= 5*time.Hour; after += 10 * time.Minute {
			last = run(back+after, true, "same")
		}
		ctl, _ := control.Load(w.dir)
		st, _ := state.Load(w.dir)
		hung := strings.Contains(w.reportTypes(), "hung_turn")
		if len(p.sent) != 0 || ctl.AwaitingUser != tracked || hung != tracked || (st.HungTurn != nil) != tracked {
			t.Fatalf("tracked %v: %s (%s), held %v, reports %s, watch %+v, %d sends", tracked, last.Action, last.Reason, ctl.AwaitingUser, w.reportTypes(), st.HungTurn, len(p.sent))
		}
	}
}

type ledgerReporter struct {
	w      *world
	t      *testing.T
	dir    string
	atSend *[]byte
}

func (r ledgerReporter) Report(ctx context.Context, e report.Event) error {
	if e.Type == "hung_turn" {
		l, err := state.LoadLedger(r.dir)
		found := false
		for _, p := range l.Pending {
			found = found || p.Action == "report:hung_turn"
		}
		if err != nil || !found {
			r.t.Errorf("hung_turn sent before it was recorded: %v %+v", err, l.Pending)
		}
		*r.atSend, _ = os.ReadFile(filepath.Join(r.dir, state.SendsName))
	}
	return r.w.Report(ctx, e)
}

func TestHungTurnReportIsRecordedBeforeItIsSent(t *testing.T) {
	w, p, _, back := hungJourney(t, 4*time.Hour)
	var atSend []byte
	check := func(at time.Duration) Result {
		t.Helper()
		opts := w.opts(t0.Add(at))
		opts.Fingerprint = func([]string) (string, error) { return "same", nil }
		opts.Online = func(context.Context) bool { return true }
		opts.Reporter = ledgerReporter{w: w, t: t, dir: w.dir, atSend: &atSend}
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for after := time.Duration(0); after < 30*time.Minute; after += 10 * time.Minute {
		check(back + after)
	}
	before, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := check(back + 30*time.Minute); !watched(r) || !strings.Contains(w.reportTypes(), "hung_turn") {
		t.Fatalf("the wait did not begin: %s (%s) %s", r.Action, r.Reason, w.reportTypes())
	}
	if len(atSend) == 0 {
		t.Fatal("sends.json was not captured when the report was sent")
	}
	if err := os.WriteFile(filepath.Join(w.dir, state.SendsName), atSend, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(w.dir, before); err != nil {
		t.Fatal(err)
	}
	for after := 40 * time.Minute; after <= 60*time.Minute; after += 10 * time.Minute {
		if r := check(back + after); !watched(r) || len(p.sent) != 0 {
			t.Fatalf("+%s: %s (%s)", after, r.Action, r.Reason)
		}
	}
	if n := strings.Count(w.reportTypes(), "hung_turn"); n != 1 {
		t.Fatalf("%d hung_turn reports: %s", n, w.reportTypes())
	}
}

func watched(r Result) bool {
	return r.Reason == decide.HungTurnReason || r.Reason == decide.HungTurnNudgeReason
}

func TestHungTurnReportSetsNoFarAwayTime(t *testing.T) {
	huge := func(l *config.Loop) { l.Progress.MinWakeInterval = config.Duration{Duration: 1000000 * time.Hour} }
	w, _, run, back := hungJourney(t, 4*time.Hour, huge)
	for after := time.Duration(0); after <= 40*time.Minute; after += 10 * time.Minute {
		run(back+after, true, "same")
	}
	var text string
	for _, r := range w.reports {
		if r.Type == "hung_turn" {
			text = r.Text
		}
	}
	if !strings.Contains(text, "no time is set") || strings.Contains(text, "asks a person at") {
		t.Fatalf("%q", text)
	}
}

func TestHeldNudgesAreCountedThroughAHandBack(t *testing.T) {
	w, p, run, back := hungJourney(t, 4*time.Hour)
	for after := time.Duration(0); after <= 150*time.Minute; after += 10 * time.Minute {
		run(back+after, true, "same")
	}
	if st, _ := state.Load(w.dir); st.HeldNudges != 3 || st.Nudges != 3 || !st.LastSentAt.IsZero() || st.LastHeldNudgeAt.IsZero() {
		t.Fatalf("after three held-back nudges: held %d, nudges %d, last sent %v", st.HeldNudges, st.Nudges, st.LastSentAt)
	}
	p.obs.Turn = &decide.TurnActivity{ID: "turn-example-1", LastActivityAt: t0.Add(back + 155*time.Minute)}
	var r Result
	for after := 160 * time.Minute; after <= 210*time.Minute; after += 10 * time.Minute {
		r = run(back+after, true, "same")
	}
	if r.Action != "await_user" || r.Reason != "no progress after 3 nudges (3"+decide.HeldNudgesClause+")" || len(p.sent) != 0 {
		t.Fatalf("%s (%s), %d sends", r.Action, r.Reason, len(p.sent))
	}
}
