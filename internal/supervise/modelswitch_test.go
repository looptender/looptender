package supervise

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type switchThread struct {
	*fakeAdapter
	real   *bb.Adapter
	dir    string
	model  string
	effort string
	status string
	reply  string
	mute   bool
	log    []string
	seen   []decide.SwitchState
}

func (s *switchThread) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	switch args[1] {
	case "show":
		return fmt.Appendf(nil, `{"thread":{"status":%q,"providerId":"claude-code"},"executionOptions":{"model":%q,"reasoningLevel":%q,"permissionMode":"accept-edits"}}`, s.status, s.model, s.effort), nil
	case "update":
		s.log = append(s.log, strings.Join(args[4:], " "))
		if rec, err := state.LoadModelSwitch(s.dir); err == nil && rec != nil {
			s.seen = append(s.seen, rec.State)
		}
		if s.reply != "" {
			return []byte(s.reply), errors.New("exit 1")
		}
		if s.mute {
			return []byte(`{"ok":true}`), nil
		}
		for i := 4; i+1 < len(args); i += 2 {
			if args[i] == "--model" {
				s.model = args[i+1]
			} else {
				s.effort = args[i+1]
			}
		}
		return []byte(`{"ok":true}`), nil
	}
	return nil, errors.New("unexpected command " + strings.Join(args, " "))
}

func (s *switchThread) ThreadOptions(ctx context.Context) decide.ThreadOptions {
	return s.real.ThreadOptions(ctx)
}

func (s *switchThread) SwitchInPlace(ctx context.Context, want decide.InPlaceWant) decide.InPlaceVerdict {
	return s.real.SwitchInPlace(ctx, want)
}

func (s *switchThread) Send(ctx context.Context, text string, mode adapter.Mode) error {
	s.log = append(s.log, "send")
	return s.fakeAdapter.Send(ctx, text, mode)
}

func switchWorld(t *testing.T) (*world, *switchThread) {
	t.Helper()
	w := newWorld(t, true, false)
	f := &fakeAdapter{obs: decide.Observation{State: decide.Active}}
	w.adapters[state.Primary] = f
	s := &switchThread{fakeAdapter: f, dir: w.dir, model: "example-medium", effort: "medium", status: "idle"}
	s.real = bb.NewWithRunner(config.BB{Thread: "thr_primary"}, s.run)
	grants, ceiling := control.ModelSwitchGrantDir, config.EffortCeilingPath
	private := t.TempDir()
	control.ModelSwitchGrantDir = func() (string, error) { return filepath.Join(private, "grants"), nil }
	config.EffortCeilingPath = func() (string, error) { return filepath.Join(private, "ceiling.json"), nil }
	t.Cleanup(func() { control.ModelSwitchGrantDir, config.EffortCeilingPath = grants, ceiling })
	return w, s
}

func switchRequest(at time.Time, model, effort string, length time.Duration) state.ModelSwitchRequest {
	return state.ModelSwitchRequest{ModelSwitchTerms: state.ModelSwitchTerms{Version: 1, ID: "ms-" + at.Format("150405"), Route: state.Primary, Provider: "claude-code",
		Set: state.ModelSwitchValues{Model: model, Effort: effort}, By: state.ModelSwitchByCommand, ConfirmedAt: at, EndsAt: at.Add(length)}}
}

