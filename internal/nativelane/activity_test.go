package nativelane

import (
	"testing"
	"time"
)

func TestLastActivity(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := t0.Add(time.Duration(h) * time.Hour); return &v }
	for name, c := range map[string]struct {
		lanes    []Lane
		want     time.Time
		finished bool
	}{
		"no lanes":               {nil, time.Time{}, false},
		"running lane":           {[]Lane{{SpawnedAt: t0, State: Running}}, t0, false},
		"settled lane":           {[]Lane{{SpawnedAt: t0, State: Settled, SettledAt: at(2)}}, *at(2), true},
		"clean exit, no handoff": {[]Lane{{SpawnedAt: t0, State: NoHandoff, SettledAt: at(1)}}, *at(1), true},
		"errored lane":           {[]Lane{{SpawnedAt: t0, State: Errored, SettledAt: at(3)}}, t0, false},
		"newer spawn wins": {[]Lane{
			{SpawnedAt: t0, State: Settled, SettledAt: at(1)},
			{SpawnedAt: *at(4), State: Running},
		}, *at(4), false},
	} {
		t.Run(name, func(t *testing.T) {
			got, finished := LastActivity(File{Lanes: c.lanes})
			if !got.Equal(c.want) || finished != c.finished {
				t.Fatalf("got %v %t, want %v %t", got, finished, c.want, c.finished)
			}
		})
	}
}
