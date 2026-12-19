package runner

import (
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

var _ adapter.TurnEndReader = (*Headless)(nil)

func TestHeadlessLastTurnEndedAt(t *testing.T) {
	ended := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	started := ended.Add(-2 * time.Minute)
	runJSON := `{"pid":1,"stopKey":"k","startedAt":"` + started.Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`

	builders := map[string]struct {
		build     func(dir string) *Headless
		okOut     string
		failedOut string
	}{
		"claude": {
			build:     func(dir string) *Headless { return NewClaude(config.Claude{CLI: "absent"}, dir) },
			okOut:     `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"completed","session_id":"00000000-0000-4000-8000-000000000001"}`,
			failedOut: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"}`,
		},
		"codex": {
			build:     func(dir string) *Headless { return NewCodex(config.Codex{CLI: "absent"}, dir) },
			okOut:     `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000aa"}` + "\n" + `{"type":"turn.completed"}`,
			failedOut: `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000aa"}` + "\n" + `{"type":"turn.failed","error":{"code":"example"}}`,
		},
		"custom": {
			build: func(dir string) *Headless {
				c := config.Custom{
					Name: "example-agent",
					Definition: config.Definition{
						Finished: config.Match{ExitCodes: []int{0}, Field: "status", Equals: []string{"ok"}},
					},
				}
				c.Definition.Output.Format, c.Definition.Output.MaxBytes = "json", 1<<10
				spec, set := specFromDefinition(c)
				return &Headless{dir: Dir(dir), spec: spec, set: set}
			},
			okOut:     `{"status":"ok"}`,
			failedOut: `{"status":"failed"}`,
		},
	}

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

	for name, b := range builders {
		t.Run(name, func(t *testing.T) {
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
						writeTurn(t, dir, runJSON, "0\n", b.okOut, ended)
						return func() {}
					},
					wantState: decide.Idle,
					wantOK:    true,
				},
				{
					name: "after a failed finished turn",
					setup: func(t *testing.T, dir string) func() {
						writeTurn(t, dir, runJSON, "1\n", b.failedOut, ended)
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
						writeTurn(t, dir, `{"pid":1,"stopKey":"k","argv0":"absent","liveness":"lock"}`, "0\n", b.okOut, ended)
						return func() {}
					},
					wantState: decide.Idle,
					wantOK:    false,
				},
				{
					name: "abandoned run metadata",
					setup: func(t *testing.T, dir string) func() {
						writeTurn(t, dir, `{"pid":1,"stopKey":"k","startedAt":"`+started.Format(time.RFC3339)+`","argv0":"absent","liveness":"lock","abandoned":true}`, "0\n", b.okOut, ended)
						return func() {}
					},
					wantState: decide.Idle,
					wantOK:    false,
				},
				{
					name: "unreadable exit code",
					setup: func(t *testing.T, dir string) func() {
						writeTurn(t, dir, runJSON, "not-a-code\n", b.okOut, ended)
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

					h := b.build(dir)
					if at, ok := h.LastTurnEndedAt(); ok || !at.IsZero() {
						t.Fatalf("before Observe: got (%v, %v), want zero/false", at, ok)
					}
					obs, err := h.Observe(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if tc.wantState != "" && obs.State != tc.wantState {
						t.Fatalf("state %s, want %s", obs.State, tc.wantState)
					}
					at, ok := h.LastTurnEndedAt()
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

			t.Run("output over limit", func(t *testing.T) {
				dir := t.TempDir()
				h := b.build(dir)
				if h.spec.MaxOutput <= 0 {
					t.Skip("no output limit")
				}
				over := strings.Repeat("x", int(h.spec.MaxOutput)+1)
				writeTurn(t, dir, runJSON, "0\n", over, ended)
				obs, err := h.Observe(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if obs.State != decide.Error {
					t.Fatalf("state %s, want error", obs.State)
				}
				if at, ok := h.LastTurnEndedAt(); ok || !at.IsZero() {
					t.Fatalf("output over limit: got (%v, %v), want zero/false", at, ok)
				}
			})

			t.Run("cleared when next turn starts running", func(t *testing.T) {
				dir := t.TempDir()
				writeTurn(t, dir, runJSON, "0\n", b.okOut, ended)
				h := b.build(dir)
				if _, err := h.Observe(t.Context()); err != nil {
					t.Fatal(err)
				}
				if at, ok := h.LastTurnEndedAt(); !ok || !at.Equal(ended) {
					t.Fatalf("after finished: got (%v, %v), want %v", at, ok, ended)
				}
				held, err := lock.AcquireNamed(dir, turnLock)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
				obs, err := h.Observe(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if obs.State != decide.Active {
					t.Fatalf("state %s, want active", obs.State)
				}
				if at, ok := h.LastTurnEndedAt(); ok || !at.IsZero() {
					t.Fatalf("while running: got (%v, %v), want zero/false", at, ok)
				}
			})

			t.Run("fresh headless after restart reads persisted record via Observe", func(t *testing.T) {
				dir := t.TempDir()
				writeTurn(t, dir, runJSON, "0\n", b.okOut, ended)

				first := b.build(dir)
				if _, err := first.Observe(t.Context()); err != nil {
					t.Fatal(err)
				}

				restarted := b.build(dir)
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
		})
	}
}
