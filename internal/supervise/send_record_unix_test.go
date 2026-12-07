//go:build unix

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
	"github.com/looptender/looptender/internal/state"
)

func TestUnwritableStateDirectorySendsNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	for _, max := range []int64{0, 20} {
		w := newWorld(t, true, false)
		w.cfg.Loop.Limits.MaxSends = max
		p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
		runTick(t, w, t0)
		sent := len(p.sent)
		if err := os.Chmod(w.dir, 0o500); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 6; i++ {
			if _, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*15*time.Minute))); err == nil {
				t.Fatalf("max_sends %d, check %d: no error from an unwritable state directory", max, i)
			}
		}
		os.Chmod(w.dir, 0o700)
		if len(p.sent) != sent {
			t.Fatalf("max_sends %d: %d sends while nothing could be saved", max, len(p.sent)-sent)
		}
	}
}

func TestSendWithoutARecordedOutcomeIsCountedByTheNextCheck(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	p.onSend = func() { os.Chmod(w.dir, 0o500) }
	t.Cleanup(func() { os.Chmod(w.dir, 0o700) })
	if _, err := Tick(context.Background(), w.cfg, w.opts(t0)); err == nil {
		t.Fatal("the check saved its state in a directory it could not write")
	}
	if len(p.sent) != 1 {
		t.Fatalf("sends %d", len(p.sent))
	}
	p.onSend = nil
	os.Chmod(w.dir, 0o700)
	if st, _ := state.Load(w.dir); st.Reprompts != 0 {
		t.Fatalf("the outcome was saved after all: %+v", st)
	}

	r := runTick(t, w, t0.Add(5*time.Minute))
	st, _ := state.Load(w.dir)
	if r.Action != "none" || r.Reason != "backing off after error" || len(p.sent) != 1 || st.Reprompts != 1 || !st.LastRepromptAt.Equal(t0) || !st.LastSendAttemptAt.Equal(t0) {
		t.Fatalf("%s (%s) sends=%d %+v", r.Action, r.Reason, len(p.sent), st)
	}
	if !strings.Contains(strings.Join(r.Warnings, "\n"), "but that check could not save what happened, so it may have been sent; it is counted as sent") {
		t.Fatalf("no warning: %v", r.Warnings)
	}
	if r = runTick(t, w, t0.Add(10*time.Minute)); r.Action != "reprompt" || len(p.sent) != 2 {
		t.Fatalf("%+v", r)
	}
	if st, _ = state.Load(w.dir); st.Reprompts != 2 {
		t.Fatalf("reprompts %d", st.Reprompts)
	}
	if r = runTick(t, w, t0.Add(20*time.Minute)); r.Action != "await_user" {
		t.Fatalf("%+v", r)
	}
	if ctl, _ := control.Load(w.dir); !ctl.AwaitingUser || len(p.sent) != 2 {
		t.Fatalf("held=%t sends=%d", ctl.AwaitingUser, len(p.sent))
	}
}

func TestARefusedSendIsReportedAsNoAction(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown})
	runTick(t, w, t0.Add(-time.Hour))
	os.Chmod(w.dir, 0o500)
	t.Cleanup(func() { os.Chmod(w.dir, 0o700) })
	r, err := Tick(context.Background(), w.cfg, w.opts(t0))
	if r.Action != "none" || r.Reason != state.ErrSendRecord.Error() || err == nil || !strings.Contains(err.Error(), "nothing was sent") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("%s (%s): %v", r.Action, r.Reason, err)
	}
}

func TestUnreadableSendRecordIsReportedOnce(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Report = &config.Report{Events: []string{"error"}}
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := os.WriteFile(filepath.Join(w.dir, state.SendsName), []byte("fictional broken record"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		_, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*10*time.Minute)))
		if err == nil || !strings.Contains(err.Error(), "the send record sends.json cannot be read") {
			t.Fatalf("check %d: %v", i, err)
		}
	}
	if len(p.sent) != 0 || strings.Count(w.reportTypes(), "error") != 1 {
		t.Fatalf("sends %d, reports %s", len(p.sent), w.reportTypes())
	}
}

func TestBriefsNeedTheirRecordWithoutASendLimit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	w, _, fallbacks := rejectingWorld(t, false)
	if w.cfg.Loop.Limits.MaxSends != 0 {
		t.Fatal("this test is about a loop without max_sends")
	}
	os.Chmod(w.dir, 0o500)
	Tick(context.Background(), w.cfg, w.opts(t0))
	os.Chmod(w.dir, 0o700)
	for id, f := range fallbacks {
		if len(f.sent) != 0 {
			t.Fatalf("handoff brief to %s sent without its record", id)
		}
	}

	sw, p, _ := switchBackWorld(t)
	sw.probeOK["primary"] = true
	p.obs = decide.Observation{State: decide.Idle}
	os.Chmod(sw.dir, 0o500)
	Tick(context.Background(), sw.cfg, sw.opts(t0.Add(2*time.Hour+time.Minute)))
	os.Chmod(sw.dir, 0o700)
	if len(p.sent) != 0 {
		t.Fatal("switch-back brief sent without its record")
	}
}
