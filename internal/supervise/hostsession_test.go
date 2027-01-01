package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
)

func setHost(t *testing.T, sessionOK bool, load float64) {
	t.Helper()
	setHostConsole(t, sessionOK, true, load)
}

func setHostConsole(t *testing.T, keychainOK, console bool, load float64) {
	t.Helper()
	old := hostcheck.System
	t.Cleanup(func() { hostcheck.PinForTests(old); consoleSeen.seen = false })
	consoleSeen.seen = false
	sessionOK := keychainOK
	r := old
	r.Console = func() (bool, bool) { return console, true }
	r.Keychain = func(context.Context) error {
		if sessionOK {
			return nil
		}
		return errors.New("fictional: the security daemon cannot be reached")
	}
	r.LoadAverage = func() (float64, error) { return load, nil }
	r.Cores = func() int { return 8 }
	hostcheck.PinForTests(r)
}

func TestASignInFailureWhileTheSessionIsGoneHoldsNothingAndSaysWhy(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth})
	setHost(t, false, 1)
	res := runTick(t, w, t0)
	if res.Action != "none" || res.Reason != HostSessionReason || res.HostSession != "unavailable" || len(p.sent) != 0 {
		t.Fatalf("session gone: %+v, %d sent", res, len(p.sent))
	}
	if strings.Contains(strings.ToLower(res.Reason), "log in") || !strings.Contains(res.Reason, "signed nothing out") {
		t.Fatalf("reason: %q", res.Reason)
	}
	if res := runTick(t, w, t0.Add(20*time.Minute)); res.Action != "none" || len(p.sent) != 0 {
		t.Fatalf("still gone: %+v", res)
	}
	setHost(t, true, 1)
	res = runTick(t, w, t0.Add(30*time.Minute))
	if res.Action != "reprompt" || res.HostSession != "restored" || len(p.sent) != 1 {
		t.Fatalf("back: %+v, %d sent", res, len(p.sent))
	}
	res = runTick(t, w, t0.Add(2*time.Hour))
	if res.Action != "await_user" || res.Reason != "auth error" {
		t.Fatalf("a real sign-in failure afterwards: %+v", res)
	}
}

func TestAnOverloadIsToldOncePerEpisodeWithACountOnly(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle, ActiveChildren: 3})
	setHost(t, true, 100)
	res := runTick(t, w, t0)
	if res.Action != "wake" || res.Reason != decide.HostOverloadWakeReason || !res.HostOverloadTold || len(p.sent) != 1 {
		t.Fatalf("overloaded: %+v, %d sent", res, len(p.sent))
	}
	if msg := p.sent[0]; !strings.HasPrefix(msg, "[keepgoing:host-load lanes=3]\n") || !strings.Contains(msg, "3 lanes running") || strings.Contains(msg, "keep going") || strings.Contains(msg, "thr_") {
		t.Fatalf("message: %q", msg)
	}
	if res := runTick(t, w, t0.Add(2*time.Hour)); res.Action != "none" || len(p.sent) != 1 {
		t.Fatalf("told once: %+v", res)
	}
	setHost(t, true, 4)
	runTick(t, w, t0.Add(3*time.Hour))
	setHost(t, true, 100)
	if res := runTick(t, w, t0.Add(5*time.Hour)); res.Action != "wake" || len(p.sent) != 2 {
		t.Fatalf("a new overload: %+v, %d sent", res, len(p.sent))
	}
	_ = hostcheck.LoadOverloaded
}

func TestARootConsoleFromTheStartIsNotAnOutage(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth})
	setHostConsole(t, true, false, 1)
	if res := runTick(t, w, t0); res.Action != "await_user" || res.Reason != "auth error" || res.HostSession != "" {
		t.Fatalf("%+v", res)
	}
}

func TestAConsoleUserWhoLeavesIsAnOutage(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHostConsole(t, true, true, 1)
	runTick(t, w, t0)
	sent := len(p.sent)
	r := hostcheck.System
	r.Console = func() (bool, bool) { return false, true }
	hostcheck.PinForTests(r)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}
	if res := runTick(t, w, t0.Add(time.Hour)); res.Action != "none" || res.HostSession != "unavailable" || len(p.sent) != sent {
		t.Fatalf("%+v", res)
	}
}

func TestALostSessionIsWaitedOutForAtMost45Minutes(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth})
	setHost(t, false, 1)
	if res := runTick(t, w, t0); res.Action != "none" {
		t.Fatalf("first: %+v", res)
	}
	if res := runTick(t, w, t0.Add(30*time.Minute)); res.Action != "none" {
		t.Fatalf("within: %+v", res)
	}
	if res := runTick(t, w, t0.Add(46*time.Minute)); res.Action != "await_user" || res.Reason != HostSessionLongReason {
		t.Fatalf("after 45 min: %+v", res)
	}
}

func TestTheGateHoldsOnlySendsAndHandoffs(t *testing.T) {
	w := newWorld(t, true, false)
	tk := &tick{ctx: context.Background(), loop: w.cfg.Loop, now: t0, res: &Result{}}
	setHost(t, false, 1)
	auth := decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth}
	for _, d := range []decide.Decision{{Action: decide.Wake}, {Action: decide.Nudge}, {Action: decide.Reprompt}, {Action: decide.Handoff}, {Action: decide.SwitchBack}, {Action: decide.AwaitUser, Reason: "auth error"}} {
		if got := tk.gateHostSession(auth, decide.Input{}, d); got.Action != decide.None || got.Reason != HostSessionReason {
			t.Errorf("%s %q: %+v", d.Action, d.Reason, got)
		}
	}
	for _, d := range []decide.Decision{
		{Action: decide.AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"},
		{Action: decide.AwaitUser, Reason: decide.SendLimitReason},
		{Action: decide.Stop, Reason: "stop requested"},
		{Action: decide.AwaitUser, Reason: "error persisted after re-prompts"},
		{Action: decide.None, Reason: "paused"},
	} {
		if got := tk.gateHostSession(auth, decide.Input{}, d); got != d {
			t.Errorf("%s %q changed to %+v", d.Action, d.Reason, got)
		}
	}
}

