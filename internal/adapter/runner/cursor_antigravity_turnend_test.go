package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
)

var (
	_ adapter.TurnEndReader = (*Cursor)(nil)
	_ adapter.TurnEndReader = (*Antigravity)(nil)
)

func TestCursorLastTurnEndedAt(t *testing.T) {
	ended := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	started := ended.Add(-2 * time.Minute)
	runJSON := `{"pid":1,"stopKey":"k","startedAt":"` + started.Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`
	failedOut := cursorInit + "\n" + `{"type":"result","subtype":"error","is_error":true,"session_id":"` + cursorSession + `"}` + "\n"

	writeTurn := func(t *testing.T, dir, run, exit, out string, mod time.Time) {
		t.Helper()
		if run != "" {
			if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(run), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if out != "" {
			if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(out), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if exit != "" {
			p := filepath.Join(dir, "exit")
			if err := os.WriteFile(p, []byte(exit), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, mod, mod); err != nil {
				t.Fatal(err)
			}
		}
	}

	cases := []struct {
		name      string
		setup     func(t *testing.T, dir string) func()
		wantState decide.State
		wantOK    bool
	}{
		{
			name:      "before first turn",
			setup:     func(t *testing.T, dir string) func() { return func() {} },
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "while a turn is running",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, runJSON, "", "", time.Time{})
				held, err := lock.AcquireNamed(dir, turnLock)
				if err != nil {
					t.Fatal(err)
				}
				return func() { _ = held.Release() }
			},
			wantState: decide.Active,
			wantOK:    false,
		},
		{
			name: "after a finished turn",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, runJSON, "0\n", cursorSuccess, ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    true,
		},
		{
			name: "after a failed finished turn",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, runJSON, "1\n", failedOut, ended)
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    true,
		},
		{
			name: "after a crashed turn",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, runJSON, "", "", time.Time{})
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    false,
		},
		{
			name: "zero startedAt in run metadata",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, `{"pid":1,"stopKey":"k","argv0":"absent","liveness":"lock"}`, "0\n", cursorSuccess, ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "abandoned run metadata",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, `{"pid":1,"stopKey":"k","startedAt":"`+started.Format(time.RFC3339)+`","argv0":"absent","liveness":"lock","abandoned":true}`, "0\n", cursorSuccess, ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "unreadable exit code",
			setup: func(t *testing.T, dir string) func() {
				writeTurn(t, dir, runJSON, "not-a-code\n", cursorSuccess, ended)
				return func() {}
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cleanup := tc.setup(t, dir)
			defer cleanup()

			c := NewCursor(config.Cursor{CLI: "absent"}, dir)
			if at, ok := c.LastTurnEndedAt(); ok || !at.IsZero() {
				t.Fatalf("before Observe: got (%v, %v), want zero/false", at, ok)
			}
			obs, err := c.Observe(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantState != "" && obs.State != tc.wantState {
				t.Fatalf("state %s, want %s", obs.State, tc.wantState)
			}
			at, ok := c.LastTurnEndedAt()
			if ok != tc.wantOK {
				t.Fatalf("LastTurnEndedAt ok=%v (at=%v), want %v", ok, at, tc.wantOK)
			}
			if tc.wantOK && !at.Equal(ended) {
				t.Fatalf("LastTurnEndedAt=%v, want %v", at, ended)
			}
			if !tc.wantOK && !at.IsZero() {
				t.Fatalf("LastTurnEndedAt=%v, want zero", at)
			}
		})
	}

	t.Run("retained across Send and cleared on next Observe while running", func(t *testing.T) {
		ctx := context.Background()
		c, _, release := cursorFixture(t, cursorSuccess, "0", true)
		if err := os.MkdirAll(string(c.dir), 0o700); err != nil {
			t.Fatal(err)
		}
		writeTurn(t, string(c.dir), runJSON, "0\n", cursorSuccess, ended)

		obs, err := c.Observe(ctx)
		if err != nil || obs.State != decide.Idle {
			t.Fatalf("observe finished: %+v %v", obs, err)
		}
		if at, ok := c.LastTurnEndedAt(); !ok || !at.Equal(ended) {
			t.Fatalf("after finished Observe: got (%v, %v), want %v", at, ok, ended)
		}

		if err := c.Send(ctx, "Continue.", adapter.ModeAuto); err != nil {
			t.Fatalf("send: %v", err)
		}
		if at, ok := c.LastTurnEndedAt(); !ok || !at.Equal(ended) {
			t.Fatalf("immediately after Send: got (%v, %v), want retained %v", at, ok, ended)
		}

		obs, err = c.Observe(ctx)
		if err != nil || obs.State != decide.Active {
			t.Fatalf("observe running: %+v %v", obs, err)
		}
		if at, ok := c.LastTurnEndedAt(); ok || !at.IsZero() {
			t.Fatalf("while running: got (%v, %v), want zero/false", at, ok)
		}

		if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			obs, err = c.Observe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if obs.State == decide.Idle {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if obs.State != decide.Idle {
			t.Fatalf("second turn did not finish: %+v", obs)
		}
		if at, ok := c.LastTurnEndedAt(); !ok || at.IsZero() {
			t.Fatalf("after second turn finished: got (%v, %v), want non-zero/true", at, ok)
		}
	})

	t.Run("fresh cursor after restart reads persisted record via Observe", func(t *testing.T) {
		dir := t.TempDir()
		writeTurn(t, dir, runJSON, "0\n", cursorSuccess, ended)

		first := NewCursor(config.Cursor{CLI: "absent"}, dir)
		if _, err := first.Observe(t.Context()); err != nil {
			t.Fatal(err)
		}

		restarted := NewCursor(config.Cursor{CLI: "absent"}, dir)
		if at, ok := restarted.LastTurnEndedAt(); ok || !at.IsZero() {
			t.Fatalf("before Observe after restart: got (%v, %v), want zero/false", at, ok)
		}
		if _, err := restarted.Observe(t.Context()); err != nil {
			t.Fatal(err)
		}
		if at, ok := restarted.LastTurnEndedAt(); !ok || !at.Equal(ended) {
			t.Fatalf("after Observe on restart: got (%v, %v), want %v", at, ok, ended)
		}
	})
}

func TestAntigravityLastTurnEndedAt(t *testing.T) {
	ended := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	started := ended.Add(-2 * time.Minute)
	turnID := strings.Repeat("a", 64)
	stopKey := strings.Repeat("b", 64)
	sessionID := "fictional-acp-session-1"
	runJSON := `{"pid":1,"stopKey":"` + stopKey + `","startedAt":"` + started.Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`

	writeFile := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeExit := func(t *testing.T, dir, exit string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, "exit")
		writeFile(t, p, exit)
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	writeStartedTurn := func(t *testing.T, dir, run string) string {
		t.Helper()
		turnDir := filepath.Join(dir, antigravityTurnsDir, turnID)
		writeFile(t, filepath.Join(dir, antigravityTurnName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
		writeFile(t, filepath.Join(turnDir, antigravityStartedName), `{"version":1,"turn":"`+turnID+`","stopKey":"`+stopKey+`"}`+"\n")
		if run != "" {
			writeFile(t, filepath.Join(dir, "run.json"), run)
		}
		return turnDir
	}

	writeFinishedSuccess := func(t *testing.T, dir, run, exit string, mod time.Time) {
		t.Helper()
		turnDir := writeStartedTurn(t, dir, run)
		writeFile(t, filepath.Join(turnDir, antigravityACPReservedName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`"}`+"\n")
		writeFile(t, filepath.Join(turnDir, antigravityOutcomeName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`","returned":true,"needsUser":false,"failed":false}`+"\n")
		if exit != "" {
			writeExit(t, dir, exit, mod)
		}
	}

	cases := []struct {
		name         string
		setup        func(t *testing.T, dir string) func()
		wantState    decide.State
		wantDeferred bool
		wantOK       bool
	}{
		{
			name:      "before first turn",
			setup:     func(t *testing.T, dir string) func() { return func() {} },
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "while a turn is running",
			setup: func(t *testing.T, dir string) func() {
				writeStartedTurn(t, dir, runJSON)
				held, err := lock.AcquireNamed(dir, turnLock)
				if err != nil {
					t.Fatal(err)
				}
				return func() { _ = held.Release() }
			},
			wantState: decide.Active,
			wantOK:    false,
		},
		{
			name: "while a turn is starting",
			setup: func(t *testing.T, dir string) func() {
				turnDir := filepath.Join(dir, antigravityTurnsDir, turnID)
				writeFile(t, filepath.Join(dir, antigravityTurnName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
				writeFile(t, filepath.Join(turnDir, antigravityPendingName), `{"version":1,"turn":"`+turnID+`","stopKey":"`+stopKey+`"}`+"\n")
				held, err := lock.AcquireNamed(dir, antigravitySendLock)
				if err != nil {
					t.Fatal(err)
				}
				return func() { _ = held.Release() }
			},
			wantState: decide.Active,
			wantOK:    false,
		},
		{
			name: "after a finished turn",
			setup: func(t *testing.T, dir string) func() {
				writeFinishedSuccess(t, dir, runJSON, "0\n", ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    true,
		},
		{
			name: "after a failed finished turn",
			setup: func(t *testing.T, dir string) func() {
				turnDir := writeStartedTurn(t, dir, runJSON)
				writeFile(t, filepath.Join(turnDir, antigravityOutcomeName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`","returned":false,"needsUser":false,"failed":true}`+"\n")
				writeExit(t, dir, "1\n", ended)
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    true,
		},
		{
			name: "after a waiting deferred interaction turn",
			setup: func(t *testing.T, dir string) func() {
				turnDir := writeStartedTurn(t, dir, runJSON)
				writeFile(t, filepath.Join(turnDir, antigravityACPReservedName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`"}`+"\n")
				writeFile(t, filepath.Join(turnDir, antigravityACPNeedsUserName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`"}`+"\n")
				writeFile(t, filepath.Join(turnDir, antigravityOutcomeName), `{"version":1,"turn":"`+turnID+`","sessionId":"`+sessionID+`","returned":false,"needsUser":true,"failed":false}`+"\n")
				writeExit(t, dir, "0\n", ended)
				return func() {}
			},
			wantState:    decide.Error,
			wantDeferred: true,
			wantOK:       false,
		},
		{
			name: "after a crashed turn",
			setup: func(t *testing.T, dir string) func() {
				writeStartedTurn(t, dir, runJSON)
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    false,
		},
		{
			name: "after a no-worker turn",
			setup: func(t *testing.T, dir string) func() {
				turnDir := filepath.Join(dir, antigravityTurnsDir, turnID)
				writeFile(t, filepath.Join(dir, antigravityTurnName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
				writeFile(t, filepath.Join(turnDir, antigravityNotStartedName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
				writeFile(t, filepath.Join(dir, "run.json"), runJSON)
				writeExit(t, dir, "0\n", ended)
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    false,
		},
		{
			name: "after a cleared unconfirmed turn",
			setup: func(t *testing.T, dir string) func() {
				turnDir := filepath.Join(dir, antigravityTurnsDir, turnID)
				writeFile(t, filepath.Join(dir, antigravityTurnName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
				writeFile(t, filepath.Join(turnDir, antigravityClearedName), `{"version":1,"turn":"`+turnID+`"}`+"\n")
				writeFile(t, filepath.Join(dir, "run.json"), runJSON)
				writeExit(t, dir, "0\n", ended)
				return func() {}
			},
			wantState: decide.Error,
			wantOK:    false,
		},
		{
			name: "zero startedAt in run metadata",
			setup: func(t *testing.T, dir string) func() {
				writeFinishedSuccess(t, dir, `{"pid":1,"stopKey":"`+stopKey+`","argv0":"absent","liveness":"lock"}`, "0\n", ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "abandoned run metadata",
			setup: func(t *testing.T, dir string) func() {
				writeFinishedSuccess(t, dir, `{"pid":1,"stopKey":"`+stopKey+`","startedAt":"`+started.Format(time.RFC3339)+`","argv0":"absent","liveness":"lock","abandoned":true}`, "0\n", ended)
				return func() {}
			},
			wantState: decide.Idle,
			wantOK:    false,
		},
		{
			name: "unreadable exit code",
			setup: func(t *testing.T, dir string) func() {
				writeFinishedSuccess(t, dir, runJSON, "not-a-code\n", ended)
				return func() {}
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cleanup := tc.setup(t, dir)
			defer cleanup()

			a := NewAntigravity(AntigravityConfig{}, dir)
			if at, ok := a.LastTurnEndedAt(); ok || !at.IsZero() {
				t.Fatalf("before Observe: got (%v, %v), want zero/false", at, ok)
			}
			obs, err := a.Observe(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantState != "" && obs.State != tc.wantState {
				t.Fatalf("state %s, want %s", obs.State, tc.wantState)
			}
			if obs.DeferredInteraction != tc.wantDeferred {
				t.Fatalf("DeferredInteraction=%v, want %v", obs.DeferredInteraction, tc.wantDeferred)
			}
			at, ok := a.LastTurnEndedAt()
			if ok != tc.wantOK {
				t.Fatalf("LastTurnEndedAt ok=%v (at=%v), want %v", ok, at, tc.wantOK)
			}
			if tc.wantOK && !at.Equal(ended) {
				t.Fatalf("LastTurnEndedAt=%v, want %v", at, ended)
			}
			if !tc.wantOK && !at.IsZero() {
				t.Fatalf("LastTurnEndedAt=%v, want zero", at)
			}
		})
	}

	t.Run("retained across Send and cleared on next Observe while running", func(t *testing.T) {
		ctx := context.Background()
		w := newAntigravityWorld(t, "ok", true)
		a := w.a

		if err := a.Send(ctx, "First turn.", adapter.ModeAuto); err != nil {
			t.Fatalf("first send: %v", err)
		}
		obs, err := a.Observe(ctx)
		if err != nil || obs.State != decide.Active {
			t.Fatalf("observe first running: %+v %v", obs, err)
		}
		if at, ok := a.LastTurnEndedAt(); ok || !at.IsZero() {
			t.Fatalf("while first running: got (%v, %v), want zero/false", at, ok)
		}

		if err := os.WriteFile(w.release, []byte("go"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			obs, err = a.Observe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if obs.State == decide.Idle {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if obs.State != decide.Idle {
			t.Fatalf("first turn did not finish: %+v", obs)
		}
		firstEnded, ok := a.LastTurnEndedAt()
		if !ok || firstEnded.IsZero() {
			t.Fatalf("after first finished: got (%v, %v), want non-zero/true", firstEnded, ok)
		}

		if err := os.Remove(w.release); err != nil {
			t.Fatal(err)
		}
		if err := a.Send(ctx, "Second turn.", adapter.ModeAuto); err != nil {
			t.Fatalf("second send: %v", err)
		}
		if at, ok := a.LastTurnEndedAt(); !ok || !at.Equal(firstEnded) {
			t.Fatalf("immediately after second Send: got (%v, %v), want retained %v", at, ok, firstEnded)
		}

		obs, err = a.Observe(ctx)
		if err != nil || obs.State != decide.Active {
			t.Fatalf("observe second running: %+v %v", obs, err)
		}
		if at, ok := a.LastTurnEndedAt(); ok || !at.IsZero() {
			t.Fatalf("while second running: got (%v, %v), want zero/false", at, ok)
		}

		if err := os.WriteFile(w.release, []byte("go"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline = time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			obs, err = a.Observe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if obs.State == decide.Idle {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if obs.State != decide.Idle {
			t.Fatalf("second turn did not finish: %+v", obs)
		}
		if at, ok := a.LastTurnEndedAt(); !ok || at.IsZero() {
			t.Fatalf("after second finished: got (%v, %v), want non-zero/true", at, ok)
		}
	})

	t.Run("fresh antigravity after restart reads persisted record via Observe", func(t *testing.T) {
		dir := t.TempDir()
		writeFinishedSuccess(t, dir, runJSON, "0\n", ended)

		first := NewAntigravity(AntigravityConfig{}, dir)
		if _, err := first.Observe(t.Context()); err != nil {
			t.Fatal(err)
		}

		restarted := NewAntigravity(AntigravityConfig{}, dir)
		if at, ok := restarted.LastTurnEndedAt(); ok || !at.IsZero() {
			t.Fatalf("before Observe after restart: got (%v, %v), want zero/false", at, ok)
		}
		if _, err := restarted.Observe(t.Context()); err != nil {
			t.Fatal(err)
		}
		if at, ok := restarted.LastTurnEndedAt(); !ok || !at.Equal(ended) {
			t.Fatalf("after Observe on restart: got (%v, %v), want %v", at, ok, ended)
		}
	})
}
