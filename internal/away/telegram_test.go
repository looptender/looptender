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

func TestATelegramStartEndsWithinTwelveHoursOfItsStart(t *testing.T) {
	r, _, err := Begin(nil, phoneStart(Routine, 0), t0)
	if err != nil || !r.Ceiling.Equal(t0.Add(TelegramMax)) || r.By.Check != CheckTelegram || !r.Valid() {
		t.Fatalf("start = %+v %v", r, err)
	}
	if _, _, err := Begin(nil, phoneStart(Routine, 13*time.Hour), t0); !errors.Is(err, ErrTooLong) {
		t.Fatalf("13h from Telegram = %v", err)
	}
	for _, level := range []string{Extended, Unleashed} {
		if _, _, err := Begin(nil, phoneStart(level, time.Hour), t0); err == nil {
			t.Fatalf("%s from Telegram started", level)
		}
	}
	later := t0.Add(10 * time.Hour)
	next, extending, err := Begin(&r, phoneStart(Routine, 0), later)
	if err != nil || !extending || !next.Ceiling.Equal(t0.Add(TelegramMax)) || !next.Since.Equal(t0) {
		t.Fatalf("extend from Telegram = %+v %v", next, err)
	}
	if _, _, err := Begin(&r, phoneStart(Routine, 4*time.Hour), later); !errors.Is(err, ErrTooLong) {
		t.Fatalf("an extend past the start's 12 hours = %v", err)
	}
	device, _, err := Begin(&r, start(Routine, "project:example-app"), later)
	if err != nil || device.By.Check != CheckSession || !device.Ceiling.Equal(later.Add(DefaultCeiling)) || !device.TelegramAt.Equal(t0) || !r.TelegramAt.Equal(t0) || !next.TelegramAt.Equal(later) {
		t.Fatalf("an extend at the device = %+v %v", device, err)
	}
	stretched := r
	stretched.Ceiling = t0.Add(20 * time.Hour)
	if stretched.Valid() {
		t.Fatal("a Telegram absence past 12 hours is valid")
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
	if _, _, err := Begin(&r, phoneStart(Routine, 13*time.Hour), later); !errors.Is(err, ErrTooLong) {
		t.Fatalf("13h extend from Telegram = %v", err)
	}
	near := r
	near.Until, near.Ceiling = t0.Add(3*time.Hour), t0.Add(3*time.Hour)
	moved, _, err := Begin(&near, phoneStart(Quiet, 0), later)
	if err != nil || !moved.Ceiling.Equal(later.Add(TelegramMax)) || !moved.Until.IsZero() || moved.Level != Quiet || moved.By != person || !moved.Valid() {
		t.Fatalf("an extend from Telegram of a device absence = %+v %v", moved, err)
	}
	old := r
	old.Since, old.Until, old.Ceiling = t0.Add(-65*time.Hour), t0.Add(3*time.Hour), t0.Add(3*time.Hour)
	capped, _, err := Begin(&old, phoneStart(Routine, 0), t0)
	if err != nil || !capped.Ceiling.Equal(old.Since.Add(MaxFor(Routine))) {
		t.Fatalf("an extend within the device's ceiling = %+v %v", capped, err)
	}
}
