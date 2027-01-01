package testsessionpipe

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testexec"
)

const StandInHarness = "codex"

const standInPackage = "github.com/looptender/looptender/internal/testsessionpipe/standin"

type Received struct {
	Thread string   `json:"thread"`
	Prompt string   `json:"prompt"`
	Args   []string `json:"args"`
}

type StandIn struct {
	t       testing.TB
	program string
	rollout string
}

func BuildStandIn(t testing.TB) *StandIn {
	t.Helper()
	dir, err := testexec.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program, err := dir.Build("codex", standInPackage, os.Environ(), "--version")
	if err != nil {
		t.Fatal(err)
	}
	return &StandIn{t: t, program: program}
}

func (s *StandIn) Join(l *Lab) {
	s.t.Helper()
	if l.Harness != StandInHarness {
		s.t.Fatalf("the stand-in agent answers as %s, and this lab's session is a %s one", StandInHarness, l.Harness)
	}
	l.env = append(l.env, "SESSIONPIPE_CODEX="+s.program)
	day := filepath.Join(l.Home, ".codex", "sessions", "2026", "01", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		s.t.Fatal(err)
	}
	meta, err := json.Marshal(map[string]any{
		"timestamp": "2026-01-02T10:00:00.000Z",
		"type":      "session_meta",
		"payload":   map[string]any{"id": l.ID, "cwd": l.Work, "cli_version": "0.170.0"},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.rollout = filepath.Join(day, "rollout-2026-01-02T10-00-00-"+l.ID+".jsonl")
	if err := os.WriteFile(s.rollout, append(meta, '\n'), 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.LastWritten(time.Now().Add(-time.Hour))
}

func (s *StandIn) LastWritten(at time.Time) {
	s.t.Helper()
	if err := os.Chtimes(s.rollout, at, at); err != nil {
		s.t.Fatal(err)
	}
}

func (s *StandIn) Received() []Received {
	s.t.Helper()
	f, err := os.Open(filepath.Join(filepath.Dir(s.program), "received.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	var all []Received
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		var r Received
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			s.t.Fatalf("the stand-in agent's record has a line that is not JSON: %v", err)
		}
		all = append(all, r)
	}
	return all
}

func (s *StandIn) Hold() (release func()) {
	s.t.Helper()
	hold := filepath.Join(filepath.Dir(s.program), "hold")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		s.t.Fatal(err)
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		if err := os.Remove(hold); err != nil {
			s.t.Errorf("the stand-in agent's hold could not be released: %v", err)
		}
	}
	s.t.Cleanup(release)
	return release
}

func (s *StandIn) WaitForTurns(n int) {
	s.t.Helper()
	for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if len(s.Received()) >= n {
			return
		}
	}
	s.t.Fatalf("the stand-in agent ran %d turns within a minute, want %d", len(s.Received()), n)
}

func (s *StandIn) FireHooks(l *Lab) {
	s.t.Helper()
	if s.rollout == "" {
		s.t.Fatal("the stand-in agent joins the lab before it is told to fire hooks")
	}
	body, err := json.Marshal(map[string]any{
		"node": l.node, "program": l.hook, "harness": l.Harness, "transcript": s.rollout, "folder": l.Work, "env": l.env,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.program), "hooks.json"), body, 0o600); err != nil {
		s.t.Fatal(err)
	}
}
