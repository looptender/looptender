package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func laneTurnFixture(t *testing.T, name, content string) *World {
	t.Helper()
	w := laneLoop(t, 2)
	if err := os.WriteFile(filepath.Join(w.world, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Thread(primaryThread).StartTurn()
	w.requestLane("docs")
	w.Advance(time.Minute)
	return w
}

func TestHarnessWaitsForALaneTheCheckStarted(t *testing.T) {
	t.Parallel()
	w := laneTurnFixture(t, "turn.lasts", "2s")
	s := w.Tick()
	w.Check(s, "the check starts the lane once", all(exit(s, 0), check(w.laneTurns("docs") == 1, "docs ran %d turns", w.laneTurns("docs"))))
}

func TestHarnessStillReportsALaneStandInEndedEarly(t *testing.T) {
	t.Parallel()
	w := laneTurnFixture(t, "turn.killed", "")
	r := w.Must("tick", "-c", w.Config, "--now", w.stamp())
	if got := w.environmentTrouble(r.Stderr); !strings.Contains(got, "ended on their own") {
		t.Fatalf("a lane's stand-in ended early and the harness reported %q", got)
	}
	if n := w.laneTurns("docs"); n != 1 {
		t.Fatalf("SETUP FAILURE: docs ran %d turns", n)
	}
}

func TestHarnessBoundsItsWaitForALane(t *testing.T) {
	t.Parallel()
	w := laneTurnFixture(t, "turn.lasts", "3s")
	w.Must("tick", "-c", w.Config, "--now", w.stamp())
	if err := w.turnsEnd(50 * time.Millisecond); err == nil || !strings.Contains(err.Error(), "native-lanes/docs/") {
		t.Fatalf("a lane still running after the limit: %v", err)
	}
	if trouble := w.environmentTrouble(""); trouble != "" {
		t.Fatalf("the lane ended on its own: %s", trouble)
	}
}

func TestHarnessRemovesNoFolderBeforeItsLaneEnds(t *testing.T) {
	t.Parallel()
	for name, finish := range map[string]func(*testing.T, *World){
		"when a scenario ends":                func(*testing.T, *World) {},
		"when a scenario stops in the middle": func(t *testing.T, _ *World) { t.SkipNow() },
	} {
		var root string
		t.Run(name, func(t *testing.T) {
			w := laneTurnFixture(t, "turn.writes", "1s")
			root = w.Root
			w.Must("tick", "-c", w.Config, "--now", w.stamp())
			finish(t, w)
		})
		if fileExists(root) {
			t.Errorf("%s: the scenario's folder is still there", name)
		}
	}
}
