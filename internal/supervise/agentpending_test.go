package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func pendingWorld(t *testing.T) (*world, *fakeAdapter) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	return w, w.primary(decide.Observation{State: decide.Pending})
}

func shownPending(t *testing.T, w *world) *state.AgentPending {
	t.Helper()
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := state.PendingAtLastCheck(w.dir, st.LastCheck)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func wantPending(t *testing.T, w *world, since time.Duration, checks int) {
	t.Helper()
	if p := shownPending(t, w); p == nil || !p.Since.Equal(t0.Add(since)) || p.Checks != checks {
		t.Fatalf("%+v, want since +%s over %d checks", p, since, checks)
	}
}

func wantNoPending(t *testing.T, w *world) {
	t.Helper()
	if p := shownPending(t, w); p != nil {
		t.Fatalf("shown as pending: %+v", p)
	}
}

func TestALongPendingAgentIsRecordedAndChangesNothing(t *testing.T) {
	w, p := pendingWorld(t)
	before, _ := control.Load(w.dir)
	for i := 0; i <= 60; i++ {
		res := tickAt(w, time.Duration(i)*5*time.Minute)
		if res.Action != "none" || res.Reason != "session pending" || res.Outcome != "succeeded" || len(p.sent) != 0 || len(w.reports) != len(quietReports(w)) || (len(w.reports) == 1) != (i >= 36) {
			t.Fatalf("check %d: %+v, sent %v, reports %q", i, res, p.sent, w.reportTypes())
		}
		if i == 0 {
			wantNoPending(t, w)
			continue
		}
		wantPending(t, w, 0, i+1)
	}
	if after, _ := control.Load(w.dir); after.Gate() != before.Gate() {
		t.Fatalf("control changed: %+v", after)
	}
	if got := shownPending(t, w).Lasted(); got != 5*time.Hour {
		t.Fatal(got)
	}
	p.obs = decide.Observation{State: decide.Active}
	tickAt(w, 5*time.Hour+5*time.Minute)
	wantNoPending(t, w)
	if _, err := os.Stat(filepath.Join(w.dir, state.AgentPendingName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record outlived the pending agent: %v", err)
	}
	p.obs = decide.Observation{State: decide.Pending}
	tickAt(w, 5*time.Hour+10*time.Minute)
	wantNoPending(t, w)
	tickAt(w, 5*time.Hour+15*time.Minute)
	wantPending(t, w, 5*time.Hour+10*time.Minute, 2)
}

func TestTimeWithoutChecksIsNotTimePending(t *testing.T) {
	w, _ := pendingWorld(t)
	tickAt(w, 0)
	tickAt(w, 5*time.Minute)
	tickAt(w, 8*time.Hour)
	wantNoPending(t, w)
	tickAt(w, 8*time.Hour+5*time.Minute)
	wantPending(t, w, 8*time.Hour, 2)
}

func TestAClockThatMovesBackStartsThePendingTimeAgain(t *testing.T) {
	for name, back := range map[string]time.Duration{"before it began": -2 * time.Hour, "after it began": 5 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			w, _ := pendingWorld(t)
			for m := 0; m <= 20; m += 5 {
				tickAt(w, time.Duration(m)*time.Minute)
			}
			tickAt(w, back)
			wantNoPending(t, w)
			tickAt(w, back+5*time.Minute)
			wantPending(t, w, back, 2)
		})
	}
}

func TestAnotherTargetOrSessionStartsThePendingTimeAgain(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *world){
		"target": func(t *testing.T, w *world) {
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.ActiveTarget = "codex-main"
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
		},
		"session": func(_ *testing.T, w *world) { w.cfg.Loop.Agent.BB = &config.BB{Thread: "thr_example_other"} },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, true)
			w.primary(decide.Observation{State: decide.Pending})
			w.adapters["codex-main"] = &fakeAdapter{name: "codex-main", obs: decide.Observation{State: decide.Pending}}
			tickAt(w, 0)
			tickAt(w, 5*time.Minute)
			wantPending(t, w, 0, 2)
			change(t, w)
			tickAt(w, 10*time.Minute)
			wantNoPending(t, w)
			tickAt(w, 15*time.Minute)
			wantPending(t, w, 10*time.Minute, 2)
		})
	}
}

func TestACheckThatCannotReadTheAgentNeitherCountsNorEndsPending(t *testing.T) {
	w, p := pendingWorld(t)
	tickAt(w, 0)
	tickAt(w, 5*time.Minute)
	p.obsErr = errors.New("fictional observation failure")
	tickAt(w, 10*time.Minute)
	wantNoPending(t, w)
	p.obsErr = nil
	tickAt(w, 15*time.Minute)
	wantPending(t, w, 0, 3)
}

func TestAPendingAgentWaitingOnAPersonIsNotShownAsPending(t *testing.T) {
	w, p := pendingWorld(t)
	p.obs.AwaitingInput = true
	tickAt(w, 0)
	tickAt(w, 5*time.Minute)
	wantNoPending(t, w)
	if u, err := state.LoadAgentPending(w.dir); u != nil || err != nil {
		t.Fatalf("%+v %v", u, err)
	}
}

func TestAStopEndsThePendingTime(t *testing.T) {
	w, _ := pendingWorld(t)
	tickAt(w, 0)
	tickAt(w, 5*time.Minute)
	if _, err := control.Update(w.dir, func(c *control.File) { c.Stop = true }); err != nil {
		t.Fatal(err)
	}
	tickAt(w, 10*time.Minute)
	if u, err := state.LoadAgentPending(w.dir); u != nil || err != nil {
		t.Fatalf("%+v %v", u, err)
	}
}

func TestADryRunLeavesThePendingRecordAlone(t *testing.T) {
	w, _ := pendingWorld(t)
	tickAt(w, 0)
	tickAt(w, 5*time.Minute)
	o := w.opts(t0.Add(10 * time.Minute))
	o.DryRun = true
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	p, err := state.LoadAgentPending(w.dir)
	if err != nil || p == nil || p.Checks != 2 || !p.LastAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("%+v %v", p, err)
	}
	wantNoPending(t, w)
	tickAt(w, 15*time.Minute)
	wantPending(t, w, 0, 3)
}

func TestAnUnusablePendingRecordStartsAgain(t *testing.T) {
	w, _ := pendingWorld(t)
	if err := os.WriteFile(filepath.Join(w.dir, state.AgentPendingName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := tickAt(w, 0); len(res.Warnings) == 0 {
		t.Fatal("no warning about the unusable record")
	}
	tickAt(w, 5*time.Minute)
	wantPending(t, w, 0, 2)
}
