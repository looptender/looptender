package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type wakeAdapter struct {
	fakeAdapter
	polls  int
	signal bool
}

func (a *wakeAdapter) PollWake(context.Context) bool { a.polls++; return a.signal }

func TestPollWakeGatesAndEligibility(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctl  control.File
		obs  decide.Observation
		want bool
	}{
		{"idle", control.File{Enabled: true}, decide.Observation{State: decide.Idle}, true},
		{"superseded", control.File{Enabled: true, SupersededBy: "thr_example_successor"}, decide.Observation{State: decide.Idle}, false},
		{"disabled", control.File{}, decide.Observation{State: decide.Idle}, false},
		{"paused", control.File{Enabled: true, Paused: true}, decide.Observation{State: decide.Idle}, false},
		{"stopped", control.File{Enabled: true, Stop: true}, decide.Observation{State: decide.Idle}, false},
		{"completed", control.File{Enabled: true, Completed: true}, decide.Observation{State: decide.Idle}, false},
		{"await_user", control.File{Enabled: true, AwaitingUser: true}, decide.Observation{State: decide.Idle}, false},
		{"active", control.File{Enabled: true}, decide.Observation{State: decide.Active}, false},
		{"error", control.File{Enabled: true}, decide.Observation{State: decide.Error}, false},
		{"unknown", control.File{Enabled: true}, decide.Observation{State: decide.Unknown}, false},
		{"gone", control.File{Enabled: true}, decide.Observation{State: decide.Idle, Gone: true}, false},
		{"child_input", control.File{Enabled: true}, decide.Observation{State: decide.Idle, AwaitingChildren: []string{"thr_child"}}, true},
		{"pending_input", control.File{Enabled: true}, decide.Observation{State: decide.Idle, AwaitingInput: true}, false},
		{"queued", control.File{Enabled: true}, decide.Observation{State: decide.Idle, Queued: 1}, false},
		{"background", control.File{Enabled: true}, decide.Observation{State: decide.Idle, Background: 1}, false},
		{"child_active", control.File{Enabled: true}, decide.Observation{State: decide.Idle, ActiveChildren: 1}, false},
		{"child_unknown", control.File{Enabled: true}, decide.Observation{State: decide.Idle, ChildrenUnverified: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			control.Save(w.dir, tc.ctl)
			a := &wakeAdapter{fakeAdapter: fakeAdapter{obs: tc.obs}, signal: true}
			made := 0
			makeAdapter := func(config.Agent, string, string) (adapter.Adapter, error) { made++; return a, nil }
			if got := PollWake(context.Background(), w.cfg, makeAdapter); got != tc.want {
				t.Fatalf("got %v", got)
			}
			held := tc.ctl.SupersededBy != "" || !tc.ctl.Enabled || tc.ctl.Paused || tc.ctl.Stop || tc.ctl.Completed || tc.ctl.AwaitingUser
			if held && (made != 0 || a.polls != 0 || a.observed != 0) {
				t.Fatal("held loop queried adapter")
			}
			if len(a.sent) != 0 || a.stopped != 0 || a.activated != 0 {
				t.Fatal("poll mutated provider")
			}
		})
	}
}

