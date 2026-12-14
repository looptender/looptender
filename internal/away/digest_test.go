package away

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func awayFor(every string) Record {
	r, _, err := Begin(nil, func() Start { s := start(Quiet, "project:example-app"); s.Digest = every; return s }(), t0)
	if err != nil {
		panic(err)
	}
	return r
}

func TestBeginSetsTheDigestCadence(t *testing.T) {
	cases := []struct {
		name  string
		every string
		want  string
		err   error
	}{
		{name: "default", every: "", want: DefaultDigest},
		{name: "one hour", every: "1h", want: "1h"},
		{name: "eight hours", every: "8h", want: "8h"},
		{name: "off", every: DigestOff, want: DigestOff},
		{name: "thirty minutes refused", every: "30m", err: ErrDigest},
		{name: "three hours refused", every: "3h", err: ErrDigest},
		{name: "free text refused", every: "every hour", err: ErrDigest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := start(Quiet, "project:example-app")
			s.Digest = c.every
			r, _, err := Begin(nil, s, t0)
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("err = %v, want %v", err, c.err)
				}
				return
			}
			if err != nil || r.Digest == nil || r.Digest.Every != c.want || r.Digest.Sent != 0 || r.Digest.Held != 0 || !r.Valid() {
				t.Fatalf("record = %+v %v", r.Digest, err)
			}
		})
	}
}

func TestBeginExtendingKeepsTheDigestCount(t *testing.T) {
	cur := awayFor("2h")
	cur.Digest.Sent, cur.Digest.LastAt, cur.Digest.Held = 3, t0.Add(6*time.Hour), 4
	now := t0.Add(7 * time.Hour)
	for _, c := range []struct {
		every, want string
	}{{"4h", "4h"}, {"", "2h"}, {DigestOff, DigestOff}} {
		s := start(Quiet, "project:example-app")
		s.Digest, s.ID = c.every, "aw-9999"
		next, extending, err := Begin(&cur, s, now)
		if err != nil || !extending || next.Digest.Every != c.want || next.Digest.Sent != 3 || !next.Digest.LastAt.Equal(t0.Add(6*time.Hour)) || next.Digest.Held != 4 {
			t.Fatalf("%q: next = %+v %v %v", c.every, next.Digest, extending, err)
		}
	}
	old := cur
	old.Digest = nil
	s := start(Quiet, "project:example-app")
	next, _, err := Begin(&old, s, now)
	if err != nil || next.Digest == nil || next.Digest.Every != DefaultDigest || next.Digest.Sent != 0 {
		t.Fatalf("extending a record without a digest = %+v %v", next.Digest, err)
	}
}

func TestDigestValidity(t *testing.T) {
	base := awayFor("2h")
	plain := base
	plain.Digest = nil
	if !plain.Valid() || plain.DigestEvery() != DigestOff || plain.Batching() || plain.DigestDue(t0.Add(48*time.Hour)) {
		t.Fatal("a record without a digest must stay valid and count as off")
	}
	for name, d := range map[string]Digest{
		"unknown cadence":   {Every: "30m"},
		"empty cadence":     {Every: ""},
		"negative sent":     {Every: "2h", Sent: -1},
		"sent past the cap": {Every: "2h", Sent: MaxDigests + 1},
		"negative held":     {Every: "2h", Held: -1},
		"last before since": {Every: "2h", Sent: 1, LastAt: t0.Add(-time.Minute)},
	} {
		r := base
		r.Digest = &d
		if r.Valid() {
			t.Fatalf("%s: accepted %+v", name, d)
		}
	}
	r := base
	r.Digest = &Digest{Every: "8h", Sent: MaxDigests, LastAt: t0.Add(time.Hour), Held: 9}
	if !r.Valid() {
		t.Fatal("refused a valid digest")
	}
}

func TestDigestDue(t *testing.T) {
	two := awayFor("2h")
	sent := two
	sent.Digest = &Digest{Every: "2h", Sent: 1, LastAt: t0.Add(2 * time.Hour)}
	capped := two
	capped.Digest = &Digest{Every: "1h", Sent: MaxDigests, LastAt: t0.Add(12 * time.Hour)}
	ended, _ := Finish(two, EndPerson, t0.Add(time.Hour))
	cases := []struct {
		name string
		r    Record
		at   time.Duration
		want bool
	}{
		{name: "before the first gap", r: two, at: 2*time.Hour - time.Second, want: false},
		{name: "at the first gap", r: two, at: 2 * time.Hour, want: true},
		{name: "after the first gap", r: two, at: 3 * time.Hour, want: true},
		{name: "one hour cadence", r: awayFor("1h"), at: time.Hour, want: true},
		{name: "eight hour cadence early", r: awayFor("8h"), at: 7 * time.Hour, want: false},
		{name: "counts from the last digest", r: sent, at: 3 * time.Hour, want: false},
		{name: "next one at the gap after the last", r: sent, at: 4 * time.Hour, want: true},
		{name: "at the cap", r: capped, at: 20 * time.Hour, want: false},
		{name: "off", r: awayFor(DigestOff), at: 20 * time.Hour, want: false},
		{name: "ended", r: ended, at: 20 * time.Hour, want: false},
	}
	for _, c := range cases {
		if got := c.r.DigestDue(t0.Add(c.at)); got != c.want {
			t.Errorf("%s: due = %t, want %t", c.name, got, c.want)
		}
	}
}

