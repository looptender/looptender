//go:build unix

package supervise

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

func writePersonClaim(t *testing.T, stateDir string, since, until time.Time) {
	t.Helper()
	dir := filepath.Join(stateDir, "claims")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"kind":"session","loop":"example-loop","scope":"","since":"` + since.UTC().Format(time.RFC3339) +
		`","at":"` + since.UTC().Format(time.RFC3339) + `","until":"` + until.UTC().Format(time.RFC3339) + `","by":{"kind":"person","device":"example-device"},"generation":1}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPersonInSessionWithholdsHeadlessWake(t *testing.T) {
	s := newReplyStandIn(t, "claude")
	if res := s.tick(t, t0); res.Action != "wake" {
		t.Fatalf("first turn: %+v", res)
	}
	s.waitIdle(t)
	writePersonClaim(t, s.w.dir, t0.Add(time.Minute), t0.Add(3*time.Hour))
	res := s.tick(t, t0.Add(2*time.Hour))
	if res.Action != "none" || res.Reason != decide.PersonInSessionReason {
		t.Fatalf("wake while a person is in the session: %+v", res)
	}
	if n := len(s.sends()); n != 1 {
		t.Fatalf("a turn started while a person was in the session: %d sends", n)
	}
}

func TestPersonInSessionControlWakesWithoutClaim(t *testing.T) {
	s := newReplyStandIn(t, "claude")
	if res := s.tick(t, t0); res.Action != "wake" {
		t.Fatalf("first turn: %+v", res)
	}
	s.waitIdle(t)
	if res := s.tick(t, t0.Add(2*time.Hour)); res.Action != "wake" {
		t.Fatalf("no claim, idle session: %+v", res)
	}
	s.waitIdle(t)
	if n := len(s.sends()); n != 2 {
		t.Fatalf("sends %d", n)
	}
}

func TestPersonInSessionReleaseAndExpiryResumeWakes(t *testing.T) {
	for _, release := range []bool{true, false} {
		s := newReplyStandIn(t, "claude")
		if res := s.tick(t, t0); res.Action != "wake" {
			t.Fatalf("first turn: %+v", res)
		}
		s.waitIdle(t)
		writePersonClaim(t, s.w.dir, t0.Add(time.Minute), t0.Add(3*time.Hour))
		if res := s.tick(t, t0.Add(2*time.Hour)); res.Action != "none" {
			t.Fatalf("held: %+v", res)
		}
		at := t0.Add(4 * time.Hour)
		if release {
			os.Remove(filepath.Join(s.w.dir, "claims", "session.json"))
			at = t0.Add(150 * time.Minute)
		}
		if res := s.tick(t, at); res.Action != "wake" {
			t.Fatalf("release=%v: %+v", release, res)
		}
		s.waitIdle(t)
		if n := len(s.sends()); n != 2 {
			t.Fatalf("release=%v: sends %d", release, n)
		}
	}
}

func TestPersonInSessionWithholdsCodexWake(t *testing.T) {
	s := newReplyStandIn(t, "codex")
	if res := s.tick(t, t0); res.Action != "wake" {
		t.Fatalf("first turn: %+v", res)
	}
	s.waitIdle(t)
	writePersonClaim(t, s.w.dir, t0.Add(time.Minute), t0.Add(3*time.Hour))
	if res := s.tick(t, t0.Add(2*time.Hour)); res.Action != "none" || res.Reason != decide.PersonInSessionReason {
		t.Fatalf("codex: %+v", res)
	}
	if n := len(s.sends()); n != 1 {
		t.Fatalf("codex sends %d", n)
	}
}

func TestPersonInSessionStopAndPauseStillWin(t *testing.T) {
	s := newReplyStandIn(t, "claude")
	if err := os.WriteFile(s.gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := s.tick(t, t0); res.Action != "wake" {
		t.Fatalf("first turn: %+v", res)
	}
	writePersonClaim(t, s.w.dir, t0.Add(time.Minute), t0.Add(3*time.Hour))
	if _, err := control.Update(s.w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	if res := s.tick(t, t0.Add(2*time.Minute)); res.Reason != "paused" {
		t.Fatalf("pause: %+v", res)
	}
	if _, err := control.Update(s.w.dir, func(f *control.File) { f.Paused, f.Stop = false, true }); err != nil {
		t.Fatal(err)
	}
	if res := s.tick(t, t0.Add(3*time.Minute)); res.Action != "stop" {
		t.Fatalf("stop: %+v", res)
	}
	os.Remove(s.gate)
}

func TestPersonClaimUnreadableWithholds(t *testing.T) {
	s := newReplyStandIn(t, "claude")
	if res := s.tick(t, t0); res.Action != "wake" {
		t.Fatalf("first turn: %+v", res)
	}
	s.waitIdle(t)
	dir := filepath.Join(s.w.dir, "claims")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := s.tick(t, t0.Add(2*time.Hour)); res.Action != "await_user" || res.Reason != decide.PersonClaimUnreadableReason {
		t.Fatalf("unreadable: %+v", res)
	}
	if ctl, err := control.Load(s.w.dir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("not held for a person: %+v %v", ctl, err)
	}
	if got := s.w.reportTypes(); got != "wake,await_user" {
		t.Fatalf("reports %q", got)
	}
	if res := s.tick(t, t0.Add(3*time.Hour)); res.Reason != "awaiting user" || s.w.reportTypes() != "wake,await_user" {
		t.Fatalf("second check: %+v %s", res, s.w.reportTypes())
	}
	if n := len(s.sends()); n != 1 {
		t.Fatalf("sends %d", n)
	}
}
