package away

import (
	"errors"
	"testing"
	"time"
)

var fromPhone = By{Kind: ByPerson, Device: "example-mac", Check: CheckTelegram}

func phoneStart(level string, length time.Duration) Start {
	s := start(level, "project:example-app")
	s.By, s.For = fromPhone, length
	return s
}

func TestATelegramStartWithoutALengthEndsWithinTwelveHoursOfItsStart(t *testing.T) {
	r, _, err := Begin(nil, phoneStart(Routine, 0), t0)
	if err != nil || !r.Ceiling.Equal(t0.Add(12*time.Hour)) || r.By.Check != CheckTelegram || !r.Valid() {
		t.Fatalf("start = %+v %v", r, err)
	}
	if _, _, err := Begin(nil, phoneStart(Routine, 25*time.Hour), t0); !errors.Is(err, ErrTooLong) {
		t.Fatalf("25h from Telegram = %v", err)
	}
	for _, level := range []string{Extended, Unleashed} {
		if _, _, err := Begin(nil, phoneStart(level, time.Hour), t0); err == nil {
			t.Fatalf("%s from Telegram started", level)
		}
	}
	later := t0.Add(10 * time.Hour)
	next, extending, err := Begin(&r, phoneStart(Routine, 0), later)
	if err != nil || !extending || !next.Ceiling.Equal(t0.Add(12*time.Hour)) || !next.Since.Equal(t0) {
		t.Fatalf("extend from Telegram = %+v %v", next, err)
	}
	device, _, err := Begin(&r, start(Routine, "project:example-app"), later)
	if err != nil || device.By.Check != CheckSession || !device.Ceiling.Equal(later.Add(DefaultCeiling)) || !device.TelegramAt.Equal(t0) || !r.TelegramAt.Equal(t0) || !next.TelegramAt.Equal(later) {
		t.Fatalf("an extend at the device = %+v %v", device, err)
	}
	stretched := r
	stretched.Ceiling = t0.Add(20 * time.Hour)
	if stretched.Valid() {
		t.Fatal("a Telegram absence past 12 hours without a chosen end is valid")
	}
	early := r
	early.TelegramAt = t0.Add(-time.Hour)
	if early.Valid() {
		t.Fatal("a Telegram change before the absence began is valid")
	}
}

