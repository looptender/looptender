package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func setProgressHold(t *testing.T, dir string, ctl control.File) {
	t.Helper()
	b, err := json.Marshal(ctl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, control.FileName), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNoProgressPreservesTimeAcrossControlHolds(t *testing.T) {
	for _, kind := range []string{"awaiting", "paused"} {
		t.Run(kind, func(t *testing.T) {
			w := newWorld(t, true, false)
			start := time.Now().UTC().Add(-48 * time.Hour)
			progressTick(t, w, start, "same")
			ctl := control.File{Enabled: true, AwaitingUser: kind == "awaiting", Paused: kind == "paused", UpdatedAt: start.Add(20 * time.Minute)}
			setProgressHold(t, w.dir, ctl)
			for _, elapsed := range []time.Duration{time.Hour, 24 * time.Hour, 47 * time.Hour} {
				progressTick(t, w, start.Add(elapsed), "same")
			}
			held := ContextInput(w.cfg, "", "", &ctl, nil, start.Add(47*time.Hour))
			if held.Progress == nil || held.Progress.Reached(start.Add(47*time.Hour), time.Hour) {
				t.Errorf("timeout ran while held: %+v", held.Progress)
			}
			resumed, err := control.Update(w.dir, func(f *control.File) { f.AwaitingUser, f.Paused = false, false })
			if err != nil {
				t.Fatal(err)
			}
			at := resumed.UpdatedAt
			preview := progressOptions(w, at, "same")
			preview.DryRun = true
			if got, err := Tick(context.Background(), w.cfg, preview); err != nil || got.Action == "await_user" {
				t.Errorf("preview after release: %+v %v", got, err)
			}
			if p, err := state.LoadProgress(w.dir); err != nil || p == nil || !p.ObservedAt.Equal(start) || !p.ChangedAt.Equal(start) {
				t.Fatalf("hold or preview changed Git evidence: %+v %v", p, err)
			}
			if got := progressTick(t, w, at, "same"); got.Action == "await_user" {
				t.Fatalf("held immediately on resume: %s", got.Reason)
			}
			if got := progressTick(t, w, at.Add(40*time.Minute-time.Nanosecond), "same"); got.Action == "await_user" {
				t.Fatalf("held before the remaining time ran out: %s", got.Reason)
			}
			if got := progressTick(t, w, at.Add(40*time.Minute), "same"); got.Action != "await_user" {
				t.Fatalf("time before the hold was refunded: %+v", got)
			}
		})
	}
}

func TestNoProgressHoldOverlappingMissedChecks(t *testing.T) {
	w := newWorld(t, true, false)
	start := time.Now().UTC().Add(-48 * time.Hour)
	for i := 0; i <= 3; i++ {
		progressTick(t, w, start.Add(time.Duration(i)*5*time.Minute), "same")
	}
	setProgressHold(t, w.dir, control.File{Enabled: true, Paused: true, UpdatedAt: start.Add(17 * time.Minute)})
	f, err := control.Update(w.dir, func(f *control.File) { f.Paused = false })
	if err != nil {
		t.Fatal(err)
	}
	progressTick(t, w, f.UpdatedAt, "same")
	p, err := state.LoadProgress(w.dir)
	if err != nil || p == nil || f.UpdatedAt.Sub(p.TimeoutStart()) != 17*time.Minute {
		t.Fatalf("overlap changed the 17 minutes used: %+v %v", p, err)
	}
	progressTick(t, w, f.UpdatedAt.Add(time.Minute), "new")
	p, err = state.LoadProgress(w.dir)
	if err != nil || p == nil || p.Held != 0 || !p.ChangedAt.Equal(p.ObservedAt) {
		t.Fatalf("new Git progress carried hold time: %+v %v", p, err)
	}
}

func TestNoProgressExpiredTimeIsRenewedOnlyExplicitly(t *testing.T) {
	for _, renew := range []bool{false, true} {
		t.Run(map[bool]string{false: "hold cleared", true: "limit renewed"}[renew], func(t *testing.T) {
			w := newWorld(t, true, false)
			start := time.Now().UTC().Add(-48 * time.Hour)
			progressTick(t, w, start, "same")
			setProgressHold(t, w.dir, control.File{Enabled: true, AwaitingUser: true, UpdatedAt: start.Add(time.Hour)})
			f, err := control.UpdateChecked(w.dir, func(f *control.File) error {
				f.AwaitingUser = false
				if !renew {
					return nil
				}
				p, err := state.LoadProgress(w.dir)
				if err != nil {
					return err
				}
				return state.RenewProgress(w.dir, *p, time.Now().UTC())
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := progressTick(t, w, f.UpdatedAt, "same"); (got.Action == "await_user") == renew {
				t.Fatalf("first check after the hold: %+v", got)
			}
			if !renew {
				return
			}
			p, err := state.LoadProgress(w.dir)
			if err != nil || p == nil || !p.ChangedAt.Equal(start) {
				t.Fatalf("the renewal changed the last Git change: %+v %v", p, err)
			}
			end := p.TimeoutStart().Add(time.Hour)
			if got := progressTick(t, w, end.Add(-time.Nanosecond), "same"); got.Action == "await_user" {
				t.Fatalf("held before the fresh limit ran out: %+v", got)
			}
			if got := progressTick(t, w, end, "same"); got.Action != "await_user" {
				t.Fatalf("the fresh limit did not hold: %+v", got)
			}
		})
	}
}

func TestNoProgressTimeoutSurvivesCorrectedClockJump(t *testing.T) {
	w := newWorld(t, true, false)
	start := time.Now().UTC().Add(-48 * time.Hour)
	progressTick(t, w, start, "same")
	setProgressHold(t, w.dir, control.File{Enabled: true, Paused: true, UpdatedAt: start.Add(5 * time.Minute)})
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = false }); err != nil {
		t.Fatal(err)
	}
	for m := 10; m < 60; m += 10 {
		if got := progressTick(t, w, start.Add(time.Duration(m)*time.Minute), "same"); got.Action == "await_user" {
			t.Fatalf("held early at %d minutes: %s", m, got.Reason)
		}
	}
	if got := progressTick(t, w, start.Add(time.Hour), "same"); got.Action != "await_user" {
		t.Fatalf("a corrected clock jump stopped the timeout: %+v", got)
	}
}
