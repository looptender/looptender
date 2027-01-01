package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
)

func holdAntigravitySend(t *testing.T, d Dir) *lock.Lock {
	t.Helper()
	held, err := lock.AcquireNamed(string(d), antigravitySendLock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
	return held
}

func reserveAntigravityTurn(t *testing.T, d Dir) string {
	t.Helper()
	turn, err := randomStopID()
	if err != nil {
		t.Fatal(err)
	}
	key, err := randomStopID()
	if err != nil {
		t.Fatal(err)
	}
	turnDir := d.antigravityTurnDir(turn)
	if err := os.MkdirAll(string(turnDir), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, turnDir.path(antigravityPendingName), `{"version":1,"turn":"`+turn+`","stopKey":"`+key+`"}`)
	if err := d.saveAntigravityTurn(turn); err != nil {
		t.Fatal(err)
	}
	return turn
}

func setStartedAside(t *testing.T, d Dir) (restore func()) {
	t.Helper()
	turn, ok, err := d.antigravityTurn()
	if err != nil || !ok {
		t.Fatalf("turn: %t %v", ok, err)
	}
	from := d.antigravityTurnDir(turn).path(antigravityStartedName)
	to := filepath.Join(t.TempDir(), antigravityStartedName)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Rename(to, from); err != nil {
			t.Fatal(err)
		}
	}
}

func starting(t *testing.T, w *antigravityWorld) {
	t.Helper()
	obs, err := w.rebuilt().Observe(context.Background())
	if err != nil || obs.State != decide.Active || obs.ErrorClass != decide.ErrNone || obs.DeferredInteraction || obs.AwaitingInput {
		t.Fatalf("a check during a send read %+v %v", obs, err)
	}
}

func TestAntigravityCheckDuringSendSeesAStartingTurn(t *testing.T) {
	ctx := context.Background()
	t.Run("before the worker is spawned", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.send(t, "fictional first task")
		waitFor(t, w.a.dir, Finished)
		held := holdAntigravitySend(t, w.a.dir)
		turn := reserveAntigravityTurn(t, w.a.dir)
		starting(t, w)
		if err := w.rebuilt().Send(ctx, "must not be sent", adapter.ModeAuto); !errors.Is(err, errAntigravitySending) {
			t.Fatalf("a second send during a send: %v", err)
		}
		if _, err := w.rebuilt().ClearUnconfirmed(ctx); !errors.Is(err, errAntigravitySending) {
			t.Fatalf("clearing during a send: %v", err)
		}
		if _, err := os.Lstat(w.a.dir.antigravityTurnDir(turn).path(antigravityClearedName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a send in progress was cleared: %v", err)
		}
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		if _, err := w.rebuilt().Observe(ctx); !errors.Is(err, errAntigravityUnconfirmed) {
			t.Fatalf("a send that ended without confirming its worker: %v", err)
		}
		if len(w.named(t, "prompt")) != 1 {
			t.Fatalf("a refused send reached the agent: %v", w.events(t))
		}
	})
	t.Run("while the send holds the turn lock", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.send(t, "fictional first task")
		waitFor(t, w.a.dir, Finished)
		holdAntigravitySend(t, w.a.dir)
		reserveAntigravityTurn(t, w.a.dir)
		setup, err := lock.AcquireNamed(string(w.a.dir), turnLock)
		if err != nil {
			t.Fatal(err)
		}
		defer setup.Release()
		starting(t, w)
	})
	t.Run("first send, before any run record", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		holdAntigravitySend(t, w.a.dir)
		reserveAntigravityTurn(t, w.a.dir)
		starting(t, w)
	})
	t.Run("worker running and returned before it is confirmed", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", true)
		w.send(t, "fictional task")
		w.await(t, "prompt", 1)
		held := holdAntigravitySend(t, w.a.dir)
		restore := setStartedAside(t, w.a.dir)
		starting(t, w)
		if err := os.WriteFile(w.release, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waitFor(t, w.a.dir, Finished)
		starting(t, w)
		restore()
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		if obs := w.observe(t); obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
			t.Fatalf("after the send confirmed its worker: %+v", obs)
		}
	})
	t.Run("worker saved human-input evidence before it is confirmed", func(t *testing.T) {
		w := newAntigravityWorld(t, "permission", false)
		w.send(t, "fictional task needing a tool")
		waitFor(t, w.a.dir, Finished)
		held := holdAntigravitySend(t, w.a.dir)
		restore := setStartedAside(t, w.a.dir)
		starting(t, w)
		restore()
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		if obs := w.observe(t); !obs.DeferredInteraction {
			t.Fatalf("after the send confirmed its worker: %+v", obs)
		}
	})
}

func TestAntigravityCheckReadsASendThatEndsDuringIt(t *testing.T) {
	ctx := context.Background()
	t.Run("between the start records and the send lock", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.send(t, "fictional task")
		waitFor(t, w.a.dir, Finished)
		held := holdAntigravitySend(t, w.a.dir)
		restore := setStartedAside(t, w.a.dir)
		t.Cleanup(func() { beforeAntigravitySendProbe = nil })
		beforeAntigravitySendProbe = func() {
			beforeAntigravitySendProbe = nil
			restore()
			if err := held.Release(); err != nil {
				t.Fatal(err)
			}
		}
		obs, err := w.rebuilt().Observe(ctx)
		if err != nil || obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
			t.Fatalf("a send that confirmed its worker during the check read %+v %v", obs, err)
		}
	})
	sendDuringStatus := func(t *testing.T, w *antigravityWorld) {
		t.Helper()
		t.Cleanup(func() { afterAntigravityStatusRead = nil })
		afterAntigravityStatusRead = func() {
			afterAntigravityStatusRead = nil
			w.send(t, "fictional task sent during the check")
		}
		obs, err := w.rebuilt().Observe(ctx)
		if err != nil || (obs.State != decide.Active && obs.State != decide.Idle) || obs.ErrorClass != decide.ErrNone {
			t.Fatalf("a send that completed during the check read %+v %v", obs, err)
		}
		waitFor(t, w.a.dir, Finished)
		if obs := w.observe(t); obs.State != decide.Idle {
			t.Fatalf("after the send: %+v", obs)
		}
	}
	t.Run("between the status and the turn pointer", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		w.send(t, "fictional first task")
		waitFor(t, w.a.dir, Finished)
		sendDuringStatus(t, w)
		if len(w.named(t, "prompt")) != 2 {
			t.Fatalf("%v", w.events(t))
		}
	})
	t.Run("first send, between the status and the turn pointer", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		sendDuringStatus(t, w)
		if len(w.named(t, "prompt")) != 1 {
			t.Fatalf("%v", w.events(t))
		}
	})
}