func TestNoteDigestAndHeld(t *testing.T) {
	r := awayFor("2h")
	held := NoteHeld(NoteHeld(r, t0.Add(time.Minute)), t0.Add(2*time.Minute))
	if held.Digest.Held != 2 || held.Generation != r.Generation+2 || !held.ChangedAt.Equal(t0.Add(2*time.Minute)) || !held.Valid() {
		t.Fatalf("held = %+v gen %d", held.Digest, held.Generation)
	}
	if r.Digest.Held != 0 {
		t.Fatal("NoteHeld changed its input")
	}
	at := t0.Add(2 * time.Hour)
	next := NoteDigest(held, at)
	if next.Digest.Sent != 1 || !next.Digest.LastAt.Equal(at) || next.Digest.Held != 2 || next.Generation != held.Generation+1 || !next.ChangedAt.Equal(at) || !next.Valid() {
		t.Fatalf("digest = %+v gen %d", next.Digest, next.Generation)
	}
	if held.Digest.Sent != 0 || held.Digest.Held != 2 {
		t.Fatal("NoteDigest changed its input")
	}
	for range MaxDigests + 3 {
		at = at.Add(time.Hour)
		if next.DigestDue(at) {
			next = NoteDigest(next, at)
		}
	}
	if next.Digest.Sent > MaxDigests {
		t.Fatalf("sent %d past the cap", next.Digest.Sent)
	}
}

func TestImmediate(t *testing.T) {
	cases := []struct {
		name      string
		event     string
		hold      string
		sendLimit bool
		allHeld   bool
		want      bool
	}{
		{name: "away notice", event: "away", want: true},
		{name: "refused hold", event: "await_user", hold: HoldRefused, want: true},
		{name: "restricted hold", event: "await_user", hold: HoldRestricted, want: true},
		{name: "spend hold", event: "await_user", hold: HoldSpend, want: true},
		{name: "send cap hold", event: "await_user", hold: HoldAwaitUser, sendLimit: true, want: true},
		{name: "every loop held", event: "degraded", hold: HoldPaused, allHeld: true, want: true},
		{name: "plain await", event: "await_user", hold: HoldAwaitUser},
		{name: "question", event: "await_user", hold: HoldQuestion},
		{name: "stop", event: "stop", hold: HoldStop},
		{name: "degraded", event: "degraded"},
		{name: "handoff", event: "handoff"},
		{name: "error", event: "error"},
	}
	for _, c := range cases {
		if got := Immediate(c.event, c.hold, c.sendLimit, c.allHeld); got != c.want {
			t.Errorf("%s: immediate = %t, want %t", c.name, got, c.want)
		}
	}
}

func TestDigestsLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	if got, err := Digests(dir, "aw-7f3c"); err != nil || got != nil {
		t.Fatalf("missing folder = %v %v", got, err)
	}
	for i := 1; i <= MaxDigests+2; i++ {
		if err := AppendDigest(dir, DigestEntry{ID: "aw-7f3c", At: t0.Add(time.Duration(i) * time.Hour), N: min(i, MaxDigests), NeedsYou: 1, Held: i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := AppendDigest(dir, DigestEntry{ID: "aw-1111", At: t0, N: 1}); err != nil {
		t.Fatal(err)
	}
	if err := AppendDigest(dir, DigestEntry{ID: "aw-1111", At: t0, N: 0}); err == nil {
		t.Fatal("recorded a digest with no number")
	}
	if err := AppendDigest(dir, DigestEntry{ID: "not an id", At: t0, N: 1}); err == nil {
		t.Fatal("recorded a digest with a bad id")
	}
	f, err := os.OpenFile(filepath.Join(dir, DigestsName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("{not json}\n{\"id\":\"aw-7f3c\",\"at\":\"2030-03-04T09:00:00Z\",\"n\":1,\"held\":-4}\n")
	f.Close()
	got, err := Digests(dir, "aw-7f3c")
	if err != nil || len(got) != MaxDigests || got[0].Held != 3 || got[len(got)-1].Held != MaxDigests+2 {
		t.Fatalf("digests = %+v %v", got, err)
	}
	other, err := Digests(dir, "aw-1111")
	if err != nil || len(other) != 1 {
		t.Fatalf("other absence = %+v %v", other, err)
	}
	info, err := os.Stat(filepath.Join(dir, DigestsName))
	if err != nil || (info.Mode().Perm()&0o077 != 0 && openToOthers(info)) {
		t.Fatalf("digests file mode %v %v", info.Mode(), err)
	}
}

func TestNoteAcceptedTakesOffOnlyWhatWasPushed(t *testing.T) {
	r := NoteHeld(NoteHeld(awayFor("2h"), t0.Add(time.Minute)), t0.Add(2*time.Minute))
	r = NoteHeld(r, t0.Add(3*time.Minute))
	if got := NoteAccepted(r, 2, t0.Add(4*time.Minute)); got.Digest.Held != 1 || r.Digest.Held != 3 || !got.Valid() {
		t.Fatalf("held = %d", got.Digest.Held)
	}
	if got := NoteAccepted(r, 9, t0.Add(4*time.Minute)); got.Digest.Held != 0 {
		t.Fatalf("held = %d", got.Digest.Held)
	}
}