func TestAnOverloadWakeCarriesNoOtherNotice(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle, ActiveChildren: 3})
	if err := state.SaveModelStepNote(w.dir, &state.ModelStepNote{Text: "[keepgoing:model-step to=claude-sonnet-example from=claude-opus-example]", At: t0}); err != nil {
		t.Fatal(err)
	}
	setHost(t, true, 100)
	res := runTick(t, w, t0)
	if res.Reason != decide.HostOverloadWakeReason || len(p.sent) != 1 || strings.Contains(p.sent[0], "model-step") {
		t.Fatalf("%+v %q", res, p.sent)
	}
	if n, _ := state.LoadModelStepNote(w.dir); n == nil {
		t.Fatal("the model-step line was consumed")
	}
	setHost(t, true, 1)
	p.obs = decide.Observation{State: decide.Idle}
	res = runTick(t, w, t0.Add(2*time.Hour))
	if res.Action != "wake" || len(p.sent) != 2 || !strings.Contains(p.sent[1], "model-step") {
		t.Fatalf("%+v %q", res, p.sent)
	}
	if n, _ := state.LoadModelStepNote(w.dir); n != nil {
		t.Fatal("the line was kept after it was sent")
	}
}

func TestAnIdleSessionWithZeroLanesIsToldOncePerOverload(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 150)
	res := runTick(t, w, t0)
	if res.Action != "wake" || res.Reason != decide.HostOverloadWakeReason || !res.HostOverloadTold || len(p.sent) != 1 {
		t.Fatalf("first overloaded check: %+v, %d sent", res, len(p.sent))
	}
	if res.Admission == nil || !res.Admission.Deferred {
		t.Fatalf("expected admission deferral alongside notice, got %+v", res.Admission)
	}
	msg := p.sent[0]
	for _, want := range []string{"[keepgoing:host-load lanes=0]\n", "0 lanes running", "looptender admission check", "75"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in %q", want, msg)
		}
	}
	if res := runTick(t, w, t0.Add(2*time.Hour)); res.Action != "none" || !strings.HasPrefix(res.Reason, "deferred: ") || len(p.sent) != 1 {
		t.Fatalf("second overloaded check should defer with no send: %+v, %d sent", res, len(p.sent))
	}
	setHost(t, true, 4)
	if res := runTick(t, w, t0.Add(3*time.Hour)); res.Action != "wake" || res.HostOverloadTold || len(p.sent) != 2 {
		t.Fatalf("recovered check should wake normally: %+v, %d sent", res, len(p.sent))
	}
	setHost(t, true, 150)
	if res := runTick(t, w, t0.Add(5*time.Hour)); res.Action != "wake" || !res.HostOverloadTold || len(p.sent) != 3 {
		t.Fatalf("second episode should notify once again: %+v, %d sent", res, len(p.sent))
	}
}

func TestHostRecoveryDoesNotResolveProviderSignIn(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth, SignInTo: "Grok Build", ErrorTurn: "example-one"})
	setHost(t, false, 1)
	if res := runTick(t, w, t0); res.Action != "none" || res.HostSession != "unavailable" {
		t.Fatalf("session gone: %+v", res)
	}
	setHost(t, true, 1)
	res := runTick(t, w, t0.Add(10*time.Minute))
	if res.Action != "await_user" || res.Reason != decide.SignInReason("Grok Build") || len(p.sent) != 0 {
		t.Fatalf("restored: %+v, %d sent", res, len(p.sent))
	}
}

func TestSignInResumeAppliesOnceToTheHeldTurn(t *testing.T) {
	for _, tc := range []struct {
		name, turn   string
		person, send bool
	}{
		{"same turn", "example-one", true, true},
		{"new turn", "example-two", true, false},
		{"no identity", "", true, false},
		{"no person", "example-one", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth, SignInTo: "Grok Build", ErrorTurn: "example-one"})
			setHost(t, true, 1)
			st, _ := state.Load(w.dir)
			st.Reprompts, st.UnconfirmedReprompts = w.cfg.Loop.Errors.MaxReprompts, 1
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
			if res := runTick(t, w, t0); res.Action != "await_user" || res.Reason != decide.SignInReason("Grok Build") {
				t.Fatal(res.Action)
			}
			runTick(t, w, t0.Add(time.Minute))
			if tc.person {
				personResumes(t, w, t0.Add(2*time.Minute))
			} else {
				resume(t, w)
			}
			p.obs.ErrorTurn = tc.turn
			res := runTick(t, w, t0.Add(3*time.Minute))
			if tc.send {
				if res.Action != "reprompt" || len(p.sent) != 1 {
					t.Fatalf("expected one try, got %s %s, %d sends", res.Action, res.Reason, len(p.sent))
				}
				res = runTick(t, w, t0.Add(time.Hour))
			}
			if res.Action != "await_user" || len(p.sent) > 1 || !tc.send && len(p.sent) != 0 {
				t.Fatalf("expected hold, got %s %s, %d sends", res.Action, res.Reason, len(p.sent))
			}
		})
	}
}
