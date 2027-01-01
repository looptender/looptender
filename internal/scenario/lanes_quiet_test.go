package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

type noticeChange struct {
	Child string `json:"child"`
	Value string `json:"value"`
}

func TestScenarioLanesMoveQuietlyOutAndBack(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	setupIncident(w, incident{fallback: true, switchBack: true, events: incidentEvents})
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(w.world, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("notifications", "")
	w.Advance(5 * time.Minute)
	startLanes(w)
	w.Advance(5 * time.Minute)
	reset := hitLimit(w)
	w.Advance(time.Minute)
	s := w.Tick()
	handoffChecked(w, s, true)
	converged(w, s)
	quiet := func(label string, perLane int) {
		t.Helper()
		var changes []noticeChange
		readLines(t, filepath.Join(w.world, "notices.jsonl"), &changes)
		last, count := map[string]string{}, map[string]int{}
		for _, c := range changes {
			if count[c.Child]%2 == 0 && c.Value != "off" || count[c.Child]%2 == 1 && c.Value != "auto" {
				w.Failf(s, "%s: %s was set to %s as change %d", label, c.Child, c.Value, count[c.Child]+1)
			}
			last[c.Child] = c.Value
			count[c.Child]++
		}
		for _, id := range lanes {
			if last[id] != "auto" || count[id] != perLane {
				w.Failf(s, "%s: %s ended on %q after %d changes", label, id, last[id], count[id])
			}
		}
	}
	quiet("out", 2)

	w.At(reset.Add(10 * time.Minute))
	w.Thread(primaryThread).FinishTurn()
	w.Thread(successor).FinishTurn()
	s = w.Tick()
	w.Check(s, "lanes in error are told first", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: successor, Mode: "auto"})))
	w.Thread(successor).FinishTurn()
	w.Advance(time.Minute)
	put("kill.update", "1")
	s = w.killedTick("killed after the first lane was silenced")
	record, err := os.ReadFile(filepath.Join(w.runtimeDir(), state.LaneNoticesName))
	w.Check(s, "the lane is on record", all(nothingSent(s), check(err == nil && strings.Contains(string(record), `"restore":"auto"`), "%s %v", record, err)))
	w.Control("pause")
	w.Advance(time.Minute)
	s = w.Tick()
	after, err := state.LoadLaneNotices(w.runtimeDir())
	w.Check(s, "a paused loop puts the setting back and moves nothing", all(nothingSent(s), check(len(s.Moves) == 0, "moved %v", s.Moves),
		check(err == nil && after != nil && len(after.Lanes) == 0, "%+v %v", after, err)))
	w.Control("resume")
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "the return, with lanes still working", all(
		action(s, "switch_back"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}), targetIs(s, "primary", primaryThread),
		childrenOf(w, primaryThread, lanes...), childrenOf(w, successor), noSendsToLanes(w),
	))
	for _, id := range lanes {
		if b, _ := os.ReadFile(filepath.Join(w.world, id+".notices")); string(b) != "auto" {
			w.Failf(s, "%s ended on %q", id, b)
		}
	}
}
