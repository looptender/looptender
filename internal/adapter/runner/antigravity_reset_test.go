package runner

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func antigravityTestSaved(t *testing.T, w *antigravityWorld) string {
	t.Helper()
	session, err := w.a.dir.antigravitySession()
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func TestAntigravityResetStartsANewConversationOnTheNextSend(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	if had, err := w.rebuilt().ResetSession(); had || err != nil {
		t.Fatalf("reset before any turn: %v %v", had, err)
	}
	if _, err := os.Lstat(w.a.dir.path(antigravityResetName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a reset before any turn left a record: %v", err)
	}
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.State != decide.Idle || antigravityTestSaved(t, w) != antigravitySession {
		t.Fatalf("first turn: %+v", obs)
	}
	before := len(w.events(t))
	if had, err := w.rebuilt().ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	for i := 0; i < 3; i++ {
		if obs := w.observe(t); obs.State != decide.Idle || obs.SessionLost || antigravityTestSaved(t, w) != "" {
			t.Fatalf("a check after the reset restored the conversation or changed the turn: %+v", obs)
		}
	}
	if had, err := w.rebuilt().ResetSession(); had || err != nil {
		t.Fatalf("second reset: %v %v", had, err)
	}
	if len(w.events(t)) != before {
		t.Fatalf("the reset reached the agent: %v", w.events(t))
	}
	w.send(t, "fictional new start")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.State != decide.Idle || len(w.named(t, "new")) != 2 || len(w.named(t, "resume")) != 0 || antigravityTestSaved(t, w) != antigravitySession {
		t.Fatalf("the turn after the reset did not start a new conversation: %+v %v", obs, w.events(t))
	}
	w.send(t, "fictional follow-up")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.State != decide.Idle || len(w.named(t, "new")) != 2 || len(w.named(t, "resume")) != 1 {
		t.Fatalf("the new conversation was not resumed: %+v %v", obs, w.events(t))
	}
}

func TestAntigravityResetClearsALostConversation(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	w.observe(t)
	w.a.cfg.Env["KEEPGOING_AGY_MODE"] = "lost"
	w.send(t, "fictional follow-up")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); !obs.SessionLost {
		t.Fatalf("%+v", obs)
	}
	if had, err := w.rebuilt().ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	for i := 0; i < 2; i++ {
		if obs := w.observe(t); obs.SessionLost || !unknownError(obs) || antigravityTestSaved(t, w) != "" {
			t.Fatalf("after the reset: %+v", obs)
		}
	}
	w.a.cfg.Env["KEEPGOING_AGY_MODE"] = "ok"
	w.send(t, "fictional new start")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.State != decide.Idle || len(w.named(t, "new")) != 2 || len(w.named(t, "resume")) != 1 || len(w.named(t, "load")) != 1 {
		t.Fatalf("%+v %v", obs, w.events(t))
	}
}

func TestAntigravityResetRefusals(t *testing.T) {
	t.Run("running turn", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", true)
		w.send(t, "fictional task")
		w.await(t, "prompt", 1)
		if had, err := w.rebuilt().ResetSession(); had || !errors.Is(err, ErrTurnRunning) || antigravityTestSaved(t, w) != antigravitySession {
			t.Fatalf("%v %v", had, err)
		}
		if err := os.WriteFile(w.release, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waitFor(t, w.a.dir, Finished)
	})
	t.Run("a send in progress", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		sending, err := w.a.holdSend()
		if err != nil {
			t.Fatal(err)
		}
		defer sending.Release()
		if had, err := w.rebuilt().ResetSession(); had || !errors.Is(err, ErrTurnRunning) {
			t.Fatalf("%v %v", had, err)
		}
	})
	t.Run("unconfirmed turn", func(t *testing.T) {
		w := newAntigravityWorld(t, "ok", false)
		turn, err := randomStopID()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(string(w.a.dir.antigravityTurnDir(turn)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := w.a.dir.saveAntigravityTurn(turn); err != nil {
			t.Fatal(err)
		}
		if had, err := w.rebuilt().ResetSession(); had || !errors.Is(err, ErrAntigravityResetUnconfirmed) {
			t.Fatalf("%v %v", had, err)
		}
	})
	t.Run("permission interruption not yet recorded by the loop", func(t *testing.T) {
		w := newAntigravityWorld(t, "permission", false)
		w.send(t, "fictional task")
		waitFor(t, w.a.dir, Finished)
		if obs := w.observe(t); !obs.DeferredInteraction {
			t.Fatalf("%+v", obs)
		}
		if had, err := w.rebuilt().ResetSession(); had || !errors.Is(err, ErrAntigravityResetHeld) || antigravityTestSaved(t, w) != antigravitySession {
			t.Fatalf("%v %v", had, err)
		}
		if err := w.rebuilt().AdoptInteraction(context.Background()); err != nil {
			t.Fatal(err)
		}
		if had, err := w.rebuilt().ResetSession(); !had || err != nil || antigravityTestSaved(t, w) != "" {
			t.Fatalf("after adoption: %v %v", had, err)
		}
	})
	t.Run("another ACP profile", func(t *testing.T) {
		for _, profile := range []string{"example-unknown-profile"} {
			w := newAntigravityWorld(t, "ok", false)
			w.a.cfg.Profile = profile
			var unsupported adapter.ErrUnsupported
			if had, err := w.rebuilt().ResetSession(); had || !errors.As(err, &unsupported) {
				t.Fatalf("%s: %v %v", profile, had, err)
			}
		}
	})
}

func antigravityTestResetIsUnfinished(t *testing.T, w *antigravityWorld) {
	t.Helper()
	obs, err := w.rebuilt().Observe(context.Background())
	if !errors.Is(err, errAntigravityResetIncomplete) || !strings.Contains(err.Error(), "run looptender session reset again") || strings.Contains(err.Error(), "inspect the private target directory") || obs.State != decide.Unknown {
		t.Fatalf("observe beside an unfinished reset: %+v %v", obs, err)
	}
	if err := w.rebuilt().Send(context.Background(), "must not be sent", adapter.ModeAuto); !errors.Is(err, errAntigravityResetIncomplete) {
		t.Fatalf("send beside an unfinished reset: %v", err)
	}
	if len(w.named(t, "prompt")) != 1 {
		t.Fatalf("a prompt was sent beside an unfinished reset: %v", w.events(t))
	}
}

func TestAntigravityResetInterruptedBeforeRemovalSaysToRunItAgain(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	w.observe(t)
	turn, ok, err := w.a.dir.antigravityTurn()
	if err != nil || !ok {
		t.Fatal(err)
	}
	if err := w.a.dir.saveAntigravityReset(turn); err != nil {
		t.Fatal(err)
	}
	antigravityTestResetIsUnfinished(t, w)
	if had, err := w.rebuilt().ResetSession(); !had || err != nil || antigravityTestSaved(t, w) != "" {
		t.Fatalf("the retry did not report the conversation it removed: %v %v", had, err)
	}
	if obs := w.observe(t); obs.State != decide.Idle {
		t.Fatalf("%+v", obs)
	}
}

func TestAntigravityResetRemovesAConversationSavedWithoutATurn(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	if err := w.a.dir.rememberAntigravitySession(antigravitySession); err != nil {
		t.Fatal(err)
	}
	if had, err := w.rebuilt().ResetSession(); !had || err != nil || antigravityTestSaved(t, w) != "" {
		t.Fatalf("%v %v", had, err)
	}
	if _, err := os.Lstat(w.a.dir.path(antigravityResetName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a reset with no turn left a record: %v", err)
	}
}

func TestAntigravityResetWithoutATurnThatCannotRemoveTheConversationClaimsNoRecord(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	if err := w.a.dir.rememberAntigravitySession(antigravitySession); err != nil {
		t.Fatal(err)
	}
	removeAntigravitySession = func(string) error { return errors.New("fictional") }
	t.Cleanup(func() { removeAntigravitySession = os.Remove })
	had, err := w.rebuilt().ResetSession()
	if had || err == nil || strings.Contains(err.Error(), "is recorded") || !strings.Contains(err.Error(), "nothing was changed; run session reset again") {
		t.Fatalf("%v %v", had, err)
	}
	if _, err := os.Lstat(w.a.dir.path(antigravityResetName)); !errors.Is(err, os.ErrNotExist) || antigravityTestSaved(t, w) != antigravitySession {
		t.Fatalf("the failed reset changed something: %v", err)
	}
	removeAntigravitySession = os.Remove
	if had, err := w.rebuilt().ResetSession(); !had || err != nil || antigravityTestSaved(t, w) != "" {
		t.Fatalf("running it again: %v %v", had, err)
	}
}

func TestAntigravityResetThatCannotRemoveTheConversationFailsClosed(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	w.send(t, "fictional task")
	waitFor(t, w.a.dir, Finished)
	w.observe(t)
	removeAntigravitySession = func(string) error { return errors.New("fictional") }
	t.Cleanup(func() { removeAntigravitySession = os.Remove })
	if _, err := w.rebuilt().ResetSession(); err == nil || !strings.Contains(err.Error(), "the reset is recorded") {
		t.Fatalf("an incomplete reset: %v", err)
	}
	antigravityTestResetIsUnfinished(t, w)
	removeAntigravitySession = os.Remove
	if had, err := w.rebuilt().ResetSession(); !had || err != nil || antigravityTestSaved(t, w) != "" {
		t.Fatalf("finishing the reset: %v %v", had, err)
	}
	if had, err := w.rebuilt().ResetSession(); had || err != nil {
		t.Fatalf("a reset with nothing left to remove: %v %v", had, err)
	}
	w.send(t, "fictional new start")
	waitFor(t, w.a.dir, Finished)
	if obs := w.observe(t); obs.State != decide.Idle || len(w.named(t, "new")) != 2 || len(w.named(t, "prompt")) != 2 {
		t.Fatalf("%+v %v", obs, w.events(t))
	}
}
