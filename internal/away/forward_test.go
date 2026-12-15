package away

import (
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
