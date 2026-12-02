package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func pinAdmission(t *testing.T, deferAt string) {
	t.Helper()
	admission.PinForTests(admission.Settings{DeferAt: deferAt, Source: "test"})
	t.Cleanup(func() { admission.PinForTests(admission.Default()) })
}

// A deferral says why, is recorded while it lasts and ends by itself: the
// A deferral writes its record on load >= high, lets the single per-episode
// overload notice through on the first overloaded check, holds ordinary wakes
// on later deferred checks, and removes the record when load drops.
func TestADeferralIsRecordedAndEndsByItself(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 150)
	res := runTick(t, w, t0)
	if res.Action != "wake" || !res.HostOverloadTold || len(p.sent) != 1 {
		t.Fatalf("expected one overload notice on first overloaded check, got %+v (%d sent)", res, len(p.sent))
	}
	if a := res.Admission; a == nil || !a.Deferred || a.Level != decide.LoadOverloaded || a.DeferAt != decide.DeferAtHigh || a.Cores != 8 {
		t.Fatalf("admission: %+v", res.Admission)
	}
	rec, err := state.LoadDeferral(w.dir)
	if err != nil || rec == nil || !rec.Since.Equal(t0) {
		t.Fatalf("record: %+v, %v", rec, err)
	}
	// A subsequent check while still overloaded defers with zero sends.
	res2 := runTick(t, w, t0.Add(2*time.Hour))
	if res2.Action != "none" || !strings.HasPrefix(res2.Reason, "deferred: this computer is overloaded (load 150.0 on 8 cores") || !strings.HasSuffix(res2.Reason, decide.AdmissionSuffix) || len(p.sent) != 1 {
		t.Fatalf("second overloaded check: %+v (%d sent)", res2, len(p.sent))
	}
	setHost(t, true, 20) // 2.5 per core: still high
	runTick(t, w, t0.Add(2*time.Hour+10*time.Minute))
	if rec, _ := state.LoadDeferral(w.dir); rec == nil || !rec.Since.Equal(t0) || rec.Level != decide.LoadHigh || len(p.sent) != 1 {
		t.Fatalf("still deferred: %+v, %d sent", rec, len(p.sent))
	}
	setHost(t, true, 4)
	if res := runTick(t, w, t0.Add(3*time.Hour)); res.Action != "wake" || len(p.sent) != 2 {
		t.Fatalf("admitted again: %+v, %d sent", res, len(p.sent))
	}
	if rec, err := state.LoadDeferral(w.dir); rec != nil || err != nil {
		t.Fatalf("record after: %+v, %v", rec, err)
	}
}

// Errors are not re-prompted and limits are not handed off while deferred.
func TestADeferralHoldsBackRepromptsAndHandoffs(t *testing.T) {
	w := newWorld(t, true, true)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrNetwork})
	setHost(t, true, 150)
	if res := runTick(t, w, t0); res.Action != "none" || len(p.sent) != 0 {
		t.Fatalf("re-prompt: %+v", res)
	}
	w2 := newWorld(t, true, true)
	w2.primary(limited)
	if res := runTick(t, w2, t0); res.Action != "none" || res.Handoff != nil || len(res.Probes) != 0 {
		t.Fatalf("handoff: %+v", res)
	}
}

// Admission never stands in the way of a stop or a hold for a person.
func TestADeferralLeavesStopsAndHolds(t *testing.T) {
	setHost(t, true, 150)
	w := newWorld(t, true, false)
	control.Update(w.dir, func(f *control.File) { f.Stop = true })
	p := w.primary(decide.Observation{State: decide.Active})
	runTick(t, w, t0)
	if p.stopped != 1 {
		t.Fatalf("stopped %d", p.stopped)
	}
	w2 := newWorld(t, true, false)
	w2.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrAuth})
	if res := runTick(t, w2, t0); res.Action != "await_user" {
		t.Fatalf("auth hold: %+v", res)
	}
}

// The overload notice to an idle session with lanes running still goes: it
// is how the session learns to wait.
func TestTheOverloadNoticeGoesWhileDeferred(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle, ActiveChildren: 2})
	setHost(t, true, 150)
	if res := runTick(t, w, t0); res.Action != "wake" || !res.HostOverloadTold || len(p.sent) != 1 {
		t.Fatalf("%+v, %d sent", res, len(p.sent))
	}
}

// Off admits at any load and suppresses host-overload notices; overloaded admits a busy computer.
func TestTheAdmissionLevelIsThePersons(t *testing.T) {
	pinAdmission(t, decide.DeferAtOff)
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 150)
	res := runTick(t, w, t0)
	if res.Action != "wake" || res.HostOverloadTold || len(p.sent) != 1 || strings.HasPrefix(p.sent[0], "[keepgoing:host-load") || !strings.Contains(p.sent[0], "keep going") {
		t.Fatalf("off (0 children): res=%+v sent=%q", res, p.sent)
	}
	wActive := newWorld(t, true, false)
	pActive := wActive.primary(decide.Observation{State: decide.Idle, ActiveChildren: 2})
	if resA := runTick(t, wActive, t0); resA.Action != "none" || resA.HostOverloadTold || len(pActive.sent) != 0 {
		t.Fatalf("off (active children): res=%+v sent=%q", resA, pActive.sent)
	}
	pinAdmission(t, decide.DeferAtOverloaded)
	w2 := newWorld(t, true, false)
	p2 := w2.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 20)
	if res := runTick(t, w2, t0); res.Action != "wake" || len(p2.sent) != 1 {
		t.Fatalf("overloaded level, busy computer: %+v", res)
	}
}

