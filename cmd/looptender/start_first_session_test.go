package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestStartRefusesAHeadlessLoopsFirstSessionOutsideAPersonsTerminal(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := newSetupFixture(t)
			args := append(f.args(), "--agent", agent)
			if code, _, errOut := f.run(t, args, ""); code != exitOK {
				t.Fatalf("init: %d %s", code, errOut)
			}
			path := filepath.Join(f.destination, config.FileName)
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))

			old := startFirstSessionByPerson
			t.Cleanup(func() { startFirstSessionByPerson = old })
			startFirstSessionByPerson = func() bool { return false }

			var out, errs bytes.Buffer
			code := startCommand(env{context.Background(), &out, &errs}, []string{"--background", "--json", "-c", path}, nil)
			if code != exitFailed || !strings.Contains(errs.String(), "only a person may do") {
				t.Fatalf("want refusal, got %d %s", code, errs.String())
			}
			var j startJSON
			if json.Unmarshal(out.Bytes(), &j) != nil || j.Reason != "first_session_needs_person" {
				t.Fatalf("json: %s", out.String())
			}
			after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			if !bytes.Equal(before, after) {
				t.Fatal("a refused start changed the control record")
			}

			if err := runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", state.Primary)).SaveSession("00000000-0000-4000-8000-000000000001"); err != nil {
				t.Fatal(err)
			}
			if p := startFirstSessionProblem(cfg, path); p != "" {
				t.Fatalf("a loop with a session is refused: %s", p)
			}
		})
	}
}

func TestStartFirstSessionCheckLeavesOtherLoopsAlone(t *testing.T) {
	old := startFirstSessionByPerson
	t.Cleanup(func() { startFirstSessionByPerson = old })
	startFirstSessionByPerson = func() bool { return false }
	dir := t.TempDir()
	for _, adapter := range []string{"bb", "process", "antigravity", config.SessionpipeAdapter, config.CustomAdapter} {
		cfg := &config.Config{}
		cfg.Loop.Name = "example-loop"
		cfg.Loop.StateDir = dir
		cfg.Loop.Agent.Adapter = adapter
		if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
			t.Errorf("%s: %s", adapter, p)
		}
	}
	cfg := &config.Config{}
	cfg.Loop.Name = "example-loop"
	cfg.Loop.StateDir = dir
	cfg.Loop.Agent.Adapter = "cursor"
	if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p == "" {
		t.Error("cursor: want the first-session refusal")
	}
	startFirstSessionByPerson = func() bool { return true }
	if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
		t.Errorf("a person is refused: %s", p)
	}
}