func TestPollWakeUsesCurrentTargetAndHandlesFailures(t *testing.T) {
	for _, which := range []string{"fallback", "removed", "no_signal", "observe_failure", "factory_failure", "unsupported", "cancel"} {
		t.Run(which, func(t *testing.T) {
			w := newWorld(t, true, true)
			target := "primary"
			if which == "fallback" {
				target = "codex-main"
			}
			if which == "removed" {
				target = "missing"
			}
			state.Save(w.dir, state.File{ActiveTarget: target})
			a := &wakeAdapter{fakeAdapter: fakeAdapter{obs: decide.Observation{State: decide.Idle}}, signal: true}
			if which == "no_signal" {
				a.signal = false
			}
			if which == "observe_failure" {
				a.obsErr = errors.New("unavailable")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if which == "cancel" {
				cancel()
			}
			called := false
			makeAdapter := func(agent config.Agent, dir, id string) (adapter.Adapter, error) {
				called = true
				if id != target || dir != w.dir {
					t.Fatal("wrong target")
				}
				c, _ := w.cfg.FallbackSet.Find(target)
				if target == "codex-main" && agent.Describe() != c.Agent.Describe() {
					t.Fatal("wrong fallback definition")
				}
				if which == "factory_failure" {
					return nil, errors.New("unavailable")
				}
				if which == "unsupported" {
					return &a.fakeAdapter, nil
				}
				return a, nil
			}
			if got := PollWake(ctx, w.cfg, makeAdapter); got != (which == "fallback") {
				t.Fatalf("got %v", got)
			}
			if which == "removed" && called {
				t.Fatal("removed target queried")
			}
		})
	}
}

type interruptedWakeAdapter struct {
	fakeAdapter
	cancel       context.CancelFunc
	pending      bool
	observations int
}

func (a *interruptedWakeAdapter) PollWake(context.Context) bool {
	pending := a.pending
	a.pending = false
	return pending
}

func (a *interruptedWakeAdapter) Observe(context.Context) (decide.Observation, error) {
	a.observations++
	a.cancel()
	return a.obs, nil
}

func TestPollWakeCancellationAfterConsumptionDefersToOrdinaryTick(t *testing.T) {
	w := newWorld(t, true, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &interruptedWakeAdapter{fakeAdapter: fakeAdapter{obs: decide.Observation{State: decide.Idle, AwaitingChildren: []string{"thr_child"}}}, cancel: cancel, pending: true}
	makeAdapter := func(config.Agent, string, string) (adapter.Adapter, error) { return a, nil }
	if PollWake(ctx, w.cfg, makeAdapter) || ctx.Err() == nil || a.observations != 1 || a.pending {
		t.Fatal("interrupted poll must consume the notice without authorizing an early check")
	}
	if PollWake(context.Background(), w.cfg, makeAdapter) || a.observations != 1 {
		t.Fatal("consumed notification replayed")
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.Enabled || ctl.AwaitingUser || len(a.sent) != 0 || a.stopped != 0 || a.activated != 0 {
		t.Fatal("interrupted poll changed controls or provider")
	}
	w.adapters[state.Primary] = &a.fakeAdapter
	result, err := Tick(context.Background(), w.cfg, w.opts(time.Now()))
	if err != nil || result.Action != "await_user" {
		t.Fatalf("ordinary tick lost escalation: %+v", result)
	}
	ctl, err = control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser || len(a.sent) != 0 || a.stopped != 0 || a.activated != 0 || len(w.probes) != 0 {
		t.Fatal("ordinary tick did not hold without sending or probing")
	}
}

type turnEndAdapter struct {
	wakeAdapter
	ended time.Time
}

func (a *turnEndAdapter) LastTurnEndedAt() (time.Time, bool) { return a.ended, !a.ended.IsZero() }

func TestPollWakeBringsTheCheckForwardAtATurnEnd(t *testing.T) {
	idle := decide.Observation{State: decide.Idle}
	for _, tc := range []struct {
		name           string
		ended, checked time.Duration
		obs            decide.Observation
		lanes          bool
		count          string
		want           bool
	}{
		{"ended since the last check", 2 * time.Second, time.Minute, idle, false, "", true},
		{"the turn failed", 2 * time.Second, time.Minute, decide.Observation{State: decide.Error}, false, "", true},
		{"the last check already saw it", 2 * time.Minute, time.Minute, idle, false, "", false},
		{"no end on record", 0, time.Minute, idle, false, "", false},
		{"the thread still shows active", 2 * time.Second, time.Minute, decide.Observation{State: decide.Active}, false, "", false},
		{"too soon after the last check", 2 * time.Second, 5 * time.Second, idle, false, "", false},
		{"ended long ago", 5 * time.Minute, 10 * time.Minute, idle, false, "", false},
		{"below the bound", 2 * time.Second, time.Minute, idle, false, `{"version":1,"facts":"same","unchanged":4}`, true},
		{"at the bound", 2 * time.Second, time.Minute, idle, false, `{"version":1,"facts":"same","unchanged":5}`, false},
		{"a count that cannot be read", 2 * time.Second, time.Minute, idle, false, `{`, false},
		{"a lane's outcome at the bound", 0, time.Minute, idle, true, `{"version":1,"facts":"same","unchanged":5}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, now := newWorld(t, true, false), time.Now()
			control.Save(w.dir, control.File{Enabled: true})
			state.Save(w.dir, state.File{CheckedAt: now.Add(-tc.checked)})
			if tc.count != "" {
				if err := os.WriteFile(filepath.Join(w.dir, state.EarlyChecksFileName), []byte(tc.count), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a := &turnEndAdapter{wakeAdapter: wakeAdapter{fakeAdapter: fakeAdapter{obs: tc.obs}, signal: tc.lanes}}
			if tc.ended > 0 {
				a.ended = now.Add(-tc.ended)
			}
			got := PollWake(context.Background(), w.cfg, func(config.Agent, string, string) (adapter.Adapter, error) { return a, nil })
			if got != tc.want || len(a.sent) != 0 {
				t.Fatalf("got %v, sent %v", got, a.sent)
			}
		})
	}
}
