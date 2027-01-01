package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func genericACPTestTurn(t *testing.T, targetDir, root, mode, log, prompt string) (*Antigravity, decide.Observation) {
	t.Helper()
	a := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": mode,
		"KEEPGOING_TEST_RESULT":      log,
	})
	if err := a.Send(context.Background(), prompt, adapter.ModeAuto); err != nil {
		t.Fatalf("Send %q: %v", prompt, err)
	}
	return a, waitGenericACPSettled(t, a)
}

func genericACPTestMethods(t *testing.T, log string) map[string]int {
	t.Helper()
	seen := map[string]int{}
	for _, e := range readGenericACPLog(t, log) {
		if method, ok := e["method"].(string); ok {
			seen[method]++
		}
	}
	return seen
}

func TestGenericACPResetStartsANewSessionOnTheNextSend(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	fresh := newGenericACPTestRunner(t, targetDir, root, nil)
	if had, err := fresh.ResetSession(); had || err != nil {
		t.Fatalf("reset before any turn: %v %v", had, err)
	}
	a, obs := genericACPTestTurn(t, targetDir, root, "ok", filepath.Join(root, "turn1.jsonl"), "fictional task")
	saved, err := a.dir.antigravitySession()
	if obs.State != decide.Idle || err != nil || saved == "" {
		t.Fatalf("first turn: %+v %q %v", obs, saved, err)
	}
	if had, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	for i := 0; i < 3; i++ {
		after := newGenericACPTestRunner(t, targetDir, root, nil)
		obs, err := after.Observe(context.Background())
		saved, savedErr := after.dir.antigravitySession()
		if err != nil || obs.State != decide.Idle || obs.SessionLost || savedErr != nil || saved != "" {
			t.Fatalf("a check after the reset restored the session or changed the turn: %+v %v %q %v", obs, err, saved, savedErr)
		}
	}
	if had, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession(); had || err != nil {
		t.Fatalf("second reset: %v %v", had, err)
	}
	log2 := filepath.Join(root, "turn2.jsonl")
	if _, obs := genericACPTestTurn(t, targetDir, root, "ok", log2, "fictional new start"); obs.State != decide.Idle {
		t.Fatalf("turn after the reset: %+v", obs)
	}
	if seen := genericACPTestMethods(t, log2); seen["session/new"] != 1 || seen["session/resume"] != 0 || seen["session/load"] != 0 {
		t.Fatalf("the turn after the reset did not start a new session: %v", seen)
	}
	log3 := filepath.Join(root, "turn3.jsonl")
	if _, obs := genericACPTestTurn(t, targetDir, root, "ok", log3, "fictional follow-up"); obs.State != decide.Idle {
		t.Fatalf("follow-up: %+v", obs)
	}
	if seen := genericACPTestMethods(t, log3); seen["session/new"] != 0 || seen["session/resume"] != 1 {
		t.Fatalf("the new session was not resumed: %v", seen)
	}
}

func TestGenericACPResetClearsALostSession(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	if _, obs := genericACPTestTurn(t, targetDir, root, "ok", filepath.Join(root, "turn1.jsonl"), "fictional task"); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	if _, obs := genericACPTestTurn(t, targetDir, root, "session-not-found", filepath.Join(root, "turn2.jsonl"), "fictional follow-up"); !obs.SessionLost {
		t.Fatalf("lost turn: %+v", obs)
	}
	if had, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	for i := 0; i < 2; i++ {
		obs, err := newGenericACPTestRunner(t, targetDir, root, nil).Observe(context.Background())
		if err != nil || obs.SessionLost || obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
			t.Fatalf("after the reset: %+v %v", obs, err)
		}
	}
	log3 := filepath.Join(root, "turn3.jsonl")
	if _, obs := genericACPTestTurn(t, targetDir, root, "ok", log3, "fictional new start"); obs.State != decide.Idle {
		t.Fatalf("turn after the reset: %+v", obs)
	}
	if seen := genericACPTestMethods(t, log3); seen["session/new"] != 1 || seen["session/resume"] != 0 || seen["session/load"] != 0 {
		t.Fatalf("the turn after the reset did not start a new session: %v", seen)
	}
}

