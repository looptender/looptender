package away

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

func extended(extras ...string) Start {
	s := start(Extended, "project:example-app")
	s.Extras, s.By.Check = extras, CheckPresence
	return s
}

func TestExtendedKeepsItsExtrasUntilTheyAreNamedAgainOrDropped(t *testing.T) {
	r := began(t, extended(ExtraPublish, ExtraAnswer, ExtraPublish))
	if !slices.Equal(r.Extras, []string{ExtraAnswer, ExtraPublish}) || !r.Valid() {
		t.Fatalf("started %+v", r)
	}
	kept, _, err := Begin(&r, extended(), t0.Add(time.Hour))
	if err != nil || !slices.Equal(kept.Extras, r.Extras) {
		t.Fatalf("extended again = %+v %v", kept, err)
	}
	named, _, err := Begin(&r, extended(ExtraDeploy), t0.Add(time.Hour))
	if err != nil || !slices.Equal(named.Extras, []string{ExtraDeploy}) {
		t.Fatalf("named again = %+v %v", named, err)
	}
	one, err := DropExtra(&r, ExtraAnswer, ByAgent, t0.Add(time.Hour))
	if err != nil || one.Level != Extended || !slices.Equal(one.Extras, []string{ExtraPublish}) || !one.Valid() || !slices.Equal(r.Extras, []string{ExtraAnswer, ExtraPublish}) {
		t.Fatalf("drop one = %+v %v, from %+v", one, err, r)
	}
	none, err := DropExtra(&one, ExtraPublish, ByAgent, t0.Add(time.Hour))
	if err != nil || none.Level != Routine || none.Extras != nil || !none.Valid() || none.ID != r.ID {
		t.Fatalf("drop the last = %+v %v", none, err)
	}
	if _, err := DropExtra(&r, ExtraDeploy, ByAgent, t0.Add(time.Hour)); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("drop one not held = %v", err)
	}
	if _, err := DropExtra(&r, ExtraAnswer, ByAgent, t0.Add(25*time.Hour)); !errors.Is(err, ErrNotAway) {
		t.Fatalf("drop after the end = %v", err)
	}
	low, err := Lower(&r, Routine, ByAgent, t0.Add(time.Hour))
	if err != nil || low.Extras != nil || !low.Valid() {
		t.Fatalf("lower = %+v %v", low, err)
	}
	ended, _ := Finish(r, EndPerson, t0.Add(time.Hour))
	if _, _, err := Begin(&ended, extended(), t0.Add(2*time.Hour)); !errors.Is(err, ErrNoExtra) {
		t.Fatalf("a new absence took the last one's extras: %v", err)
	}
}

func TestARecordWithExtrasItMayNotHaveIsInvalid(t *testing.T) {
	good := began(t, extended(ExtraAnswer, ExtraDeploy))
	for name, change := range map[string]func(*Record){
		"no presence check": func(r *Record) { r.By.Check = CheckSession },
		"no extras":         func(r *Record) { r.Extras = nil },
		"an unknown extra":  func(r *Record) { r.Extras = []string{"unleashed"} },
		"unsorted":          func(r *Record) { r.Extras = []string{ExtraDeploy, ExtraAnswer} },
		"twice":             func(r *Record) { r.Extras = []string{ExtraDeploy, ExtraDeploy} },
		"at routine":        func(r *Record) { r.Level = Routine },
	} {
		r := good
		change(&r)
		if r.Valid() || WakeLine(r, keyOf("example-app"), "example-loop", t0) != "" {
			t.Errorf("%s: a valid record or a wake line: %+v", name, r)
		}
	}
}

func TestDroppingAnExtraIsRecorded(t *testing.T) {
	s := start(Extended, "project:example-app")
	s.Extras, s.By.Check = []string{ExtraDeploy, ExtraPublish}, CheckPresence
	r := began(t, s)
	one, err := DropExtra(&r, ExtraDeploy, ByAgent, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	none, err := DropExtra(&one, ExtraPublish, ByPerson, t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []LevelChange{
		{At: t0.Add(time.Hour), From: Extended, To: Extended, By: ByAgent, FromExtras: []string{ExtraDeploy, ExtraPublish}, ToExtras: []string{ExtraPublish}},
		{At: t0.Add(2 * time.Hour), From: Extended, To: Routine, By: ByPerson, FromExtras: []string{ExtraPublish}},
	}
	if !one.Valid() || !none.Valid() || !reflect.DeepEqual(none.Changes, want) {
		t.Fatalf("changes = %+v", none.Changes)
	}
	bad := one
	bad.Extras = []string{ExtraDeploy, ExtraPublish}
	if bad.Valid() {
		t.Fatal("a record whose extras do not match its last change is valid")
	}
}