func TestATelegramExtendOfADeviceAbsenceIsCappedAndNeverShortens(t *testing.T) {
	s := start(Routine, "project:example-app")
	s.For = 60 * time.Hour
	r, _, err := Begin(nil, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	later := t0.Add(2 * time.Hour)
	same, extending, err := Begin(&r, phoneStart(Routine, 3*time.Hour), later)
	if err != nil || !extending || !same.End().Equal(r.End()) || same.By != person || !same.TelegramAt.Equal(later) || !r.TelegramAt.IsZero() {
		t.Fatalf("a shorter extend from Telegram = %+v %v", same, err)
	}
	if _, _, err := Begin(&r, phoneStart(Routine, 25*time.Hour), later); !errors.Is(err, ErrTooLong) {
		t.Fatalf("25h extend from Telegram = %v", err)
	}
	near := r
	near.Until, near.Ceiling = t0.Add(3*time.Hour), t0.Add(3*time.Hour)
	moved, _, err := Begin(&near, phoneStart(Quiet, 0), later)
	if err != nil || !moved.Ceiling.Equal(later.Add(12*time.Hour)) || !moved.Until.IsZero() || moved.Level != Quiet || moved.By != person || !moved.Valid() {
		t.Fatalf("an extend from Telegram of a device absence = %+v %v", moved, err)
	}
	old := r
	old.Since, old.Until, old.Ceiling = t0.Add(-65*time.Hour), t0.Add(3*time.Hour), t0.Add(3*time.Hour)
	capped, _, err := Begin(&old, phoneStart(Routine, 0), t0)
	if err != nil || !capped.Ceiling.Equal(old.Since.Add(MaxFor(Routine))) {
		t.Fatalf("an extend within the device's ceiling = %+v %v", capped, err)
	}
}

func TestATelegramStartWithALengthMayLastTwentyFourHours(t *testing.T) {
	for _, level := range []string{Quiet, Routine} {
		for _, length := range []time.Duration{13 * time.Hour, 24 * time.Hour} {
			r, extending, err := Begin(nil, phoneStart(level, length), t0)
			if err != nil || extending || !r.End().Equal(t0.Add(length)) || !r.Ceiling.Equal(r.Until) || r.By.Check != CheckTelegram || !r.Valid() {
				t.Fatalf("%s for %s = %+v %v", level, length, r, err)
			}
		}
	}
	r, _, err := Begin(nil, phoneStart(Routine, 24*time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}
	past := r
	past.Until, past.Ceiling = t0.Add(25*time.Hour), t0.Add(25*time.Hour)
	if past.Valid() {
		t.Fatal("a Telegram absence past 24 hours is valid")
	}
}

func TestATelegramExtendOfATelegramAbsence(t *testing.T) {
	plain, long := phoneStart(Routine, 0), phoneStart(Routine, 24*time.Hour)
	for _, tc := range []struct {
		name   string
		first  Start
		at     time.Duration
		second Start
		end    time.Duration
	}{
		{"a length moves the end to that long after the message", plain, 10 * time.Hour, phoneStart(Routine, 4*time.Hour), 14 * time.Hour},
		{"a length stops at 24 hours after the start", plain, 10 * time.Hour, long, 24 * time.Hour},
		{"a shorter length leaves the end", plain, 2 * time.Hour, phoneStart(Routine, 3*time.Hour), 12 * time.Hour},
		{"no length reaches 12 hours after the start", phoneStart(Routine, 3*time.Hour), 2 * time.Hour, plain, 12 * time.Hour},
		{"no length leaves a 24 hour end", long, time.Hour, plain, 24 * time.Hour},
		{"no length leaves a 24 hour end after 12 hours have passed", long, 15 * time.Hour, plain, 24 * time.Hour},
		{"lowering leaves a 24 hour end after 12 hours have passed", long, 15 * time.Hour, phoneStart(Quiet, 0), 24 * time.Hour},
		{"a length late in a 24 hour absence leaves the end", long, 23 * time.Hour, long, 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur, _, err := Begin(nil, tc.first, t0)
			if err != nil {
				t.Fatal(err)
			}
			now := t0.Add(tc.at)
			next, extending, err := Begin(&cur, tc.second, now)
			if err != nil || !extending || !next.End().Equal(t0.Add(tc.end)) || !next.Since.Equal(t0) || next.ID != cur.ID || next.Level != tc.second.Level || !next.TelegramAt.Equal(now) || !next.Valid() {
				t.Fatalf("extend = %+v %v, want the end at %s", next, err, t0.Add(tc.end))
			}
		})
	}
}

func TestATelegramLengthOnADeviceAbsenceStopsAtTheDeviceLimit(t *testing.T) {
	s := start(Routine, "project:example-app")
	s.For = 3 * time.Hour
	cur, _, err := Begin(nil, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	later := t0.Add(2 * time.Hour)
	next, extending, err := Begin(&cur, phoneStart(Routine, 24*time.Hour), later)
	if err != nil || !extending || !next.End().Equal(t0.Add(26*time.Hour)) || next.By != person || !next.Valid() {
		t.Fatalf("24h on a device absence = %+v %v", next, err)
	}
	s.For = 70 * time.Hour
	old, _, err := Begin(nil, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	capped, _, err := Begin(&old, phoneStart(Routine, 24*time.Hour), t0.Add(65*time.Hour))
	if err != nil || !capped.End().Equal(t0.Add(MaxFor(Routine))) || !capped.Valid() {
		t.Fatalf("24h near the device limit = %+v %v", capped, err)
	}
	if _, _, err := Begin(&old, s, t0.Add(65*time.Hour)); !errors.Is(err, ErrTooLong) {
		t.Fatalf("the same past the limit at the device = %v", err)
	}
}

func TestTheDefaultDigestsAndNoticesCoverATwentyFourHourAbsence(t *testing.T) {
	r, _, err := Begin(nil, phoneStart(Routine, 24*time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}
	for h := 1; h < 24; h++ {
		now := t0.Add(time.Duration(h) * time.Hour)
		if r.DigestDue(now) {
			r = NoteDigest(r, now)
		}
	}
	if r.Digest.Sent != 11 || r.Digest.Sent >= MaxDigests {
		t.Fatalf("digests in 24 hours = %d, want 11 of %d", r.Digest.Sent, MaxDigests)
	}
	if r.Digest.Every != DefaultDigest {
		t.Fatalf("cadence = %s", r.Digest.Every)
	}
}