func askSwitch(t *testing.T, w *world, r state.ModelSwitchRequest) {
	t.Helper()
	raw, err := state.EncodeModelSwitchRequest(r)
	if err == nil {
		err = control.IssueModelSwitch(w.dir, state.ModelSwitchRequestName, raw)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func switchTick(t *testing.T, w *world, s *switchThread, now time.Time) Result {
	t.Helper()
	o := w.opts(now)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return s, nil }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantSwitch(t *testing.T, w *world, want decide.SwitchState) state.ModelSwitch {
	t.Helper()
	rec, err := state.LoadModelSwitch(w.dir)
	if err != nil || rec == nil || rec.State != want {
		t.Fatalf("record %+v %v, want %s", rec, err, want)
	}
	return *rec
}

func wantLog(t *testing.T, s *switchThread, want ...string) {
	t.Helper()
	if strings.Join(s.log, "|") != strings.Join(want, "|") {
		t.Fatalf("log %q, want %q", s.log, want)
	}
}

const (
	toLarge  = "--model example-large --reasoning-level high"
	toMedium = "--model example-medium --reasoning-level medium"
)

func TestModelSwitchAppliesAndRevertsWithNoSend(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0.Add(time.Minute))
	rec := wantSwitch(t, w, decide.SwitchInForce)
	if rec.BeforeModel.Value != "example-medium" || rec.BeforeEffort.Value != "medium" || rec.BeforeModel.Source != state.SwitchBeforeObserved {
		t.Fatalf("%+v", rec)
	}
	if _, raw, err := state.ReadModelSwitchRequest(w.dir); raw != nil || err != nil {
		t.Fatalf("the request was kept: %q %v", raw, err)
	}
	switchTick(t, w, s, t0.Add(6*time.Hour))
	wantLog(t, s, toLarge)
	switchTick(t, w, s, t0.Add(12*time.Hour))
	wantSwitch(t, w, decide.SwitchReverted)
	switchTick(t, w, s, t0.Add(13*time.Hour))
	wantLog(t, s, toLarge, toMedium)
	if len(s.seen) != 2 || s.seen[0] != decide.SwitchApplyUnconfirmed || s.seen[1] != decide.SwitchRevertUnconfirmed {
		t.Fatalf("the record was not written before each change: %v", s.seen)
	}
	if st := loadState(t, w); !st.LastSendAttemptAt.IsZero() || st.SendsRecorded != 0 {
		t.Fatalf("a send was reserved: %+v", st)
	}
	changes, err := state.LoadModelSwitchChanges(w.dir)
	if err != nil || len(changes) != 3 || countEvent(w.reports, "model_switch") != 3 {
		t.Fatalf("%+v %v events %v", changes, err, w.reports)
	}
}

func TestModelSwitchWaitsForATurnBoundary(t *testing.T) {
	w, s := switchWorld(t)
	s.status = "active"
	askSwitch(t, w, switchRequest(t0, "example-large", "", time.Hour))
	switchTick(t, w, s, t0)
	wantSwitch(t, w, decide.SwitchPending)
	s.status = "idle"
	switchTick(t, w, s, t0.Add(time.Minute))
	s.status = "active"
	switchTick(t, w, s, t0.Add(2*time.Hour))
	wantSwitch(t, w, decide.SwitchInForce)
	wantLog(t, s, "--model example-large")
	s.status = "error"
	switchTick(t, w, s, t0.Add(3*time.Hour))
	wantSwitch(t, w, decide.SwitchReverted)
	wantLog(t, s, "--model example-large", "--model example-medium")
}

func TestAHeldLoopIsNeitherSwitchedNorPutBack(t *testing.T) {
	for name, hold := range map[string]func(*control.File){
		"paused":    func(f *control.File) { f.Paused = true },
		"stopped":   func(f *control.File) { f.Stop = true },
		"off":       func(f *control.File) { f.Enabled = false },
		"awaiting":  func(f *control.File) { f.AwaitingUser = true },
		"completed": func(f *control.File) { f.Completed = true },
	} {
		t.Run(name, func(t *testing.T) {
			w, s := switchWorld(t)
			set := func(change func(*control.File)) {
				if _, err := control.Update(w.dir, change); err != nil {
					t.Fatal(err)
				}
			}
			askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
			set(hold)
			switchTick(t, w, s, t0)
			wantLog(t, s)
			free := func(f *control.File) {
				f.Enabled, f.Paused, f.Stop, f.AwaitingUser, f.Completed = true, false, false, false, false
			}
			set(free)
			switchTick(t, w, s, t0.Add(time.Minute))
			wantLog(t, s, toLarge)
			set(hold)
			switchTick(t, w, s, t0.Add(2*time.Hour))
			wantLog(t, s, toLarge)
			wantSwitch(t, w, decide.SwitchInForce)
			set(free)
			s.obs = decide.Observation{State: decide.Idle}
			res := switchTick(t, w, s, t0.Add(3*time.Hour))
			if res.Action != "wake" {
				t.Fatalf("%+v", res)
			}
			wantLog(t, s, toLarge, toMedium, "send")
			wantSwitch(t, w, decide.SwitchReverted)
		})
	}
}

func TestAStopBetweenTheDecisionAndTheUpdateWins(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) {
		_, err := control.Update(w.dir, func(f *control.File) { f.Stop = true })
		return s, err
	}
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	wantLog(t, s)
	wantSwitch(t, w, decide.SwitchPending)
}

