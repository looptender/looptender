package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLaneNoticesRoundTripAndDamageIsNotAbsence(t *testing.T) {
	dir := t.TempDir()
	if f, err := LoadLaneNotices(dir); f != nil || err != nil {
		t.Fatalf("%+v %v", f, err)
	}
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	in := &LaneNotices{Lanes: map[string]LaneNotice{"thr_example_lane": {Restore: LaneNoticesOn, From: "thr_example_left", To: "thr_example_new", Candidate: "c", Working: true, At: at}},
		Ahead: &LanesAhead{From: "thr_example_left", To: "thr_example_new", Candidate: "c", At: at}, Finished: []string{"thr_example_done"}, Carried: []ChildMove{{From: "thr_example_first", To: "thr_example_left", Candidate: "c", At: at, Listed: true, Remaining: []string{"thr_example_late"}}}, Loud: 2, LoudAt: at}
	if err := SaveLaneNotices(dir, in); err != nil {
		t.Fatal(err)
	}
	if out, err := LoadLaneNotices(dir); err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("%+v %v", out, err)
	}
	for name, raw := range map[string]string{
		"cut short":                     `{`,
		"an unknown field":              `{"version":1,"example":true}`,
		"another version":               `{"version":2}`,
		"another setting":               `{"version":1,"lanes":{"thr_a":{"restore":"off","from":"thr_b","to":"thr_c","at":"2030-01-01T12:00:00Z"}}}`,
		"an unusable lane":              `{"version":1,"lanes":{"--all":{"restore":"auto","from":"thr_b","to":"thr_c","at":"2030-01-01T12:00:00Z"}}}`,
		"a move to itself":              `{"version":1,"ahead":{"from":"thr_b","to":"thr_b","candidate":"c","at":"2030-01-01T12:00:00Z"}}`,
		"text as a lane":                `{"version":1,"finished":["private example text"]}`,
		"a carried move with no source": `{"version":1,"carried":[{"from":"","to":"thr_c","candidate":"c","at":"2030-01-01T12:00:00Z","listed":true}]}`,
		"a count undated":               `{"version":1,"loud":1}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, LaneNoticesName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if f, err := LoadLaneNotices(dir); f != nil || err == nil {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
}
