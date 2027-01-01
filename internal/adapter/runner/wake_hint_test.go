package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/wakehint"
)

func waitForWakeHint(t *testing.T, stateDir string) wakehint.File {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	path := filepath.Join(stateDir, wakehint.FileName)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			f, err := wakehint.Load(stateDir)
			if err == nil && f.Pending {
				return f
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	f, err := wakehint.Load(stateDir)
	t.Fatalf("wake-hint.json did not become pending in %s: file=%+v err=%v", stateDir, f, err)
	return wakehint.File{}
}

func TestWakeHintHeadlessClaudeAndCodexEmitAfterExit(t *testing.T) {
	patientStart(t)

	cases := []struct {
		name      string
		marker    string
		build     func(t *testing.T, workdir, targetDir string) *Headless
		secretStr string
	}{
		{
			name:   "claude",
			marker: "control.json",
			build: func(t *testing.T, workdir, targetDir string) *Headless {
				out := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000ab","result":"secret-claude-output"}`
				return NewClaude(config.Claude{CLI: helperCLI(t, out, 0, 0), Workdir: workdir}, targetDir)
			},
			secretStr: "secret-claude-output",
		},
		{
			name:   "codex",
			marker: "state.json",
			build: func(t *testing.T, workdir, targetDir string) *Headless {
				out := "{\"type\":\"thread.started\",\"thread_id\":\"00000000-0000-4000-8000-0000000000cd\"}\n{\"type\":\"turn.completed\"}\n"
				return NewCodex(config.Codex{CLI: helperCLI(t, out, 0, 0), Workdir: workdir}, targetDir)
			},
			secretStr: "secret-codex-prompt",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "loop-state")
			workdir := filepath.Join(root, "work")
			targetDir := filepath.Join(stateDir, "targets", "primary")
			if err := os.MkdirAll(stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(workdir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stateDir, tc.marker), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			h := tc.build(t, workdir, targetDir)
			if err := h.Send(context.Background(), "prompt-"+tc.secretStr, adapter.ModeAuto); err != nil {
				t.Fatalf("send: %v", err)
			}
			waitFor(t, h.dir, Finished)

			if _, err := os.Stat(filepath.Join(targetDir, "exit")); err != nil {
				t.Fatalf("exit file missing: %v", err)
			}
			f := waitForWakeHint(t, stateDir)
			if !f.Pending {
				t.Fatalf("pending = false, want true")
			}
			if f.LastSource != wakehint.SourceHeadlessExit {
				t.Fatalf("lastSource = %q, want %q", f.LastSource, wakehint.SourceHeadlessExit)
			}

			wantID := headlessExitEventID(targetDir, "")
			if !strings.HasPrefix(wantID, "headless-exit:") {
				t.Fatalf("event id = %q, want headless-exit: prefix", wantID)
			}
			if !slices.Contains(f.SeenEventIDs, wantID) {
				t.Fatalf("seenEventIds = %v, want to contain %q", f.SeenEventIDs, wantID)
			}
			if again := headlessExitEventID(targetDir, ""); again != wantID {
				t.Fatalf("event id not deterministic: %q != %q", again, wantID)
			}

			raw, err := os.ReadFile(filepath.Join(stateDir, wakehint.FileName))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), tc.secretStr) || strings.Contains(string(raw), targetDir) {
				t.Fatalf("wake-hint.json leaked payload or path: %s", string(raw))
			}

			obs, err := h.Observe(context.Background())
			if err != nil || obs.State != decide.Idle {
				t.Fatalf("observe = (%+v, %v), want idle", obs, err)
			}
		})
	}
}

func waitForRunnerExit(t *testing.T, d Dir) {
	t.Helper()
	rec, err := d.record()
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); alive(rec.PID); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the runner of the turn in %s did not end", d)
		}
	}
}

func TestWakeHintSkipsNonLoopDir(t *testing.T) {
	patientStart(t)

	for _, rel := range []string{"target", filepath.Join("targets", "primary")} {
		t.Run(rel, func(t *testing.T) {
			root := t.TempDir()
			targetDir := filepath.Join(root, rel)
			out := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000ef","result":"ok"}`
			h := NewClaude(config.Claude{CLI: helperCLI(t, out, 0, 0), Workdir: root}, targetDir)
			if err := h.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
				t.Fatalf("send: %v", err)
			}
			waitFor(t, h.dir, Finished)
			waitForRunnerExit(t, h.dir)
			if _, err := os.Stat(filepath.Join(root, wakehint.FileName)); !os.IsNotExist(err) {
				t.Fatalf("unexpected wake-hint.json in non-loop root %s", root)
			}
		})
	}
}

func TestWakeHintCorruptSidecarDoesNotBreakTurn(t *testing.T) {
	patientStart(t)
	root := t.TempDir()
	stateDir := filepath.Join(root, "loop-state")
	targetDir := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "control.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, wakehint.FileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000f1","result":"ok"}`
	h := NewClaude(config.Claude{CLI: helperCLI(t, out, 0, 0), Workdir: root}, targetDir)
	if err := h.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitFor(t, h.dir, Finished)
	waitForRunnerExit(t, h.dir)

	st, err := h.dir.Status()
	if err != nil || st.Phase != Finished || st.ExitCode != 0 {
		t.Fatalf("status = (%+v, %v), want finished exit 0", st, err)
	}
	obs, err := h.Observe(context.Background())
	if err != nil || obs.State != decide.Idle {
		t.Fatalf("observe = (%+v, %v), want idle", obs, err)
	}
}

func TestWakeHintACPTurnEmitsAfterExit(t *testing.T) {
	for _, mode := range []string{"ok", "prompt-error"} {
		t.Run(mode, func(t *testing.T) {
			w := newAntigravityWorld(t, mode, false)
			stateDir := filepath.Join(t.TempDir(), "loop-state")
			target := filepath.Join(stateDir, "targets", "primary")
			if err := os.MkdirAll(stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stateDir, "control.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := w.a.cfg
			cfg.Env["KEEPGOING_AGY_TARGET"] = target
			w.a = NewAntigravity(cfg, target)
			w.send(t, "secret-fictional-task")
			waitFor(t, w.a.dir, Finished)
			f := waitForWakeHint(t, stateDir)
			if f.LastSource != wakehint.SourceHeadlessExit || len(f.SeenEventIDs) != 1 || !strings.HasPrefix(f.SeenEventIDs[0], "headless-exit:") {
				t.Fatalf("hint %+v", f)
			}
			raw, err := os.ReadFile(filepath.Join(stateDir, wakehint.FileName))
			if err != nil || strings.Contains(string(raw), "secret-fictional-task") || strings.Contains(string(raw), target) {
				t.Fatalf("hint leaked the prompt or a path: %s %v", raw, err)
			}
		})
	}
}
