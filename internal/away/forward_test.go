package away

import (
	"fmt"
	"testing"
	"time"
)

func TestForwardsAreCountedAndChecked(t *testing.T) {
	t0 := time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)
	r := Record{Since: t0, Generation: 1}
	if n, _ := r.ForwardsFailed(); n != 0 || r.AllHeldSent("") {
		t.Fatal("a fresh record has forwards")
	}
	print := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	r = NoteAllHeld(NoteForwardFailed(r, t0.Add(time.Minute)), print, t0.Add(2*time.Minute))
	if n, at := r.ForwardsFailed(); n != 1 || !at.Equal(t0.Add(time.Minute)) || !r.AllHeldSent(print) || r.AllHeldSent(print[1:]+"0") || r.Generation != 3 {
		t.Fatalf("record = %+v", r)
	}
	for _, f := range []Forwards{
		{AllHeld: "not-a-digest"},
		{Failed: 1},
		{Failed: -1, FailedAt: t0},
		{FailedAt: t0},
		{Failed: 1, FailedAt: t0.Add(-time.Hour)},
	} {
		if f.valid(t0) {
			t.Errorf("%+v is valid", f)
		}
	}
	if !r.Forwards.valid(t0) {
		t.Errorf("%+v is not valid", *r.Forwards)
	}
}

func TestForwardsSurviveAnExtend(t *testing.T) {
	r := began(t, start(Routine, "project:example-app"))
	print := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	r = NoteAllHeld(NoteForwardFailed(r, t0.Add(time.Minute)), print, t0.Add(time.Minute))
	got, extending, err := Begin(&r, start(Routine, "project:example-app"), t0.Add(time.Hour))
	if err != nil || !extending || !got.Valid() {
		t.Fatalf("extend = %+v %t %v", got, extending, err)
	}
	if n, at := got.ForwardsFailed(); n != 1 || !at.Equal(t0.Add(time.Minute)) || !got.AllHeldSent(print) {
		t.Fatalf("forwards after an extend = %+v", got.Forwards)
	}
	got.Forwards.Failed = 5
	if r.Forwards.Failed != 1 {
		t.Fatal("the extend shares its forwards with the record it replaced")
	}
}

func TestForwardsAreCappedAndTheRestFoldIntoTheDigest(t *testing.T) {
	r := began(t, start(Routine, "project:example-app"))
	at := t0.Add(10 * time.Second)
	for i := range ForwardsPerMinute {
		var ok bool
		if r, ok = ClaimForward(r, false, at); !ok {
			t.Fatalf("forward %d in a minute refused", i+1)
		}
	}
	held := r.Digest.Held
	r, ok := ClaimForward(r, false, at.Add(30*time.Second))
	if ok || r.ForwardsFolded() != 1 || r.Digest.Held != held+1 || !r.Valid() {
		t.Fatalf("over the minute = %t %+v %+v", ok, r.Forwards, r.Digest)
	}
	if r, ok = ClaimForward(r, true, at.Add(40*time.Second)); !ok {
		t.Fatal("an urgent notice waited for the minute cap")
	}
	if r, ok = ClaimForward(r, false, at.Add(time.Minute)); !ok || !r.Valid() {
		t.Fatalf("the next minute = %t %+v", ok, r.Forwards)
	}
	for i := 0; r.Forwards.Sent < MaxForwards-UrgentReserve; i++ {
		if r, ok = ClaimForward(r, false, at.Add(time.Duration(2+i)*time.Minute)); !ok {
			t.Fatalf("forward %d refused", r.Forwards.Sent+1)
		}
	}
	later := at.Add(70 * time.Minute)
	if r, ok = ClaimForward(r, false, later); ok || r.ForwardsFolded() != 2 || !r.Valid() {
		t.Fatalf("over the absence = %t %+v", ok, r.Forwards)
	}
	for r.Forwards.Sent < MaxForwards {
		if r, ok = ClaimForward(r, true, later); !ok {
			t.Fatalf("urgent forward %d used up by others", r.Forwards.Sent+1)
		}
	}
	if next, due := r.NextDigest(); !due || next.Sub(later) > time.Hour {
		t.Fatalf("fixture: next digest %v %t", next, due)
	}
	if r, ok = ClaimForward(r, true, later); ok || r.ForwardsFolded() != 3 {
		t.Fatalf("an urgent notice past the reserve with a digest within the hour = %t %+v", ok, r.Forwards)
	}
	off := r
	off.Digest = &Digest{Every: DigestOff}
	if off, ok = ClaimForward(off, true, later); !ok || !off.Valid() {
		t.Fatalf("an urgent notice with digests off = %t %+v", ok, off.Forwards)
	}
	if r.FoldedToDigest() == off.FoldedToDigest() {
		t.Fatal("folding does not tell digests off from on")
	}
	for _, f := range []Forwards{{Sent: -1}, {MinuteN: -1, MinuteAt: t0}, {MinuteN: 1}, {Folded: -1}} {
		if f.valid(t0) {
			t.Errorf("%+v is valid", f)
		}
	}
	if big := (Forwards{Sent: MaxForwards * 10, MinuteN: ForwardsPerMinute * 10, MinuteAt: t0}); !big.valid(t0) {
		t.Error("a record with counts over today's caps is unreadable")
	}
}