func TestAChangeByHandIsNotOverwritten(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0)
	s.model = "example-other"
	switchTick(t, w, s, t0.Add(time.Hour))
	if rec := wantSwitch(t, w, decide.SwitchInForce); !rec.ModelStoodDown || rec.EffortStoodDown {
		t.Fatalf("%+v", rec)
	}
	switchTick(t, w, s, t0.Add(13*time.Hour))
	wantLog(t, s, toLarge, "--reasoning-level medium")
	if s.model != "example-other" {
		t.Fatal("the person's model was overwritten")
	}
	w, s = switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0)
	s.model, s.effort = "example-other", "low"
	switchTick(t, w, s, t0.Add(13*time.Hour))
	wantSwitch(t, w, decide.SwitchEndedLeft)
	wantLog(t, s, toLarge)
}

func TestARefusedTurnChangesNoModel(t *testing.T) {
	for _, class := range []decide.ErrorClass{decide.ErrRefused, decide.ErrRestricted} {
		w, s := switchWorld(t)
		askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
		s.obs = decide.Observation{State: decide.Error, ErrorClass: class}
		s.status = "error"
		switchTick(t, w, s, t0)
		wantSwitch(t, w, decide.SwitchPending)
		for _, l := range s.log {
			if l != "send" {
				t.Fatalf("%s: %q", class, s.log)
			}
		}
		w, s = switchWorld(t)
		askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
		switchTick(t, w, s, t0)
		s.obs, s.status, s.log = decide.Observation{State: decide.Error, ErrorClass: class}, "error", nil
		switchTick(t, w, s, t0.Add(2*time.Hour))
		wantSwitch(t, w, decide.SwitchInForce)
		if s.model != "example-large" {
			t.Fatalf("%s: put back during a refusal: %q", class, s.log)
		}
	}
}

func TestAnUnknownErrorDoesNotEndASwitch(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0)
	s.obs, s.status = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, "error"
	switchTick(t, w, s, t0.Add(time.Hour))
	wantSwitch(t, w, decide.SwitchInForce)
	if s.model != "example-large" {
		t.Fatal("an unclassified error changed the model")
	}
}

func TestARequestNoPersonConfirmedIsRemovedAndReported(t *testing.T) {
	r := switchRequest(t0, "example-large", "high", time.Hour)
	raw, err := state.EncodeModelSwitchRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		body   []byte
		reason decide.SwitchRefusal
	}{"no grant": {raw, decide.SwitchNotGranted}, "not a request": {[]byte("{}"), decide.SwitchUnreadable}} {
		w, s := switchWorld(t)
		askSwitch(t, w, switchRequest(t0.Add(-2*time.Hour), "example-small", "", time.Hour))
		s.model = "example-small"
		if err := os.WriteFile(filepath.Join(w.dir, state.ModelSwitchRequestName), c.body, 0o600); err != nil {
			t.Fatal(err)
		}
		res := switchTick(t, w, s, t0)
		wantLog(t, s)
		changes, _ := state.LoadModelSwitchChanges(w.dir)
		if len(changes) != 1 || changes[0].Reason != string(c.reason) || changes[0].Model != "" || countEvent(w.reports, "model_switch") != 1 || !strings.Contains(strings.Join(res.Warnings, " "), "removed") {
			t.Fatalf("%s: %+v %q", name, changes, res.Warnings)
		}
		if _, err := os.Lstat(filepath.Join(w.dir, state.ModelSwitchRequestName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: request kept: %v", name, err)
		}
	}
}

