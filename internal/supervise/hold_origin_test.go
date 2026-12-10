package supervise

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

func TestSupervisorHoldErasesTheOwnersHoldOrigin(t *testing.T) {
	tests := []struct {
		name   string
		obs    decide.Observation
		limits func(w *world)
		before bool
	}{
		{"auth error", decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}, nil, false},
		{"deadline", decide.Observation{State: decide.Idle}, func(w *world) { w.cfg.Loop.Limits.Deadline = t0.Add(-time.Hour).Format(time.RFC3339) }, true},
		{"target gone", decide.Observation{State: decide.Unknown, Gone: true}, nil, false},
		{"session lost", decide.Observation{State: decide.Idle, SessionLost: true}, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			if tc.limits != nil {
				tc.limits(w)
			}
			if _, err := control.Update(w.dir, func(f *control.File) {
				f.Ownership = &control.Ownership{ThreadID: "thr_primary", Generation: 2}
			}); err != nil {
				t.Fatal(err)
			}
			origin := &control.HoldOrigin{Kind: control.HoldOriginOwnerRequest, Thread: "thr_primary", Generation: 2, At: t0}
			p := w.primary(tc.obs)
			if tc.before {
				f, _ := control.Load(w.dir)
				f.AwaitingOrigin = origin
				b, _ := json.Marshal(f)
				if err := os.WriteFile(filepath.Join(w.dir, control.FileName), b, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				p.onObserve = func() {
					control.Update(w.dir, func(f *control.File) { f.AwaitingUser, f.AwaitingOrigin = true, origin })
				}
			}
			if res := runTick(t, w, t0); res.Action != "await_user" {
				t.Fatalf("decision: %+v", res)
			}
			f, err := control.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			if !f.AwaitingUser || f.AwaitingOrigin != nil {
				t.Fatalf("the supervisor's hold kept the owner's origin: awaiting %v origin %+v", f.AwaitingUser, f.AwaitingOrigin)
			}
			if _, err := control.DecideSelfResume(control.SelfResumeRequest{Caller: "thr_primary", Control: f}); err == nil {
				t.Fatal("the owner could clear the supervisor's hold")
			}
		})
	}
}
