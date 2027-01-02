//go:build unix

package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func TestStudioAwayEndReviewEndsOnlyTheAwayStateItShowed(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	if conf := s.run(t, studioAwayStart); conf.Result.Outcome != "done" {
		t.Fatalf("start = %+v", conf.Result)
	}
	first, err := away.Load(s.awayDir)
	if err != nil || first == nil || !first.Active() {
		t.Fatalf("record = %+v %v", first, err)
	}
	code, old, raw := s.post(t, "prepare", s.form, `{"action":"end"}`)
	if code != http.StatusOK || old.Preview == nil {
		t.Fatalf("prepare end = %d %s", code, raw)
	}
	awayNow = func() time.Time { return awayT0.Add(time.Minute) }
	if conf := s.run(t, `{"action":"end"}`); conf.Result.Outcome != "done" {
		t.Fatalf("end = %+v", conf.Result)
	}
	if conf := s.run(t, studioAwayStart); conf.Result.Outcome != "done" {
		t.Fatalf("second start = %+v", conf.Result)
	}
	second, err := away.Load(s.awayDir)
	if err != nil || second == nil || !second.Active() || second.ID == first.ID {
		t.Fatalf("second record = %+v %v", second, err)
	}
	code, conf, raw := s.post(t, "confirm", old.Preview.Form, `{"action":"end"}`)
	if code != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("a review of the first away state = %d %s", code, raw)
	}
	if r, _ := away.Load(s.awayDir); r == nil || !r.Active() || r.ID != second.ID {
		t.Fatalf("the second away state was ended by a review of the first: %+v", r)
	}
	if conf := s.run(t, `{"action":"end"}`); conf.Result.Outcome != "done" {
		t.Fatalf("a fresh review = %+v", conf.Result)
	}
}
