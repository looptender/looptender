package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
)

func TestAntigravityHoldReadsRecordsPublishedBetweenItsReads(t *testing.T) {
	d := Dir(t.TempDir())
	id := acpHoldID{acpFixtureTurn, "fictional conversation 01"}
	published := false
	read := func(name string) (acpHoldID, bool, error) {
		got, ok, err := d.readAntigravityACPRecord(name)
		if !published {
			published = true
			for _, record := range []string{antigravityACPReservedName, antigravityACPNeedsUserName} {
				if created, err := d.publishAntigravityACPRecord(record, id); err != nil || !created {
					t.Fatalf("publish %s: %t %v", record, created, err)
				}
			}
		}
		return got, ok, err
	}
	h, ok, err := readAntigravityHold(read)
	if err != nil || !ok || !h.NeedsUser || h.Adopted || h.SessionID != id.session || h.Turn != id.turn {
		t.Fatalf("a hold published between reads was read as %+v ok=%t err=%v", h, ok, err)
	}
}

func TestAntigravityObserveReadsATurnThatEndsBetweenItsRecords(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	turn, ok, err := w.a.dir.antigravityTurn()
	if err != nil || !ok {
		t.Fatalf("turn: %t %v", ok, err)
	}
	turnDir := w.a.dir.antigravityTurnDir(turn)
	aside := t.TempDir()
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	move(w.a.dir.path("exit"), filepath.Join(aside, "exit"))
	move(turnDir.path(antigravityACPReservedName), filepath.Join(aside, antigravityACPReservedName))
	move(turnDir.path(antigravityOutcomeName), filepath.Join(aside, antigravityOutcomeName))
	held, err := lock.AcquireNamed(string(w.a.dir), turnLock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { afterAntigravityOutcomeRead = nil })
	afterAntigravityOutcomeRead = func() {
		afterAntigravityOutcomeRead = nil
		move(filepath.Join(aside, antigravityACPReservedName), turnDir.path(antigravityACPReservedName))
		move(filepath.Join(aside, antigravityOutcomeName), turnDir.path(antigravityOutcomeName))
	}
	obs, err := w.rebuilt().Observe(context.Background())
	if err != nil || obs.State != decide.Active {
		t.Fatalf("a turn that ended between reads was read as %+v %v", obs, err)
	}
	move(filepath.Join(aside, "exit"), w.a.dir.path("exit"))
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if obs := w.observe(t); obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		t.Fatalf("after the turn ended: %+v", obs)
	}
}
