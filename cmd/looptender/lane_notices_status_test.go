package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestStatusNamesLanesStillSilent(t *testing.T) {
	dir := t.TempDir()
	text := func() string {
		var b bytes.Buffer
		printLaneNotices(&b, describeLaneNotices(dir))
		return b.String()
	}
	if got := text(); got != "" {
		t.Fatal(got)
	}
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := state.SaveLaneNotices(dir, &state.LaneNotices{Lanes: map[string]state.LaneNotice{"thr_example_lane": {Restore: "auto", From: "thr_example_left", To: "thr_example_new", At: at}}, Carried: []state.ChildMove{{From: "thr_example_first", To: "thr_example_left", Candidate: "c", At: at, Listed: true, Remaining: []string{"thr_example_late", "thr_example_later"}}}, Finished: []string{"thr_example_done"}, Loud: 2, LoudAt: at}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"not yet confirmed on again for 1 lane(s)", "bb thread update thr_example_lane --parent-notifications auto", "at least 2 lane(s) from an earlier, unfinished move", "1 lane(s) finished or stopped while being moved", "2 lane(s) of the last move were moved with their notifications on"} {
		if got := text(); !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, state.LaneNoticesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := text(); !strings.Contains(got, "cannot be read") || !strings.Contains(got, "--parent-notifications auto") {
		t.Fatal(got)
	}
}
