package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/state"
)

func TestAtLimitCountsRecordedLaneProgress(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	r.roster["example-lane"] = "active"
	progressLaneTick(t, w, r, t0)
	r.roster["example-lane"] = "idle"
	progressLaneTick(t, w, r, t0.Add(30*time.Minute))
	now := t0.Add(time.Hour)
	read := func() string {
		raw, err := os.ReadFile(filepath.Join(w.dir, state.ProgressName))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	before := read()
	ctl, err := control.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	look := func() LimitOutlook {
		o, err := AtLimit(context.Background(), w.cfg, ctl, st, &health.Registry{}, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, AtLimitOptions{Now: now})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := look(); o.Stop != "" {
		t.Fatalf("a finished lane did not count: %+v", o)
	}
	w.cfg.Loop.Progress.Lanes = false
	if o := look(); o.Stop != LimitStopNoProgress || o.Decision.Action != decide.AwaitUser {
		t.Fatalf("without lanes = %+v", o)
	}
	if read() != before {
		t.Fatal("looking changed the progress record")
	}
	w.cfg.Loop.Progress.Lanes = true
	if res := progressLaneTick(t, w, r, now); res.Action == string(decide.AwaitUser) {
		t.Fatalf("the check disagrees: %+v", res)
	}
}
