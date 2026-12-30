package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLaneIdleCountsOnlyAnUnbrokenRun(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2030, 3, 4, 9, m, 0, 0, time.UTC) }
	prev := &LaneIdle{Version: LaneIdleVersion, Identity: "example-a", Since: at(0), CheckedAt: at(40)}
	check := LaneIdleCheck{Identity: "example-a", Now: at(45), StaleAfter: 12 * time.Minute, LaneChange: at(0)}
	for _, tc := range []struct {
		name  string
		prev  *LaneIdle
		mut   func(*LaneIdleCheck)
		since time.Time
	}{
		{"first check", nil, func(*LaneIdleCheck) {}, at(45)},
		{"the run goes on", prev, func(*LaneIdleCheck) {}, at(0)},
		{"at the longest gap", prev, func(c *LaneIdleCheck) { c.Now = at(52) }, at(0)},
		{"a longer gap", prev, func(c *LaneIdleCheck) { c.Now = at(53) }, at(53)},
		{"another target or session", prev, func(c *LaneIdleCheck) { c.Identity = "example-b" }, at(45)},
		{"the clock went back", prev, func(c *LaneIdleCheck) { c.Now = at(39) }, at(39)},
		{"a Looptender lane started or finished since", prev, func(c *LaneIdleCheck) { c.LaneChange = at(1) }, at(45)},
		{"a lane working", prev, func(c *LaneIdleCheck) { c.Working = 1 }, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check
			tc.mut(&c)
			next := tc.prev.After(c)
			if tc.since.IsZero() {
				if next != nil {
					t.Fatalf("kept %+v", next)
				}
				return
			}
			if next == nil || !next.Since.Equal(tc.since) || !next.CheckedAt.Equal(c.Now) || next.Identity != c.Identity || next.NoneFor() != c.Now.Sub(tc.since) {
				t.Fatalf("%+v, want since %v", next, tc.since)
			}
		})
	}
}

func TestLaneIdleRecord(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadLaneIdle(dir); r != nil || err != nil || r.NoneFor() != 0 {
		t.Fatalf("missing: %+v %v", r, err)
	}
	now := time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)
	want := LaneIdle{Version: LaneIdleVersion, Identity: "example-a", Since: now, CheckedAt: now.Add(time.Hour)}
	if err := SaveLaneIdle(dir, &want); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadLaneIdle(dir); err != nil || r == nil || *r != want {
		t.Fatalf("%+v %v", r, err)
	}
	for range 2 {
		if err := SaveLaneIdle(dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, LaneIdleName)); !os.IsNotExist(err) {
		t.Fatalf("not removed: %v", err)
	}
	for _, body := range []string{"", "{", "{}", `{"version":2,"identity":"example-a","since":"2030-03-04T09:00:00Z","checkedAt":"2030-03-04T09:00:00Z"}`,
		`{"version":1,"since":"2030-03-04T09:00:00Z","checkedAt":"2030-03-04T09:00:00Z"}`,
		`{"version":1,"identity":"example-a","since":"2030-03-04T09:00:00Z","checkedAt":"2030-03-04T08:00:00Z"}`} {
		if err := os.WriteFile(filepath.Join(dir, LaneIdleName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := LoadLaneIdle(dir); r != nil || err != ErrLaneIdle {
			t.Fatalf("%q: %+v %v", body, r, err)
		}
	}
}
