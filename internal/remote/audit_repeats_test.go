package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
}

type fakeTimers struct {
	c   *clock
	all []*fakeTimer
}

func (f *fakeTimers) after(d time.Duration, fn func()) func() {
	t := &fakeTimer{at: f.c.now().Add(d), f: fn}
	f.all = append(f.all, t)
	return func() { t.stopped = true }
}

func (f *fakeTimers) advance(d time.Duration) {
	f.c.advance(d)
	for _, t := range slices.Clone(f.all) {
		if !t.stopped && !f.c.now().Before(t.at) {
			t.stopped = true
			t.f()
		}
	}
}

func newRepeatService(t *testing.T) (*Service, *fakeTimers, string) {
	t.Helper()
	s, c, dir := newTestService(t)
	f := &fakeTimers{c: c}
	s.repeats.after = f.after
	return s, f, dir
}

func auditEntries(t *testing.T, s *Service) []AuditEntry {
	t.Helper()
	entries, err := s.Audit().Recent(10000)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func refusalsStanding(entries []AuditEntry) int {
	n := 0
	for _, e := range entries {
		if e.Outcome != "refused" {
			continue
		}
		if e.Repeated > 0 {
			n += e.Repeated
		} else {
			n++
		}
	}
	return n
}

func refusal(login, reason string) AuditEntry {
	return AuditEntry{Action: "connect", Login: login, Outcome: "refused", Reason: reason}
}

func TestManyIdenticalRefusalsGiveTwoRecordsWithTheTotal(t *testing.T) {
	s, f, _ := newRepeatService(t)
	for i := 0; i < 500; i++ {
		s.Record(refusal("person@example.com", "example reason"))
		f.advance(time.Millisecond)
	}
	if got := auditEntries(t, s); len(got) != 1 || got[0].Repeated != 0 {
		t.Fatalf("inside the window: %+v", got)
	}
	f.advance(auditRepeatWindow)
	got := auditEntries(t, s)
	if len(got) != 2 || got[1].Repeated != 499 || refusalsStanding(got) != 500 {
		t.Fatalf("after the window: %d records standing for %d refusals", len(got), refusalsStanding(got))
	}
	if e := got[1]; e.Login != "person@example.com" || e.Reason != "example reason" || e.Action != "connect" || e.Outcome != "refused" {
		t.Fatalf("count record %+v", e)
	}
	s.Record(refusal("person@example.com", "example reason"))
	f.advance(auditRepeatWindow)
	got = auditEntries(t, s)
	if len(got) != 3 || got[2].Repeated != 0 {
		t.Fatalf("a refusal after the window: %+v", got)
	}
}

func TestLockedOutRequestsAreCounted(t *testing.T) {
	s, f, _ := newRepeatService(t)
	s.lockedUntil = f.c.now().Add(LockoutFor)
	for i := 0; i < 50; i++ {
		if _, _, err := s.SignInBegin(phone); !errors.Is(err, ErrLockedOut) {
			t.Fatal(err)
		}
	}
	f.advance(auditRepeatWindow)
	if got := auditEntries(t, s); len(got) != 2 || got[1].Repeated != 49 || got[1].Reason != ErrLockedOut.Error() {
		t.Fatalf("records %+v", got)
	}
}

func TestADifferentReasonOrCallerIsNotMerged(t *testing.T) {
	s, f, _ := newRepeatService(t)
	a := refusal("person@example.com", "example reason")
	kinds := []AuditEntry{a, a, a, a}
	kinds[1].Reason = "another reason"
	kinds[2].Login = "someone@example.com"
	kinds[3].Device = "Example phone"
	for i := 0; i < 5; i++ {
		for _, e := range kinds {
			s.Record(e)
		}
	}
	if got := auditEntries(t, s); len(got) != 4 {
		t.Fatalf("first refusals: %+v", got)
	}
	f.advance(auditRepeatWindow)
	got := auditEntries(t, s)
	if len(got) != 8 || refusalsStanding(got) != 20 {
		t.Fatalf("%d records standing for %d refusals", len(got), refusalsStanding(got))
	}
	for _, want := range kinds {
		n := 0
		for _, e := range got {
			if e.Reason == want.Reason && e.Login == want.Login && e.Device == want.Device && e.Repeated == 4 {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%d count records for %+v in %+v", n, want, got)
		}
	}
}

func TestACountIsWrittenBeforeTheCallersNextDifferentEvent(t *testing.T) {
	s, f, _ := newRepeatService(t)
	for i := 0; i < 4; i++ {
		s.Record(refusal("person@example.com", "example reason"))
		s.Record(refusal("someone@example.com", "example reason"))
	}
	for i := 0; i < 3; i++ {
		s.Record(AuditEntry{Action: "pause", Login: "person@example.com", Outcome: "done"})
	}
	got := auditEntries(t, s)
	if len(got) != 6 || got[2].Repeated != 3 || got[2].Login != "person@example.com" {
		t.Fatalf("records %+v", got)
	}
	for _, e := range got[3:] {
		if e.Action != "pause" || e.Outcome != "done" || e.Repeated != 0 {
			t.Fatalf("an accepted action was changed or merged: %+v", got)
		}
	}
	f.advance(auditRepeatWindow)
	if got = auditEntries(t, s); len(got) != 7 || refusalsStanding(got) != 8 {
		t.Fatalf("records %+v", got)
	}
}

func TestACountOfSeveralActionsSaysSo(t *testing.T) {
	s, f, _ := newRepeatService(t)
	for i := 0; i < 5; i++ {
		e := refusal("person@example.com", "not available remotely")
		e.Action, e.Loop = fmt.Sprintf("get /example/%d", i), fmt.Sprintf("example-loop-%d", i%2)
		s.Record(e)
	}
	f.advance(auditRepeatWindow)
	got := auditEntries(t, s)
	if len(got) != 2 || got[0].Action != "get /example/0" || got[1].Action != "several" || got[1].Loop != "" || got[1].Repeated != 4 {
		t.Fatalf("records %+v", got)
	}
}

func TestShutdownWritesThePendingCount(t *testing.T) {
	s, _, _ := newRepeatService(t)
	for i := 0; i < 7; i++ {
		s.Record(refusal("person@example.com", "example reason"))
	}
	s.CloseAudit()
	if got := auditEntries(t, s); len(got) != 2 || got[1].Repeated != 6 {
		t.Fatalf("after shutdown: %+v", got)
	}
	s.Record(refusal("person@example.com", "example reason"))
	s.Record(refusal("person@example.com", "example reason"))
	s.CloseAudit()
	if got := auditEntries(t, s); len(got) != 4 || refusalsStanding(got) != 9 {
		t.Fatalf("refusals still arriving after shutdown: %+v", got)
	}
}

func TestTheNumberOfRefusalsTrackedIsBounded(t *testing.T) {
	s, f, _ := newRepeatService(t)
	callers := auditRepeatMax + 10
	for i := 0; i < callers; i++ {
		for j := 0; j < 3; j++ {
			s.Record(refusal(fmt.Sprintf("person-%d@example.com", i), "example reason"))
		}
		f.advance(time.Millisecond)
		if n := len(s.repeats.kinds); n > auditRepeatMax {
			t.Fatalf("tracking %d after %d callers", n, i+1)
		}
	}
	got := auditEntries(t, s)
	if len(got) != callers+10 {
		t.Fatalf("%d records before the window ends, want %d", len(got), callers+10)
	}
	for i, e := range slices.DeleteFunc(slices.Clone(got), func(e AuditEntry) bool { return e.Repeated == 0 }) {
		if e.Login != fmt.Sprintf("person-%d@example.com", i) || e.Repeated != 2 {
			t.Fatalf("count %d written at the bound: %+v", i, e)
		}
	}
	f.advance(auditRepeatWindow)
	if got = auditEntries(t, s); len(got) != 2*callers || refusalsStanding(got) != 3*callers || len(s.repeats.kinds) != 0 {
		t.Fatalf("%d records standing for %d refusals, %d still tracked", len(got), refusalsStanding(got), len(s.repeats.kinds))
	}
}

func TestRefusalsAreNotHeldBackWhileTheAuditCannotBeWritten(t *testing.T) {
	s, _, dir := newRepeatService(t)
	path := filepath.Join(dir, AuditFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		s.Record(refusal("person@example.com", "example reason"))
	}
	if n, _ := s.AuditFailures(); n != 3 {
		t.Fatalf("failures %d, want 3", n)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.Record(refusal("person@example.com", "example reason"))
	if got := auditEntries(t, s); len(got) != 1 {
		t.Fatalf("records once it can be written: %+v", got)
	}
}