func TestGenericACPResetRefusesAnUnrecordedPermissionInterruption(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	a, obs := genericACPTestTurn(t, targetDir, root, "permission", filepath.Join(root, "turn1.jsonl"), "fictional task")
	if !obs.DeferredInteraction {
		t.Fatalf("%+v", obs)
	}
	before, err := a.dir.antigravitySession()
	if err != nil || before == "" {
		t.Fatalf("saved session: %q %v", before, err)
	}
	restarted := newGenericACPTestRunner(t, targetDir, root, nil)
	if had, err := restarted.ResetSession(); had || !errors.Is(err, ErrAntigravityResetHeld) {
		t.Fatalf("%v %v", had, err)
	}
	if saved, err := restarted.dir.antigravitySession(); err != nil || saved != before {
		t.Fatalf("a refused reset changed the saved session: %q %v", saved, err)
	}
	if err := restarted.AdoptInteraction(context.Background()); err != nil {
		t.Fatal(err)
	}
	if had, err := restarted.ResetSession(); !had || err != nil {
		t.Fatalf("after adoption: %v %v", had, err)
	}
}

func TestGenericACPResetRefusals(t *testing.T) {
	t.Run("running turn", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "target")
		a := newGenericACPTestRunner(t, targetDir, root, map[string]string{"KEEPGOING_GENERIC_ACP_MODE": "stall-open"})
		if err := a.Send(context.Background(), "fictional task", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		if had, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession(); had || !errors.Is(err, ErrTurnRunning) {
			t.Fatalf("%v %v", had, err)
		}
		deadline := time.Now().Add(40 * time.Second)
		for {
			obs, err := a.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if obs.State != decide.Active {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the stalled turn did not end")
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	t.Run("unconfirmed start", func(t *testing.T) {
		a := newGenericACPTestRunner(t, filepath.Join(t.TempDir(), "target"), t.TempDir(), nil)
		if err := os.MkdirAll(string(a.dir), 0o700); err != nil {
			t.Fatal(err)
		}
		turn, err := randomStopID()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(string(a.dir.antigravityTurnDir(turn)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := a.dir.saveAntigravityTurn(turn); err != nil {
			t.Fatal(err)
		}
		if had, err := a.ResetSession(); had || !errors.Is(err, ErrAntigravityResetUnconfirmed) {
			t.Fatalf("%v %v", had, err)
		}
	})
	t.Run("incomplete reset", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "target")
		if _, obs := genericACPTestTurn(t, targetDir, root, "ok", filepath.Join(root, "turn1.jsonl"), "fictional task"); obs.State != decide.Idle {
			t.Fatalf("first turn: %+v", obs)
		}
		removeAntigravitySession = func(string) error { return errors.New("fictional") }
		t.Cleanup(func() { removeAntigravitySession = os.Remove })
		_, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession()
		if err == nil || !strings.HasPrefix(err.Error(), "acp: ") || strings.Contains(err.Error(), "antigravity") {
			t.Fatalf("an incomplete reset: %v", err)
		}
		after := newGenericACPTestRunner(t, targetDir, root, nil)
		if _, err := after.Observe(context.Background()); !errors.Is(err, errAntigravityResetIncomplete) {
			t.Fatalf("observe beside an unfinished reset: %v", err)
		}
		if err := after.Send(context.Background(), "must not be sent", adapter.ModeAuto); !errors.Is(err, errAntigravityResetIncomplete) {
			t.Fatalf("send beside an unfinished reset: %v", err)
		}
		removeAntigravitySession = os.Remove
		if had, err := newGenericACPTestRunner(t, targetDir, root, nil).ResetSession(); !had || err != nil {
			t.Fatalf("finishing the reset: %v %v", had, err)
		}
		if saved, err := after.dir.antigravitySession(); err != nil || saved != "" {
			t.Fatalf("after finishing: %q %v", saved, err)
		}
	})
}
