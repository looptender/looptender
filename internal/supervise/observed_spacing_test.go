package supervise

import (
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestIdleSpacingSpacesAnObservedSessionsWakesWithNoRepository(t *testing.T) {
	every5 := []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55, 60}
	for _, c := range []struct {
		name     string
		spacing  *config.IdleSpacing
		maxSends int64
		minutes  int
		want     []int
		held     bool
	}{
		{"no key: woken at every check", nil, 0, 60, every5, false},
		{"first 10m, max 50m, no repository: spaced", observedSpacing(10, 50), 0, 220, []int{0, 10, 30, 70, 120, 170, 220}, false},
		{"another first and max, no repository: spaced by them", observedSpacing(15, 30), 0, 105, []int{0, 15, 45, 75, 105}, false},
		{"a send limit ends it: held for a person", observedSpacing(10, 50), 3, 120, []int{0, 10, 30}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Prompt = "Fictional wake text."
			w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
				Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly}}
			w.cfg.Loop.Progress.IdleSpacing = c.spacing
			w.cfg.Loop.Limits.MaxSends = c.maxSends
			p := w.primary(decide.Observation{State: decide.Idle})
			var got []int
			held := false
			for m := 0; m <= c.minutes; m += 5 {
				before := len(p.sent)
				res := runTick(t, w, t0.Add(time.Duration(m)*time.Minute))
				if len(p.sent) > before {
					got = append(got, m)
				}
				held = held || res.Action == string(decide.AwaitUser)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("woken at minutes %v, want %v", got, c.want)
			}
			if held != c.held {
				t.Fatalf("held for a person: %v, want %v", held, c.held)
			}
		})
	}
}

func observedSpacing(first, max int) *config.IdleSpacing {
	return &config.IdleSpacing{First: config.Duration{Duration: time.Duration(first) * time.Minute}, Max: config.Duration{Duration: time.Duration(max) * time.Minute}}
}

func TestTheSessionpipeReaderGivesIdleSpacingNoTurnFact(t *testing.T) {
	var a adapter.Adapter = sessionpipe.New(config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl"}, t.TempDir())
	if _, counts := a.(interface{ LastTurn() (string, bool) }); counts {
		t.Fatal("the sessionpipe reader now records turns, so a wake's own turn may start the spacing over; check what setup's review says about it")
	}
}