func TestUnrecordedForwardsBelongToTheirAbsence(t *testing.T) {
	dir := t.TempDir()
	if n, _ := Unrecorded(dir, "aw-0001"); n != 0 {
		t.Fatal("a fresh folder has unrecorded forwards")
	}
	for i := range 2 {
		if err := NoteUnrecorded(dir, "aw-0001", t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if n, at := Unrecorded(dir, "aw-0001"); n != 2 || !at.Equal(t0.Add(time.Minute)) {
		t.Fatalf("unrecorded = %d %v", n, at)
	}
	if n, _ := Unrecorded(dir, "aw-0002"); n != 0 {
		t.Fatal("another absence sees the count")
	}
	if err := NoteUnrecorded(dir, "aw-0002", t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := Unrecorded(dir, "aw-0002"); n != 1 {
		t.Fatalf("a new absence starts at %d", n)
	}
}

func TestUrgentNotesAreCappedPerLoopAndNeverUseTheReserve(t *testing.T) {
	const a, b = "0123456789abcdef", "fedcba9876543210"
	r := began(t, start(Routine, "project:example-app"))
	claim := func(key string, at time.Time) string {
		t.Helper()
		next, why := ClaimNote(r, key, at)
		if !next.Valid() {
			t.Fatalf("claim left an invalid record: %+v", next.Forwards)
		}
		r = next
		return why
	}
	steps := []struct {
		key  string
		at   time.Duration
		want string
	}{
		{a, time.Minute, NoteSent},
		{a, 59 * time.Minute, NoteLoopHour},
		{b, 59 * time.Minute, NoteSent},
		{a, 61 * time.Minute, NoteSent},
		{a, 122 * time.Minute, NoteSent},
		{a, 183 * time.Minute, NoteSent},
		{a, 300 * time.Minute, NoteLoopAbsence},
		{"not-a-key", 300 * time.Minute, NoteLoopAbsence},
	}
	for i, s := range steps {
		if got := claim(s.key, t0.Add(s.at)); got != s.want {
			t.Fatalf("step %d (%s at %s) = %q, want %q", i, s.key[:4], s.at, got, s.want)
		}
	}
	if notes, loops := r.NotesSent(); notes != 5 || loops != 2 || r.Forwards.Sent != 5 {
		t.Fatalf("notes = %d from %d loops, sent %d", notes, loops, r.Forwards.Sent)
	}
	if r.Digest == nil || r.Digest.Held != 3 || r.Forwards.Folded != 0 {
		t.Fatalf("held %+v folded %d", r.Digest, r.Forwards.Folded)
	}

	full := began(t, start(Routine, "project:example-app"))
	at := t0.Add(time.Minute)
	for i := range MaxForwards - UrgentReserve {
		var ok bool
		if full, ok = ClaimForward(full, false, at.Add(time.Duration(i)*time.Minute)); !ok {
			t.Fatalf("forward %d refused", i+1)
		}
	}
	r = full
	if got := claim(a, t0.Add(10*time.Hour)); got != NoteTelegramFull || r.Forwards.Folded != 1 || r.Forwards.Sent != MaxForwards-UrgentReserve {
		t.Fatalf("a note into the reserve = %q, %+v", got, r.Forwards)
	}
	if next, ok := ClaimForward(r, true, t0.Add(10*time.Hour)); !ok || next.Forwards.Sent != MaxForwards-UrgentReserve+1 {
		t.Fatalf("the reserve was not kept for urgent notices: %+v", next.Forwards)
	}

	minute := began(t, start(Routine, "project:example-app"))
	for i := range ForwardsPerMinute {
		var ok bool
		if minute, ok = ClaimForward(minute, false, t0.Add(10*time.Second)); !ok {
			t.Fatalf("forward %d refused", i+1)
		}
	}
	r = minute
	if got := claim(a, t0.Add(20*time.Second)); got != NoteTelegramFull {
		t.Fatalf("a note over the minute limit = %q", got)
	}
	if got := claim(a, t0.Add(70*time.Second)); got != NoteSent {
		t.Fatalf("a note in the next minute = %q", got)
	}
}

func TestUrgentNoteCountsAreChecked(t *testing.T) {
	for _, notes := range []map[string]NoteUse{
		{"0123456789abcdef": {N: 0, At: t0}},
		{"0123456789abcdef": {N: NotesPerLoop + 1, At: t0}},
		{"0123456789abcdef": {N: 1}},
		{"0123456789abcdef": {N: 1, At: t0.Add(-time.Hour)}},
		{"not-a-key": {N: 1, At: t0}},
	} {
		if (Forwards{Notes: notes}).valid(t0) {
			t.Errorf("%+v is valid", notes)
		}
	}
	r := began(t, start(Routine, "project:example-app"))
	r, _ = ClaimNote(r, "0123456789abcdef", t0.Add(time.Minute))
	before := r.Forwards.Notes["0123456789abcdef"]
	next, _ := ClaimNote(r, "0123456789abcdef", t0.Add(2*time.Hour))
	if r.Forwards.Notes["0123456789abcdef"] != before || next.Forwards.Notes["0123456789abcdef"].N != 2 {
		t.Fatal("a claim changed the record it was made from")
	}
}

func TestUrgentNotesKeepAtMostSixtyFourLoops(t *testing.T) {
	r := began(t, start(Routine, "project:example-app"))
	notes := map[string]NoteUse{}
	for i := range maxNoteLoops {
		notes[fmt.Sprintf("%016x", i)] = NoteUse{N: 1, At: t0.Add(time.Minute)}
	}
	r.Forwards = &Forwards{Notes: notes}
	if !r.Valid() {
		t.Fatal("64 loops are not valid")
	}
	if _, why := ClaimNote(r, "ffffffffffffffff", t0.Add(3*time.Hour)); why != NoteLoopAbsence {
		t.Fatalf("a 65th loop = %q", why)
	}
	if next, why := ClaimNote(r, fmt.Sprintf("%016x", 3), t0.Add(3*time.Hour)); why != NoteSent || next.Forwards.Notes[fmt.Sprintf("%016x", 3)].N != 2 {
		t.Fatalf("a loop already counted = %q", why)
	}
	notes["ffffffffffffffff"] = NoteUse{N: 1, At: t0.Add(time.Minute)}
	if (Forwards{Notes: notes}).valid(t0) {
		t.Fatal("65 loops are valid")
	}
}