// Toggling defer_at to off suppresses overload notices while off, still clears
// the prior episode if load recovers, and never double-tells if load stayed
// overloaded across high -> off -> high.
func TestTheOverloadEpisodeClearsDuringDeferAtOffWhenLoadRecovers(t *testing.T) {
	t.Run("recovers while off then tells again when re-enabled", func(t *testing.T) {
		pinAdmission(t, decide.DeferAtHigh)
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		setHost(t, true, 150)
		res1 := runTick(t, w, t0)
		if res1.Action != "wake" || !res1.HostOverloadTold || len(p.sent) != 1 {
			t.Fatalf("first overload: %+v sent=%d", res1, len(p.sent))
		}

		pinAdmission(t, decide.DeferAtOff)
		setHost(t, true, 4)
		res2 := runTick(t, w, t0.Add(2*time.Hour))
		if res2.Action != "wake" || res2.HostOverloadTold || len(p.sent) != 2 {
			t.Fatalf("recovered while off: %+v sent=%d", res2, len(p.sent))
		}

		pinAdmission(t, decide.DeferAtHigh)
		setHost(t, true, 150)
		res3 := runTick(t, w, t0.Add(4*time.Hour))
		if res3.Action != "wake" || !res3.HostOverloadTold || len(p.sent) != 3 {
			t.Fatalf("new overload after recovery: %+v sent=%d", res3, len(p.sent))
		}
	})

	t.Run("same overload episode across high -> off -> high does not double-tell", func(t *testing.T) {
		pinAdmission(t, decide.DeferAtHigh)
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		setHost(t, true, 150)
		res1 := runTick(t, w, t0)
		if res1.Action != "wake" || !res1.HostOverloadTold || len(p.sent) != 1 {
			t.Fatalf("first overload: %+v sent=%d", res1, len(p.sent))
		}

		pinAdmission(t, decide.DeferAtOff)
		res2 := runTick(t, w, t0.Add(2*time.Hour))
		if res2.Action != "wake" || res2.HostOverloadTold || len(p.sent) != 2 {
			t.Fatalf("overloaded while off: %+v sent=%d", res2, len(p.sent))
		}

		pinAdmission(t, decide.DeferAtHigh)
		res3 := runTick(t, w, t0.Add(4*time.Hour))
		if res3.Action != "none" || res3.HostOverloadTold || !strings.HasPrefix(res3.Reason, "deferred: ") || len(p.sent) != 2 {
			t.Fatalf("re-enabled in same episode should defer without double-telling: %+v sent=%d", res3, len(p.sent))
		}
	})
}

// A load that cannot be read admits, and the check says so.
func TestAnUnreadableLoadAdmits(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	opts := w.opts(t0)
	opts.LoadReading = func() hostcheck.Load { return hostcheck.Load{Level: decide.LoadUnknown, MemoryFreePercent: -1} }
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Action != "wake" || len(p.sent) != 1 || res.Admission == nil || !res.Admission.Unknown {
		t.Fatalf("%+v, %v", res, err)
	}
}

// The backstop: a send that reaches reserveSend while deferred is refused
// before anything is recorded; a stop and a report are not.
func TestReserveSendRefusesWhileDeferred(t *testing.T) {
	w := newWorld(t, true, false)
	tk := &tick{ctx: context.Background(), loop: w.cfg.Loop, now: t0, res: &Result{}}
	tk.admission = decide.Admission{Defer: true, Reason: "deferred: example"}
	for _, a := range []string{"wake", "reprompt", "handoff", "new_thread", laneRetryAction} {
		if _, err := tk.reserveSend(a, "primary"); !errors.Is(err, ErrDeferredByLoad) {
			t.Errorf("%s: %v", a, err)
		}
	}
	if sends, _ := state.LoadSends(w.dir); sends != 0 {
		t.Fatalf("%d recorded", sends)
	}
	for _, a := range []string{"stop", laneStopAction, "report:example"} {
		if _, err := tk.reserveSend(a, "primary"); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
}

// A connectivity-outage verification probe waits while admission defers new
// provider work, and runs on the first admitted check once load falls.
func TestAdmissionDefersOutageVerificationProbe(t *testing.T) {
	w, _, check := probeWorld(t, func() probe.Result { return probe.Result{OK: true} })
	if r, _ := check(0, false); r.Network != "down" || len(w.probes) != 0 {
		t.Fatalf("initial outage: %+v probes=%v", r, w.probes)
	}
	setHost(t, true, 150)
	if r, st := check(60, false); len(w.probes) != 0 || st.NetworkDistrusted {
		t.Fatalf("deferred check ran verification probe: %+v probes=%v distrusted=%v", r, w.probes, st.NetworkDistrusted)
	}
	setHost(t, true, 4)
	if r, st := check(70, false); len(w.probes) != 1 || !st.NetworkDistrusted || r.Network != "down_untrusted" {
		t.Fatalf("admitted check did not verify outage: %+v probes=%v distrusted=%v", r, w.probes, st.NetworkDistrusted)
	}
}