func TestAForgedRequestDoesNotDelayARevert(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	switchTick(t, w, s, t0)
	raw, _ := state.EncodeModelSwitchRequest(switchRequest(t0.Add(2*time.Hour), "example-other", "", time.Hour))
	if err := os.WriteFile(filepath.Join(w.dir, state.ModelSwitchRequestName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	switchTick(t, w, s, t0.Add(2*time.Hour))
	wantSwitch(t, w, decide.SwitchReverted)
	wantLog(t, s, toLarge, toMedium)
}

func TestASwitchOutsideTheBoundsIsRefused(t *testing.T) {
	for name, bound := range map[string]func(*world){
		"policy": func(w *world) {
			w.cfg.Loop.ModelPolicy = &config.ModelPolicy{Loop: []config.ModelAllow{{Provider: "claude-code", Model: "example-medium"}}}
		},
		"ceiling": func(*world) {
			path, _ := config.EffortCeilingPath()
			if err := os.WriteFile(path, []byte(`{"version":1,"effort":"medium"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"old request": func(w *world) {
			askSwitch(t, w, switchRequest(t0.Add(-31*time.Minute), "example-large", "high", 12*time.Hour))
		},
	} {
		w, s := switchWorld(t)
		askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
		bound(w)
		switchTick(t, w, s, t0)
		wantSwitch(t, w, decide.SwitchRefused)
		if len(s.log) != 0 {
			t.Fatalf("%s: %q", name, s.log)
		}
	}
}

func TestABBRefusalChangesNothingAndIsNotRetried(t *testing.T) {
	w, s := switchWorld(t)
	s.reply = `{"ok":false,"error":{"code":"invalid_model"}}`
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	switchTick(t, w, s, t0)
	switchTick(t, w, s, t0.Add(time.Minute))
	wantSwitch(t, w, decide.SwitchRefused)
	wantLog(t, s, toLarge)
}

func TestAnUnconfirmedUpdate(t *testing.T) {
	w, s := switchWorld(t)
	s.mute = true
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	switchTick(t, w, s, t0)
	switchTick(t, w, s, t0.Add(time.Minute))
	wantSwitch(t, w, decide.SwitchApplyUnconfirmed)
	wantLog(t, s, toLarge)
	s.model, s.effort = "example-large", "high"
	switchTick(t, w, s, t0.Add(2*time.Minute))
	wantSwitch(t, w, decide.SwitchInForce)
	switchTick(t, w, s, t0.Add(2*time.Hour))
	switchTick(t, w, s, t0.Add(3*time.Hour))
	wantSwitch(t, w, decide.SwitchRevertUnconfirmed)
	wantLog(t, s, toLarge, toMedium, toMedium)
	switchTick(t, w, s, t0.Add(25*time.Hour))
	wantSwitch(t, w, decide.SwitchStoodDown)
	wantLog(t, s, toLarge, toMedium, toMedium)
}

func TestAReplacementPutsBackWhatThePersonHad(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0)
	askSwitch(t, w, switchRequest(t0.Add(time.Hour), "example-small", "", 2*time.Hour))
	switchTick(t, w, s, t0.Add(time.Hour))
	wantSwitch(t, w, decide.SwitchInForce)
	switchTick(t, w, s, t0.Add(4*time.Hour))
	wantSwitch(t, w, decide.SwitchReverted)
	wantLog(t, s, toLarge, "--model example-small --reasoning-level high", toMedium)
}

func TestARefusedReplacementPutsTheFirstSwitchBack(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", 12*time.Hour))
	switchTick(t, w, s, t0)
	s.reply = `{"ok":false,"error":{"code":"invalid_model"}}`
	askSwitch(t, w, switchRequest(t0.Add(time.Hour), "example-missing", "", 2*time.Hour))
	switchTick(t, w, s, t0.Add(time.Hour))
	wantSwitch(t, w, decide.SwitchRevertUnconfirmed)
	s.reply = ""
	switchTick(t, w, s, t0.Add(2*time.Hour))
	wantSwitch(t, w, decide.SwitchReverted)
	if s.model != "example-medium" || s.effort != "medium" {
		t.Fatalf("%s %s", s.model, s.effort)
	}
}

func TestADamagedModelSwitchRecordChangesNoModel(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	path := filepath.Join(w.dir, state.ModelSwitchName)
	if err := os.WriteFile(path, []byte(`{"version":1`), 0o600); err != nil {
		t.Fatal(err)
	}
	res := switchTick(t, w, s, t0)
	wantLog(t, s)
	if b, _ := os.ReadFile(path); string(b) != `{"version":1` || !strings.Contains(strings.Join(res.Warnings, " "), state.ModelSwitchName) {
		t.Fatalf("%q %q", b, res.Warnings)
	}
}

func TestADryRunTakesNoModelSwitch(t *testing.T) {
	w, s := switchWorld(t)
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	o := w.opts(t0)
	o.DryRun = true
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return s, nil }
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	wantLog(t, s)
	if r, err := state.LoadModelSwitchRequest(w.dir); r == nil || err != nil {
		t.Fatalf("taken by a dry run: %v", err)
	}
}

func TestOnlyTheSwitchedRouteIsBuiltWithItsValues(t *testing.T) {
	w, s := switchWorld(t)
	built := func(now time.Time) *config.BB {
		var got *config.BB
		o := w.opts(now)
		o.NewAdapter = func(a config.Agent, _, _ string) (adapter.Adapter, error) {
			got = a.BB
			return s, nil
		}
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := built(t0); got != w.cfg.Loop.BB {
		t.Fatalf("a loop with no switch was built from a copy: %+v", got)
	}
	askSwitch(t, w, switchRequest(t0, "example-large", "high", time.Hour))
	built(t0)
	if got := built(t0.Add(time.Minute)); got.Model != "example-large" || got.Reasoning != "high" || w.cfg.Loop.BB.Model != "" {
		t.Fatalf("%+v", got)
	}
	rec := wantSwitch(t, w, decide.SwitchInForce)
	if got := SwitchedAgent("claude-other", w.cfg.Loop.Agent, &rec, t0.Add(time.Minute)); got.BB != w.cfg.Loop.BB {
		t.Fatalf("another route took the switch: %+v", got.BB)
	}
	if got := built(t0.Add(2 * time.Hour)); got.Model != "" {
		t.Fatalf("after the end: %+v", got)
	}
}

func TestASwitchBackDuringTheWindowSetsTheSwitch(t *testing.T) {
	w := newWorld(t, true, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	rec := switchRequest(t0, "example-large", "high", 12*time.Hour).Pending()
	rec.State, rec.AppliedAt, rec.Route = decide.SwitchInForce, t0, "claude-other"
	rec.BeforeModel = &state.ModelSwitchBefore{Value: "example-medium", Source: state.SwitchBeforeObserved}
	rec.BeforeEffort = &state.ModelSwitchBefore{Value: "medium", Source: state.SwitchBeforeObserved}
	if err := state.SaveModelSwitch(w.dir, rec); err != nil {
		t.Fatal(err)
	}
	w.primary(limited)
	o := w.opts(t0.Add(time.Hour))
	inner, built := o.NewAdapter, map[string]string{}
	o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		built[target] = a.BB.Model
		return inner(a, dir, target)
	}
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil || res.Target != "claude-other" || built["claude-other"] != "example-large" || built[state.Primary] != "" {
		t.Fatalf("%+v %v %v", res, built, err)
	}
	wantSwitch(t, w, decide.SwitchInForce)
}

func TestASwitchThatEndsOnAnotherRoutePutsNothingBack(t *testing.T) {
	w, s := switchWorld(t)
	rec := switchRequest(t0, "example-large", "", time.Hour).Pending()
	rec.State, rec.AppliedAt, rec.Route = decide.SwitchInForce, t0, "claude-other"
	rec.BeforeModel = &state.ModelSwitchBefore{Value: "example-medium", Source: state.SwitchBeforeObserved}
	if err := state.SaveModelSwitch(w.dir, rec); err != nil {
		t.Fatal(err)
	}
	s.obs = decide.Observation{State: decide.Idle}
	switchTick(t, w, s, t0.Add(2*time.Hour))
	wantSwitch(t, w, decide.SwitchEndedElsewhere)
	wantLog(t, s, "send")
}
