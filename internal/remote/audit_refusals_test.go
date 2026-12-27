package remote

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote/remotetest"
)

func refusals(t *testing.T, s *Service, action string) []AuditEntry {
	t.Helper()
	entries, err := s.Audit().Recent(500)
	if err != nil {
		t.Fatal(err)
	}
	var out []AuditEntry
	for _, e := range entries {
		if e.Action == action && e.Outcome == "refused" {
			out = append(out, e)
		}
	}
	return out
}

func TestARequestRefusedWhileSignInIsPausedIsRecorded(t *testing.T) {
	s, c, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	for i := 0; i < LockoutFailures; i++ {
		c.advance(time.Minute)
		_, _ = s.SignInFinish(phone, "unknown", strings.NewReader("{}"))
	}
	c.advance(time.Minute)
	if _, _, err := s.SignInBegin(phone); !errors.Is(err, ErrLockedOut) {
		t.Fatalf("lockout: %v", err)
	}
	var found bool
	for _, e := range refusals(t, s, "connect") {
		if e.Reason == ErrLockedOut.Error() && e.Login == phone.Login {
			found = true
		}
	}
	if !found {
		t.Fatalf("no record of the refusal while sign-in is paused: %+v", refusals(t, s, "connect"))
	}
}

func TestAConfirmationThatCouldNotBeginIsRecorded(t *testing.T) {
	s, _, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	ss := signIn(t, s, k)
	var err error
	for i := 0; i <= confirmWindow.limit; i++ {
		_, _, err = s.ConfirmBegin(ss.ID, phone, strings.Repeat("a", 64), "example-loop", "resume")
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("confirm begin: %v", err)
	}
	got := refusals(t, s, "confirm resume")
	if len(got) != 1 {
		t.Fatalf("records of the confirmation that could not begin: %+v", got)
	}
	e := got[0]
	if e.Reason != ErrRateLimited.Error() || e.Loop != "example-loop" || e.Login != phone.Login || e.Device != "Example phone" {
		t.Fatalf("record %+v", e)
	}
}

func TestARecordThatCannotBeWrittenIsCounted(t *testing.T) {
	s, c, dir := newTestService(t)
	if n, at := s.AuditFailures(); n != 0 || !at.IsZero() {
		t.Fatalf("failures before any: %d %v", n, at)
	}
	s.Record(AuditEntry{Action: "example", Outcome: "done"})
	if n, _ := s.AuditFailures(); n != 0 {
		t.Fatalf("a written record counted as a failure: %d", n)
	}
	path := filepath.Join(dir, AuditFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	s.Record(AuditEntry{Action: "example", Outcome: "done"})
	s.Record(AuditEntry{Action: "example", Outcome: "done"})
	n, at := s.AuditFailures()
	if n != 2 || !at.Equal(c.now()) {
		t.Fatalf("failures %d at %v, want 2 at %v", n, at, c.now())
	}
}
